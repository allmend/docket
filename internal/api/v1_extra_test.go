package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/google/uuid"
)

// TestAddedRoutes pins the agent API and the tracks rename. A path that slips
// back to /tags, or a new route registered without a tier, fails here.
func TestAddedRoutes(t *testing.T) {
	routes := walkTiers(t)

	want := map[string]model.Tier{
		"GET /api/v1/me":                                    model.TierRead,
		"GET /api/v1/teams/{key}/columns":                   model.TierRead,
		"POST /api/v1/teams/{key}/columns":                  model.TierWrite,
		"PUT /api/v1/teams/{key}/columns/{columnID}":        model.TierWrite,
		"DELETE /api/v1/teams/{key}/columns/{columnID}":     model.TierWrite,
		"POST /api/v1/teams/{key}/columns/{columnID}/move":  model.TierWrite,
		"GET /api/v1/teams/{key}/sprints":                   model.TierRead,
		"POST /api/v1/teams/{key}/sprints":                  model.TierWrite,
		"POST /api/v1/teams/{key}/sprints/{sprintID}/start": model.TierWrite,
		"POST /api/v1/teams/{key}/sprints/{sprintID}/close": model.TierWrite,
		"POST /api/v1/tickets/{ref}/close":                  model.TierWrite,
		"POST /api/v1/tickets/{ref}/reopen":                 model.TierWrite,
		"POST /api/v1/tickets/{ref}/move":                   model.TierWrite,
		"POST /api/v1/tickets/{ref}/sprint":                 model.TierWrite,
		"GET /api/v1/tickets/{ref}/comments":                model.TierRead,
		"POST /api/v1/tickets/{ref}/comments":               model.TierWrite,
		"PUT /api/v1/comments/{commentID}":                  model.TierWrite,
		"DELETE /api/v1/comments/{commentID}":               model.TierWrite,
		"GET /api/v1/tickets/{ref}/runs":                    model.TierRead,
		"POST /api/v1/tickets/{ref}/runs":                   model.TierWrite,
		"GET /api/v1/agent-stats":                           model.TierRead,
		"GET /api/v1/search":                                model.TierRead,
		"POST /api/v1/tickets/{ref}/links":                  model.TierWrite,
		"DELETE /api/v1/tickets/{ref}/links/{linkID}":       model.TierWrite,
		"POST /api/v1/tickets/{ref}/tracks":                 model.TierWrite,
		"DELETE /api/v1/tickets/{ref}/tracks/{trackID}":     model.TierWrite,
		"POST /workspaces/{teamSlug}/tracks":                model.TierWrite,
		"DELETE /workspaces/{teamSlug}/tracks/{trackID}":    model.TierWrite,
		"GET /workspaces/{teamSlug}/tracks/{trackID}":       model.TierRead,
		"GET /boards/{boardID}/tracks":                      model.TierRead,
		"GET /boards/{boardID}/tracks/manage":               model.TierRead,
		"POST /boards/{boardID}/tracks":                     model.TierWrite,
		"DELETE /boards/{boardID}/tracks/{trackID}":         model.TierWrite,
		"POST /tickets/{ticketID}/tracks":                   model.TierWrite,
		"DELETE /tickets/{ticketID}/tracks/{trackID}":       model.TierWrite,
		"POST /settings/agents":                             model.TierAdmin,
		"POST /settings/agents/{userID}/token":              model.TierAdmin,
		"PUT /settings/agents/{userID}/active":              model.TierAdmin,
	}
	for route, tier := range want {
		got, ok := routes[route]
		if !ok {
			t.Errorf("missing %s", route)
			continue
		}
		if got != tier {
			t.Errorf("%s tier=%v want %v", route, got, tier)
		}
	}
	for route := range routes {
		if strings.Contains(route, "/tags") {
			t.Errorf("route still says tags: %s", route)
		}
	}
}

func TestV1ParseRun(t *testing.T) {
	h := &Handler{}
	orgID, userID, ticketID := uuid.New(), uuid.New(), uuid.New()
	agentCtx := service.WithUserKind(
		service.WithIdentity(context.Background(), orgID, userID, "member"),
		model.UserKindAgent,
	)
	humanCtx := service.WithIdentity(context.Background(), orgID, userID, "member")

	t.Run("nothing to record", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(agentCtx)
		run, ok := h.v1ParseRun(rec, req, ticketID, nil)
		if !ok || run != nil || rec.Body.Len() != 0 {
			t.Fatalf("ok=%v run=%v body=%s", ok, run, rec.Body.String())
		}
	})

	t.Run("human payload is ignored", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(humanCtx)
		run, ok := h.v1ParseRun(rec, req, ticketID, &service.AgentRunInput{Model: "gemma"})
		if !ok || run != nil || rec.Body.Len() != 0 {
			t.Fatalf("ok=%v run=%v body=%s", ok, run, rec.Body.String())
		}
	})

	t.Run("agent with a bad report", func(t *testing.T) {
		neg := -1
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(agentCtx)
		run, ok := h.v1ParseRun(rec, req, ticketID, &service.AgentRunInput{WallMs: &neg})
		if ok || run != nil || rec.Code != http.StatusBadRequest {
			t.Fatalf("ok=%v code=%d body=%s", ok, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "wall_ms") {
			t.Fatalf("body=%s", rec.Body.String())
		}
	})

	t.Run("agent report is kept", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(agentCtx)
		run, ok := h.v1ParseRun(rec, req, ticketID, &service.AgentRunInput{Model: "gemma", Summary: "wired the filter"})
		if !ok || run == nil {
			t.Fatalf("ok=%v run=%v body=%s", ok, run, rec.Body.String())
		}
		if run.Model != "gemma" || run.OrgID != orgID || run.AgentUserID != userID || run.TicketID != ticketID {
			t.Fatalf("run=%+v", run)
		}
	})
}

func TestAgentStatsTotals(t *testing.T) {
	if agentStatsTotals(nil) != nil || agentStatsTotals([]model.AgentRunStats{}) != nil {
		t.Fatal("empty rollup should be nil")
	}
	got := agentStatsTotals([]model.AgentRunStats{
		{Runs: 2, CodeRuns: 1, TotalTokens: 800, WallMs: 400},
		{Runs: 1, CodeRuns: 1, TotalTokens: 700, WallMs: 900},
	})
	if got["Runs"] != 3 || got["CodeRuns"] != 2 || got["TokensDisplay"] != "1.5k" || got["WallDisplay"] != "1.3s" {
		t.Fatalf("totals=%v", got)
	}
}
