package store

import (
	"context"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
)

func scanAgentRun(row interface{ Scan(...any) error }, r *model.AgentRun) error {
	return row.Scan(
		&r.ID, &r.OrgID, &r.TicketID, &r.AgentUserID,
		&r.AgentName, &r.AgentUsername, &r.CommentID,
		&r.TaskKind, &r.Model,
		&r.PromptTokens, &r.CompletionTokens, &r.TotalTokens, &r.WallMs,
		&r.DiffAdded, &r.DiffRemoved, &r.FilesChanged,
		&r.ExternalID, &r.Summary, &r.CreatedAt,
	)
}

const agentRunSelect = `
	r.id, r.org_id, r.ticket_id, r.agent_user_id,
	COALESCE(u.name, ''), COALESCE(u.username, ''), r.comment_id,
	r.task_kind, r.model,
	r.prompt_tokens, r.completion_tokens, r.total_tokens, r.wall_ms,
	r.diff_added, r.diff_removed, r.files_changed,
	r.external_id, r.summary, r.created_at`

// InsertAgentRun inserts a run. Ticket must belong to org; comment_id, if set,
// must belong to the same ticket. Returns pgx.ErrNoRows when the ownership
// check fails.
func (s *Store) InsertAgentRun(ctx context.Context, run *model.AgentRun) (*model.AgentRun, error) {
	var out model.AgentRun
	err := scanAgentRun(s.primary.QueryRow(ctx, `
		WITH inserted AS (
			INSERT INTO agent_runs (
				org_id, ticket_id, agent_user_id, comment_id,
				task_kind, model, prompt_tokens, completion_tokens, total_tokens, wall_ms,
				diff_added, diff_removed, files_changed, external_id, summary
			)
			SELECT $1, t.id, $3, $4,
				$5, $6, $7, $8, $9, $10,
				$11, $12, $13, $14, $15
			FROM tickets t
			WHERE t.org_id = $1 AND t.id = $2
			  AND (
				$4::uuid IS NULL
				OR EXISTS (
					SELECT 1 FROM ticket_comments c
					WHERE c.id = $4 AND c.org_id = $1 AND c.ticket_id = t.id
				)
			  )
			RETURNING *
		)
		SELECT `+agentRunSelect+`
		FROM inserted r
		JOIN users u ON u.id = r.agent_user_id
	`,
		run.OrgID, run.TicketID, run.AgentUserID, run.CommentID,
		run.TaskKind, run.Model,
		run.PromptTokens, run.CompletionTokens, run.TotalTokens, run.WallMs,
		run.DiffAdded, run.DiffRemoved, run.FilesChanged,
		run.ExternalID, run.Summary,
	), &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) GetAgentRun(ctx context.Context, orgID, runID uuid.UUID) (*model.AgentRun, error) {
	var out model.AgentRun
	err := scanAgentRun(s.replica.QueryRow(ctx, `
		SELECT `+agentRunSelect+`
		FROM agent_runs r
		JOIN users u ON u.id = r.agent_user_id
		WHERE r.org_id = $1 AND r.id = $2
	`, orgID, runID), &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) ListAgentRunsForTicket(ctx context.Context, orgID, ticketID uuid.UUID) ([]model.AgentRun, error) {
	rows, err := s.replica.Query(ctx, `
		SELECT `+agentRunSelect+`
		FROM agent_runs r
		JOIN users u ON u.id = r.agent_user_id
		WHERE r.org_id = $1 AND r.ticket_id = $2
		ORDER BY r.created_at ASC
	`, orgID, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AgentRun
	for rows.Next() {
		var r model.AgentRun
		if err := scanAgentRun(rows, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AgentRunStatsByAgentModel rolls up runs for the org, one row per agent × model.
func (s *Store) AgentRunStatsByAgentModel(ctx context.Context, orgID uuid.UUID) ([]model.AgentRunStats, error) {
	rows, err := s.replica.Query(ctx, `
		SELECT
			r.agent_user_id,
			COALESCE(u.name, ''),
			COALESCE(u.username, ''),
			r.model,
			COUNT(*)::int,
			COALESCE(SUM(r.prompt_tokens), 0),
			COALESCE(SUM(r.completion_tokens), 0),
			COALESCE(SUM(
				COALESCE(r.total_tokens, COALESCE(r.prompt_tokens, 0) + COALESCE(r.completion_tokens, 0))
			), 0),
			COALESCE(SUM(r.wall_ms), 0),
			COALESCE(SUM(r.diff_added), 0),
			COALESCE(SUM(r.diff_removed), 0),
			COALESCE(SUM(r.files_changed), 0),
			COUNT(*) FILTER (
				WHERE lower(r.task_kind) = 'code'
				   OR r.diff_added IS NOT NULL
				   OR r.diff_removed IS NOT NULL
				   OR r.files_changed IS NOT NULL
			)::int
		FROM agent_runs r
		JOIN users u ON u.id = r.agent_user_id
		WHERE r.org_id = $1
		GROUP BY r.agent_user_id, u.name, u.username, r.model
		ORDER BY u.name ASC, r.model ASC
	`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AgentRunStats
	for rows.Next() {
		var st model.AgentRunStats
		if err := rows.Scan(
			&st.AgentUserID, &st.AgentName, &st.AgentUsername, &st.Model,
			&st.Runs, &st.PromptTokens, &st.CompletionTokens, &st.TotalTokens,
			&st.WallMs, &st.DiffAdded, &st.DiffRemoved, &st.FilesChanged, &st.CodeRuns,
		); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}
