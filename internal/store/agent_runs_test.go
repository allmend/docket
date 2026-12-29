package store

import (
	"context"
	"errors"
	"testing"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestInsertAgentRunAndStats(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	org := seedOrg(t, "agent-runs-org")
	agent, err := s.CreateAgent(ctx, org.ID, "coderbot", "Coder Bot", "coderbot@agents.local")
	if err != nil {
		t.Fatal(err)
	}
	ticket := seedTicket(t, org.ID, agent.ID, "Do the thing")

	tok, wall, add, rem := 100, 2500, 8, 2
	run, err := s.InsertAgentRun(ctx, &model.AgentRun{
		OrgID:       org.ID,
		TicketID:    ticket.ID,
		AgentUserID: agent.ID,
		Model:       "gpt-4.1",
		TaskKind:    "code",
		TotalTokens: &tok,
		WallMs:      &wall,
		DiffAdded:   &add,
		DiffRemoved: &rem,
	})
	if err != nil {
		t.Fatal(err)
	}
	if run.AgentName != "Coder Bot" || run.Model != "gpt-4.1" {
		t.Fatalf("run=%+v", run)
	}

	listed, err := s.ListAgentRunsForTicket(ctx, org.ID, ticket.ID)
	if err != nil || len(listed) != 1 {
		t.Fatalf("list=%v err=%v", listed, err)
	}

	stats, err := s.AgentRunStatsByAgentModel(ctx, org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 {
		t.Fatalf("stats=%+v", stats)
	}
	st := stats[0]
	if st.Runs != 1 || st.TotalTokens != 100 || st.CodeRuns != 1 || st.DiffAdded != 8 {
		t.Fatalf("rollup=%+v", st)
	}

	other := seedOrg(t, "agent-runs-other-org")
	otherAgent, err := s.CreateAgent(ctx, other.ID, "otherbot", "Other Bot", "otherbot@agents.local")
	if err != nil {
		t.Fatal(err)
	}
	otherTicket := seedTicket(t, other.ID, otherAgent.ID, "elsewhere")
	if _, err := s.InsertAgentRun(ctx, &model.AgentRun{
		OrgID: other.ID, TicketID: otherTicket.ID, AgentUserID: otherAgent.ID, Model: "other",
	}); err != nil {
		t.Fatal(err)
	}
	again, err := s.AgentRunStatsByAgentModel(ctx, org.ID)
	if err != nil || len(again) != 1 || again[0].AgentUserID != agent.ID {
		t.Fatalf("stats leaked: %+v err=%v", again, err)
	}
}

func TestInsertAgentRunRejectsForeignTicketAndComment(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	org := seedOrg(t, "agent-runs-guard-org")
	agent, err := s.CreateAgent(ctx, org.ID, "guardbot", "Guard Bot", "guardbot@agents.local")
	if err != nil {
		t.Fatal(err)
	}
	home := seedTicket(t, org.ID, agent.ID, "home")
	other := seedTicket(t, org.ID, agent.ID, "other")
	comment, err := s.CreateComment(ctx, org.ID, home.ID, agent.ID, "on home")
	if err != nil {
		t.Fatal(err)
	}

	foreignOrg := seedOrg(t, "agent-runs-guard-foreign")
	foreignTicket := seedTicket(t, foreignOrg.ID, seedUser(t, foreignOrg.ID, "eve").ID, "foreign")
	if _, err := s.InsertAgentRun(ctx, &model.AgentRun{
		OrgID: org.ID, TicketID: foreignTicket.ID, AgentUserID: agent.ID, Model: "nope",
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("foreign ticket: %v", err)
	}

	if _, err := s.InsertAgentRun(ctx, &model.AgentRun{
		OrgID: org.ID, TicketID: other.ID, AgentUserID: agent.ID, CommentID: &comment.ID, Model: "nope",
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("comment on a different ticket: %v", err)
	}

	missing := uuid.New()
	if _, err := s.InsertAgentRun(ctx, &model.AgentRun{
		OrgID: org.ID, TicketID: home.ID, AgentUserID: agent.ID, CommentID: &missing, Model: "nope",
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("missing comment: %v", err)
	}

	linked, err := s.InsertAgentRun(ctx, &model.AgentRun{
		OrgID: org.ID, TicketID: home.ID, AgentUserID: agent.ID, CommentID: &comment.ID, Model: "ok", Summary: "done",
	})
	if err != nil {
		t.Fatal(err)
	}
	if linked.CommentID == nil || *linked.CommentID != comment.ID || linked.Summary != "done" {
		t.Fatalf("linked=%+v", linked)
	}
}
