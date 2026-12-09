package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/allmend/docket/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// AgentRunInput is the optional payload agents send when reporting a run.
// Every field may be omitted; empty reports are rejected.
type AgentRunInput struct {
	CommentID        *uuid.UUID `json:"comment_id"`
	TaskKind         string     `json:"task_kind"`
	Model            string     `json:"model"`
	PromptTokens     *int       `json:"prompt_tokens"`
	CompletionTokens *int       `json:"completion_tokens"`
	TotalTokens      *int       `json:"total_tokens"`
	WallMs           *int       `json:"wall_ms"`
	DiffAdded        *int       `json:"diff_added"`
	DiffRemoved      *int       `json:"diff_removed"`
	FilesChanged     *int       `json:"files_changed"`
	ExternalID       string     `json:"external_id"`
	Summary          string     `json:"summary"`
}

// HasAny reports whether the payload contains anything worth recording.
func (in *AgentRunInput) HasAny() bool {
	if in == nil {
		return false
	}
	return strings.TrimSpace(in.TaskKind) != "" ||
		strings.TrimSpace(in.Model) != "" ||
		strings.TrimSpace(in.ExternalID) != "" ||
		strings.TrimSpace(in.Summary) != "" ||
		in.PromptTokens != nil || in.CompletionTokens != nil || in.TotalTokens != nil ||
		in.WallMs != nil || in.DiffAdded != nil || in.DiffRemoved != nil || in.FilesChanged != nil ||
		in.CommentID != nil
}

// CreateAgentRun records optional run metadata for an agent on a ticket.
// Only agent principals may report runs. Closed tickets still accept runs so
// an agent can attach final metrics after closing.
func (s *CommentService) CreateAgentRun(ctx context.Context, orgID, ticketID, agentID uuid.UUID, in AgentRunInput) (*model.AgentRun, error) {
	if !IsAgentFromContext(ctx) {
		return nil, fmt.Errorf("%w: only agents can report runs", ErrForbidden)
	}
	run, err := ParseAgentRun(orgID, ticketID, agentID, in)
	if err != nil {
		return nil, err
	}
	out, err := s.store.InsertAgentRun(ctx, run)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("ticket or comment not found: %w", pgx.ErrNoRows)
		}
		return nil, err
	}
	return out, nil
}

// InsertParsedAgentRun persists a run that has already been validated.
func (s *CommentService) InsertParsedAgentRun(ctx context.Context, run *model.AgentRun) (*model.AgentRun, error) {
	if run == nil {
		return nil, nil
	}
	out, err := s.store.InsertAgentRun(ctx, run)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("ticket or comment not found: %w", pgx.ErrNoRows)
		}
		return nil, err
	}
	return out, nil
}

// ListAgentRuns returns runs for a ticket, oldest first.
func (s *CommentService) ListAgentRuns(ctx context.Context, orgID, ticketID uuid.UUID) ([]model.AgentRun, error) {
	return s.store.ListAgentRunsForTicket(ctx, orgID, ticketID)
}

// AgentRunStats returns org rollups grouped by agent × model.
func (s *CommentService) AgentRunStats(ctx context.Context, orgID uuid.UUID) ([]model.AgentRunStats, error) {
	return s.store.AgentRunStatsByAgentModel(ctx, orgID)
}

// AttachRunsToComments stamps the newest run linked to each comment onto Comment.Run.
func AttachRunsToComments(comments []model.Comment, runs []model.AgentRun) {
	if len(comments) == 0 || len(runs) == 0 {
		return
	}
	byComment := map[uuid.UUID]*model.AgentRun{}
	for i := range runs {
		r := &runs[i]
		if r.CommentID == nil {
			continue
		}
		// Newest wins (runs are oldest-first).
		byComment[*r.CommentID] = r
	}
	for i := range comments {
		if r, ok := byComment[comments[i].ID]; ok {
			comments[i].Run = r
		}
	}
}

// ParseAgentRun validates optional telemetry. Empty input (no fields set) errors.
func ParseAgentRun(orgID, ticketID, agentID uuid.UUID, in AgentRunInput) (*model.AgentRun, error) {
	taskKind := sanitizeLabel(in.TaskKind, 32)
	modelName := strings.TrimSpace(in.Model)
	if len(modelName) > 128 {
		modelName = modelName[:128]
	}
	ext := strings.TrimSpace(in.ExternalID)
	if len(ext) > 128 {
		ext = ext[:128]
	}
	summary := strings.TrimSpace(in.Summary)
	if len(summary) > 500 {
		summary = summary[:500]
	}

	prompt, err := nonNegInt("prompt_tokens", in.PromptTokens)
	if err != nil {
		return nil, err
	}
	completion, err := nonNegInt("completion_tokens", in.CompletionTokens)
	if err != nil {
		return nil, err
	}
	total, err := nonNegInt("total_tokens", in.TotalTokens)
	if err != nil {
		return nil, err
	}
	wall, err := nonNegInt("wall_ms", in.WallMs)
	if err != nil {
		return nil, err
	}
	added, err := nonNegInt("diff_added", in.DiffAdded)
	if err != nil {
		return nil, err
	}
	removed, err := nonNegInt("diff_removed", in.DiffRemoved)
	if err != nil {
		return nil, err
	}
	files, err := nonNegInt("files_changed", in.FilesChanged)
	if err != nil {
		return nil, err
	}

	if total == nil && (prompt != nil || completion != nil) {
		n := 0
		if prompt != nil {
			n += *prompt
		}
		if completion != nil {
			n += *completion
		}
		total = &n
	}

	hasSomething := taskKind != "" || modelName != "" || ext != "" || summary != "" ||
		prompt != nil || completion != nil || total != nil || wall != nil ||
		added != nil || removed != nil || files != nil
	if !hasSomething {
		return nil, fmt.Errorf("%w: report at least one of model, tokens, wall_ms, diff_*, task_kind, or summary", ErrInvalidInput)
	}

	return &model.AgentRun{
		OrgID:            orgID,
		TicketID:         ticketID,
		AgentUserID:      agentID,
		CommentID:        in.CommentID,
		TaskKind:         taskKind,
		Model:            modelName,
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      total,
		WallMs:           wall,
		DiffAdded:        added,
		DiffRemoved:      removed,
		FilesChanged:     files,
		ExternalID:       ext,
		Summary:          summary,
	}, nil
}

func nonNegInt(field string, v *int) (*int, error) {
	if v == nil {
		return nil, nil
	}
	if *v < 0 {
		return nil, fmt.Errorf("%w: %s must be >= 0", ErrInvalidInput, field)
	}
	return v, nil
}

// sanitizeLabel lowercases and keeps [a-z0-9_-], truncating to max.
func sanitizeLabel(s string, max int) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out
}
