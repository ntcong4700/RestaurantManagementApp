package http

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestOrderNoteBelongsToItsLine(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	path := "/sessions/" + o.session.ID + "/items"
	type lineDTO struct {
		ID   string `json:"id"`
		Note string `json:"note"`
	}
	post := func(note any) lineDTO {
		t.Helper()
		body := map[string]any{"menu_number": "A01", "quantity": 1}
		if note != nil {
			body["note"] = note
		}
		return decodeMenu[lineDTO](t, staffRequest(t, o.f.handler, "POST", path, o.staff.AccessToken, body), 201)
	}
	want := map[string]string{}
	long := strings.Repeat("ở", 200)
	for _, tt := range []struct {
		note any
		want string
	}{{"  không hành, ít cay  ", "không hành, ít cay"}, {nil, ""}, {"   ", ""}, {long, long}} {
		line := post(tt.note)
		if line.Note != tt.want {
			t.Fatalf("note %q became %q", tt.note, line.Note)
		}
		want[line.ID] = tt.want
	}
	for _, bad := range []any{long + "x", "two\nlines", 5} {
		body := map[string]any{"menu_number": "A01", "quantity": 1, "note": bad}
		if res := staffRequest(t, o.f.handler, "POST", path, o.staff.AccessToken, body); res.Code != 400 {
			t.Fatalf("bad note accepted: %d", res.Code)
		}
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || len(detail.Items) != len(want) {
		t.Fatalf("bill: %+v %v", detail, err)
	}
	for _, line := range detail.Items {
		if line.Note != want[line.ID] {
			t.Fatalf("bill shows note %q, want %q", line.Note, want[line.ID])
		}
		_, err := o.f.pool.Exec(ctx, "UPDATE order_items SET note='changed' WHERE id=$1", line.ID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("note of a sent line could change: %v", err)
		}
	}
}
