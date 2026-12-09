package store

import (
	"context"
	"time"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
)

func scanToken(row interface{ Scan(...any) error }, t *model.APIToken) error {
	return row.Scan(
		&t.ID, &t.OrgID, &t.CreatedBy, &t.Name, &t.Scope,
		&t.CreatedAt, &t.LastUsedAt, &t.RevokedAt,
	)
}

const tokenCols = `id, org_id, created_by, name, scope, created_at, last_used_at, revoked_at`

func (s *Store) CreateAPIToken(ctx context.Context, orgID, createdBy uuid.UUID, name string, tokenHash string, scope model.TokenScope) (*model.APIToken, error) {
	var t model.APIToken
	err := scanToken(s.primary.QueryRow(ctx,
		`INSERT INTO api_tokens (org_id, created_by, name, token_hash, scope)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING `+tokenCols,
		orgID, createdBy, name, tokenHash, scope,
	), &t)
	return &t, err
}

// GetAPITokenByHash looks up a token by its SHA-256 hash.
// No org_id filter — this is used during authentication before org is known.
// A token whose creator is deactivated is not found: it acts as that user.
func (s *Store) GetAPITokenByHash(ctx context.Context, hash string) (*model.APIToken, error) {
	var t model.APIToken
	err := scanToken(s.replica.QueryRow(ctx,
		`SELECT t.id, t.org_id, t.created_by, t.name, t.scope, t.created_at, t.last_used_at, t.revoked_at
		 FROM api_tokens t
		 JOIN users u ON u.id = t.created_by
		 WHERE t.token_hash = $1 AND u.deactivated_at IS NULL`,
		hash,
	), &t)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) GetAPIToken(ctx context.Context, orgID, tokenID uuid.UUID) (*model.APIToken, error) {
	var t model.APIToken
	err := scanToken(s.replica.QueryRow(ctx,
		`SELECT `+tokenCols+` FROM api_tokens WHERE org_id = $1 AND id = $2`,
		orgID, tokenID,
	), &t)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) ListAPITokens(ctx context.Context, orgID uuid.UUID) ([]model.APIToken, error) {
	rows, err := s.replica.Query(ctx,
		`SELECT `+tokenCols+` FROM api_tokens
		 WHERE org_id = $1
		 ORDER BY created_at DESC`,
		orgID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.APIToken
	for rows.Next() {
		var t model.APIToken
		if err := scanToken(rows, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) RevokeAPIToken(ctx context.Context, orgID, tokenID uuid.UUID) error {
	now := time.Now()
	_, err := s.primary.Exec(ctx,
		`UPDATE api_tokens SET revoked_at = $1 WHERE org_id = $2 AND id = $3 AND revoked_at IS NULL`,
		now, orgID, tokenID,
	)
	return err
}

// TouchAPIToken updates last_used_at to now. Best-effort — errors are ignored by callers.
func (s *Store) TouchAPIToken(ctx context.Context, tokenID uuid.UUID) error {
	_, err := s.primary.Exec(ctx,
		`UPDATE api_tokens SET last_used_at = NOW() WHERE id = $1`,
		tokenID,
	)
	return err
}

func (s *Store) ListOrgMembers(ctx context.Context, orgID uuid.UUID) ([]model.User, error) {
	// Members UI is humans only — agents have their own settings tab.
	rows, err := s.replica.Query(ctx,
		`SELECT `+userCols+`
		 FROM users WHERE org_id = $1 AND kind = 'human' ORDER BY name`,
		orgID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.User
	for rows.Next() {
		var u model.User
		if err := scanUser(rows, &u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ListAgents returns machine agent users in the org.
func (s *Store) ListAgents(ctx context.Context, orgID uuid.UUID) ([]model.User, error) {
	rows, err := s.replica.Query(ctx,
		`SELECT `+userCols+`
		 FROM users WHERE org_id = $1 AND kind = 'agent' ORDER BY name`,
		orgID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.User
	for rows.Next() {
		var u model.User
		if err := scanUser(rows, &u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ListAPITokensForUser returns tokens owned by a specific user (agent identity).
func (s *Store) ListAPITokensForUser(ctx context.Context, orgID, userID uuid.UUID) ([]model.APIToken, error) {
	rows, err := s.replica.Query(ctx,
		`SELECT `+tokenCols+` FROM api_tokens
		 WHERE org_id = $1 AND created_by = $2
		 ORDER BY created_at DESC`,
		orgID, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.APIToken
	for rows.Next() {
		var t model.APIToken
		if err := scanToken(rows, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateUserRole changes a user's role. A demotion only goes through while some
// other active admin remains, so an org can never lock itself out of its admin
// functions. Returns pgx.ErrNoRows when the user is unknown or the demotion
// would remove the last active admin.
func (s *Store) UpdateUserRole(ctx context.Context, orgID, userID uuid.UUID, role string) error {
	tag, err := s.primary.Exec(ctx,
		`UPDATE users SET role = $1, updated_at = NOW()
		 WHERE org_id = $2 AND id = $3
		   AND ($1 = 'admin' OR EXISTS (
		       SELECT 1 FROM users
		       WHERE org_id = $2 AND role = 'admin' AND deactivated_at IS NULL AND id <> $3))`,
		role, orgID, userID,
	)
	return noRowsIfUnaffected(tag, err)
}

// RevokeUserAPITokens revokes every API token a user created in orgID.
func (s *Store) RevokeUserAPITokens(ctx context.Context, orgID, userID uuid.UUID) error {
	_, err := s.primary.Exec(ctx,
		`UPDATE api_tokens SET revoked_at = NOW()
		 WHERE org_id = $1 AND created_by = $2 AND revoked_at IS NULL`,
		orgID, userID,
	)
	return err
}
