package store

import (
	"context"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
)

// epicProgressCols aggregates an epic's tickets (alias c) into
// model.EpicProgress. A ticket closed for another reason than done counts as
// dropped, not towards done or total.
const epicProgressCols = `
	COUNT(c.id) FILTER (WHERE c.closed_at IS NOT NULL AND COALESCE(c.close_reason, 'done') = 'done'),
	COUNT(c.id) FILTER (WHERE c.closed_at IS NULL OR COALESCE(c.close_reason, 'done') = 'done'),
	COUNT(c.id) FILTER (WHERE c.closed_at IS NOT NULL AND COALESCE(c.close_reason, 'done') <> 'done'),
	COALESCE(SUM(c.story_points) FILTER (WHERE c.closed_at IS NOT NULL AND COALESCE(c.close_reason, 'done') = 'done'), 0)::float8,
	COALESCE(SUM(c.story_points) FILTER (WHERE c.closed_at IS NULL OR COALESCE(c.close_reason, 'done') = 'done'), 0)::float8`

func progressDest(p *model.EpicProgress) []any {
	return []any{&p.Done, &p.Total, &p.Dropped, &p.DonePoints, &p.TotalPoints}
}

// CreateEpic inserts an epic. The same ownership guard as CreateTicket applies;
// a lead from another org is rejected the same way, with pgx.ErrNoRows.
func (s *Store) CreateEpic(ctx context.Context,
	orgID, boardID, columnID, createdBy uuid.UUID,
	teamID *uuid.UUID, number int,
	title, body string, leadID *uuid.UUID,
) (*model.Ticket, error) {
	var t model.Ticket
	err := scanTicket(s.primary.QueryRow(ctx,
		`INSERT INTO tickets
		     (org_id, board_id, column_id, created_by, team_id, number, title, body, priority, position, kind, assignee_id)
		 SELECT $1, $2, $3, $4, $5, $6, $7, $8, '', 0, 'epic', $9::uuid
		 WHERE EXISTS (
		     SELECT 1 FROM columns c JOIN boards b ON b.id = c.board_id
		     WHERE c.id = $3 AND b.id = $2 AND b.org_id = $1)
		   AND ($9::uuid IS NULL OR EXISTS (SELECT 1 FROM users WHERE id = $9 AND org_id = $1))
		 RETURNING `+ticketColsReturning,
		orgID, boardID, columnID, createdBy, teamID, number, title, body, leadID,
	), &t)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListEpics returns a board's epics with their progress, by number. Tickets
// from other workspaces count too: an epic can hold any ticket in the org.
func (s *Store) ListEpics(ctx context.Context, orgID, boardID uuid.UUID) ([]model.EpicSummary, error) {
	rows, err := s.replica.Query(ctx,
		`SELECT `+ticketCols+`, p.*`+ticketJoins+`
		 CROSS JOIN LATERAL (
		     SELECT `+epicProgressCols+`
		     FROM tickets c WHERE c.epic_id = t.id AND c.org_id = $1
		 ) p
		 WHERE t.org_id = $1 AND t.board_id = $2 AND t.kind = 'epic'
		 ORDER BY t.number`,
		orgID, boardID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.EpicSummary
	for rows.Next() {
		var e model.EpicSummary
		if err := scanTicket(rows, &e.Ticket, progressDest(&e.Progress)...); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListOpenEpics returns every open epic in the org, grouped by workspace, for
// the pickers that put a ticket in one.
func (s *Store) ListOpenEpics(ctx context.Context, orgID uuid.UUID) ([]model.Ticket, error) {
	return s.queryTickets(ctx,
		`SELECT `+ticketCols+ticketJoins+`
		 WHERE t.org_id = $1 AND t.kind = 'epic' AND t.closed_at IS NULL
		 ORDER BY tm.key, t.number`,
		orgID,
	)
}

// GetEpicProgress counts one epic's tickets.
func (s *Store) GetEpicProgress(ctx context.Context, orgID, epicID uuid.UUID) (model.EpicProgress, error) {
	var p model.EpicProgress
	err := s.replica.QueryRow(ctx,
		`SELECT `+epicProgressCols+` FROM tickets c WHERE c.org_id = $1 AND c.epic_id = $2`,
		orgID, epicID,
	).Scan(progressDest(&p)...)
	return p, err
}

// ListEpicTickets returns the tickets that are part of an epic, from every
// workspace: open ones first, then by workspace and number.
func (s *Store) ListEpicTickets(ctx context.Context, orgID, epicID uuid.UUID) ([]model.Ticket, error) {
	return s.queryTickets(ctx,
		`SELECT `+ticketCols+ticketJoins+`
		 WHERE t.org_id = $1 AND t.epic_id = $2
		 ORDER BY (t.closed_at IS NOT NULL), tm.key, t.number`,
		orgID, epicID,
	)
}

// SearchTicketsForEpic finds open tickets to add to an epic, by display ID or
// title, leaving out epics and the tickets already in it.
func (s *Store) SearchTicketsForEpic(ctx context.Context, orgID, epicID uuid.UUID, q string) ([]model.Ticket, error) {
	return s.queryTickets(ctx,
		`SELECT `+ticketCols+ticketJoins+`
		 WHERE t.org_id = $1 AND t.kind = 'ticket' AND t.closed_at IS NULL
		   AND t.epic_id IS DISTINCT FROM $2
		   AND (COALESCE(tm.key || '-' || t.number::text, '') ILIKE $3 ESCAPE '\' OR t.title ILIKE $3 ESCAPE '\')
		 ORDER BY tm.key, t.number
		 LIMIT 20`,
		orgID, epicID, containsPattern(q),
	)
}

// SetTicketEpic makes a ticket part of an epic, or of none when epicID is nil.
// Both must belong to the org, the ticket must not be an epic and the target
// must be one; otherwise nothing is written and pgx.ErrNoRows comes back.
func (s *Store) SetTicketEpic(ctx context.Context, orgID, ticketID uuid.UUID, epicID *uuid.UUID) error {
	tag, err := s.primary.Exec(ctx,
		`UPDATE tickets SET epic_id = $3::uuid, updated_at = NOW()
		 WHERE org_id = $1 AND id = $2 AND kind = 'ticket'
		   AND ($3::uuid IS NULL
		        OR EXISTS (SELECT 1 FROM tickets e WHERE e.id = $3 AND e.org_id = $1 AND e.kind = 'epic'))`,
		orgID, ticketID, epicID,
	)
	return noRowsIfUnaffected(tag, err)
}

// SetEpicLead sets or, with nil, clears an epic's lead. A user from another org
// writes nothing and returns pgx.ErrNoRows.
func (s *Store) SetEpicLead(ctx context.Context, orgID, epicID uuid.UUID, leadID *uuid.UUID) error {
	tag, err := s.primary.Exec(ctx,
		`UPDATE tickets SET assignee_id = $3::uuid, updated_at = NOW()
		 WHERE org_id = $1 AND id = $2 AND kind = 'epic'
		   AND ($3::uuid IS NULL OR EXISTS (SELECT 1 FROM users WHERE id = $3 AND org_id = $1))`,
		orgID, epicID, leadID,
	)
	return noRowsIfUnaffected(tag, err)
}

// IsEpic reports whether the ticket is an epic.
func (s *Store) IsEpic(ctx context.Context, orgID, ticketID uuid.UUID) (bool, error) {
	var epic bool
	err := s.replica.QueryRow(ctx,
		`SELECT kind = 'epic' FROM tickets WHERE org_id = $1 AND id = $2`,
		orgID, ticketID,
	).Scan(&epic)
	return epic, err
}

// queryTickets runs a query that selects ticketCols and collects the rows.
func (s *Store) queryTickets(ctx context.Context, sql string, args ...any) ([]model.Ticket, error) {
	rows, err := s.replica.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tickets []model.Ticket
	for rows.Next() {
		var t model.Ticket
		if err := scanTicket(rows, &t); err != nil {
			return nil, err
		}
		tickets = append(tickets, t)
	}
	return tickets, rows.Err()
}
