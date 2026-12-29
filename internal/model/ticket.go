package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/allmend/docket/internal/markdown"
	"github.com/google/uuid"
)

type Priority string

const (
	PriorityNone     Priority = ""
	PriorityLow      Priority = "low"
	PriorityMedium   Priority = "medium"
	PriorityHigh     Priority = "high"
	PriorityCritical Priority = "critical"
)

type Ticket struct {
	ID                 uuid.UUID  `json:"id"`
	OrgID              uuid.UUID  `json:"org_id"`
	BoardID            uuid.UUID  `json:"board_id"`
	ColumnID           uuid.UUID  `json:"column_id"`
	TeamID             *uuid.UUID `json:"team_id,omitempty"`
	AssigneeID         *uuid.UUID `json:"assignee_id,omitempty"`
	CreatedBy          uuid.UUID  `json:"created_by"`
	Number             int        `json:"number"`   // sequential per team
	TeamKey            string     `json:"team_key"` // denormalised for display
	Title              string     `json:"title"`
	Body               string     `json:"body"`
	AcceptanceCriteria string     `json:"acceptance_criteria"`
	Priority           Priority   `json:"priority"`
	StoryPoints        *float64   `json:"story_points,omitempty"`
	Position           float64    `json:"position"`
	SprintID           *uuid.UUID `json:"sprint_id,omitempty"`
	ExternalRef        *string    `json:"external_ref,omitempty"`
	ClosedAt           *time.Time `json:"closed_at,omitempty"`
	CloseReason        *string    `json:"close_reason,omitempty"`
	Tags               []Tag      `json:"tags,omitempty"`
	Kind               TicketKind `json:"kind"`              // "ticket" or "epic"
	EpicID             *uuid.UUID `json:"epic_id,omitempty"` // the epic this ticket is part of

	// Denormalised for display — populated by joins
	EpicRef       string  `json:"epic,omitempty"` // display ID of the epic, e.g. "BE-12"
	EpicTitle     string  `json:"epic_title,omitempty"`
	AssigneeName  *string `json:"assignee_name,omitempty"`
	CreatedByName string  `json:"created_by_name"`
	Assignees     []User  `json:"assignees,omitempty"` // populated by board view bulk-load
	IsBlocked     bool    `json:"is_blocked"`          // populated by board view bulk-load
	BlockedBy     string  `json:"blocked_by"`          // display ID of the blocking ticket
	IsWaiting     bool    `json:"is_waiting"`          // depends on a ticket still open
	WaitingOn     string  `json:"waiting_on"`          // display ID of that dependency

	// Links is filled only for the single-ticket API read, read outward from
	// this ticket (a ticket something blocks lists "blocked_by").
	Links []TicketLink `json:"links,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DisplayID returns the human-readable ticket identifier, e.g. "PROJ-42".
// Falls back to a short UUID fragment if no team is set.
func (t Ticket) DisplayID() string {
	if t.TeamKey != "" && t.Number > 0 {
		return fmt.Sprintf("%s-%d", t.TeamKey, t.Number)
	}
	return t.ID.String()[:8]
}

// BodyHTML renders the ticket body as sanitised HTML.
func (t Ticket) BodyHTML() template.HTML {
	return markdown.Render(t.Body)
}

// ACItem represents a single acceptance criterion.
type ACItem struct {
	Text    string
	Checked bool
}

// ParseACLine reports whether line is an acceptance-criteria checklist item
// ("- [ ] text" or "- [x] text", leading whitespace allowed) and returns it.
// It is the one definition of "an item": the rendered list, toggling and
// deleting all count items through it, so an index means the same thing to all
// three — brackets elsewhere in the text are not checkboxes.
func ParseACLine(line string) (ACItem, bool) {
	line = strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(line, "- [x] "), strings.HasPrefix(line, "- [X] "):
		return ACItem{Text: line[6:], Checked: true}, true
	case strings.HasPrefix(line, "- [ ] "):
		return ACItem{Text: line[6:], Checked: false}, true
	}
	return ACItem{}, false
}

// ACItems parses the acceptance_criteria field into a slice of checklist items.
func (t Ticket) ACItems() []ACItem {
	var items []ACItem
	for _, line := range strings.Split(t.AcceptanceCriteria, "\n") {
		if item, ok := ParseACLine(line); ok {
			items = append(items, item)
		}
	}
	return items
}

func (p Priority) String() string { return string(p) }

// Valid reports whether p is one of the known priorities. The column is TEXT
// with no CHECK constraint, so this is the only guard against arbitrary values
// (which would sort last under priorityOrder and render with no badge).
func (p Priority) Valid() bool {
	switch p {
	case PriorityNone, PriorityLow, PriorityMedium, PriorityHigh, PriorityCritical:
		return true
	}
	return false
}

// BodyVersion fingerprints a ticket description. The description editor sends
// the version it started from, and a save is refused when the stored body no
// longer matches it: someone else saved in between. It must stay byte-identical
// to bodyVersionSQL in the store, which computes the same value in Postgres.
func BodyVersion(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:8])
}
