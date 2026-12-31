package postgres

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/dining/domain"
	menu "restaurant-management-app/internal/menu/domain"
)

// LockSession acquires table then session locks. All settlement writers must
// use this protocol before reading quantities or locking order items.
func LockSession(ctx context.Context, tx pgx.Tx, id string, exclusive bool) (domain.Session, error) {
	var tableID string
	if err := tx.QueryRow(ctx, "SELECT table_id FROM dining_sessions WHERE id=$1", id).Scan(&tableID); err != nil {
		return domain.Session{}, databaseError(err)
	}
	lock := " FOR SHARE"
	if exclusive {
		lock = " FOR UPDATE"
	}
	var found string
	if err := tx.QueryRow(ctx, "SELECT id FROM restaurant_tables WHERE id=$1"+lock, tableID).Scan(&found); err != nil {
		return domain.Session{}, databaseError(err)
	}
	return readSession(tx.QueryRow(ctx, sessionSelect+lock+" OF d", id))
}

// LoadOrder reads quantities in a fresh statement after LockSession; lock=true
// locks existing items in ID order first. Shared with the payment SQL adapter.
func LoadOrder(ctx context.Context, tx pgx.Tx, session *domain.Session, lock bool) error {
	if lock {
		rows, err := tx.Query(ctx, "SELECT id FROM order_items WHERE session_id=$1 ORDER BY id FOR UPDATE", session.ID)
		if err != nil {
			return databaseError(err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return domain.ErrUnavailable
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return domain.ErrUnavailable
		}
	}
	rows, err := tx.Query(ctx, `SELECT o.id,o.session_id,o.menu_item_id,o.menu_number_snapshot,o.name_snapshot,
		o.unit_price_cents,o.currency,o.ordered_qty,o.cancelled_qty,
		(SELECT coalesce(sum(quantity),0)::bigint FROM payment_allocations WHERE order_item_id=o.id),
		coalesce(o.note,''),o.created_by,o.created_at FROM order_items o WHERE o.session_id=$1 ORDER BY o.created_at,o.id`, session.ID)
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	session.Items = []domain.OrderItem{}
	for rows.Next() {
		var item domain.OrderItem
		if err := rows.Scan(&item.ID, &item.SessionID, &item.MenuItemID, &item.MenuNumberSnapshot, &item.NameSnapshot,
			&item.UnitPriceCents, &item.Currency, &item.OrderedQty, &item.CancelledQty, &item.PaidQty, &item.Note, &item.CreatedBy, &item.CreatedAt); err != nil {
			return domain.ErrUnavailable
		}
		session.Items = append(session.Items, item)
	}
	if rows.Err() != nil {
		return domain.ErrUnavailable
	}
	session.Totals, err = domain.CalculateTotals(session.Items)
	if err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

func (s *Store) AddItem(ctx context.Context, actor auth.Actor, sessionID string, input domain.AddItemInput, now time.Time) (domain.OrderItem, error) {
	var item domain.OrderItem
	err := s.transaction(ctx, actor, now, false, false, func(tx pgx.Tx) error {
		var err error
		input, err = input.Normalize()
		if err != nil {
			return err
		}
		session, err := LockSession(ctx, tx, sessionID, true)
		if err != nil {
			return err
		}
		if session.Status != "open" {
			return domain.ErrConflict
		}
		if err := LoadOrder(ctx, tx, &session, true); err != nil {
			return err
		}
		if len(session.Items) >= domain.MaxSessionItems || (session.Totals.PaidQty > 0 && session.Totals.RemainingQty == 0) {
			return domain.ErrConflict
		}
		column, identifier := "id", ""
		if input.MenuItemID != nil {
			identifier = *input.MenuItemID
		} else {
			column, identifier = "menu_number", *input.MenuNumber
		}
		var categoryID string
		var sizes []menu.Size
		var active, categoryActive bool
		if err := tx.QueryRow(ctx, `SELECT id,category_id,menu_number,name,price_cents,sizes,currency,active
			FROM menu_items WHERE `+column+`=$1 AND deleted_at IS NULL FOR SHARE`, identifier).
			Scan(&item.MenuItemID, &categoryID, &item.MenuNumberSnapshot, &item.NameSnapshot, &item.UnitPriceCents, &sizes, &item.Currency, &active); err != nil {
			return databaseError(err)
		}
		if err := tx.QueryRow(ctx, "SELECT active FROM menu_categories WHERE id=$1 FOR SHARE", categoryID).Scan(&categoryActive); err != nil {
			return databaseError(err)
		}
		// A missing, unknown or removed size means the menu changed since it was shown.
		if !active || !categoryActive || (input.Size == nil) != (len(sizes) == 0) {
			return domain.ErrConflict
		}
		if input.Size != nil {
			at := slices.IndexFunc(sizes, func(size menu.Size) bool { return size.Name == *input.Size })
			if at < 0 {
				return domain.ErrConflict
			}
			item.NameSnapshot += " (" + sizes[at].Name + ")"
			item.UnitPriceCents = sizes[at].PriceCents
		}
		item.ID, item.SessionID, item.OrderedQty = uuid.NewString(), sessionID, input.Quantity
		item.Note = input.Note
		item.CreatedBy, item.CreatedAt = actor.UserID, now
		if _, err := domain.CalculateTotals(append(session.Items, item)); err != nil {
			return domain.ErrInvalidInput
		}
		if _, err := tx.Exec(ctx, `INSERT INTO order_items
			(id,session_id,menu_item_id,menu_number_snapshot,name_snapshot,unit_price_cents,currency,ordered_qty,created_by,created_at,note)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,nullif($11,''))`, item.ID, sessionID, item.MenuItemID, item.MenuNumberSnapshot,
			item.NameSnapshot, item.UnitPriceCents, item.Currency, item.OrderedQty, actor.UserID, now, item.Note); err != nil {
			return databaseError(err)
		}
		return audit(ctx, tx, actor.UserID, "dining.order_item_added", "order_item", item.ID, now)
	})
	return item, err
}

func (s *Store) CancelItem(ctx context.Context, actor auth.Actor, sessionID, itemID string, input domain.CancelInput, now time.Time) (domain.CancellationResult, error) {
	var result domain.CancellationResult
	err := s.transaction(ctx, actor, now, true, false, func(tx pgx.Tx) error {
		session, err := LockSession(ctx, tx, sessionID, true)
		if err != nil {
			return err
		}
		if session.Status != "open" {
			return domain.ErrConflict
		}
		if err := LoadOrder(ctx, tx, &session, true); err != nil {
			return err
		}
		var item *domain.OrderItem
		for i := range session.Items {
			if session.Items[i].ID == itemID {
				item = &session.Items[i]
				break
			}
		}
		if item == nil {
			return domain.ErrNotFound
		}
		if input.Quantity > item.RemainingQty() {
			return domain.ErrConflict
		}
		item.CancelledQty += input.Quantity
		event := domain.Cancellation{ID: uuid.NewString(), OrderItemID: item.ID, Quantity: input.Quantity,
			Reason: input.Reason, CancelledBy: actor.UserID, CreatedAt: now}
		if _, err := tx.Exec(ctx, "UPDATE order_items SET cancelled_qty=$1 WHERE id=$2", item.CancelledQty, item.ID); err != nil {
			return databaseError(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO order_item_cancellations (id,order_item_id,quantity,reason,cancelled_by,created_at)
			VALUES ($1,$2,$3,$4,$5,$6)`, event.ID, item.ID, input.Quantity, event.Reason, actor.UserID, now); err != nil {
			return databaseError(err)
		}
		result = domain.CancellationResult{Cancellation: event, Item: *item}
		return audit(ctx, tx, actor.UserID, "dining.order_item_cancelled", "order_item", item.ID, now)
	})
	return result, err
}

func (s *Store) CloseSession(ctx context.Context, actor auth.Actor, sessionID string, now time.Time) (domain.Session, error) {
	var session domain.Session
	err := s.transaction(ctx, actor, now, false, false, func(tx pgx.Tx) error {
		var err error
		session, err = LockSession(ctx, tx, sessionID, true)
		if err != nil {
			return err
		}
		if session.Status != "open" {
			return domain.ErrConflict
		}
		if err := LoadOrder(ctx, tx, &session, true); err != nil {
			return err
		}
		if session.Totals.RemainingQty != 0 {
			return domain.ErrConflict
		}
		if _, err := tx.Exec(ctx, "UPDATE dining_sessions SET status='closed',closed_at=greatest($1,opened_at) WHERE id=$2", now, session.ID); err != nil {
			return databaseError(err)
		}
		closed, err := readSession(tx.QueryRow(ctx, sessionSelect, session.ID))
		if err != nil {
			return err
		}
		closed.Items, closed.Totals = session.Items, session.Totals
		session = closed
		return audit(ctx, tx, actor.UserID, "dining.session_closed", "dining_session", session.ID, now)
	})
	return session, err
}

func (s *Store) MoveSession(ctx context.Context, actor auth.Actor, sessionID, tableID string, now time.Time) (domain.Session, error) {
	var session domain.Session
	err := s.transaction(ctx, actor, now, false, false, func(tx pgx.Tx) error {
		var from string
		if err := tx.QueryRow(ctx, "SELECT table_id FROM dining_sessions WHERE id=$1", sessionID).Scan(&from); err != nil {
			return databaseError(err)
		}
		// Both tables in ID order, then the session: opposite moves cannot deadlock.
		for _, id := range []string{min(from, tableID), max(from, tableID)} {
			if err := lockTable(ctx, tx, id); err != nil {
				return err
			}
		}
		current, err := readSession(tx.QueryRow(ctx, sessionSelect+" FOR UPDATE OF d", sessionID))
		if err != nil {
			return err
		}
		target, err := readTable(tx.QueryRow(ctx, tableSelect, tableID))
		if err != nil {
			return err
		}
		// A different current table means someone else moved this session first.
		if current.Status != "open" || current.Table.ID != from || !target.Active || target.CurrentSessionID != nil {
			return domain.ErrConflict
		}
		if _, err := tx.Exec(ctx, "UPDATE dining_sessions SET table_id=$1 WHERE id=$2", tableID, sessionID); err != nil {
			return databaseError(err)
		}
		if session, err = readSession(tx.QueryRow(ctx, sessionSelect, sessionID)); err != nil {
			return err
		}
		if err := LoadOrder(ctx, tx, &session, false); err != nil {
			return err
		}
		return audit(ctx, tx, actor.UserID, "dining.session_moved", "dining_session", sessionID, now)
	})
	return session, err
}
