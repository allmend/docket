package store

import (
	"context"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
)

func scanComment(row interface{ Scan(...any) error }, c *model.Comment) error {
	var kind string
	err := row.Scan(&c.ID, &c.OrgID, &c.TicketID, &c.AuthorID, &c.AuthorName, &kind, &c.Body, &c.Edited, &c.CreatedAt, &c.UpdatedAt)
	c.AuthorIsAgent = kind == model.UserKindAgent
	return err
}

func (s *Store) ListComments(ctx context.Context, orgID, ticketID uuid.UUID) ([]model.Comment, error) {
	rows, err := s.replica.Query(ctx,
		`SELECT c.id, c.org_id, c.ticket_id, c.author_id, u.name, u.kind, c.body, c.edited, c.created_at, c.updated_at
		 FROM ticket_comments c
		 JOIN users u ON u.id = c.author_id
		 WHERE c.org_id = $1 AND c.ticket_id = $2
		 ORDER BY c.created_at ASC`,
		orgID, ticketID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var comments []model.Comment
	for rows.Next() {
		var c model.Comment
		if err := scanComment(rows, &c); err != nil {
			return nil, err
		}
		comments = append(comments, c)
	}
	return comments, rows.Err()
}

func (s *Store) CreateComment(ctx context.Context, orgID, ticketID, authorID uuid.UUID, body string) (*model.Comment, error) {
	var c model.Comment
	err := scanComment(s.primary.QueryRow(ctx,
		`INSERT INTO ticket_comments (org_id, ticket_id, author_id, body)
		 VALUES ($1, $2, $3, $4)
		 RETURNING id, org_id, ticket_id, author_id,
		   (SELECT name FROM users WHERE id = $3),
		   (SELECT kind FROM users WHERE id = $3),
		   body, edited, created_at, updated_at`,
		orgID, ticketID, authorID, body,
	), &c)
	return &c, err
}

func (s *Store) GetComment(ctx context.Context, orgID, commentID uuid.UUID) (*model.Comment, error) {
	var c model.Comment
	err := scanComment(s.replica.QueryRow(ctx,
		`SELECT c.id, c.org_id, c.ticket_id, c.author_id, u.name, u.kind, c.body, c.edited, c.created_at, c.updated_at
		 FROM ticket_comments c
		 JOIN users u ON u.id = c.author_id
		 WHERE c.org_id = $1 AND c.id = $2`,
		orgID, commentID,
	), &c)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) UpdateComment(ctx context.Context, orgID, commentID uuid.UUID, body string) (*model.Comment, error) {
	var c model.Comment
	err := scanComment(s.primary.QueryRow(ctx,
		`UPDATE ticket_comments SET body = $3, edited = TRUE, updated_at = NOW()
		 WHERE org_id = $1 AND id = $2
		 RETURNING id, org_id, ticket_id, author_id,
		   (SELECT name FROM users WHERE id = author_id),
		   (SELECT kind FROM users WHERE id = author_id),
		   body, edited, created_at, updated_at`,
		orgID, commentID, body,
	), &c)
	return &c, err
}

func (s *Store) DeleteComment(ctx context.Context, orgID, commentID uuid.UUID) error {
	_, err := s.primary.Exec(ctx,
		`DELETE FROM ticket_comments WHERE org_id = $1 AND id = $2`,
		orgID, commentID,
	)
	return err
}

// AppendHistory records one change on a ticket. ticket_history has no org_id of
// its own, so the insert only proceeds when the ticket belongs to orgID;
// otherwise nothing is written and it returns pgx.ErrNoRows.
func (s *Store) AppendHistory(ctx context.Context, orgID, ticketID, actorID uuid.UUID, actorName, field, oldValue, newValue string) error {
	return noRowsIfUnaffected(s.primary.Exec(ctx,
		`INSERT INTO ticket_history (ticket_id, actor_id, actor_name, field, old_value, new_value)
		 SELECT $2, $3, $4, $5, $6, $7
		 WHERE EXISTS (SELECT 1 FROM tickets WHERE org_id = $1 AND id = $2)`,
		orgID, ticketID, actorID, actorName, field, oldValue, newValue,
	))
}

// ListHistory returns a ticket's history. ticket_history has no org_id of its
// own, so the org filter goes through the ticket.
func (s *Store) ListHistory(ctx context.Context, orgID, ticketID uuid.UUID) ([]model.HistoryEntry, error) {
	rows, err := s.replica.Query(ctx,
		`SELECT h.id, h.ticket_id, h.actor_id, h.actor_name, h.field, h.old_value, h.new_value, h.created_at,
		        COALESCE(u.kind, 'human')
		 FROM ticket_history h
		 JOIN tickets t ON t.id = h.ticket_id
		 LEFT JOIN users u ON u.id = h.actor_id
		 WHERE t.org_id = $1 AND h.ticket_id = $2
		 ORDER BY h.created_at ASC`,
		orgID, ticketID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []model.HistoryEntry
	for rows.Next() {
		var e model.HistoryEntry
		var kind string
		if err := rows.Scan(&e.ID, &e.TicketID, &e.ActorID, &e.ActorName, &e.Field, &e.OldValue, &e.NewValue, &e.CreatedAt, &kind); err != nil {
			return nil, err
		}
		e.ActorIsAgent = kind == model.UserKindAgent
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// MarkTicketAgentFlags sets CreatedByIsAgent and LastActorIsAgent on tickets.
func (s *Store) MarkTicketAgentFlags(ctx context.Context, orgID uuid.UUID, tickets []model.Ticket) error {
	if len(tickets) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(tickets))
	for i := range tickets {
		ids[i] = tickets[i].ID
	}
	rows, err := s.replica.Query(ctx,
		`SELECT t.id,
		        COALESCE(cu.kind, 'human') AS creator_kind,
		        COALESCE((
		          SELECT u.kind FROM ticket_history h
		          JOIN users u ON u.id = h.actor_id
		          WHERE h.ticket_id = t.id
		          ORDER BY h.created_at DESC LIMIT 1
		        ), cu.kind, 'human') AS last_kind
		 FROM tickets t
		 LEFT JOIN users cu ON cu.id = t.created_by
		 WHERE t.org_id = $1 AND t.id = ANY($2)`,
		orgID, ids,
	)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[uuid.UUID][2]bool{}
	for rows.Next() {
		var id uuid.UUID
		var creatorKind, lastKind string
		if err := rows.Scan(&id, &creatorKind, &lastKind); err != nil {
			return err
		}
		byID[id] = [2]bool{creatorKind == model.UserKindAgent, lastKind == model.UserKindAgent}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range tickets {
		if f, ok := byID[tickets[i].ID]; ok {
			tickets[i].CreatedByIsAgent = f[0]
			tickets[i].LastActorIsAgent = f[1]
		}
	}
	return nil
}
