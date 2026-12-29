package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/allmend/docket/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// V1Routes mounts the versioned public JSON API under /api/v1.
//
// URL conventions:
//   - Teams identified by key:         /api/v1/teams/{key}
//   - Tickets identified by KEY-N ref: /api/v1/tickets/{ref}  (e.g. ENG-42)
//
// All mutations accept JSON bodies. All responses are JSON.
func (h *Handler) V1Routes(r chi.Router) {
	a := routes{r: r, api: true}

	// Reads need at least an api:read token (JWT sessions always pass).
	a.get(model.TierRead, "/teams", h.v1ListTeams)
	a.get(model.TierRead, "/teams/{key}", h.v1GetTeam)
	a.get(model.TierRead, "/teams/{key}/tickets", h.v1ListTickets)
	a.get(model.TierRead, "/tickets/{ref}", h.v1GetTicket)
	a.get(model.TierRead, "/teams/{key}/epics", h.v1ListEpics)
	a.get(model.TierRead, "/epics/{ref}", h.v1GetEpic)

	// Writes need api:write — a read-only or metrics-only token must not be
	// able to create, update, or delete anything.
	a.post(model.TierWrite, "/teams", h.v1CreateTeam)
	a.put(model.TierWrite, "/teams/{key}", h.v1UpdateTeam)
	a.delete(model.TierWrite, "/teams/{key}", h.v1DeleteTeam)
	a.post(model.TierWrite, "/teams/{key}/tickets", h.v1CreateTicket)
	a.put(model.TierWrite, "/tickets/{ref}", h.v1UpdateTicket)
	a.delete(model.TierWrite, "/tickets/{ref}", h.v1DeleteTicket)
	a.post(model.TierWrite, "/teams/{key}/epics", h.v1CreateEpic)
	a.put(model.TierWrite, "/epics/{ref}", h.v1UpdateEpic)
	a.delete(model.TierWrite, "/epics/{ref}", h.v1DeleteEpic)

	// Business metrics — Prometheus text format, scoped to the caller's org.
	// The lowest scope (metrics:read) suffices.
	a.get(model.TierMetrics, "/metrics", h.v1Metrics)
}

// v1Metrics returns business metrics in Prometheus text format scoped to the
// caller's org. Safe to scrape with a per-org API token — no cross-tenant data.
func (h *Handler) v1Metrics(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ctx := r.Context()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")

	type labelledGauge struct {
		name   string
		help   string
		labels []string
		value  float64
	}
	var series []labelledGauge

	if rows, err := h.metrics.TicketCounts(ctx, orgID); err == nil {
		for _, r := range rows {
			series = append(series, labelledGauge{
				name:   "docket_tickets_total",
				help:   "Current open ticket count per org/team/column/priority.",
				labels: []string{"org", r.OrgSlug, "team", r.TeamKey, "column", r.Column, "priority", r.Priority},
				value:  float64(r.Count),
			})
		}
	}

	if rows, err := h.metrics.BacklogSize(ctx, orgID); err == nil {
		for _, r := range rows {
			series = append(series, labelledGauge{
				name:   "docket_backlog_size",
				help:   "Open tickets with no sprint assigned per org/team.",
				labels: []string{"org", r.OrgSlug, "team", r.TeamKey},
				value:  float64(r.Count),
			})
		}
	}

	if rows, err := h.metrics.BlockedCount(ctx, orgID); err == nil {
		for _, r := range rows {
			series = append(series, labelledGauge{
				name:   "docket_tickets_blocked_total",
				help:   "Open tickets with the blocked flag set per org/team.",
				labels: []string{"org", r.OrgSlug, "team", r.TeamKey},
				value:  float64(r.Count),
			})
		}
	}

	if rows, err := h.metrics.SprintStats(ctx, orgID); err == nil {
		for _, r := range rows {
			sl := []string{"org", r.OrgSlug, "team", r.TeamKey, "sprint", r.SprintName}
			series = append(series,
				labelledGauge{"docket_sprint_committed_tickets", "Tickets committed at sprint start.", sl, float64(r.CommittedTickets)},
				labelledGauge{"docket_sprint_completed_tickets", "Tickets completed (Done column) in the sprint.", sl, float64(r.CompletedTickets)},
				labelledGauge{"docket_sprint_committed_points", "Story points committed at sprint start.", sl, r.CommittedPoints},
				labelledGauge{"docket_sprint_completed_points", "Story points in Done columns for the sprint.", sl, r.CompletedPoints},
				labelledGauge{"docket_sprint_remaining_points", "Committed points not yet in a Done column.", sl, r.CommittedPoints - r.CompletedPoints},
			)
			// Only emitted when the sprint has dates. A burndown's ideal line is
			// committed * (end - now) / (end - start), which needs the real
			// timebox — deriving it from the dashboard's time range would draw a
			// line that has nothing to do with the sprint.
			if r.StartUnix != nil && r.EndUnix != nil {
				series = append(series,
					labelledGauge{"docket_sprint_start_timestamp_seconds", "Sprint start as a unix timestamp.", sl, *r.StartUnix},
					labelledGauge{"docket_sprint_end_timestamp_seconds", "Sprint end as a unix timestamp, exclusive.", sl, *r.EndUnix},
				)
			}
		}
	}

	// Write Prometheus text format. Emit one # HELP / # TYPE per unique metric name.
	seen := make(map[string]bool)
	for _, s := range series {
		if !seen[s.name] {
			fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n", s.name, s.help, s.name)
			seen[s.name] = true
		}
		fmt.Fprintf(w, "%s{", s.name)
		for i := 0; i < len(s.labels)-1; i += 2 {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `%s="%s"`, s.labels[i], promEscape(s.labels[i+1]))
		}
		fmt.Fprintf(w, "} %g\n", s.value)
	}
}

// promEscape escapes label values for Prometheus text format.
func promEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

// --- helpers ---

const priorityError = `invalid priority: expected one of "" (none), low, medium, high, critical`

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// apiServiceError is serviceError for the JSON API: known sentinels get their
// status, anything else a generic 500 carrying only the fallback message.
func apiServiceError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, service.ErrTicketClosed):
		apiError(w, http.StatusConflict, "ticket is closed")
	case errors.Is(err, service.ErrEditConflict):
		apiError(w, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrForbidden):
		apiError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, service.ErrInvalidInput):
		apiError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrDuplicate):
		apiError(w, http.StatusConflict, "already exists")
	case isNotFound(err):
		apiError(w, http.StatusNotFound, "not found")
	default:
		apiError(w, http.StatusInternalServerError, fallback)
	}
}

// parseRef splits "ENG-42" into ("ENG", 42). Returns an error on bad format.
func parseRef(ref string) (key string, number int, err error) {
	i := strings.LastIndex(ref, "-")
	if i <= 0 || i == len(ref)-1 {
		return "", 0, fmt.Errorf("invalid ticket ref %q: expected KEY-N", ref)
	}
	n, err := strconv.Atoi(ref[i+1:])
	if err != nil || n <= 0 {
		return "", 0, fmt.Errorf("invalid ticket ref %q: number must be a positive integer", ref)
	}
	return strings.ToUpper(ref[:i]), n, nil
}

func isNotFound(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

// --- team handlers ---

func (h *Handler) v1ListTeams(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	teams, err := h.teams.ListTeams(r.Context(), orgID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to list teams")
		return
	}
	if teams == nil {
		teams = []model.Team{} // JSON [] rather than null for an empty org
	}
	writeJSON(w, http.StatusOK, teams)
}

func (h *Handler) v1CreateTeam(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())

	var body struct {
		Name        string `json:"name"`
		Key         string `json:"key"`
		Description string `json:"description"`
		Mode        string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Name == "" || body.Key == "" {
		apiError(w, http.StatusBadRequest, "name and key are required")
		return
	}

	mode := model.BoardMode(body.Mode)
	if mode != model.BoardModeKanban && mode != model.BoardModeScrum && mode != model.BoardModeBlank {
		mode = model.BoardModeKanban
	}

	team, _, err := h.teams.CreateTeam(r.Context(), orgID, userID, body.Name, body.Key, body.Description, mode)
	if err != nil {
		apiServiceError(w, err, "failed to create team")
		return
	}
	writeJSON(w, http.StatusCreated, team)
}

func (h *Handler) v1GetTeam(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	key := strings.ToUpper(chi.URLParam(r, "key"))

	team, err := h.teams.GetTeamByKey(r.Context(), orgID, key)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("team %q not found", key))
			return
		}
		apiError(w, http.StatusInternalServerError, "failed to get team")
		return
	}
	writeJSON(w, http.StatusOK, team)
}

func (h *Handler) v1UpdateTeam(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	key := strings.ToUpper(chi.URLParam(r, "key"))

	team, err := h.teams.GetTeamByKey(r.Context(), orgID, key)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("team %q not found", key))
			return
		}
		apiError(w, http.StatusInternalServerError, "failed to get team")
		return
	}

	// Pointers tell an omitted field (keep) from an explicit "" (clear).
	var body struct {
		Name        string  `json:"name"`
		Description *string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Name == "" {
		body.Name = team.Name
	}
	description := team.Description
	if body.Description != nil {
		description = *body.Description
	}

	updated, err := h.teams.UpdateTeam(r.Context(), orgID, team.ID, body.Name, description)
	if err != nil {
		apiServiceError(w, err, "failed to update team")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) v1DeleteTeam(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	key := strings.ToUpper(chi.URLParam(r, "key"))

	team, err := h.teams.GetTeamByKey(r.Context(), orgID, key)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("team %q not found", key))
			return
		}
		apiError(w, http.StatusInternalServerError, "failed to get team")
		return
	}

	if err := h.teams.DeleteTeam(r.Context(), orgID, team.ID); err != nil {
		apiError(w, http.StatusInternalServerError, "failed to delete team")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- ticket handlers ---

func (h *Handler) v1ListTickets(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	key := strings.ToUpper(chi.URLParam(r, "key"))

	team, err := h.teams.GetTeamByKey(r.Context(), orgID, key)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("team %q not found", key))
			return
		}
		apiError(w, http.StatusInternalServerError, "failed to get team")
		return
	}

	tickets, err := h.tickets.ListByTeam(r.Context(), orgID, team.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to list tickets")
		return
	}
	if tickets == nil {
		tickets = []model.Ticket{} // JSON [] rather than null for an empty team
	}
	writeJSON(w, http.StatusOK, tickets)
}

func (h *Handler) v1CreateTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	key := strings.ToUpper(chi.URLParam(r, "key"))

	team, err := h.teams.GetTeamByKey(r.Context(), orgID, key)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("team %q not found", key))
			return
		}
		apiError(w, http.StatusInternalServerError, "failed to get team")
		return
	}

	var body struct {
		BoardID  string  `json:"board_id"`
		ColumnID string  `json:"column_id"`
		Title    string  `json:"title"`
		Body     string  `json:"body"`
		Priority *string `json:"priority"`
		Epic     string  `json:"epic"` // ref of the epic it is part of, e.g. "ENG-7"
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Title == "" || body.BoardID == "" || body.ColumnID == "" {
		apiError(w, http.StatusBadRequest, "title, board_id, and column_id are required")
		return
	}

	boardID, err := uuid.Parse(body.BoardID)
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid board_id")
		return
	}
	columnID, err := uuid.Parse(body.ColumnID)
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid column_id")
		return
	}

	// An omitted priority defaults to medium; an explicit "" means none.
	priority := model.PriorityMedium
	if body.Priority != nil {
		priority = model.Priority(*body.Priority)
	}
	if !priority.Valid() {
		apiError(w, http.StatusBadRequest, priorityError)
		return
	}

	// board_id must be the team's own board, otherwise the ticket would be
	// numbered under one team and displayed on another's board.
	board, err := h.boards.GetBoard(r.Context(), orgID, boardID)
	if err != nil || board.TeamID == nil || *board.TeamID != team.ID {
		apiError(w, http.StatusBadRequest, "board_id does not belong to this team")
		return
	}

	epicID, ok := h.v1EpicID(w, r, orgID, body.Epic, nil)
	if !ok {
		return
	}

	ticket, err := h.tickets.CreateTicketInTeam(r.Context(), orgID, boardID, columnID, userID, team.ID, body.Title, body.Body, priority)
	if isNotFound(err) {
		// The insert is guarded on the column belonging to the board and org.
		apiError(w, http.StatusBadRequest, "column_id does not belong to this board")
		return
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to create ticket")
		return
	}
	if epicID != nil {
		if err := h.tickets.SetEpic(r.Context(), orgID, ticket.ID, epicID, userID); err != nil {
			apiServiceError(w, err, "failed to set epic")
			return
		}
		if ticket, err = h.tickets.GetTicket(r.Context(), orgID, ticket.ID); err != nil {
			apiError(w, http.StatusInternalServerError, "failed to get ticket")
			return
		}
	}
	writeJSON(w, http.StatusCreated, ticket)
}

func (h *Handler) v1GetTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	key, number, err := parseRef(chi.URLParam(r, "ref"))
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}

	ticket, err := h.tickets.GetByRefWithTags(r.Context(), orgID, key, number)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("%s-%d not found", key, number))
			return
		}
		apiError(w, http.StatusInternalServerError, "failed to get ticket")
		return
	}
	writeJSON(w, http.StatusOK, ticket)
}

func (h *Handler) v1UpdateTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	key, number, err := parseRef(chi.URLParam(r, "ref"))
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}

	ticket, err := h.tickets.GetByRef(r.Context(), orgID, key, number)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("%s-%d not found", key, number))
			return
		}
		apiError(w, http.StatusInternalServerError, "failed to get ticket")
		return
	}

	var body struct {
		Title      string  `json:"title"`
		Body       *string `json:"body"`
		Priority   *string `json:"priority"`
		AssigneeID *string `json:"assignee_id"`
		Epic       *string `json:"epic"` // epic ref; "" takes the ticket out of its epic
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	if body.Title == "" {
		body.Title = ticket.Title
	}
	// Omitted fields keep their value; an explicit "" clears body or priority.
	text := ticket.Body
	if body.Body != nil {
		text = *body.Body
	}
	priority := ticket.Priority
	if body.Priority != nil {
		priority = model.Priority(*body.Priority)
	}
	if !priority.Valid() {
		apiError(w, http.StatusBadRequest, priorityError)
		return
	}

	var assigneeID *uuid.UUID
	if body.AssigneeID != nil {
		id, err := uuid.Parse(*body.AssigneeID)
		if err != nil {
			apiError(w, http.StatusBadRequest, "invalid assignee_id")
			return
		}
		assigneeID = &id
	}

	actorID := service.UserIDFromContext(r.Context())
	// Checked before anything is written: a refused request changes nothing.
	setEpic := body.Epic != nil
	var epicID *uuid.UUID
	if setEpic {
		if ticket.IsEpic() {
			if *body.Epic != "" {
				apiError(w, http.StatusBadRequest, "an epic can't be part of another epic")
				return
			}
			setEpic = false
		}
		var ok bool
		if epicID, ok = h.v1EpicID(w, r, orgID, *body.Epic, ticket.EpicID); !ok {
			return
		}
	}
	updated, err := h.tickets.UpdateTicket(r.Context(), orgID, ticket.ID, actorID, body.Title, text, priority, assigneeID)
	if err != nil {
		apiServiceError(w, err, "failed to update ticket")
		return
	}
	if setEpic {
		if err := h.tickets.SetEpic(r.Context(), orgID, ticket.ID, epicID, actorID); err != nil {
			apiServiceError(w, err, "failed to set epic")
			return
		}
		if updated, err = h.tickets.GetTicket(r.Context(), orgID, ticket.ID); err != nil {
			apiError(w, http.StatusInternalServerError, "failed to get ticket")
			return
		}
	}
	// Match the GET shape; tags must not vanish just because this was a PUT.
	if err := h.tickets.LoadTags(r.Context(), orgID, updated); err != nil {
		apiError(w, http.StatusInternalServerError, "failed to load ticket tags")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) v1DeleteTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	key, number, err := parseRef(chi.URLParam(r, "ref"))
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}

	ticket, err := h.tickets.GetByRef(r.Context(), orgID, key, number)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("%s-%d not found", key, number))
			return
		}
		apiError(w, http.StatusInternalServerError, "failed to get ticket")
		return
	}

	if err := h.tickets.DeleteTicket(r.Context(), orgID, ticket.ID, service.UserIDFromContext(r.Context())); err != nil {
		apiError(w, http.StatusInternalServerError, "failed to delete ticket")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
