package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TestReorderColumns checks that a board's columns take the order given, and
// that a list which isn't exactly the board's columns changes nothing.
func TestReorderColumns(t *testing.T) {
	s := requireStore(t)
	resetDB(t)
	ctx := context.Background()

	orgA := seedOrg(t, "org-a")
	orgB := seedOrg(t, "org-b")
	userA := seedUser(t, orgA.ID, "alice")
	ticketA := seedTicket(t, orgA.ID, userA.ID, "a")   // board A1, one column
	ticketA2 := seedTicket(t, orgA.ID, userA.ID, "a2") // another board in the org

	board, todo := ticketA.BoardID, ticketA.ColumnID
	add := func(name string, pos float64) uuid.UUID {
		c, err := s.CreateColumn(ctx, orgA.ID, board, name, pos)
		if err != nil {
			t.Fatalf("create column: %v", err)
		}
		return c.ID
	}
	doing, done := add("Doing", 2000), add("Done", 3000)

	order := func() [3]uuid.UUID {
		t.Helper()
		cols, err := s.ListColumns(ctx, orgA.ID, board)
		if err != nil || len(cols) != 3 {
			t.Fatalf("list columns: %d, %v", len(cols), err)
		}
		return [3]uuid.UUID{cols[0].ID, cols[1].ID, cols[2].ID}
	}

	want := [3]uuid.UUID{done, todo, doing}
	if err := s.ReorderColumns(ctx, orgA.ID, board, want[:]); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	if got := order(); got != want {
		t.Fatalf("order = %v, want %v", got, want)
	}

	for _, tc := range []struct {
		name string
		org  uuid.UUID
		ids  []uuid.UUID
	}{
		{"a column missing", orgA.ID, []uuid.UUID{todo, doing}},
		{"a column twice", orgA.ID, []uuid.UUID{todo, doing, doing}},
		{"a column from another board", orgA.ID, []uuid.UUID{todo, doing, ticketA2.ColumnID}},
		{"one column too many", orgA.ID, []uuid.UUID{todo, doing, done, ticketA2.ColumnID}},
		{"nothing", orgA.ID, nil},
		{"caller from another org", orgB.ID, []uuid.UUID{todo, doing, done}},
	} {
		if err := s.ReorderColumns(ctx, tc.org, board, tc.ids); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: got %v, want pgx.ErrNoRows", tc.name, err)
		}
		if got := order(); got != want {
			t.Fatalf("%s changed the order to %v", tc.name, got)
		}
	}
}
