package http

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"restaurant-management-app/internal/dining/domain"
)

func (o *orderFixture) table(t *testing.T, number string) domain.Table {
	t.Helper()
	table, err := o.dining.CreateTable(context.Background(), o.root.AccessToken, number)
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func TestMoveSessionKeepsItsBill(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	path := "/sessions/" + o.session.ID + "/move"
	from, to, disabled := o.session.Table, o.table(t, "T2"), o.table(t, "T3")
	off := false
	if _, err := o.dining.UpdateTable(ctx, o.root.AccessToken, disabled.ID, domain.TablePatch{Active: &off}); err != nil {
		t.Fatal(err)
	}
	o.pay(t, o.add(t, 3), 1)

	for _, tt := range []struct {
		access string
		body   any
		want   int
	}{
		{"", map[string]any{"table_id": to.ID}, 401},
		{o.staff.AccessToken, map[string]any{}, 400},
		{o.staff.AccessToken, map[string]any{"table_id": "bad"}, 400},
		{o.staff.AccessToken, map[string]any{"table_id": uuid.NewString()}, 404},
		{o.staff.AccessToken, map[string]any{"table_id": disabled.ID}, 409},
		{o.staff.AccessToken, map[string]any{"table_id": from.ID}, 409},
		{o.staff.AccessToken, map[string]any{"table_id": to.ID}, 200},
	} {
		if res := staffRequest(t, o.f.handler, "POST", path, tt.access, tt.body); res.Code != tt.want {
			t.Fatalf("%v: got %d, want %d", tt.body, res.Code, tt.want)
		}
	}

	moved, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || moved.Table.ID != to.ID || moved.Table.Status != "occupied" || len(moved.Items) != 1 ||
		moved.Totals.PaidQty != 1 || moved.Totals.RemainingQty != 2 || !moved.OpenedAt.Equal(o.session.OpenedAt) {
		t.Fatalf("bill changed while moving: %+v %v", moved, err)
	}
	// The old table is free at once, and an occupied table takes nobody else.
	other, err := o.dining.OpenSession(ctx, o.staff.AccessToken, from.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.dining.MoveSession(ctx, o.staff.AccessToken, other.ID, to.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("moved onto an occupied table: %v", err)
	}
	// Ordering and paying go on at the new table.
	o.pay(t, o.add(t, 1), 1)
	o.pay(t, moved.Items[0], 2)
	if _, err := o.dining.CloseSession(ctx, o.staff.AccessToken, o.session.ID); err != nil {
		t.Fatal(err)
	}
	free := o.table(t, "T4")
	if _, err := o.dining.MoveSession(ctx, o.staff.AccessToken, o.session.ID, free.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("closed session moved: %v", err)
	}
	reject := func(session, table string) {
		t.Helper()
		_, err := o.f.pool.Exec(ctx, "UPDATE dining_sessions SET table_id=$1 WHERE id=$2", table, session)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("database allowed the move: %v", err)
		}
	}
	reject(o.session.ID, free.ID)
	reject(other.ID, disabled.ID)
	var audits int
	if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='dining.session_moved'").Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audits=%d %v", audits, err)
	}
}

func TestConcurrentMovesHaveOneWinner(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	second, target := o.table(t, "T2"), o.table(t, "T3")
	other, err := o.dining.OpenSession(ctx, o.staff.AccessToken, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	race := func(moves ...func() error) (won int) {
		t.Helper()
		start, results := make(chan struct{}), make(chan error, len(moves))
		var workers sync.WaitGroup
		for _, move := range moves {
			workers.Go(func() { <-start; results <- move() })
		}
		close(start)
		workers.Wait()
		close(results)
		for err := range results {
			if err == nil {
				won++
			} else if !errors.Is(err, domain.ErrConflict) {
				t.Fatal(err)
			}
		}
		return won
	}
	move := func(session, table string) func() error {
		return func() error { _, err := o.dining.MoveSession(ctx, o.staff.AccessToken, session, table); return err }
	}
	if won := race(move(o.session.ID, target.ID), move(other.ID, target.ID)); won != 1 {
		t.Fatalf("%d sessions moved to one table", won)
	}
	// Two occupied tables swapping at the same moment: both refused, no deadlock.
	a, _ := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	b, _ := o.dining.GetSession(ctx, o.staff.AccessToken, other.ID)
	for range 10 {
		if won := race(move(a.ID, b.Table.ID), move(b.ID, a.Table.ID)); won != 0 {
			t.Fatalf("%d moves onto occupied tables", won)
		}
	}
	// Moving while an order comes in: neither is lost.
	free := o.table(t, "T4")
	number := "A01"
	if won := race(move(a.ID, free.ID), func() error {
		_, err := o.dining.AddItem(ctx, o.staff.AccessToken, a.ID, domain.AddItemInput{MenuNumber: &number, Quantity: 1})
		return err
	}); won != 2 {
		t.Fatalf("only %d of move and order succeeded", won)
	}
	a, err = o.dining.GetSession(ctx, o.staff.AccessToken, a.ID)
	if err != nil || a.Table.ID != free.ID || len(a.Items) != 1 {
		t.Fatalf("after the race: %+v %v", a, err)
	}
}
