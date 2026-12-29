package store

import (
	"context"
	"errors"
	"testing"

	"github.com/allmend/docket/internal/model"
	"github.com/jackc/pgx/v5"
)

// epicWorld is an org with two workspaces and an epic in the first.
type epicWorld struct {
	org    *model.Org
	user   *model.User
	teams  [2]*model.Team
	boards [2]*model.Board
	cols   [2]*model.Column
	epic   *model.Ticket
	n      int
}

func buildEpicWorld(t *testing.T, slug string, mode model.BoardMode) *epicWorld {
	t.Helper()
	ctx := context.Background()
	w := &epicWorld{org: seedOrg(t, slug)}
	w.user = seedUser(t, w.org.ID, slug+"-lead")
	for i, key := range []string{"AA", "BB"} {
		var err error
		if w.teams[i], err = testStore.CreateTeam(ctx, w.org.ID, w.user.ID, key, key, slug+"-"+key, ""); err != nil {
			t.Fatalf("team: %v", err)
		}
		if w.boards[i], err = testStore.CreateBoard(ctx, w.org.ID, w.user.ID, &w.teams[i].ID, key, "", mode); err != nil {
			t.Fatalf("board: %v", err)
		}
		if w.cols[i], err = testStore.CreateColumn(ctx, w.org.ID, w.boards[i].ID, "To Do", 1000); err != nil {
			t.Fatalf("column: %v", err)
		}
	}
	w.n = 1
	epic, err := testStore.CreateEpic(ctx, w.org.ID, w.boards[0].ID, w.cols[0].ID, w.user.ID, &w.teams[0].ID, 1, "Billing rewrite", "", &w.user.ID)
	if err != nil {
		t.Fatalf("epic: %v", err)
	}
	w.epic = epic
	return w
}

func (w *epicWorld) ticket(t *testing.T, ws int, pts float64, closeReason string) *model.Ticket {
	t.Helper()
	ctx := context.Background()
	w.n++
	tk, err := testStore.CreateTicket(ctx, w.org.ID, w.boards[ws].ID, w.cols[ws].ID, w.user.ID, &w.teams[ws].ID, w.n, "Billing work", "", model.PriorityNone, float64(w.n)*1000)
	if err != nil {
		t.Fatalf("ticket: %v", err)
	}
	if _, err := testStore.UpdateTicketPoints(ctx, w.org.ID, tk.ID, &pts); err != nil {
		t.Fatalf("points: %v", err)
	}
	if err := testStore.SetTicketEpic(ctx, w.org.ID, tk.ID, &w.epic.ID); err != nil {
		t.Fatalf("set epic: %v", err)
	}
	if closeReason != "" {
		if _, err := testStore.CloseTicket(ctx, w.org.ID, tk.ID, closeReason); err != nil {
			t.Fatalf("close: %v", err)
		}
	}
	return tk
}

func TestEpicProgress_CountsAcrossWorkspacesAndSkipsDropped(t *testing.T) {
	s := requireStore(t)
	resetDB(t)
	ctx := context.Background()
	w := buildEpicWorld(t, "org", model.BoardModeKanban)

	if w.epic.Kind != model.KindEpic || w.epic.AssigneeName == nil || *w.epic.AssigneeName != w.user.Name {
		t.Fatalf("epic lost its kind or lead: %+v", w.epic)
	}
	open := w.ticket(t, 0, 3, "")
	w.ticket(t, 1, 5, model.CloseReasonDone)
	w.ticket(t, 1, 8, model.CloseReasonWontDo)

	want := model.EpicProgress{Done: 1, Total: 2, Dropped: 1, DonePoints: 5, TotalPoints: 8}
	if got, err := s.GetEpicProgress(ctx, w.org.ID, w.epic.ID); err != nil || got != want {
		t.Fatalf("GetEpicProgress = %+v, %v; want %+v", got, err, want)
	}
	epics, err := s.ListEpics(ctx, w.org.ID, w.boards[0].ID)
	if err != nil || len(epics) != 1 || epics[0].Progress != want || epics[0].DisplayID() != "AA-1" {
		t.Fatalf("ListEpics = %+v, %v; want one with %+v", epics, err, want)
	}
	if other, _ := s.ListEpics(ctx, w.org.ID, w.boards[1].ID); len(other) != 0 {
		t.Fatalf("the epic is listed in a workspace it doesn't belong to: %+v", other)
	}
	tickets, err := s.ListEpicTickets(ctx, w.org.ID, w.epic.ID)
	if err != nil || len(tickets) != 3 || tickets[0].ID != open.ID {
		t.Fatalf("ListEpicTickets = %d tickets, %v; want 3, the open one first", len(tickets), err)
	}
	if got := tickets[0]; got.EpicRef != "AA-1" || got.EpicTitle != "Billing rewrite" {
		t.Errorf("ticket doesn't name its epic: %q %q", got.EpicRef, got.EpicTitle)
	}
	// RETURNING has its own copy of those columns.
	upd, err := s.UpdateTicketTitle(ctx, w.org.ID, open.ID, "Renamed")
	if err != nil || upd.EpicRef != "AA-1" || upd.EpicTitle != "Billing rewrite" {
		t.Errorf("update returned epic %q %q, %v", upd.EpicRef, upd.EpicTitle, err)
	}

	// Deleting the epic keeps its tickets.
	if err := s.DeleteTicket(ctx, w.org.ID, w.epic.ID); err != nil {
		t.Fatalf("delete epic: %v", err)
	}
	if got, err := s.GetTicket(ctx, w.org.ID, open.ID); err != nil || got.EpicID != nil {
		t.Fatalf("after deleting the epic: %+v, %v", got, err)
	}
}

// Everything that shows or counts a board's tickets leaves its epics out.
func TestEpics_AreNotBoardTickets(t *testing.T) {
	s := requireStore(t)
	for _, mode := range []model.BoardMode{model.BoardModeKanban, model.BoardModeScrum} {
		t.Run(string(mode), func(t *testing.T) {
			resetDB(t)
			ctx := context.Background()
			w := buildEpicWorld(t, "org", mode)
			org, board, col := w.org.ID, w.boards[0].ID, w.cols[0].ID

			lists := map[string]func() ([]model.Ticket, error){
				"board":    func() ([]model.Ticket, error) { return s.ListTicketsByBoard(ctx, org, board) },
				"column":   func() ([]model.Ticket, error) { return s.ListTicketsByColumn(ctx, org, col) },
				"team":     func() ([]model.Ticket, error) { return s.ListTicketsByTeam(ctx, org, w.teams[0].ID) },
				"backlog":  func() ([]model.Ticket, error) { return s.ListBacklogTickets(ctx, org, board) },
				"assignee": func() ([]model.Ticket, error) { return s.ListTicketsByAssignee(ctx, org, w.user.ID) },
			}
			for name, list := range lists {
				if got, err := list(); err != nil || len(got) != 0 {
					t.Errorf("%s: %d tickets, %v; want none", name, len(got), err)
				}
			}
			if n, err := s.CountBacklogTickets(ctx, org, board); err != nil || n != 0 {
				t.Errorf("CountBacklogTickets = %d, %v", n, err)
			}
			if rows, err := s.MetricsTicketCounts(ctx, org); err != nil || len(rows) != 0 {
				t.Errorf("MetricsTicketCounts = %+v, %v", rows, err)
			}
			if rows, err := s.MetricsBacklogSize(ctx, org); err != nil || len(rows) != 0 {
				t.Errorf("MetricsBacklogSize = %+v, %v", rows, err)
			}
			// It doesn't stop its column from being deleted, but must be moved out first.
			if c, err := s.CountColumnTickets(ctx, org, col); err != nil || c.Visible() != 0 || c.Hidden != 1 {
				t.Errorf("CountColumnTickets = %+v, %v; want one hidden", c, err)
			}
			if _, err := s.CloseTicket(ctx, org, w.epic.ID, model.CloseReasonDone); err != nil {
				t.Fatalf("close: %v", err)
			}
			f, err := s.FlowSummary(ctx, org, board)
			if err != nil || f.Open() != 0 || f.DoneLast7d != 0 {
				t.Errorf("FlowSummary = %+v, %v", f, err)
			}
		})
	}
}

func TestEpics_Guards(t *testing.T) {
	s := requireStore(t)
	resetDB(t)
	ctx := context.Background()
	a := buildEpicWorld(t, "org-a", model.BoardModeScrum)
	b := buildEpicWorld(t, "org-b", model.BoardModeScrum)
	tk := a.ticket(t, 0, 1, "")
	plain := a.ticket(t, 1, 1, "")

	rejected := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: err = %v, want pgx.ErrNoRows", name, err)
		}
	}
	rejected("another org's epic", s.SetTicketEpic(ctx, a.org.ID, tk.ID, &b.epic.ID))
	rejected("another org's ticket", s.SetTicketEpic(ctx, b.org.ID, tk.ID, &b.epic.ID))
	rejected("a ticket that isn't an epic", s.SetTicketEpic(ctx, a.org.ID, tk.ID, &plain.ID))
	rejected("an epic in an epic", s.SetTicketEpic(ctx, a.org.ID, a.epic.ID, &a.epic.ID))
	rejected("another org's lead", s.SetEpicLead(ctx, a.org.ID, a.epic.ID, &b.user.ID))
	rejected("a lead on a ticket", s.SetEpicLead(ctx, a.org.ID, tk.ID, &a.user.ID))
	_, err := s.CreateEpic(ctx, a.org.ID, a.boards[0].ID, a.cols[0].ID, a.user.ID, &a.teams[0].ID, 99, "x", "", &b.user.ID)
	rejected("creating with another org's lead", err)

	sprint, err := s.CreateSprint(ctx, a.org.ID, a.boards[0].ID, a.user.ID, "S1", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rejected("an epic in a sprint", s.AssignTicketToSprint(ctx, a.org.ID, a.epic.ID, &sprint.ID))
	pts := 3.0
	if _, err := s.UpdateTicketPoints(ctx, a.org.ID, a.epic.ID, &pts); err == nil {
		t.Error("an epic got points of its own")
	}

	// The lead can be cleared, and a ticket taken out of its epic.
	if err := s.SetEpicLead(ctx, a.org.ID, a.epic.ID, nil); err != nil {
		t.Errorf("clear lead: %v", err)
	}
	if err := s.SetTicketEpic(ctx, a.org.ID, tk.ID, nil); err != nil {
		t.Errorf("leave epic: %v", err)
	}
	if got, _ := s.GetTicket(ctx, a.org.ID, tk.ID); got.EpicID != nil {
		t.Error("the ticket is still in its epic")
	}

	// The search offers tickets not in the epic yet, never epics or org B's.
	b.ticket(t, 0, 1, "")
	found, err := s.SearchTicketsForEpic(ctx, a.org.ID, a.epic.ID, "Billing")
	if err != nil || len(found) != 1 || found[0].ID != tk.ID {
		t.Errorf("search = %+v, %v; want only the ticket outside the epic", found, err)
	}
	if got, _ := s.ListEpicTickets(ctx, a.org.ID, b.epic.ID); len(got) != 0 {
		t.Errorf("org A sees org B's epic tickets: %+v", got)
	}
	if p, _ := s.GetEpicProgress(ctx, a.org.ID, b.epic.ID); p != (model.EpicProgress{}) {
		t.Errorf("org A sees org B's epic progress: %+v", p)
	}
}
