package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	auth "restaurant-management-app/internal/auth/domain"
	diningpostgres "restaurant-management-app/internal/dining/adapters/postgres"
	dining "restaurant-management-app/internal/dining/domain"
	"restaurant-management-app/internal/payments/application"
	"restaurant-management-app/internal/payments/domain"
	platform "restaurant-management-app/internal/platform/postgres"
)

type Store struct{ pool *pgxpool.Pool }

var _ application.Store = (*Store)(nil)

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func databaseError(err error) error {
	switch {
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, dining.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, dining.ErrConflict):
		return domain.ErrConflict
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505", "23514":
			return domain.ErrConflict
		case "23503":
			return domain.ErrNotFound
		}
	}
	return domain.ErrUnavailable
}

func (s *Store) transaction(ctx context.Context, actor auth.Actor, now time.Time, rootOnly bool, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ErrUnavailable
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if err := platform.AuthorizeActor(ctx, tx, actor, now, rootOnly, false); err != nil {
		if errors.Is(err, auth.ErrUnavailable) {
			return domain.ErrUnavailable
		}
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

// reserve serializes identical actor/endpoint/key operations before taking
// business locks. A blocked INSERT is followed by a fresh row-lock statement.
func reserve(ctx context.Context, tx pgx.Tx, actorID, endpoint, key string, hash []byte, retention time.Duration) (json.RawMessage, error) {
	hours := int64(retention / time.Hour)
	tag, err := tx.Exec(ctx, `INSERT INTO idempotency_keys (actor_id,endpoint,key,request_hash,expires_at)
		VALUES ($1,$2,$3,$4,clock_timestamp()+$5*interval '1 hour')
		ON CONFLICT (actor_id,endpoint,key) DO NOTHING`, actorID, endpoint, key, hash, hours)
	if err != nil {
		return nil, databaseError(err)
	}
	if tag.RowsAffected() == 1 {
		return nil, nil
	}
	var oldHash, body []byte
	var expired bool
	if err := tx.QueryRow(ctx, `SELECT request_hash,response_body::text,expires_at<=clock_timestamp()
		FROM idempotency_keys WHERE actor_id=$1 AND endpoint=$2 AND key=$3 FOR UPDATE`,
		actorID, endpoint, key).Scan(&oldHash, &body, &expired); err != nil {
		return nil, databaseError(err)
	}
	if expired {
		_, err := tx.Exec(ctx, `UPDATE idempotency_keys SET request_hash=$4,payment_id=NULL,refund_id=NULL,response_status=NULL,response_body=NULL,
			created_at=clock_timestamp(),expires_at=clock_timestamp()+$5*interval '1 hour'
			WHERE actor_id=$1 AND endpoint=$2 AND key=$3`, actorID, endpoint, key, hash, hours)
		if err != nil {
			return nil, databaseError(err)
		}
		return nil, nil
	}
	if !bytes.Equal(oldHash, hash) {
		return nil, domain.ErrIdempotencyConflict
	}
	if !json.Valid(body) {
		return nil, domain.ErrUnavailable
	}
	return body, nil
}

func (s *Store) Create(ctx context.Context, actor auth.Actor, sessionID, key string, input domain.Input, now time.Time, retention time.Duration) (domain.Receipt, error) {
	var receipt domain.Receipt
	err := s.transaction(ctx, actor, now, false, func(tx pgx.Tx) error {
		var err error
		input, err = input.Normalize()
		if err != nil || !domain.ValidKey(key) || retention < 24*time.Hour || retention > 8760*time.Hour {
			return domain.ErrInvalidInput
		}
		hash, err := input.Fingerprint()
		if err != nil {
			return err
		}
		endpoint := "/sessions/" + sessionID + "/payments"
		cached, err := reserve(ctx, tx, actor.UserID, endpoint, key, hash, retention)
		if err != nil {
			return err
		}
		if cached != nil {
			if err := json.Unmarshal(cached, &receipt); err != nil || receipt.Payment.ID == "" {
				return domain.ErrUnavailable
			}
			return nil
		}
		session, err := diningpostgres.LockSession(ctx, tx, sessionID, true)
		if err != nil {
			return databaseError(err)
		}
		if session.Status != "open" {
			return domain.ErrConflict
		}
		if err := diningpostgres.LoadOrder(ctx, tx, &session, true); err != nil {
			return databaseError(err)
		}
		allocations, amount, err := domain.Allocate(session.Items, input)
		if err != nil {
			return err
		}
		payment := domain.Payment{ID: uuid.NewString(), SessionID: session.ID, CollectedBy: actor.UserID,
			Method: input.Method, AmountCents: amount, Currency: "EUR", CreatedAt: now, Allocations: allocations}
		if _, err := tx.Exec(ctx, `INSERT INTO payments (id,session_id,collected_by,method,amount_cents,currency,created_at)
			VALUES ($1,$2,$3,$4,$5,'EUR',$6)`, payment.ID, sessionID, actor.UserID, payment.Method, amount, now); err != nil {
			return databaseError(err)
		}
		for n := range payment.Allocations {
			a := &payment.Allocations[n]
			a.ID = uuid.NewString()
			if _, err := tx.Exec(ctx, `INSERT INTO payment_allocations (id,payment_id,order_item_id,quantity,unit_price_cents,amount_cents)
				VALUES ($1,$2,$3,$4,$5,$6)`, a.ID, payment.ID, a.OrderItemID, a.Quantity, a.UnitPriceCents, a.AmountCents); err != nil {
				return databaseError(err)
			}
		}
		if err := diningpostgres.LoadOrder(ctx, tx, &session, false); err != nil {
			return databaseError(err)
		}
		receipt = domain.Receipt{Payment: payment, Remaining: domain.Balance{Quantity: session.Totals.RemainingQty,
			AmountCents: session.Totals.RemainingCents, Currency: "EUR", PaymentStatus: session.Totals.PaymentStatus,
			CanClose: session.Totals.RemainingQty == 0}}
		body, err := json.Marshal(receipt)
		if err != nil {
			return domain.ErrUnavailable
		}
		if _, err := tx.Exec(ctx, `UPDATE idempotency_keys SET payment_id=$4,response_status=201,response_body=$5::jsonb,
			expires_at=clock_timestamp()+$6*interval '1 hour' WHERE actor_id=$1 AND endpoint=$2 AND key=$3`,
			actor.UserID, endpoint, key, payment.ID, string(body), int64(retention/time.Hour)); err != nil {
			return domain.ErrUnavailable
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,entity_id,created_at)
			VALUES ($1,$2,'payment.created','payment',$3,$4)`, uuid.NewString(), actor.UserID, payment.ID, now); err != nil {
			return domain.ErrUnavailable
		}
		return nil
	})
	return receipt, err
}

func (s *Store) List(ctx context.Context, actor auth.Actor, sessionID string, filter domain.Filter, now time.Time) (domain.Page, error) {
	page := domain.Page{Items: []domain.Payment{}, Limit: filter.Limit, Offset: filter.Offset}
	err := s.transaction(ctx, actor, now, false, func(tx pgx.Tx) error {
		if !filter.Valid() {
			return domain.ErrInvalidInput
		}
		if _, err := diningpostgres.LockSession(ctx, tx, sessionID, false); err != nil {
			return databaseError(err)
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM payments WHERE session_id=$1", sessionID).Scan(&page.Total); err != nil {
			return databaseError(err)
		}
		rows, err := tx.Query(ctx, `SELECT id,session_id,collected_by,method,amount_cents,currency,created_at
			FROM payments WHERE session_id=$1 ORDER BY created_at,id LIMIT $2 OFFSET $3`, sessionID, filter.Limit, filter.Offset)
		if err != nil {
			return databaseError(err)
		}
		for rows.Next() {
			var p domain.Payment
			if err := rows.Scan(&p.ID, &p.SessionID, &p.CollectedBy, &p.Method, &p.AmountCents, &p.Currency, &p.CreatedAt); err != nil {
				rows.Close()
				return domain.ErrUnavailable
			}
			p.Allocations = []domain.Allocation{}
			page.Items = append(page.Items, p)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return domain.ErrUnavailable
		}
		for n := range page.Items {
			rows, err := tx.Query(ctx, `SELECT id,order_item_id,quantity,unit_price_cents,amount_cents FROM payment_allocations
				WHERE payment_id=$1 ORDER BY order_item_id`, page.Items[n].ID)
			if err != nil {
				return databaseError(err)
			}
			for rows.Next() {
				var a domain.Allocation
				if err := rows.Scan(&a.ID, &a.OrderItemID, &a.Quantity, &a.UnitPriceCents, &a.AmountCents); err != nil {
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
