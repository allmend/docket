package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/allmend/docket/internal/metrics"
	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// CreateGlobalTicket handles the "New Ticket" modal form submission.
// The workspace chip pre-selects the current workspace; the ticket lands in its backlog.
func (h *Handler) CreateGlobalTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())

	if !parseForm(w, r) {
		return
	}

	teamID, err := uuid.Parse(r.FormValue("team_id"))
	if err != nil {
		http.Error(w, "invalid team ID", http.StatusBadRequest)
		return
	}

	title := r.FormValue("title")
	if title == "" {
		http.Error(w, "title is required", http.StatusBadRequest)
		return
	}

	priority := model.Priority(r.FormValue("priority"))
	if priority == "" {
		priority = model.PriorityNone
	}

	board, err := h.boards.GetBoardByTeam(r.Context(), orgID, teamID)
	if err != nil {
		http.Error(w, "team has no board", http.StatusBadRequest)
		return
	}

	cols, err := h.boards.ListColumns(r.Context(), orgID, board.ID)
	if err != nil || len(cols) == 0 {
		http.Error(w, "board has no columns", http.StatusBadRequest)
		return
	}

	ticket, err := h.tickets.CreateTicketInTeam(r.Context(), orgID, board.ID, cols[0].ID, userID, teamID, title, r.FormValue("body"), priority)
	if err != nil {
		serviceError(w, err, "failed to create ticket")
		return
	}

	for _, raw := range r.Form["assignee_id"] {
		uid, err := uuid.Parse(raw)
		if err != nil {
			continue
		}
		_ = h.tickets.AddAssignee(r.Context(), orgID, ticket.ID, uid, userID)
	}
	for _, raw := range r.Form["track_id"] {
		uid, err := uuid.Parse(raw)
		if err != nil {
			continue
		}
		_ = h.boards.AddTagToTicket(r.Context(), orgID, ticket.ID, uid)
	}
	if raw := r.FormValue("story_points"); raw != "" {
		if pts, err := strconv.ParseFloat(raw, 64); err == nil {
			// The first estimate, not a re-estimate, even when filed straight
			// into the active sprint.
			_, _ = h.tickets.UpdatePoints(r.Context(), orgID, ticket.ID, userID, &pts, true)
		}
	}

	// No redirect: the modal stays on the page the user was on. It closes (or
	// resets, with "Add another") and ticketCreated drives a toast linking to
	// the new ticket.
	trigger, _ := json.Marshal(map[string]any{"ticketCreated": map[string]string{"ref": ticket.DisplayID()}})
	w.Header().Set("HX-Trigger", string(trigger))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) CreateTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	boardID, ok := pathUUID(w, r, "boardID")
	if !ok {
		return
	}

	if !parseForm(w, r) {
		return
	}

	columnID, err := uuid.Parse(r.FormValue("column_id"))
	if err != nil {
		http.Error(w, "invalid column ID", http.StatusBadRequest)
		return
	}

	title := r.FormValue("title")
	if title == "" {
		http.Error(w, "title is required", http.StatusBadRequest)
		return
	}

	priority := model.Priority(r.FormValue("priority"))
	if priority == "" {
		priority = model.PriorityNone
	}

	ticket, err := h.tickets.CreateTicket(r.Context(), orgID, boardID, columnID, userID, title, r.FormValue("body"), priority)
	if err != nil {
		serviceError(w, err, "failed to create ticket")
		return
	}

	columns, _ := h.boards.ListColumns(r.Context(), orgID, boardID)
	w.Header().Set("HX-Trigger", `{"open-modal":{"id":"ticket-detail"}}`)
	h.render(w, "ticket-detail.html", map[string]any{
		"Ticket":    ticket,
		"Activity":  []model.ActivityItem{},
		"Assignees": []model.User{},
		"Columns":   columns,
		"Tags":      []model.Tag{},
		"BoardTags": []model.Tag{},
		// A ticket this new has no links and is never in a started sprint, but
		// the keys must still be present — the drawer template reads them.
		"Links":            []model.TicketLink{},
		"SprintActive":     false,
		"ActivityDeferred": false,
		"CurrentUser":      h.auth.GetCurrentUser(r.Context()),
		"AgentFields":      map[string]bool{},
	})
}

// CreateBacklogTicket creates a ticket directly into the backlog (scrum boards).
// It lands in the first column with sprint_id NULL, then redirects to the backlog page.
func (h *Handler) CreateBacklogTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	boardID, ok := pathUUID(w, r, "boardID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	title := r.FormValue("title")
	if title == "" {
		http.Error(w, "title is required", http.StatusBadRequest)
		return
	}
	priority := model.Priority(r.FormValue("priority"))
	if priority == "" {
		priority = model.PriorityNone
	}

	// Resolve first column for this board.
	cols, err := h.boards.ListColumns(r.Context(), orgID, boardID)
	if err != nil || len(cols) == 0 {
		http.Error(w, "board has no columns", http.StatusBadRequest)
		return
	}

	ticket, err := h.tickets.CreateTicket(r.Context(), orgID, boardID, cols[0].ID, userID, title, r.FormValue("body"), priority)
	if err != nil {
		http.Error(w, "failed to create ticket", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"open-modal":{"id":"ticket-detail"}}`)
	h.render(w, "ticket-detail.html", map[string]any{
		"Ticket":    ticket,
		"Activity":  []model.ActivityItem{},
		"Assignees": []model.User{},
		"Columns":   cols,
		"Tags":      []model.Tag{},
		"BoardTags": []model.Tag{},
		// A ticket this new has no links and is never in a started sprint, but
		// the keys must still be present — the drawer template reads them.
		"Links":            []model.TicketLink{},
		"SprintActive":     false,
		"ActivityDeferred": false,
		"CurrentUser":      h.auth.GetCurrentUser(r.Context()),
		"AgentFields":      map[string]bool{},
	})
}

// TicketQuickView renders the lightweight modal partial (triggered by card click on the board).
func (h *Handler) TicketQuickView(w http.ResponseWriter, r *http.Request) {
	ticket, orgID, ok := h.ticketFromPath(w, r)
	if !ok {
		return
	}

	// The drawer paints without its activity, which grows with the ticket's
	// age; #ticket-activity then fetches this URL with ?with=activity on load.
	deferActivity := r.URL.Query().Get("with") != "activity"
	activity := []model.ActivityItem{}
	if !deferActivity {
		comments, history, runs := h.loadTicketThread(r.Context(), orgID, ticket.ID)
		h.stampCommentsEditable(r, comments)
		activity = model.MergeActivityWithRuns(history, comments, runs)
	}
	assignees, _ := h.tickets.ListAssignees(r.Context(), orgID, ticket.ID)
	columns, _ := h.boards.ListColumns(r.Context(), orgID, ticket.BoardID)
	links, _ := h.links.ListLinks(r.Context(), orgID, ticket.ID)
	tags, _ := h.boards.ListTicketTags(r.Context(), orgID, ticket.ID)
	allBoardTags, _ := h.boards.ListBoardTags(r.Context(), orgID, ticket.BoardID)
	boardTags := filterUnusedTags(allBoardTags, tags)
	dodItems, _ := h.boards.ListDodItems(r.Context(), orgID, ticket.BoardID)
	sprintActive := false
	if ticket.SprintID != nil {
		if sp, err := h.boards.GetSprint(r.Context(), orgID, *ticket.SprintID); err == nil {
			sprintActive = sp.Status.IsActive()
		}
	}

	var historyForFields []model.HistoryEntry
	if !deferActivity {
		historyForFields, _ = h.comments.ListHistory(r.Context(), orgID, ticket.ID)
	} else {
		historyForFields, _ = h.comments.ListHistory(r.Context(), orgID, ticket.ID)
	}
	h.render(w, "ticket-detail.html", map[string]any{
		"Ticket":           ticket,
		"Activity":         activity,
		"ActivityDeferred": deferActivity,
		"Assignees":        assignees,
		"Columns":          columns,
		"Links":            links,
		"Tags":             tags,
		"BoardTags":        boardTags,
		"DodItems":         dodItems,
		"SprintActive":     sprintActive,
		"CurrentUser":      h.auth.GetCurrentUser(r.Context()),
		"AgentFields":      agentFieldsFromHistory(historyForFields),
	})
}

// loadTicketThread loads comments (with linked runs stamped), history, and all runs.
func (h *Handler) loadTicketThread(ctx context.Context, orgID, ticketID uuid.UUID) ([]model.Comment, []model.HistoryEntry, []model.AgentRun) {
	comments, _ := h.comments.ListComments(ctx, orgID, ticketID)
	history, _ := h.comments.ListHistory(ctx, orgID, ticketID)
	runs, _ := h.comments.ListAgentRuns(ctx, orgID, ticketID)
	service.AttachRunsToComments(comments, runs)
	return comments, history, runs
}

// agentFieldsFromHistory returns a map of field → true when the latest change
// on that field was made by an agent (for orange outlines on ticket detail).
func agentFieldsFromHistory(history []model.HistoryEntry) map[string]bool {
	out := map[string]bool{}
	for _, h := range history {
		// Walk oldest→newest so the last write wins.
		out[h.Field] = h.ActorIsAgent
	}
	return out
}

// TicketPage renders the full permalink page for a ticket, resolved by KEY-N ref.
// URL: /tickets/BE-42
func (h *Handler) TicketPage(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ref := chi.URLParam(r, "ref")

	ticket, err := h.resolveTicketRef(r, orgID, ref)
	if err != nil {
		// Only a malformed ref is the caller's fault; an unknown one is a 404,
		// and any other failure is ours — never echo a database error.
		switch {
		case isNotFound(err):
			http.Error(w, "ticket not found", http.StatusNotFound)
		case errors.Is(err, errBadTicketRef):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, "failed to load ticket", http.StatusInternalServerError)
		}
		return
	}

	// Load board so we can render the breadcrumb.
	board, _ := h.boards.GetBoard(r.Context(), orgID, ticket.BoardID)
	var team *model.Team
	if board != nil && board.TeamID != nil {
		team, _ = h.teams.GetTeam(r.Context(), orgID, *board.TeamID)
	}

	comments, history, runs := h.loadTicketThread(r.Context(), orgID, ticket.ID)
	h.stampCommentsEditable(r, comments)
	assignees, _ := h.tickets.ListAssignees(r.Context(), orgID, ticket.ID)
	columns, _ := h.boards.ListColumns(r.Context(), orgID, ticket.BoardID)
	links, _ := h.links.ListLinks(r.Context(), orgID, ticket.ID)
	tags, _ := h.boards.ListTicketTags(r.Context(), orgID, ticket.ID)
	allBoardTags, _ := h.boards.ListBoardTags(r.Context(), orgID, ticket.BoardID)
	boardTags := filterUnusedTags(allBoardTags, tags)
	dodItems, _ := h.boards.ListDodItems(r.Context(), orgID, ticket.BoardID)
	sprintActive := false
	if ticket.SprintID != nil {
		if sp, err := h.boards.GetSprint(r.Context(), orgID, *ticket.SprintID); err == nil {
			sprintActive = sp.Status.IsActive()
		}
	}

	h.render(w, "ticket-page.html", h.pageData(r, map[string]any{
		"Ticket":       ticket,
		"Board":        board,
		"Team":         team,
		"Activity":     model.MergeActivityWithRuns(history, comments, runs),
		"Assignees":    assignees,
		"Columns":      columns,
		"Links":        links,
		"Tags":         tags,
		"BoardTags":    boardTags,
		"DodItems":     dodItems,
		"SprintActive": sprintActive,
		"AgentFields":  agentFieldsFromHistory(history),
	}))
}

// TicketRefineView renders the refinement detail pane for a single ticket.
// Used by the backlog refinement side-by-side view (right pane).
func (h *Handler) TicketRefineView(w http.ResponseWriter, r *http.Request) {
	ticket, orgID, ok := h.ticketFromPath(w, r)
	if !ok {
		return
	}

	tags, _ := h.boards.ListTicketTags(r.Context(), orgID, ticket.ID)
	allBoardTags, _ := h.boards.ListBoardTags(r.Context(), orgID, ticket.BoardID)
	boardTags := filterUnusedTags(allBoardTags, tags)
	links, _ := h.links.ListLinks(r.Context(), orgID, ticket.ID)

	h.render(w, "ticket-refine.html", map[string]any{
		"Ticket":    ticket,
		"Tags":      tags,
		"BoardTags": boardTags,
		"Links":     links,
	})
}

// TicketBodyView renders the read-only ticket body fragment (used by cancel in edit form).
func (h *Handler) TicketBodyView(w http.ResponseWriter, r *http.Request) {
	ticket, orgID, ok := h.ticketFromPath(w, r)
	if !ok {
		return
	}

	board, _ := h.boards.GetBoard(r.Context(), orgID, ticket.BoardID)
	var team *model.Team
	if board != nil && board.TeamID != nil {
		team, _ = h.teams.GetTeam(r.Context(), orgID, *board.TeamID)
	}

	h.render(w, "ticket-body.html", map[string]any{
		"Ticket": ticket,
		"Board":  board,
		"Team":   team,
	})
}

// TicketEditForm returns the inline edit form fragment (HTMX swap into the page).
func (h *Handler) TicketEditForm(w http.ResponseWriter, r *http.Request) {
	ticket, _, ok := h.ticketFromPath(w, r)
	if !ok {
		return
	}

	h.render(w, "ticket-edit-form.html", ticket)
}

// SimilarTickets lists open tickets resembling the title being typed in the
// New Ticket dialog, as a hint that the ticket may already exist.
func (h *Handler) SimilarTickets(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	tickets, err := h.tickets.SimilarOpen(r.Context(), orgID, r.URL.Query().Get("title"))
	if err != nil {
		slog.Error("similar tickets", "err", err, "org_id", orgID)
		tickets = nil // a hint, not worth an error in the dialog
	}
	h.render(w, "ticket-similar.html", map[string]any{"Tickets": tickets})
}

// TicketBodyEditForm returns the description-only edit form fragment.
func (h *Handler) TicketBodyEditForm(w http.ResponseWriter, r *http.Request) {
	ticket, _, ok := h.ticketFromPath(w, r)
	if !ok {
		return
	}
	h.render(w, "ticket-body-edit-form.html", ticket)
}

// TicketBodySectionView renders the read-only description fragment (cancel path).
func (h *Handler) TicketBodySectionView(w http.ResponseWriter, r *http.Request) {
	ticket, _, ok := h.ticketFromPath(w, r)
	if !ok {
		return
	}
	h.render(w, "ticket-body-section.html", ticket)
}

func (h *Handler) UpdateTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}

	if !parseForm(w, r) {
		return
	}

	var assigneeID *uuid.UUID
	if raw := r.FormValue("assignee_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err == nil {
			assigneeID = &id
		}
	}

	userID := service.UserIDFromContext(r.Context())
	ticket, err := h.tickets.UpdateTicket(
		r.Context(), orgID, ticketID, userID,
		r.FormValue("title"), r.FormValue("body"),
		model.Priority(r.FormValue("priority")),
		assigneeID,
	)
	if err != nil {
		serviceError(w, err, "failed to update ticket")
		return
	}

	board, _ := h.boards.GetBoard(r.Context(), orgID, ticket.BoardID)
	var team *model.Team
	if board != nil && board.TeamID != nil {
		team, _ = h.teams.GetTeam(r.Context(), orgID, *board.TeamID)
	}

	// From the ticket page edit form: re-render the body section.
	h.render(w, "ticket-body.html", map[string]any{
		"Ticket": ticket,
		"Board":  board,
		"Team":   team,
	})
}

func (h *Handler) CloseTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	if _, err := h.tickets.CloseTicket(r.Context(), orgID, ticketID, userID, r.FormValue("reason"), r.FormValue("reason_note")); err != nil {
		serviceError(w, err, "failed to close ticket")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ReopenTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if _, err := h.tickets.ReopenTicket(r.Context(), orgID, ticketID, userID); err != nil {
		serviceError(w, err, "failed to reopen ticket")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) DeleteTicket(w http.ResponseWriter, r *http.Request) {
	ticket, orgID, ok := h.ticketFromPath(w, r)
	if !ok {
		return
	}

	if err := h.tickets.DeleteTicket(r.Context(), orgID, ticket.ID); err != nil {
		http.Error(w, "failed to delete ticket", http.StatusInternalServerError)
		return
	}

	// Back to the workspace board. This used to redirect to /boards/{id}, a
	// route with no GET handler, so every delete from the permalink page ended
	// on an error page.
	w.Header().Set("HX-Redirect", h.workspacePageURL(r, orgID, ticket.BoardID, "board"))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) MoveTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}

	if !parseForm(w, r) {
		return
	}

	columnID, err := uuid.Parse(r.FormValue("column_id"))
	if err != nil {
		http.Error(w, "invalid column ID", http.StatusBadRequest)
		return
	}

	prevPos, _ := strconv.ParseFloat(r.FormValue("prev_pos"), 64)
	nextPos, _ := strconv.ParseFloat(r.FormValue("next_pos"), 64)
	nextID, _ := uuid.Parse(r.FormValue("next_id")) // optional; Nil when absent

	newPos, err := h.tickets.MoveTicket(r.Context(), orgID, ticketID, columnID, service.UserIDFromContext(r.Context()), prevPos, nextPos, nextID)
	if err != nil {
		serviceError(w, err, "failed to move ticket")
		return
	}

	w.Header().Set("X-New-Position", strconv.FormatFloat(newPos, 'f', -1, 64))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) UpdateTicketPriority(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	ticket, err := h.tickets.UpdatePriority(r.Context(), orgID, ticketID, userID, model.Priority(r.FormValue("priority")))
	if err != nil {
		serviceError(w, err, "failed to update priority")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-priority-select.html", ticket)
}

func (h *Handler) UpdateTicketPoints(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	var points *float64
	if v := r.FormValue("story_points"); v != "" {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n < 0 {
			http.Error(w, "invalid story points", http.StatusBadRequest)
			return
		}
		points = &n
	}
	override := r.FormValue("override") == "true"
	if _, err := h.tickets.UpdatePoints(r.Context(), orgID, ticketID, userID, points, override); err != nil {
		serviceError(w, err, "failed to update story points")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) SearchTicketAssignees(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	q := r.URL.Query().Get("q")
	users, _ := h.tickets.SearchUsers(r.Context(), orgID, q)
	current, _ := h.tickets.ListAssignees(r.Context(), orgID, ticketID)
	currentSet := make(map[uuid.UUID]bool, len(current))
	for _, u := range current {
		currentSet[u.ID] = true
	}
	var filtered []model.User
	for _, u := range users {
		if !currentSet[u.ID] {
			filtered = append(filtered, u)
		}
	}
	h.render(w, "ticket-assignee-results.html", map[string]any{
		"TicketID": ticketID,
		"Users":    filtered,
	})
}

func (h *Handler) AddTicketAssignee(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	userID, err := uuid.Parse(r.FormValue("user_id"))
	if err != nil {
		http.Error(w, "invalid user ID", http.StatusBadRequest)
		return
	}
	if err := h.tickets.AddAssignee(r.Context(), orgID, ticketID, userID, actorID); err != nil {
		serviceError(w, err, "failed to add assignee")
		return
	}
	ticket, _ := h.tickets.GetTicket(r.Context(), orgID, ticketID)
	assignees, _ := h.tickets.ListAssignees(r.Context(), orgID, ticketID)
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-assignees.html", map[string]any{
		"Ticket":      ticket,
		"Assignees":   assignees,
		"CurrentUser": h.auth.GetCurrentUser(r.Context()),
	})
}

func (h *Handler) RemoveTicketAssignee(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	userID, ok := pathUUID(w, r, "userID")
	if !ok {
		return
	}
	if err := h.tickets.RemoveAssignee(r.Context(), orgID, ticketID, userID, actorID); err != nil {
		serviceError(w, err, "failed to remove assignee")
		return
	}
	ticket, _ := h.tickets.GetTicket(r.Context(), orgID, ticketID)
	assignees, _ := h.tickets.ListAssignees(r.Context(), orgID, ticketID)
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-assignees.html", map[string]any{
		"Ticket":      ticket,
		"Assignees":   assignees,
		"CurrentUser": h.auth.GetCurrentUser(r.Context()),
	})
}

func (h *Handler) MyIssues(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())

	tickets, err := h.tickets.ListMyTickets(r.Context(), orgID, userID)
	if err != nil {
		http.Error(w, "failed to load issues", http.StatusInternalServerError)
		return
	}

	// Build column name lookup across all boards the tickets belong to.
	colNames := make(map[uuid.UUID]string)
	boardsSeen := make(map[uuid.UUID]bool)
	for _, t := range tickets {
		if !boardsSeen[t.BoardID] {
			boardsSeen[t.BoardID] = true
			if cols, err := h.boards.ListColumns(r.Context(), orgID, t.BoardID); err == nil {
				for _, c := range cols {
					colNames[c.ID] = c.Name
				}
			}
		}
	}

	// Group by column name (= status).
	type issueGroup struct {
		Name    string
		Tickets []model.Ticket
	}
	seen := make(map[uuid.UUID]int) // columnID → index in groups
	var groups []issueGroup
	for _, t := range tickets {
		name := colNames[t.ColumnID]
		if name == "" {
			name = "No status"
		}
		if idx, ok := seen[t.ColumnID]; ok {
			groups[idx].Tickets = append(groups[idx].Tickets, t)
		} else {
			seen[t.ColumnID] = len(groups)
			groups = append(groups, issueGroup{Name: name, Tickets: []model.Ticket{t}})
		}
	}

	totalPts := 0
	for _, t := range tickets {
		if t.StoryPoints != nil {
			totalPts += int(*t.StoryPoints)
		}
	}

	h.render(w, "my-issues.html", h.pageData(r, map[string]any{
		"Groups":      groups,
		"Total":       len(tickets),
		"TotalPoints": totalPts,
	}))
}

func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	query := r.URL.Query().Get("q")

	tickets, err := h.tickets.Search(r.Context(), orgID, query, 8)
	if err != nil {
		slog.Error("search", "err", err, "org_id", orgID)
		http.Error(w, "search failed", http.StatusInternalServerError)
		return
	}

	h.render(w, "search-results.html", map[string]any{
		"Query":   query,
		"Tickets": tickets,
	})
}

func (h *Handler) UpdateTicketColumn(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	columnID, err := uuid.Parse(r.FormValue("column_id"))
	if err != nil {
		http.Error(w, "invalid column ID", http.StatusBadRequest)
		return
	}
	ticket, err := h.tickets.MoveToColumn(r.Context(), orgID, ticketID, columnID, userID)
	if err != nil {
		serviceError(w, err, "failed to move ticket")
		return
	}

	// If this ticket is on a scrum board and has no sprint assigned, auto-assign it
	// to the active or planning sprint so the column change persists on the board view.
	if ticket.SprintID == nil {
		if board, _ := h.boards.GetBoard(r.Context(), orgID, ticket.BoardID); board != nil && board.Mode.IsScrum() {
			_ = h.boards.AutoAssignToSprint(r.Context(), orgID, ticket.ID, ticket.BoardID)
		}
	}

	w.Header().Set("HX-Trigger", "boardUpdated")
	w.WriteHeader(http.StatusNoContent)
}

// SprintPlaceTicket assigns a ticket to a sprint and moves it to a target column.
// Called when dragging a ticket from the virtual backlog column into a sprint column on the board.
func (h *Handler) SprintPlaceTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	sprintID, err := uuid.Parse(r.FormValue("sprint_id"))
	if err != nil {
		http.Error(w, "invalid sprint ID", http.StatusBadRequest)
		return
	}
	columnID, err := uuid.Parse(r.FormValue("column_id"))
	if err != nil {
		http.Error(w, "invalid column ID", http.StatusBadRequest)
		return
	}
	prevPos, _ := strconv.ParseFloat(r.FormValue("prev_pos"), 64)
	nextPos, _ := strconv.ParseFloat(r.FormValue("next_pos"), 64)
	nextID, _ := uuid.Parse(r.FormValue("next_id")) // optional; Nil when absent

	if err := h.boards.AssignTicketToSprint(r.Context(), orgID, ticketID, &sprintID); err != nil {
		serviceError(w, err, "assign to sprint failed")
		return
	}
	newPos, err := h.tickets.MoveTicket(r.Context(), orgID, ticketID, columnID, service.UserIDFromContext(r.Context()), prevPos, nextPos, nextID)
	if err != nil {
		serviceError(w, err, "move failed")
		return
	}
	if r.FormValue("unplanned") == "1" {
		if t, err := h.tickets.GetTicket(r.Context(), orgID, ticketID); err == nil && t.StoryPoints != nil {
			metrics.SprintUnplannedPoints.WithLabelValues(orgID.String(), sprintID.String()).Add(float64(*t.StoryPoints))
		}
	}
	w.Header().Set("X-New-Position", strconv.FormatFloat(newPos, 'f', -1, 64))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) UpdateTicketTitle(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	title := r.FormValue("title")
	if title == "" {
		http.Error(w, "title is required", http.StatusBadRequest)
		return
	}
	ticket, err := h.tickets.UpdateTicketTitle(r.Context(), orgID, ticketID, userID, title)
	if err != nil {
		serviceError(w, err, "failed to update title")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-title-section.html", ticket)
}

func (h *Handler) UpdateTicketBody(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	mine := r.FormValue("body")
	ticket, err := h.tickets.UpdateTicketBody(r.Context(), orgID, ticketID, userID, mine, r.FormValue("base_version"))
	if errors.Is(err, service.ErrEditConflict) {
		// Someone saved in between. Show their version next to the text being
		// saved instead of overwriting it; saving again from there is a
		// deliberate overwrite, since the form now carries their version.
		current, _, ok := h.ticketFromPath(w, r)
		if !ok {
			return
		}
		h.render(w, "ticket-body-conflict.html", map[string]any{"Ticket": current, "Mine": mine})
		return
	}
	if err != nil {
		serviceError(w, err, "failed to update description")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-body-section.html", ticket)
}

func (h *Handler) ToggleACCheckbox(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	var index int
	if _, err := fmt.Sscanf(chi.URLParam(r, "index"), "%d", &index); err != nil {
		http.Error(w, "invalid index", http.StatusBadRequest)
		return
	}
	ticket, err := h.tickets.ToggleACCheckbox(r.Context(), orgID, ticketID, index)
	if err != nil {
		serviceError(w, err, "failed to toggle checkbox")
		return
	}
	h.render(w, "ticket-ac-section.html", ticket)
}

func (h *Handler) UpdateTicketAC(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	ticket, err := h.tickets.UpdateTicketAC(r.Context(), orgID, ticketID, userID, r.FormValue("ac"))
	if err != nil {
		serviceError(w, err, "failed to update acceptance criteria")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-ac-section.html", ticket)
}

func (h *Handler) AddACItem(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	text := r.FormValue("text")
	if text == "" {
		http.Error(w, "text required", http.StatusBadRequest)
		return
	}
	ticket, err := h.tickets.AddACItem(r.Context(), orgID, ticketID, text)
	if err != nil {
		serviceError(w, err, "failed to add item")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-ac-section.html", ticket)
}

func (h *Handler) DeleteACItem(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	var index int
	if _, err := fmt.Sscanf(chi.URLParam(r, "index"), "%d", &index); err != nil {
		http.Error(w, "invalid index", http.StatusBadRequest)
		return
	}
	ticket, err := h.tickets.DeleteACItem(r.Context(), orgID, ticketID, index)
	if err != nil {
		serviceError(w, err, "failed to delete item")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-ac-section.html", ticket)
}

func (h *Handler) SearchTicketsForLink(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	q := r.URL.Query().Get("q")
	tickets, err := h.tickets.SearchTicketsForLink(r.Context(), orgID, ticketID, q)
	if err != nil {
		http.Error(w, "search failed", http.StatusInternalServerError)
		return
	}
	h.render(w, "link-search-results.html", map[string]any{
		"Tickets":  tickets,
		"Query":    q,
		"TicketID": ticketID,
	})
}

// resolveTicketRef resolves either a KEY-N ref (e.g. "BE-42") or a raw UUID.
func (h *Handler) resolveTicketRef(r *http.Request, orgID uuid.UUID, ref string) (*model.Ticket, error) {
	// Try UUID first.
	if id, err := uuid.Parse(ref); err == nil {
		return h.tickets.GetTicket(r.Context(), orgID, id)
	}
	key, n, err := parseRef(ref)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errBadTicketRef, err)
	}
	return h.tickets.GetByRef(r.Context(), orgID, key, n)
}

// errBadTicketRef marks a ref that is neither a UUID nor KEY-N.
var errBadTicketRef = errors.New("bad ticket ref")
