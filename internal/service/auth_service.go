package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/store"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrOrgNotFound        = errors.New("org not found")
	// ErrUserExists is a duplicate username or email within the org. Which one
	// is deliberately not distinguished: telling an admin is harmless, but this
	// same path would confirm account existence if it ever serves self-signup.
	ErrUserExists = errors.New("a user with that username or email already exists")
)

const (
	accessTokenTTL  = 15 * time.Minute
	refreshTokenTTL = 5 * 24 * time.Hour

	// refreshGrace is how long a rotated refresh token keeps working. It only has
	// to cover requests that were already in flight when the rotation happened,
	// so it is deliberately short — long enough for a page's worth of concurrent
	// HTMX requests, far too short to be useful to someone replaying a stolen
	// token. Logout revokes outright and ignores this entirely.
	refreshGrace = 30 * time.Second
)

const (
	// MinPasswordLen is the shortest password accepted when one is set through
	// the UI. Length is the only rule: composition rules push people towards
	// predictable patterns.
	MinPasswordLen = 12

	// maxPasswordBytes is bcrypt's input limit. Longer input is refused rather
	// than silently truncated.
	maxPasswordBytes = 72
)

// ValidatePassword checks a new password against the length limits. The error
// wraps ErrInvalidInput and is safe to show to the user.
func ValidatePassword(pw string) error {
	switch {
	case utf8.RuneCountInString(pw) < MinPasswordLen:
		return fmt.Errorf("%w: the password must be at least %d characters", ErrInvalidInput, MinPasswordLen)
	case len(pw) > maxPasswordBytes:
		return fmt.Errorf("%w: the password must be at most %d bytes", ErrInvalidInput, maxPasswordBytes)
	}
	return nil
}

type AuthService struct {
	store     *store.Store
	jwtSecret []byte
}

func NewAuthService(st *store.Store, jwtSecret string) *AuthService {
	return &AuthService{store: st, jwtSecret: []byte(jwtSecret)}
}

// TokenPair holds an access token and a refresh token.
type TokenPair struct {
	AccessToken  string
	RefreshToken string
}

// LoginSingleOrg validates username/password against the only org in the database.
// Used in single-tenant deployments where org selection is not exposed in the UI.
func (s *AuthService) LoginSingleOrg(ctx context.Context, username, password string) (*model.User, *TokenPair, error) {
	org, err := s.store.GetFirstOrg(ctx)
	if err != nil {
		bcrypt.CompareHashAndPassword([]byte("$2a$10$aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), []byte(password)) //nolint
		return nil, nil, ErrInvalidCredentials
	}
	return s.loginWithOrg(ctx, org, username, password)
}

func (s *AuthService) loginWithOrg(ctx context.Context, org *model.Org, username, password string) (*model.User, *TokenPair, error) {
	user, err := s.store.GetUserByUsername(ctx, org.ID, username)
	if err != nil {
		bcrypt.CompareHashAndPassword([]byte("$2a$10$aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), []byte(password)) //nolint
		return nil, nil, ErrInvalidCredentials
	}
	// Agents have no password login — they use API tokens only. Reject before
	// the password check so a missing hash does not leak "this username is an agent".
	if user.IsAgent() {
		bcrypt.CompareHashAndPassword([]byte("$2a$10$aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), []byte(password)) //nolint
		return nil, nil, ErrInvalidCredentials
	}

	hash, err := s.store.GetPasswordHash(ctx, user.ID)
	if err != nil {
		return nil, nil, ErrInvalidCredentials
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return nil, nil, ErrInvalidCredentials
	}
	// Checked after the password so a deactivated account answers exactly like
	// a wrong password, in content and in timing.
	if !user.IsActive() {
		return nil, nil, ErrInvalidCredentials
	}

	pair, err := s.issueTokenPair(ctx, user, uuid.Nil)
	if err != nil {
		return nil, nil, err
	}
	return user, pair, nil
}

// Refresh exchanges a valid refresh token for a new token pair.
func (s *AuthService) Refresh(ctx context.Context, rawRefreshToken string) (*model.User, *TokenPair, error) {
	h := hashToken(rawRefreshToken)
	row, err := s.store.ValidateRefreshToken(ctx, h, refreshGrace)
	if err != nil {
		if userID, reused, rerr := s.store.RevokeReusedRefreshToken(ctx, h, refreshGrace); rerr != nil {
			slog.Error("refresh token reuse check", "err", rerr)
		} else if reused {
			slog.Warn("rotated refresh token replayed after its grace window; revoked the session",
				"user_id", userID)
		}
		return nil, nil, ErrInvalidCredentials
	}

	user, err := s.store.GetUserByID(ctx, row.OrgID, row.UserID)
	if err != nil || user.IsAgent() {
		return nil, nil, ErrInvalidCredentials
	}

	// Rotate: supersede old, issue new. Superseding rather than revoking leaves
	// the old token usable for refreshGrace, so the sibling requests that raced
	// this one get a session instead of a redirect to /login.
	if err := s.store.SupersedeRefreshToken(ctx, h); err != nil {
		return nil, nil, fmt.Errorf("supersede: %w", err)
	}

	pair, err := s.issueTokenPair(ctx, user, row.FamilyID)
	if err != nil {
		return nil, nil, err
	}
	return user, pair, nil
}

// RevokeRefreshToken invalidates a raw refresh token so it can no longer be
// exchanged for new access tokens. Called on logout. Best-effort — errors are
// not fatal since the cookie has already been cleared on the client.
func (s *AuthService) RevokeRefreshToken(ctx context.Context, rawToken string) {
	_ = s.store.RevokeRefreshToken(ctx, hashToken(rawToken))
}

// CreateOrgWithAdmin bootstraps a new org with a local admin user.
func (s *AuthService) CreateOrgWithAdmin(ctx context.Context, orgName, orgSlug, username, name, email, password string) (*model.User, error) {
	org, err := s.store.CreateOrg(ctx, orgName, orgSlug)
	if err != nil {
		return nil, fmt.Errorf("create org: %w", err)
	}

	if err := s.store.EnsureLocalProvider(ctx, org.ID); err != nil {
		return nil, fmt.Errorf("ensure provider: %w", err)
	}

	user, err := s.store.CreateUser(ctx, org.ID, username, name, email, "admin")
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	if err := s.store.UpsertPassword(ctx, user.ID, string(hash)); err != nil {
		return nil, fmt.Errorf("upsert password: %w", err)
	}

	return user, nil
}

// ChangeOwnPassword sets a new password for the signed-in user, who must prove
// they know the current one. Every session of theirs is revoked, and the
// returned pair starts a fresh one for the caller, so the browser that made the
// change stays signed in and every other one is signed out.
func (s *AuthService) ChangeOwnPassword(ctx context.Context, orgID, userID uuid.UUID, current, next string) (*TokenPair, error) {
	user, err := s.store.GetUserByID(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	if err := rejectAgentAccount(user); err != nil {
		return nil, err
	}
	hash, err := s.store.GetPasswordHash(ctx, user.ID)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(current)) != nil {
		return nil, fmt.Errorf("%w: the current password is incorrect", ErrInvalidInput)
	}
	if err := s.setPassword(ctx, orgID, userID, next); err != nil {
		return nil, err
	}
	return s.issueTokenPair(ctx, user, uuid.Nil)
}

// AdminSetPassword sets a member's password without knowing the old one and
// signs them out everywhere. The route that calls it is admin-only.
func (s *AuthService) AdminSetPassword(ctx context.Context, orgID, targetID uuid.UUID, password string) error {
	u, err := s.store.GetUserByID(ctx, orgID, targetID)
	if err != nil {
		return err
	}
	if err := rejectAgentAccount(u); err != nil {
		return err
	}
	return s.setPassword(ctx, orgID, targetID, password)
}

// rejectAgentAccount refuses password and role changes for a machine agent.
// Agents authenticate only with API tokens.
func rejectAgentAccount(u *model.User) error {
	if u != nil && u.IsAgent() {
		return fmt.Errorf("%w: agents authenticate with API tokens only", ErrInvalidInput)
	}
	return nil
}

// setPassword validates and stores a new password and revokes the user's
// sessions, in one transaction: a password change that left the old sessions
// alive would not lock out whoever had the old password.
func (s *AuthService) setPassword(ctx context.Context, orgID, userID uuid.UUID, password string) error {
	if err := ValidatePassword(password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	return s.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.SetPassword(ctx, orgID, userID, string(hash)); err != nil {
			return err
		}
		return tx.RevokeUserSessions(ctx, orgID, userID)
	})
}

// SetMemberActive deactivates or reactivates a member. Deactivating revokes
// their sessions and the API tokens they created; reactivating restores
// neither. An admin cannot deactivate themselves, and the org always keeps one
// active admin. The route that calls it is admin-only.
func (s *AuthService) SetMemberActive(ctx context.Context, orgID, actorID, targetID uuid.UUID, active bool) error {
	if active {
		return s.store.ReactivateUser(ctx, orgID, targetID)
	}
	if actorID == targetID {
		return fmt.Errorf("%w: you cannot deactivate your own account", ErrInvalidInput)
	}
	target, err := s.store.GetUserByID(ctx, orgID, targetID)
	if err != nil {
		return err
	}
	if !target.IsActive() {
		return nil
	}
	return s.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.DeactivateUser(ctx, orgID, targetID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: the org must keep at least one active admin", ErrInvalidInput)
			}
			return err
		}
		if err := tx.RevokeUserSessions(ctx, orgID, targetID); err != nil {
			return err
		}
		return tx.RevokeUserAPITokens(ctx, orgID, targetID)
	})
}

// CreateLocalUser adds a new user to an existing org with a hashed password.
// Only admins should be able to call the handler that invokes this.
func (s *AuthService) CreateLocalUser(ctx context.Context, orgID uuid.UUID, username, name, email, password, role string) (*model.User, error) {
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	user, err := s.store.CreateUser(ctx, orgID, username, name, email, role)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			return nil, ErrUserExists
		}
		return nil, fmt.Errorf("create user: %w", err)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	if err := s.store.UpsertPassword(ctx, user.ID, string(hash)); err != nil {
		return nil, fmt.Errorf("upsert password: %w", err)
	}

	return user, nil
}

// ValidateAccessToken parses and validates a JWT, returning the claims.
func (s *AuthService) ValidateAccessToken(tokenStr string) (*model.Claims, error) {
	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return s.jwtSecret, nil
	}, jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("invalid claims")
	}

	sub, ok1 := claims["sub"].(string)
	org, ok2 := claims["org"].(string)
	role, ok3 := claims["role"].(string)
	if !ok1 || !ok2 || !ok3 {
		return nil, errors.New("malformed token claims")
	}
	return &model.Claims{
		UserID: sub,
		OrgID:  org,
		Role:   role,
	}, nil
}

// issueTokenPair signs an access token and stores a new refresh token in
// familyID (uuid.Nil starts a new family, as on login).
func (s *AuthService) issueTokenPair(ctx context.Context, user *model.User, familyID uuid.UUID) (*TokenPair, error) {
	if user.IsAgent() {
		return nil, fmt.Errorf("%w: agents authenticate with API tokens only", ErrInvalidInput)
	}
	if familyID == uuid.Nil {
		familyID = uuid.New()
	}
	accessToken, err := s.signAccessToken(user)
	if err != nil {
		return nil, fmt.Errorf("sign access token: %w", err)
	}

	raw, err := generateToken()
	if err != nil {
		return nil, fmt.Errorf("generate refresh token: %w", err)
	}

	if err := s.store.CreateRefreshToken(ctx, user.ID, hashToken(raw), time.Now().Add(refreshTokenTTL), familyID); err != nil {
		return nil, fmt.Errorf("store refresh token: %w", err)
	}

	return &TokenPair{AccessToken: accessToken, RefreshToken: raw}, nil
}

func (s *AuthService) signAccessToken(user *model.User) (string, error) {
	claims := jwt.MapClaims{
		"sub":  user.ID.String(),
		"org":  user.OrgID.String(),
		"role": user.Role,
		"exp":  time.Now().Add(accessTokenTTL).Unix(),
		"iat":  time.Now().Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.jwtSecret)
}

func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashToken(raw string) string {
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

// --- Context helpers (used by middleware and handlers) ---

type ctxKeyOrgID struct{}
type ctxKeyUserID struct{}
type ctxKeyRole struct{}
type ctxKeyScope struct{}
type ctxKeyUserKind struct{}

// WithIdentity stores identity information on context (called by middleware).
func WithIdentity(ctx context.Context, orgID, userID uuid.UUID, role string) context.Context {
	ctx = context.WithValue(ctx, ctxKeyOrgID{}, orgID)
	ctx = context.WithValue(ctx, ctxKeyUserID{}, userID)
	ctx = context.WithValue(ctx, ctxKeyRole{}, role)
	return ctx
}

// WithUserKind stores whether the principal is a human or agent.
func WithUserKind(ctx context.Context, kind string) context.Context {
	return context.WithValue(ctx, ctxKeyUserKind{}, kind)
}

// UserKindFromContext returns the user kind (human/agent). Empty means human.
func UserKindFromContext(ctx context.Context) string {
	v, _ := ctx.Value(ctxKeyUserKind{}).(string)
	if v == "" {
		return model.UserKindHuman
	}
	return v
}

// IsAgentFromContext reports whether the authenticated principal is an agent.
func IsAgentFromContext(ctx context.Context) bool {
	return UserKindFromContext(ctx) == model.UserKindAgent
}

// OrgIDFromContext returns the org UUID from context.
func OrgIDFromContext(ctx context.Context) uuid.UUID {
	v, _ := ctx.Value(ctxKeyOrgID{}).(uuid.UUID)
	return v
}

// UserIDFromContext returns the user UUID from context.
func UserIDFromContext(ctx context.Context) uuid.UUID {
	v, _ := ctx.Value(ctxKeyUserID{}).(uuid.UUID)
	return v
}

// RoleFromContext returns the role string from context.
func RoleFromContext(ctx context.Context) string {
	v, _ := ctx.Value(ctxKeyRole{}).(string)
	return v
}

// WithScope stores the token scope on context.
func WithScope(ctx context.Context, scope model.TokenScope) context.Context {
	return context.WithValue(ctx, ctxKeyScope{}, scope)
}

// ScopeFromContext returns the token scope from context.
func ScopeFromContext(ctx context.Context) model.TokenScope {
	v, _ := ctx.Value(ctxKeyScope{}).(model.TokenScope)
	return v
}

// GetCurrentUser returns the User record for the authenticated user on the context.
func (s *AuthService) GetCurrentUser(ctx context.Context) *model.User {
	orgID := OrgIDFromContext(ctx)
	userID := UserIDFromContext(ctx)
	if orgID == (uuid.UUID{}) || userID == (uuid.UUID{}) {
		return nil
	}
	return s.GetUser(ctx, orgID, userID)
}

// GetUser loads a user by org and id. Used by auth middleware for token principals.
func (s *AuthService) GetUser(ctx context.Context, orgID, userID uuid.UUID) *model.User {
	if orgID == (uuid.UUID{}) || userID == (uuid.UUID{}) {
		return nil
	}
	u, _ := s.store.GetUserByID(ctx, orgID, userID)
	return u
}

// GetCurrentOrg returns the Org for the request context.
func (s *AuthService) GetCurrentOrg(ctx context.Context) *model.Org {
	orgID := OrgIDFromContext(ctx)
	if orgID == (uuid.UUID{}) {
		return nil
	}
	org, _ := s.store.GetOrgByID(ctx, orgID)
	return org
}

// OrgExists reports whether any org has been created. Auto-seeding runs only
// when this is false: seeding "whenever the configured admin is missing" would
// quietly mint a default-password admin on a restart after the operator had
// changed SEED_USERNAME or dropped the seed env vars.
func (s *AuthService) OrgExists(ctx context.Context) (bool, error) {
	_, err := s.store.GetFirstOrg(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// SingleOrgName returns the name of the sole org, for display on the login page
// before anyone is authenticated. Empty when it can't be resolved — the caller
// treats that as "don't show an org name".
func (s *AuthService) SingleOrgName(ctx context.Context) string {
	org, err := s.store.GetFirstOrg(ctx)
	if err != nil || org == nil {
		return ""
	}
	return org.Name
}
