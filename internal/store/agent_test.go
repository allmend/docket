package store

import (
	"context"
	"errors"
	"testing"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
)

func TestCreateAgentAndList(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	org := seedOrg(t, "agents-org")

	agent, err := s.CreateAgent(ctx, org.ID, "sprintbot", "Sprint Bot", "sprintbot@agents.local")
	if err != nil {
		t.Fatal(err)
	}
	if agent.Kind != model.UserKindAgent {
		t.Fatalf("kind=%q", agent.Kind)
	}

	agents, err := s.ListAgents(ctx, org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 1 || agents[0].Username != "sprintbot" {
		t.Fatalf("agents=%+v", agents)
	}

	humans, err := s.ListOrgMembers(ctx, org.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range humans {
		if h.Kind == model.UserKindAgent {
			t.Fatal("agents must not appear in human members list")
		}
	}

	other := seedOrg(t, "agents-other-org")
	leaked, err := s.ListAgents(ctx, other.ID)
	if err != nil || len(leaked) != 0 {
		t.Fatalf("other org agents=%v err=%v", leaked, err)
	}

	if _, err := s.CreateAgent(ctx, org.ID, "sprintbot", "Again", "again@agents.local"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate username: %v", err)
	}
}

func TestHumanUserKindAndAgentTokenRevoke(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	org := seedOrg(t, "agents-token-org")
	human := seedUser(t, org.ID, "ada")
	if human.Kind != model.UserKindHuman {
		t.Fatalf("kind=%q", human.Kind)
	}
	agent, err := s.CreateAgent(ctx, org.ID, "revokebot", "Revoke Bot", "revokebot@agents.local")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAgent(ctx, org.ID, "ada", "Taken", "ada-agent@agents.local"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("agent colliding with a human: %v", err)
	}

	agentTok, err := s.CreateAPIToken(ctx, org.ID, agent.ID, "agent", "hash-"+uuid.NewString(), model.ScopeAPIWrite)
	if err != nil {
		t.Fatal(err)
	}
	humanTok, err := s.CreateAPIToken(ctx, org.ID, human.ID, "human", "hash-"+uuid.NewString(), model.ScopeAPIWrite)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeUserAPITokens(ctx, org.ID, agent.ID); err != nil {
		t.Fatal(err)
	}
	agentTokens, err := s.ListAPITokensForUser(ctx, org.ID, agent.ID)
	if err != nil || len(agentTokens) != 1 || !agentTokens[0].IsRevoked() || agentTokens[0].ID != agentTok.ID {
		t.Fatalf("agent tokens=%+v err=%v", agentTokens, err)
	}
	humanTokens, err := s.ListAPITokensForUser(ctx, org.ID, human.ID)
	if err != nil || len(humanTokens) != 1 || humanTokens[0].IsRevoked() || humanTokens[0].ID != humanTok.ID {
		t.Fatalf("human tokens=%+v err=%v", humanTokens, err)
	}
}

func TestAgentAttributionOnTicketAndComment(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	org := seedOrg(t, "agents-flags-org")
	human := seedUser(t, org.ID, "grace")
	agent, err := s.CreateAgent(ctx, org.ID, "flagbot", "Flag Bot", "flagbot@agents.local")
	if err != nil {
		t.Fatal(err)
	}
	byAgent := seedTicket(t, org.ID, agent.ID, "agent filed")
	byHuman := seedTicket(t, org.ID, human.ID, "human filed")
	if err := s.AppendHistory(ctx, org.ID, byAgent.ID, human.ID, human.Name, "title", "agent filed", "renamed"); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendHistory(ctx, org.ID, byHuman.ID, agent.ID, agent.Name, "priority", "", "high"); err != nil {
		t.Fatal(err)
	}

	history, err := s.ListHistory(ctx, org.ID, byHuman.ID)
	if err != nil || len(history) != 1 || !history[0].ActorIsAgent {
		t.Fatalf("history=%+v err=%v", history, err)
	}
	agentHistory, err := s.ListHistory(ctx, org.ID, byAgent.ID)
	if err != nil || len(agentHistory) != 1 || agentHistory[0].ActorIsAgent {
		t.Fatalf("agent ticket history=%+v err=%v", agentHistory, err)
	}

	comment, err := s.CreateComment(ctx, org.ID, byAgent.ID, agent.ID, "shipped")
	if err != nil || !comment.AuthorIsAgent {
		t.Fatalf("comment=%+v err=%v", comment, err)
	}

	tickets := []model.Ticket{*byAgent, *byHuman, {ID: uuid.New()}}
	if err := s.MarkTicketAgentFlags(ctx, org.ID, tickets); err != nil {
		t.Fatal(err)
	}
	if !tickets[0].CreatedByIsAgent || tickets[0].LastActorIsAgent {
		t.Fatalf("agent-filed ticket flags=%+v", tickets[0])
	}
	if tickets[1].CreatedByIsAgent || !tickets[1].LastActorIsAgent {
		t.Fatalf("human-filed ticket flags=%+v", tickets[1])
	}
	if tickets[2].CreatedByIsAgent || tickets[2].LastActorIsAgent {
		t.Fatal("unknown ticket should stay unmarked")
	}
	if err := s.MarkTicketAgentFlags(ctx, org.ID, nil); err != nil {
		t.Fatal(err)
	}
}
