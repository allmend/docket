package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// assertNotEpic returns ErrInvalidInput if the ticket is an epic. what names
// the thing an epic can't have or do, for the message.
func (s *TicketService) assertNotEpic(ctx context.Context, orgID, ticketID uuid.UUID, what string) error {
	epic, err := s.store.IsEpic(ctx, orgID, ticketID)
	if err != nil {
		return err
	}
	if epic {
		return errEpic(what)
	}
	return nil
}

func errEpic(what string) error {
	return fmt.Errorf("%w: an epic %s", ErrInvalidInput, what)
}

// CreateEpic creates an epic in a team's workspace. It takes the team's next
// ticket number, like any ticket.
func (s *TicketService) CreateEpic(ctx context.Context, orgID, teamID, actorID uuid.UUID, title, body string, leadID *uuid.UUID) (*model.Ticket, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}
	if err := s.checkLead(ctx, orgID, leadID); err != nil {
		return nil, err
	}
	board, err := s.store.GetBoardByTeamID(ctx, orgID, teamID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: the workspace has no board", ErrInvalidInput)
		}
		return nil, fmt.Errorf("get board: %w", err)
	}
	cols, err := s.store.ListColumns(ctx, orgID, board.ID)
	if err != nil {
		return nil, fmt.Errorf("list columns: %w", err)
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("%w: the workspace's board has no columns", ErrInvalidInput)
	}
	number, err := s.store.NextTicketNumber(ctx, orgID, teamID)
	if err != nil {
		return nil, fmt.Errorf("next ticket number: %w", err)
	}
	epic, err := s.store.CreateEpic(ctx, orgID, board.ID, cols[0].ID, actorID, &teamID, number, title, body, leadID)
	if err != nil {
		return nil, err
	}
	s.notifyLead(ctx, orgID, epic.ID, actorID, leadID)
	return epic, nil
}

// ListEpics returns a board's epics with their progress.
func (s *TicketService) ListEpics(ctx context.Context, orgID, boardID uuid.UUID) ([]model.EpicSummary, error) {
	return s.store.ListEpics(ctx, orgID, boardID)
}

// ListOpenEpics returns every open epic in the org, for epic pickers.
func (s *TicketService) ListOpenEpics(ctx context.Context, orgID uuid.UUID) ([]model.Ticket, error) {
	return s.store.ListOpenEpics(ctx, orgID)
}

// EpicTickets returns an epic's tickets and its progress.
func (s *TicketService) EpicTickets(ctx context.Context, orgID, epicID uuid.UUID) ([]model.Ticket, model.EpicProgress, error) {
	tickets, err := s.store.ListEpicTickets(ctx, orgID, epicID)
	if err != nil {
		return nil, model.EpicProgress{}, fmt.Errorf("list epic tickets: %w", err)
	}
	progress, err := s.store.GetEpicProgress(ctx, orgID, epicID)
	if err != nil {
		return nil, model.EpicProgress{}, fmt.Errorf("epic progress: %w", err)
	}
	return tickets, progress, nil
}

// SearchTicketsForEpic finds open tickets that can be added to an epic.
func (s *TicketService) SearchTicketsForEpic(ctx context.Context, orgID, epicID uuid.UUID, q string) ([]model.Ticket, error) {
	if q = strings.TrimSpace(q); q == "" {
		return nil, nil
	}
	return s.store.SearchTicketsForEpic(ctx, orgID, epicID, q)
}

// SetEpic makes a ticket part of an epic, or of none when epicID is nil. It
// replaces any epic the ticket was in, and is recorded on the ticket and on
// both epics. The epic may be in another workspace. The ticket must be open,
// and so must the epic it joins; leaving a closed epic is allowed.
func (s *TicketService) SetEpic(ctx context.Context, orgID, ticketID uuid.UUID, epicID *uuid.UUID, actorID uuid.UUID) error {
	ticket, err := s.store.GetTicket(ctx, orgID, ticketID)
	if err != nil {
		return err
	}
	if ticket.IsEpic() {
		return errEpic("can't be part of another epic")
	}
	if ticket.ClosedAt != nil {
		return ErrTicketClosed
	}
	if sameID(ticket.EpicID, epicID) {
		return nil
	}
	newRef := ""
	if epicID != nil {
		epic, err := s.store.GetTicket(ctx, orgID, *epicID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: unknown epic", ErrInvalidInput)
			}
			return err
		}
		if !epic.IsEpic() {
			return fmt.Errorf("%w: %s is not an epic", ErrInvalidInput, epic.DisplayID())
		}
		if epic.ClosedAt != nil {
			return fmt.Errorf("%w: epic %s is closed", ErrInvalidInput, epic.DisplayID())
		}
		newRef = epic.DisplayID()
	}
	if err := s.store.SetTicketEpic(ctx, orgID, ticketID, epicID); err != nil {
		return err
	}

	actor := s.actorName(ctx, orgID, actorID)
	_ = s.store.AppendHistory(ctx, orgID, ticketID, actorID, actor, "epic", ticket.EpicRef, newRef)
	if ticket.EpicID != nil {
		_ = s.store.AppendHistory(ctx, orgID, *ticket.EpicID, actorID, actor, "epic_ticket", ticket.DisplayID(), "")
	}
	if epicID != nil {
		_ = s.store.AppendHistory(ctx, orgID, *epicID, actorID, actor, "epic_ticket", "", ticket.DisplayID())
	}
	return nil
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// SetEpicLead sets or, with nil, clears who leads an epic.
func (s *TicketService) SetEpicLead(ctx context.Context, orgID, epicID uuid.UUID, leadID *uuid.UUID, actorID uuid.UUID) error {
	epic, err := s.store.GetTicket(ctx, orgID, epicID)
	if err != nil {
		return err
	}
	if !epic.IsEpic() {
		return fmt.Errorf("%w: only an epic has a lead", ErrInvalidInput)
	}
	if epic.ClosedAt != nil {
		return ErrTicketClosed
	}
	if sameID(epic.AssigneeID, leadID) {
		return nil
	}
	if err := s.checkLead(ctx, orgID, leadID); err != nil {
		return err
	}
	if err := s.store.SetEpicLead(ctx, orgID, epicID, leadID); err != nil {
		return err
	}
	oldName, newName := "", ""
	if epic.AssigneeName != nil {
		oldName = *epic.AssigneeName
	}
	if leadID != nil {
		newName = s.actorName(ctx, orgID, *leadID)
	}
	_ = s.store.AppendHistory(ctx, orgID, epicID, actorID, s.actorName(ctx, orgID, actorID), "lead", oldName, newName)
	s.notifyLead(ctx, orgID, epicID, actorID, leadID)
	return nil
}

func (s *TicketService) checkLead(ctx context.Context, orgID uuid.UUID, leadID *uuid.UUID) error {
	if leadID == nil {
		return nil
	}
	if _, err := s.store.GetUserByID(ctx, orgID, *leadID); err != nil {
		return fmt.Errorf("%w: unknown lead", ErrInvalidInput)
	}
	return nil
}

func (s *TicketService) notifyLead(ctx context.Context, orgID, epicID, actorID uuid.UUID, leadID *uuid.UUID) {
	if s.notifications == nil || leadID == nil || *leadID == actorID {
		return
	}
	s.notifications.Notify(ctx, orgID, *leadID, &epicID, &actorID, s.actorName(ctx, orgID, actorID), "assigned")
}

// releaseEpicTickets records on each of an epic's tickets that it is no longer
// part of it, before the epic is deleted. The database clears epic_id itself.
func (s *TicketService) releaseEpicTickets(ctx context.Context, orgID uuid.UUID, epic *model.Ticket, actorID uuid.UUID) {
	tickets, err := s.store.ListEpicTickets(ctx, orgID, epic.ID)
	if err != nil {
		return
	}
	actor := s.actorName(ctx, orgID, actorID)
	for _, t := range tickets {
		_ = s.store.AppendHistory(ctx, orgID, t.ID, actorID, actor, "epic", epic.DisplayID(), "")
	}
}
