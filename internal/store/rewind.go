package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// RewindOrg moves everything recorded in an org back in time: timestamps by d,
// and sprint dates, which have no time of day, by days. The sample data uses it
// to build a history: act, rewind, act again. It is not for an org in use.
func (s *Store) RewindOrg(ctx context.Context, orgID uuid.UUID, d time.Duration, days int) error {
	_, err := s.primary.Exec(ctx, `
		WITH
		o AS (UPDATE orgs SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval WHERE id = $1),
		u AS (UPDATE users SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval,
		      deactivated_at = deactivated_at - $2::interval WHERE org_id = $1),
		ip AS (UPDATE identity_providers SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval WHERE org_id = $1),
		up AS (UPDATE user_passwords SET updated_at = updated_at - $2::interval
		       WHERE user_id IN (SELECT id FROM users WHERE org_id = $1)),
		rt AS (UPDATE refresh_tokens SET created_at = created_at - $2::interval, expires_at = expires_at - $2::interval,
		       revoked_at = revoked_at - $2::interval, superseded_at = superseded_at - $2::interval
		       WHERE user_id IN (SELECT id FROM users WHERE org_id = $1)),
		at AS (UPDATE api_tokens SET created_at = created_at - $2::interval, last_used_at = last_used_at - $2::interval,
		       revoked_at = revoked_at - $2::interval WHERE org_id = $1),
		t AS (UPDATE teams SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval WHERE org_id = $1),
		tm AS (UPDATE team_members SET joined_at = joined_at - $2::interval WHERE org_id = $1),
		b AS (UPDATE boards SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval WHERE org_id = $1),
		c AS (UPDATE columns SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval WHERE org_id = $1),
		di AS (UPDATE dod_items SET created_at = created_at - $2::interval WHERE org_id = $1),
		dc AS (UPDATE dod_checks SET checked_at = checked_at - $2::interval WHERE org_id = $1),
		sp AS (UPDATE sprints SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval,
		       start_date = start_date - $3::int, end_date = end_date - $3::int WHERE org_id = $1),
		sc AS (UPDATE sprint_capacity SET updated_at = updated_at - $2::interval WHERE org_id = $1),
		tk AS (UPDATE tickets SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval,
		       closed_at = closed_at - $2::interval WHERE org_id = $1),
		ta AS (UPDATE ticket_assignees SET assigned_at = assigned_at - $2::interval
		       WHERE ticket_id IN (SELECT id FROM tickets WHERE org_id = $1)),
		tc AS (UPDATE ticket_comments SET created_at = created_at - $2::interval, updated_at = updated_at - $2::interval WHERE org_id = $1),
		th AS (UPDATE ticket_history SET created_at = created_at - $2::interval
		       WHERE ticket_id IN (SELECT id FROM tickets WHERE org_id = $1)),
		tl AS (UPDATE ticket_links SET created_at = created_at - $2::interval WHERE org_id = $1),
		n AS (UPDATE notifications SET created_at = created_at - $2::interval, read_at = read_at - $2::interval WHERE org_id = $1),
		rb AS (UPDATE retro_boards SET created_at = created_at - $2::interval, closed_at = closed_at - $2::interval WHERE org_id = $1)
		UPDATE retro_cards SET created_at = created_at - $2::interval WHERE org_id = $1`,
		orgID, d, days,
	)
	return err
}
