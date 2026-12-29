package model

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AgentRun is optional telemetry an agent may attach to a ticket (and optionally
// a comment) after doing work. Every metric field is optional — agents report
// what they can measure.
type AgentRun struct {
	ID               uuid.UUID  `json:"id"`
	OrgID            uuid.UUID  `json:"org_id"`
	TicketID         uuid.UUID  `json:"ticket_id"`
	AgentUserID      uuid.UUID  `json:"agent_user_id"`
	AgentName        string     `json:"agent_name,omitempty"`
	AgentUsername    string     `json:"agent_username,omitempty"`
	CommentID        *uuid.UUID `json:"comment_id,omitempty"`
	TaskKind         string     `json:"task_kind,omitempty"` // e.g. "code"; empty = unspecified
	Model            string     `json:"model,omitempty"`
	PromptTokens     *int       `json:"prompt_tokens,omitempty"`
	CompletionTokens *int       `json:"completion_tokens,omitempty"`
	TotalTokens      *int       `json:"total_tokens,omitempty"`
	WallMs           *int       `json:"wall_ms,omitempty"`
	DiffAdded        *int       `json:"diff_added,omitempty"`
	DiffRemoved      *int       `json:"diff_removed,omitempty"`
	FilesChanged     *int       `json:"files_changed,omitempty"`
	ExternalID       string     `json:"external_id,omitempty"`
	Summary          string     `json:"summary,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

// IsCodeRelated reports whether this run looks like a code-change task.
func (r *AgentRun) IsCodeRelated() bool {
	if r == nil {
		return false
	}
	if strings.EqualFold(r.TaskKind, "code") {
		return true
	}
	return r.DiffAdded != nil || r.DiffRemoved != nil || r.FilesChanged != nil
}

// HasDiff reports whether any line-diff stats were provided.
func (r *AgentRun) HasDiff() bool {
	return r != nil && (r.DiffAdded != nil || r.DiffRemoved != nil || r.FilesChanged != nil)
}

// TokenTotal prefers TotalTokens, else sums prompt+completion when either is set.
func (r *AgentRun) TokenTotal() *int {
	if r == nil {
		return nil
	}
	if r.TotalTokens != nil {
		return r.TotalTokens
	}
	if r.PromptTokens == nil && r.CompletionTokens == nil {
		return nil
	}
	n := 0
	if r.PromptTokens != nil {
		n += *r.PromptTokens
	}
	if r.CompletionTokens != nil {
		n += *r.CompletionTokens
	}
	return &n
}

// DiffLine returns a compact "+N −M" (and optional files) string, or "".
func (r *AgentRun) DiffLine() string {
	if !r.HasDiff() {
		return ""
	}
	add, rem := 0, 0
	if r.DiffAdded != nil {
		add = *r.DiffAdded
	}
	if r.DiffRemoved != nil {
		rem = *r.DiffRemoved
	}
	s := fmt.Sprintf("+%d −%d", add, rem)
	if r.FilesChanged != nil {
		s += fmt.Sprintf(" · %d files", *r.FilesChanged)
	}
	return s
}

// MetaLine is a single muted summary for ticket/comment UI footers.
func (r *AgentRun) MetaLine() string {
	if r == nil {
		return ""
	}
	parts := make([]string, 0, 5)
	if r.Model != "" {
		parts = append(parts, r.Model)
	}
	if tot := r.TokenTotal(); tot != nil {
		parts = append(parts, formatTokenCount(int64(*tot))+" tok")
	}
	if r.WallMs != nil {
		parts = append(parts, formatWallMs(int64(*r.WallMs)))
	}
	if d := r.DiffLine(); d != "" {
		parts = append(parts, d)
	} else if r.TaskKind != "" {
		parts = append(parts, r.TaskKind)
	}
	return strings.Join(parts, " · ")
}

func formatTokenCount(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 100_000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%dk", n/1000)
}

func formatWallMs(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	sec := float64(ms) / 1000
	if sec < 60 {
		return fmt.Sprintf("%.1fs", sec)
	}
	min := ms / 60000
	rem := (ms / 1000) % 60
	return fmt.Sprintf("%dm%02ds", min, rem)
}

// AgentRunStats is an org rollup row grouped by agent × model.
type AgentRunStats struct {
	AgentUserID      uuid.UUID `json:"agent_user_id"`
	AgentName        string    `json:"agent_name"`
	AgentUsername    string    `json:"agent_username"`
	Model            string    `json:"model"`
	Runs             int       `json:"runs"`
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	TotalTokens      int64     `json:"total_tokens"`
	WallMs           int64     `json:"wall_ms"`
	DiffAdded        int64     `json:"diff_added"`
	DiffRemoved      int64     `json:"diff_removed"`
	FilesChanged     int64     `json:"files_changed"`
	CodeRuns         int       `json:"code_runs"`
}

// AddedOrZero / RemovedOrZero / FilesOrZero are template-friendly diff counts.
func (r *AgentRun) AddedOrZero() int {
	if r == nil || r.DiffAdded == nil {
		return 0
	}
	return *r.DiffAdded
}
func (r *AgentRun) RemovedOrZero() int {
	if r == nil || r.DiffRemoved == nil {
		return 0
	}
	return *r.DiffRemoved
}
func (r *AgentRun) FilesOrZero() int {
	if r == nil || r.FilesChanged == nil {
		return 0
	}
	return *r.FilesChanged
}

// TokensLine is the compact token count for UI footers, or "".
func (r *AgentRun) TokensLine() string {
	tot := r.TokenTotal()
	if tot == nil {
		return ""
	}
	return formatTokenCount(int64(*tot)) + " tok"
}

// WallLine is the compact duration for UI footers, or "".
func (r *AgentRun) WallLine() string {
	if r == nil || r.WallMs == nil {
		return ""
	}
	return formatWallMs(int64(*r.WallMs))
}

// WallDisplay formats cumulative wall time for the stats table.
func (s AgentRunStats) WallDisplay() string {
	return formatWallMs(s.WallMs)
}

// TokensDisplay formats cumulative tokens for the stats table.
func (s AgentRunStats) TokensDisplay() string {
	return formatTokenCount(s.TotalTokens)
}

// DiffDisplay formats cumulative diff for the stats table.
func (s AgentRunStats) DiffDisplay() string {
	if s.DiffAdded == 0 && s.DiffRemoved == 0 {
		return "—"
	}
	return fmt.Sprintf("+%d −%d", s.DiffAdded, s.DiffRemoved)
}

// ModelLabel shows a placeholder when model was not reported.
func (s AgentRunStats) ModelLabel() string {
	if s.Model == "" {
		return "(unspecified)"
	}
	return s.Model
}
