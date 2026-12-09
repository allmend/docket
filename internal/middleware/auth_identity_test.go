package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/google/uuid"
)

type fakeUsers struct {
	user   *model.User
	claims *model.Claims
}

func (f *fakeUsers) GetUser(context.Context, uuid.UUID, uuid.UUID) *model.User { return f.user }

func (f *fakeUsers) ValidateAccessToken(string) (*model.Claims, error) {
	if f.claims == nil {
		return nil, errors.New("invalid")
	}
	return f.claims, nil
}

func (f *fakeUsers) Refresh(context.Context, string) (*model.User, *service.TokenPair, error) {
	return nil, nil, errors.New("no refresh")
}

type fakeTokens struct {
	tok *model.APIToken
	err error
}

func (f *fakeTokens) Validate(context.Context, string) (*model.APIToken, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.tok, nil
}

func serveIdentity(t *testing.T, users identityLookup, tokens apiTokenLookup, authz string) (int, context.Context) {
	t.Helper()
	var got context.Context
	h := authenticate(users, tokens, true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Context()
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.Header.Set("Authorization", authz)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, got
}

func TestAPITokenOfAdminStaysMember(t *testing.T) {
	orgID, userID := uuid.New(), uuid.New()
	code, ctx := serveIdentity(t,
		&fakeUsers{user: &model.User{ID: userID, OrgID: orgID, Role: "admin", Kind: model.UserKindHuman}},
		&fakeTokens{tok: &model.APIToken{OrgID: orgID, CreatedBy: userID, Scope: model.ScopeAPIWrite}},
		"Bearer dkt_admin-token",
	)
	if code != http.StatusNoContent {
		t.Fatalf("status %d", code)
	}
	if service.RoleFromContext(ctx) != "member" {
		t.Fatalf("role %q, want member", service.RoleFromContext(ctx))
	}
	if service.IsAgentFromContext(ctx) {
		t.Fatal("human token reported as agent")
	}
	if err := service.CanDo(ctx, model.TierAdmin); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("admin token CanDo(TierAdmin) = %v, want forbidden", err)
	}
	if err := service.CanDo(ctx, model.TierWrite); err != nil {
		t.Fatalf("write token lost write access: %v", err)
	}
}

func TestAPITokenKeepsAgentKind(t *testing.T) {
	orgID, userID := uuid.New(), uuid.New()
	code, ctx := serveIdentity(t,
		&fakeUsers{user: &model.User{ID: userID, OrgID: orgID, Role: "admin", Kind: model.UserKindAgent}},
		&fakeTokens{tok: &model.APIToken{OrgID: orgID, CreatedBy: userID, Scope: model.ScopeAPIWrite}},
		"Bearer dkt_agent-token",
	)
	if code != http.StatusNoContent {
		t.Fatalf("status %d", code)
	}
	if !service.IsAgentFromContext(ctx) {
		t.Fatal("agent token lost its kind")
	}
	if service.RoleFromContext(ctx) != "member" {
		t.Fatalf("role %q, want member even if the agent row says admin", service.RoleFromContext(ctx))
	}
	if err := service.CanDo(ctx, model.TierAdmin); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("agent token CanDo(TierAdmin) = %v, want forbidden", err)
	}
}

func TestAPITokenWithoutUserIs401(t *testing.T) {
	orgID, userID := uuid.New(), uuid.New()
	code, ctx := serveIdentity(t,
		&fakeUsers{},
		&fakeTokens{tok: &model.APIToken{OrgID: orgID, CreatedBy: userID, Scope: model.ScopeAPIWrite}},
		"Bearer dkt_orphan",
	)
	if code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", code)
	}
	if ctx != nil {
		t.Fatal("handler ran without a user row")
	}
}

func TestJWTForAgentIsRejected(t *testing.T) {
	orgID, userID := uuid.New(), uuid.New()
	code, ctx := serveIdentity(t,
		&fakeUsers{
			user:   &model.User{ID: userID, OrgID: orgID, Role: "admin", Kind: model.UserKindAgent},
			claims: &model.Claims{UserID: userID.String(), OrgID: orgID.String(), Role: "admin"},
		},
		&fakeTokens{},
		"Bearer session-jwt",
	)
	if code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", code)
	}
	if ctx != nil {
		t.Fatal("agent JWT reached the handler")
	}
}

func TestJWTForHumanAdminKeepsRole(t *testing.T) {
	orgID, userID := uuid.New(), uuid.New()
	code, ctx := serveIdentity(t,
		&fakeUsers{
			user:   &model.User{ID: userID, OrgID: orgID, Role: "admin", Kind: model.UserKindHuman},
			claims: &model.Claims{UserID: userID.String(), OrgID: orgID.String(), Role: "admin"},
		},
		&fakeTokens{},
		"Bearer session-jwt",
	)
	if code != http.StatusNoContent {
		t.Fatalf("status %d", code)
	}
	if service.RoleFromContext(ctx) != "admin" {
		t.Fatalf("role %q, want admin", service.RoleFromContext(ctx))
	}
	if err := service.CanDo(ctx, model.TierAdmin); err != nil {
		t.Fatalf("human admin session: %v", err)
	}
}
