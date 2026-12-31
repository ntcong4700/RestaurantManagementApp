package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	auth "restaurant-management-app/internal/auth/domain"
	diningpostgres "restaurant-management-app/internal/dining/adapters/postgres"
	"restaurant-management-app/internal/payments/domain"
)

// Lock order extends the dining/payment protocol: table -> session -> items
// -> payment -> original allocations in ID order. Closed sessions are allowed.
func lockRefundPayment(ctx context.Context, tx pgx.Tx, paymentID string, exclusive bool) (domain.Payment, error) {
	var sessionID string
	if err := tx.QueryRow(ctx, "SELECT session_id FROM payments WHERE id=$1", paymentID).Scan(&sessionID); err != nil {
		return domain.Payment{}, databaseError(err)
	}
	session, err := diningpostgres.LockSession(ctx, tx, sessionID, exclusive)
	if err != nil {
		return domain.Payment{}, databaseError(err)
	}
	if exclusive {
		if err := diningpostgres.LoadOrder(ctx, tx, &session, true); err != nil {
			return domain.Payment{}, databaseError(err)
		}
	}
	lock := " FOR SHARE"
	if exclusive {
		lock = " FOR UPDATE"
	}
	var p domain.Payment
	if err := tx.QueryRow(ctx, `SELECT id,session_id,collected_by,method,amount_cents,currency,created_at
		FROM payments WHERE id=$1`+lock, paymentID).Scan(&p.ID, &p.SessionID, &p.CollectedBy, &p.Method, &p.AmountCents, &p.Currency, &p.CreatedAt); err != nil {
		return p, databaseError(err)
	}
	if exclusive {
		rows, err := tx.Query(ctx, "SELECT id FROM payment_allocations WHERE payment_id=$1 ORDER BY id FOR UPDATE", paymentID)
		if err != nil {
			return p, databaseError(err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return p, domain.ErrUnavailable
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return p, domain.ErrUnavailable
		}
	}
	return p, nil
}

func loadRefundable(ctx context.Context, tx pgx.Tx, paymentID string) (domain.RefundableBalance, error) {
	rows, err := tx.Query(ctx, `SELECT a.id,a.order_item_id,a.unit_price_cents,a.quantity,
		(SELECT coalesce(sum(quantity),0)::bigint FROM refund_allocations WHERE payment_allocation_id=a.id)
		FROM payment_allocations a WHERE a.payment_id=$1 ORDER BY a.id`, paymentID)
	if err != nil {
		return domain.RefundableBalance{}, databaseError(err)
	}
	defer rows.Close()
	lines := []domain.RefundableAllocation{}
	for rows.Next() {
		var line domain.RefundableAllocation
		if err := rows.Scan(&line.PaymentAllocationID, &line.OrderItemID, &line.UnitPriceCents, &line.PaidQty, &line.RefundedQty); err != nil {
			return domain.RefundableBalance{}, domain.ErrUnavailable
		}
		lines = append(lines, line)
	}
	if rows.Err() != nil {
		return domain.RefundableBalance{}, domain.ErrUnavailable
	}
	balance, err := domain.CalculateRefundable(lines)
	if err != nil {
		return balance, domain.ErrUnavailable
	}
	return balance, nil
}

func (s *Store) CreateRefund(ctx context.Context, actor auth.Actor, paymentID, key string, input domain.RefundInput, now time.Time, retention time.Duration) (domain.RefundReceipt, error) {
	var receipt domain.RefundReceipt
	err := s.transaction(ctx, actor, now, true, func(tx pgx.Tx) error {
		var err error
		input, err = input.Normalize()
		if err != nil || !domain.ValidKey(key) || retention < 24*time.Hour || retention > 8760*time.Hour {
			return domain.ErrInvalidInput
		}
		hash, err := input.Fingerprint()
		if err != nil {
			return err
		}
		endpoint := "/payments/" + paymentID + "/refunds"
		cached, err := reserve(ctx, tx, actor.UserID, endpoint, key, hash, retention)
		if err != nil {
			return err
		}
		if cached != nil {
			if err := json.Unmarshal(cached, &receipt); err != nil || receipt.Refund.ID == "" {
				return domain.ErrUnavailable
			}
			return nil
		}
		payment, err := lockRefundPayment(ctx, tx, paymentID, true)
		if err != nil {
			return err
		}
		balance, err := loadRefundable(ctx, tx, paymentID)
		if err != nil {
			return err
		}
		allocations, amount, err := domain.AllocateRefund(balance.Allocations, input)
		if err != nil {
			return err
		}
		refund := domain.Refund{ID: uuid.NewString(), PaymentID: paymentID, SessionID: payment.SessionID,
			CollectedBy: payment.CollectedBy, ProcessedBy: actor.UserID, Reason: input.Reason,
			AmountCents: amount, Currency: payment.Currency, CreatedAt: now, Allocations: allocations}
		if _, err := tx.Exec(ctx, `INSERT INTO refunds (id,payment_id,processed_by,reason,amount_cents,currency,created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, refund.ID, paymentID, actor.UserID, refund.Reason, amount, refund.Currency, now); err != nil {
			return databaseError(err)
		}
		for n := range refund.Allocations {
			a := &refund.Allocations[n]
			a.ID = uuid.NewString()
			if _, err := tx.Exec(ctx, `INSERT INTO refund_allocations (id,refund_id,payment_allocation_id,quantity,amount_cents)
				VALUES ($1,$2,$3,$4,$5)`, a.ID, refund.ID, a.PaymentAllocationID, a.Quantity, a.AmountCents); err != nil {
				return databaseError(err)
			}
		}
		balance, err = loadRefundable(ctx, tx, paymentID)
		if err != nil {
			return err
		}
		receipt = domain.RefundReceipt{Refund: refund, Refundable: balance}
		body, err := json.Marshal(receipt)
		if err != nil {
			return domain.ErrUnavailable
		}
		if _, err := tx.Exec(ctx, `UPDATE idempotency_keys SET refund_id=$4,response_status=201,response_body=$5::jsonb,
			expires_at=clock_timestamp()+$6*interval '1 hour' WHERE actor_id=$1 AND endpoint=$2 AND key=$3`,
			actor.UserID, endpoint, key, refund.ID, string(body), int64(retention/time.Hour)); err != nil {
			return domain.ErrUnavailable
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,entity_id,created_at)
			VALUES ($1,$2,'refund.created','refund',$3,$4)`, uuid.NewString(), actor.UserID, refund.ID, now); err != nil {
			return domain.ErrUnavailable
		}
		return nil
	})
	return receipt, err
}

func (s *Store) ListRefunds(ctx context.Context, actor auth.Actor, paymentID string, filter domain.Filter, now time.Time) (domain.RefundPage, error) {
	page := domain.RefundPage{Items: []domain.Refund{}, Limit: filter.Limit, Offset: filter.Offset}
	err := s.transaction(ctx, actor, now, true, func(tx pgx.Tx) error {
		if !filter.Valid() {
			return domain.ErrInvalidInput
		}
		payment, err := lockRefundPayment(ctx, tx, paymentID, false)
		if err != nil {
			return err
		}
		page.Refundable, err = loadRefundable(ctx, tx, paymentID)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM refunds WHERE payment_id=$1", paymentID).Scan(&page.Total); err != nil {
			return databaseError(err)
		}
		rows, err := tx.Query(ctx, `SELECT id,processed_by,reason,amount_cents,currency,created_at FROM refunds
			WHERE payment_id=$1 ORDER BY created_at,id LIMIT $2 OFFSET $3`, paymentID, filter.Limit, filter.Offset)
		if err != nil {
			return databaseError(err)
		}
		for rows.Next() {
			refund := domain.Refund{PaymentID: payment.ID, SessionID: payment.SessionID, CollectedBy: payment.CollectedBy, Allocations: []domain.RefundAllocation{}}
			if err := rows.Scan(&refund.ID, &refund.ProcessedBy, &refund.Reason, &refund.AmountCents, &refund.Currency, &refund.CreatedAt); err != nil {
				rows.Close()
				return domain.ErrUnavailable
			}
			page.Items = append(page.Items, refund)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return domain.ErrUnavailable
		}
		for n := range page.Items {
			rows, err := tx.Query(ctx, `SELECT r.id,r.payment_allocation_id,a.order_item_id,r.quantity,a.unit_price_cents,r.amount_cents
				FROM refund_allocations r JOIN payment_allocations a ON a.id=r.payment_allocation_id
				WHERE r.refund_id=$1 ORDER BY r.payment_allocation_id`, page.Items[n].ID)
			if err != nil {
				return databaseError(err)
			}
			for rows.Next() {
				var a domain.RefundAllocation
				if err := rows.Scan(&a.ID, &a.PaymentAllocationID, &a.OrderItemID, &a.Quantity, &a.UnitPriceCents, &a.AmountCents); err != nil {
					rows.Close()
					return domain.ErrUnavailable
				}
				page.Items[n].Allocations = append(page.Items[n].Allocations, a)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return domain.ErrUnavailable
			}
		}
		return nil
	})
	return page, err
}
