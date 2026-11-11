package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TestDeactivateUser_CutsEveryWayIn pins what deactivation means: the user's
// refresh tokens stop validating and the API tokens they created stop being
// found, whether or not anything revoked them first. Reactivating restores the
// account.
func TestDeactivateUser_CutsEveryWayIn(t *testing.T) {
	s := requireStore(t)
	resetDB(t)
	ctx := context.Background()

	org := seedOrg(t, "org-a")
	alice := seedUser(t, org.ID, "alice")

	if err := s.CreateRefreshToken(ctx, alice.ID, "alice-session", time.Now().Add(time.Hour), uuid.New()); err != nil {
		t.Fatalf("create refresh token: %v", err)
	}
	if _, err := s.CreateAPIToken(ctx, org.ID, alice.ID, "ci", "alice-token", model.ScopeAPIWrite); err != nil {
		t.Fatalf("create api token: %v", err)
	}

	if err := s.DeactivateUser(ctx, org.ID, alice.ID); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	u, err := s.GetUserByID(ctx, org.ID, alice.ID)
	if err != nil || u.IsActive() {
		t.Fatalf("after deactivate: user %+v, err %v; want inactive", u, err)
	}
	if _, err := s.ValidateRefreshToken(ctx, "alice-session", time.Minute); err == nil {
		t.Error("a deactivated user's refresh token still validates")
	}
	if _, err := s.GetAPITokenByHash(ctx, "alice-token"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a deactivated user's API token: got %v, want pgx.ErrNoRows", err)
	}
	if err := s.DeactivateUser(ctx, org.ID, alice.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("deactivating twice: got %v, want pgx.ErrNoRows", err)
	}

	if err := s.ReactivateUser(ctx, org.ID, alice.ID); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if _, err := s.ValidateRefreshToken(ctx, "alice-session", time.Minute); err != nil {
		t.Errorf("refresh token after reactivation (nothing revoked it): %v", err)
	}
	if _, err := s.GetAPITokenByHash(ctx, "alice-token"); err != nil {
		t.Errorf("API token after reactivation (nothing revoked it): %v", err)
	}
}

// TestDeactivateUser_KeepsOneActiveAdmin: the last active admin cannot be
// deactivated, and a deactivated admin does not count as one for demotions.
func TestDeactivateUser_KeepsOneActiveAdmin(t *testing.T) {
	s := requireStore(t)
	resetDB(t)
	ctx := context.Background()

	org := seedOrg(t, "org-a")
	newAdmin := func(username string) *model.User {
		t.Helper()
		u, err := s.CreateUser(ctx, org.ID, username, username, username+"@example.com", "admin")
		if err != nil {
			t.Fatalf("create admin %q: %v", username, err)
		}
		return u
	}
	root := newAdmin("root")

	if err := s.DeactivateUser(ctx, org.ID, root.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("deactivate the only admin: got %v, want pgx.ErrNoRows", err)
	}

	second := newAdmin("second")
	if err := s.DeactivateUser(ctx, org.ID, second.ID); err != nil {
		t.Fatalf("deactivate one of two admins: %v", err)
	}
	if err := s.DeactivateUser(ctx, org.ID, root.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("deactivate the last active admin: got %v, want pgx.ErrNoRows", err)
	}
	if err := s.UpdateUserRole(ctx, org.ID, root.ID, "member"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("demote the last active admin: got %v, want pgx.ErrNoRows", err)
	}
}

// TestAccountControls_OrgIsolation: another org's ID changes nothing.
func TestAccountControls_OrgIsolation(t *testing.T) {
	s := requireStore(t)
	resetDB(t)
	ctx := context.Background()

	orgA := seedOrg(t, "org-a")
	orgB := seedOrg(t, "org-b")
	alice := seedUser(t, orgA.ID, "alice")

	if err := s.UpsertPassword(ctx, alice.ID, "original-hash"); err != nil {
		t.Fatalf("seed password: %v", err)
	}
	if err := s.CreateRefreshToken(ctx, alice.ID, "alice-session", time.Now().Add(time.Hour), uuid.New()); err != nil {
		t.Fatalf("create refresh token: %v", err)
	}
	if _, err := s.CreateAPIToken(ctx, orgA.ID, alice.ID, "ci", "alice-token", model.ScopeAPIRead); err != nil {
		t.Fatalf("create api token: %v", err)
	}

	if err := s.SetPassword(ctx, orgB.ID, alice.ID, "other-hash"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("cross-org SetPassword: got %v, want pgx.ErrNoRows", err)
	}
	if h, _ := s.GetPasswordHash(ctx, alice.ID); h != "original-hash" {
		t.Errorf("cross-org SetPassword changed the hash to %q", h)
	}
	if err := s.DeactivateUser(ctx, orgB.ID, alice.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("cross-org DeactivateUser: got %v, want pgx.ErrNoRows", err)
	}
	if err := s.ReactivateUser(ctx, orgB.ID, alice.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("cross-org ReactivateUser: got %v, want pgx.ErrNoRows", err)
	}
	if err := s.RevokeUserSessions(ctx, orgB.ID, alice.ID); err != nil {
		t.Fatalf("cross-org RevokeUserSessions: %v", err)
	}
	if err := s.RevokeUserAPITokens(ctx, orgB.ID, alice.ID); err != nil {
		t.Fatalf("cross-org RevokeUserAPITokens: %v", err)
	}
	if _, err := s.ValidateRefreshToken(ctx, "alice-session", time.Minute); err != nil {
		t.Errorf("cross-org RevokeUserSessions revoked the session: %v", err)
	}
	if tok, err := s.GetAPITokenByHash(ctx, "alice-token"); err != nil || tok.IsRevoked() {
		t.Errorf("cross-org RevokeUserAPITokens touched the token: %+v, %v", tok, err)
	}

	// The same calls with the right org do take effect.
	if err := s.SetPassword(ctx, orgA.ID, alice.ID, "new-hash"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	if h, _ := s.GetPasswordHash(ctx, alice.ID); h != "new-hash" {
		t.Errorf("SetPassword: hash is %q, want new-hash", h)
	}
	if err := s.RevokeUserSessions(ctx, orgA.ID, alice.ID); err != nil {
		t.Fatalf("RevokeUserSessions: %v", err)
	}
	if _, err := s.ValidateRefreshToken(ctx, "alice-session", time.Minute); err == nil {
		t.Error("RevokeUserSessions left the session valid")
	}
	if err := s.RevokeUserAPITokens(ctx, orgA.ID, alice.ID); err != nil {
		t.Fatalf("RevokeUserAPITokens: %v", err)
	}
	if tok, err := s.GetAPITokenByHash(ctx, "alice-token"); err != nil || !tok.IsRevoked() {
		t.Errorf("RevokeUserAPITokens: token %+v, err %v; want revoked", tok, err)
	}
}
