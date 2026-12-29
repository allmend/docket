package store

import (
	"context"
	"errors"
	"time"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *Store) GetFirstOrg(ctx context.Context) (*model.Org, error) {
	var o model.Org
	err := s.replica.QueryRow(ctx,
		// Ordered so login and auto-seed agree on which org is "the" org even
		// if a second one ever appears; a bare LIMIT 1 is arbitrary.
		`SELECT id, name, slug, created_at, updated_at FROM orgs ORDER BY created_at, id LIMIT 1`,
	).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (s *Store) GetOrgByID(ctx context.Context, id uuid.UUID) (*model.Org, error) {
	var o model.Org
	err := s.replica.QueryRow(ctx,
		`SELECT id, name, slug, created_at, updated_at FROM orgs WHERE id = $1`,
		id,
	).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (s *Store) CreateOrg(ctx context.Context, name, slug string) (*model.Org, error) {
	var o model.Org
	err := s.primary.QueryRow(ctx,
		`INSERT INTO orgs (name, slug) VALUES ($1, $2)
		 ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name
		 RETURNING id, name, slug, created_at, updated_at`,
		name, slug,
	).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

const userCols = `id, org_id, username, name, email, role, kind, created_at, updated_at, deactivated_at`

func scanUser(row interface{ Scan(...any) error }, u *model.User) error {
	return row.Scan(&u.ID, &u.OrgID, &u.Username, &u.Name, &u.Email, &u.Role, &u.Kind, &u.CreatedAt, &u.UpdatedAt, &u.DeactivatedAt)
}

func (s *Store) GetUserByUsername(ctx context.Context, orgID uuid.UUID, username string) (*model.User, error) {
	var u model.User
	err := scanUser(s.replica.QueryRow(ctx,
		`SELECT `+userCols+` FROM users WHERE org_id = $1 AND username = $2`,
		orgID, username,
	), &u)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, orgID, userID uuid.UUID) (*model.User, error) {
	var u model.User
	err := scanUser(s.replica.QueryRow(ctx,
		`SELECT `+userCols+` FROM users WHERE org_id = $1 AND id = $2`,
		orgID, userID,
	), &u)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// ErrDuplicate reports a unique-constraint violation, so callers can tell "this
// already exists" apart from a real failure without knowing any Postgres.
var ErrDuplicate = errors.New("already exists")

// isUniqueViolation matches Postgres 23505.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// CreateUser inserts a user. It deliberately does NOT upsert: it used to carry
// ON CONFLICT (org_id, username) DO UPDATE, which meant adding a member whose
// username already existed silently overwrote that account's name and email —
// and since the caller follows up with UpsertPassword, reset their password too.
// Seeding does not need it either: CreateOrgWithAdmin inserts the org first and
// orgs.slug is UNIQUE, so a second startup never reaches this.
//
// Both (org_id, username) and (org_id, email) are unique, so either collision
// surfaces as ErrDuplicate.
func (s *Store) CreateUser(ctx context.Context, orgID uuid.UUID, username, name, email, role string) (*model.User, error) {
	return s.createUser(ctx, orgID, username, name, email, role, model.UserKindHuman)
}

// CreateAgent inserts a machine agent user. Agents have no password and
// authenticate only via API tokens owned by their user id.
func (s *Store) CreateAgent(ctx context.Context, orgID uuid.UUID, username, name, email string) (*model.User, error) {
	return s.createUser(ctx, orgID, username, name, email, "member", model.UserKindAgent)
}

func (s *Store) createUser(ctx context.Context, orgID uuid.UUID, username, name, email, role, kind string) (*model.User, error) {
	var u model.User
	err := scanUser(s.primary.QueryRow(ctx,
		`INSERT INTO users (org_id, username, name, email, role, kind)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 RETURNING `+userCols,
		orgID, username, name, email, role, kind,
	), &u)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	return &u, nil
}

func (s *Store) UpsertPassword(ctx context.Context, userID uuid.UUID, hash string) error {
	_, err := s.primary.Exec(ctx,
		`INSERT INTO user_passwords (user_id, password_hash)
		 VALUES ($1, $2)
		 ON CONFLICT (user_id) DO UPDATE SET password_hash = $2, updated_at = NOW()`,
		userID, hash,
	)
	return err
}

// SetPassword replaces a user's password hash, scoped to orgID: a user ID from
// another org matches nothing and returns pgx.ErrNoRows.
func (s *Store) SetPassword(ctx context.Context, orgID, userID uuid.UUID, hash string) error {
	tag, err := s.primary.Exec(ctx,
		`INSERT INTO user_passwords (user_id, password_hash)
		 SELECT $2, $3::text
		 WHERE EXISTS (SELECT 1 FROM users WHERE id = $2 AND org_id = $1)
		 ON CONFLICT (user_id) DO UPDATE SET password_hash = EXCLUDED.password_hash, updated_at = NOW()`,
		orgID, userID, hash,
	)
	return noRowsIfUnaffected(tag, err)
}

// RevokeUserSessions revokes every refresh token of a user in orgID, so no
// session of theirs can be renewed. Access tokens already issued run out on
// their own within their 15-minute lifetime.
func (s *Store) RevokeUserSessions(ctx context.Context, orgID, userID uuid.UUID) error {
	_, err := s.primary.Exec(ctx,
		`UPDATE refresh_tokens SET revoked_at = NOW()
		 WHERE user_id = $2 AND revoked_at IS NULL
		   AND EXISTS (SELECT 1 FROM users WHERE id = $2 AND org_id = $1)`,
		orgID, userID,
	)
	return err
}

// DeactivateUser switches an account off. Like a demotion in UpdateUserRole, it
// only goes through for an admin while another active admin remains. Returns
// pgx.ErrNoRows when the user is unknown, already deactivated, or the last
// active admin.
func (s *Store) DeactivateUser(ctx context.Context, orgID, userID uuid.UUID) error {
	tag, err := s.primary.Exec(ctx,
		`UPDATE users SET deactivated_at = NOW(), updated_at = NOW()
		 WHERE org_id = $1 AND id = $2 AND deactivated_at IS NULL
		   AND (role <> 'admin' OR EXISTS (
		       SELECT 1 FROM users o
		       WHERE o.org_id = $1 AND o.role = 'admin' AND o.deactivated_at IS NULL AND o.id <> $2))`,
		orgID, userID,
	)
	return noRowsIfUnaffected(tag, err)
}

// ReactivateUser switches an account back on. Sessions and API tokens revoked
// by the deactivation stay revoked.
func (s *Store) ReactivateUser(ctx context.Context, orgID, userID uuid.UUID) error {
	tag, err := s.primary.Exec(ctx,
		`UPDATE users SET deactivated_at = NULL, updated_at = NOW()
		 WHERE org_id = $1 AND id = $2`,
		orgID, userID,
	)
	return noRowsIfUnaffected(tag, err)
}

func (s *Store) GetPasswordHash(ctx context.Context, userID uuid.UUID) (string, error) {
	var hash string
	err := s.replica.QueryRow(ctx,
		`SELECT password_hash FROM user_passwords WHERE user_id = $1`,
		userID,
	).Scan(&hash)
	return hash, err
}

// CreateRefreshToken stores a refresh token in familyID: a fresh family on
// login, the presented token's family on rotation.
func (s *Store) CreateRefreshToken(ctx context.Context, userID uuid.UUID, tokenHash string, expiresAt time.Time, familyID uuid.UUID) error {
	_, err := s.primary.Exec(ctx,
		`INSERT INTO refresh_tokens (user_id, token_hash, expires_at, family_id) VALUES ($1, $2, $3, $4)`,
		userID, tokenHash, expiresAt, familyID,
	)
	return err
}

type RefreshTokenRow struct {
	UserID   uuid.UUID
	OrgID    uuid.UUID
	FamilyID uuid.UUID
}

// ValidateRefreshToken accepts a token that is unrevoked and unexpired, and
// additionally one that was superseded by a rotation less than grace ago — see
// SupersedeRefreshToken for why. Revocation is unaffected by grace and always
// takes effect immediately. A deactivated user's tokens never validate.
func (s *Store) ValidateRefreshToken(ctx context.Context, tokenHash string, grace time.Duration) (*RefreshTokenRow, error) {
	var r RefreshTokenRow
	// NOTE: must use primary when a real read replica is added — replication lag
	// could make a just-revoked token appear valid on the replica.
	err := s.replica.QueryRow(ctx,
		`SELECT rt.user_id, u.org_id, rt.family_id FROM refresh_tokens rt
		 JOIN users u ON u.id = rt.user_id
		 WHERE rt.token_hash = $1
		   AND u.deactivated_at IS NULL
		   AND rt.revoked_at IS NULL
		   AND rt.expires_at > NOW()
		   AND (rt.superseded_at IS NULL
		        OR rt.superseded_at > NOW() - make_interval(secs => $2))`,
		tokenHash, grace.Seconds(),
	).Scan(&r.UserID, &r.OrgID, &r.FamilyID)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// RevokeReusedRefreshToken handles a token ValidateRefreshToken rejected. If it
// is an unrevoked, unexpired token that was rotated more than grace ago, it was
// replayed after its replacement was issued: either a client bug or someone
// else holding a copy. The whole family is revoked, which also logs out the
// legitimate holder of the newest token. Reports whether that happened.
func (s *Store) RevokeReusedRefreshToken(ctx context.Context, tokenHash string, grace time.Duration) (userID uuid.UUID, reused bool, err error) {
	err = s.primary.QueryRow(ctx,
		`WITH reused AS (
		     SELECT family_id, user_id FROM refresh_tokens
		     WHERE token_hash = $1
		       AND revoked_at IS NULL
		       AND expires_at > NOW()
		       AND superseded_at IS NOT NULL
		       AND superseded_at <= NOW() - make_interval(secs => $2)
		 ), revoked AS (
		     UPDATE refresh_tokens SET revoked_at = NOW()
		     WHERE family_id = (SELECT family_id FROM reused) AND revoked_at IS NULL
		 )
		 SELECT user_id FROM reused`,
		tokenHash, grace.Seconds(),
	).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	return userID, true, nil
}

// SupersedeRefreshToken marks a token as rotated. It stays usable for the grace
// window ValidateRefreshToken applies, so concurrent requests that were already
// in flight with this token do not get logged out by the rotation.
//
// The superseded_at IS NULL guard keeps the *first* rotation's timestamp. Without
// it every racing request would push the timestamp forward and the window would
// slide indefinitely, which is the opposite of a grace period.
func (s *Store) SupersedeRefreshToken(ctx context.Context, tokenHash string) error {
	_, err := s.primary.Exec(ctx,
		`UPDATE refresh_tokens SET superseded_at = NOW()
		 WHERE token_hash = $1 AND superseded_at IS NULL`,
		tokenHash,
	)
	return err
}

// RevokeRefreshToken kills a token and every other token of its family
// immediately, with no grace — this is logout, where the whole point is that
// the session stops working. Revoking only the presented token left its
// predecessors usable while still inside their rotation grace window.
func (s *Store) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	_, err := s.primary.Exec(ctx,
		`UPDATE refresh_tokens SET revoked_at = NOW()
		 WHERE family_id = (SELECT family_id FROM refresh_tokens WHERE token_hash = $1)
		   AND revoked_at IS NULL`,
		tokenHash,
	)
	return err
}

func (s *Store) ListUsers(ctx context.Context, orgID uuid.UUID) ([]model.User, error) {
	rows, err := s.replica.Query(ctx,
		`SELECT `+userCols+` FROM users WHERE org_id = $1 ORDER BY name`,
		orgID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []model.User
	for rows.Next() {
		var u model.User
		if err := scanUser(rows, &u); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// SearchUsers finds active humans and agents by name/username (assignee pickers,
// @mentions). Agents are assignable so they appear here.
func (s *Store) SearchUsers(ctx context.Context, orgID uuid.UUID, q string) ([]model.User, error) {
	rows, err := s.replica.Query(ctx,
		`SELECT `+userCols+`
		 FROM users WHERE org_id = $1 AND deactivated_at IS NULL
		   AND (name ILIKE $2 ESCAPE '\' OR username ILIKE $2 ESCAPE '\')
		 ORDER BY name LIMIT 10`,
		orgID, containsPattern(q),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []model.User
	for rows.Next() {
		var u model.User
		if err := scanUser(rows, &u); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func (s *Store) EnsureLocalProvider(ctx context.Context, orgID uuid.UUID) error {
	_, err := s.primary.Exec(ctx,
		`INSERT INTO identity_providers (org_id, provider, enabled)
		 VALUES ($1, 'local', TRUE)
		 ON CONFLICT DO NOTHING`,
		orgID,
	)
	return err
}
