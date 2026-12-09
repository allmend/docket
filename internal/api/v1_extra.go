package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// registerV1Extra mounts the expanded agent-facing JSON surface.
func (h *Handler) registerV1Extra(a routes) {
	a.get(model.TierRead, "/me", h.v1Me)

	a.get(model.TierRead, "/teams/{key}/columns", h.v1ListColumns)
	a.post(model.TierWrite, "/teams/{key}/columns", h.v1CreateColumn)
	a.put(model.TierWrite, "/teams/{key}/columns/{columnID}", h.v1RenameColumn)
	a.delete(model.TierWrite, "/teams/{key}/columns/{columnID}", h.v1DeleteColumn)
	a.post(model.TierWrite, "/teams/{key}/columns/{columnID}/move", h.v1MoveColumn)

	a.get(model.TierRead, "/teams/{key}/sprints", h.v1ListSprints)
	a.post(model.TierWrite, "/teams/{key}/sprints", h.v1CreateSprint)
	a.post(model.TierWrite, "/teams/{key}/sprints/{sprintID}/start", h.v1StartSprint)
	a.post(model.TierWrite, "/teams/{key}/sprints/{sprintID}/close", h.v1CloseSprint)

	a.post(model.TierWrite, "/tickets/{ref}/close", h.v1CloseTicket)
	a.post(model.TierWrite, "/tickets/{ref}/reopen", h.v1ReopenTicket)
	a.post(model.TierWrite, "/tickets/{ref}/move", h.v1MoveTicket)
	a.post(model.TierWrite, "/tickets/{ref}/sprint", h.v1AssignSprint)

	a.get(model.TierRead, "/tickets/{ref}/comments", h.v1ListComments)
	a.post(model.TierWrite, "/tickets/{ref}/comments", h.v1CreateComment)
	a.put(model.TierWrite, "/comments/{commentID}", h.v1UpdateComment)
	a.delete(model.TierWrite, "/comments/{commentID}", h.v1DeleteComment)

	a.get(model.TierRead, "/tickets/{ref}/runs", h.v1ListRuns)
	a.post(model.TierWrite, "/tickets/{ref}/runs", h.v1CreateRun)
	a.get(model.TierRead, "/agent-stats", h.v1AgentStats)

	a.get(model.TierRead, "/search", h.v1Search)

	a.post(model.TierWrite, "/tickets/{ref}/links", h.v1CreateLink)
	a.delete(model.TierWrite, "/tickets/{ref}/links/{linkID}", h.v1DeleteLinkAPI)

	a.post(model.TierWrite, "/tickets/{ref}/tracks", h.v1AddTrack)
	a.delete(model.TierWrite, "/tickets/{ref}/tracks/{trackID}", h.v1RemoveTrack)
}

func (h *Handler) v1Me(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	u := h.auth.GetUser(r.Context(), orgID, userID)
	if u == nil {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	org := h.auth.GetCurrentOrg(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"id":       u.ID,
		"username": u.Username,
		"name":     u.Name,
		"kind":     u.Kind,
		"role":     u.Role,
		"org": map[string]any{
			"id":   orgID,
			"name": orgName(org),
			"slug": orgSlug(org),
		},
	})
}

func orgName(o *model.Org) string {
	if o == nil {
		return ""
	}
	return o.Name
}
func orgSlug(o *model.Org) string {
	if o == nil {
		return ""
	}
	return o.Slug
}

func (h *Handler) v1TeamBoard(w http.ResponseWriter, r *http.Request) (*model.Team, *model.Board, bool) {
	orgID := service.OrgIDFromContext(r.Context())
	key := strings.ToUpper(chi.URLParam(r, "key"))
	team, err := h.teams.GetTeamByKey(r.Context(), orgID, key)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("team %q not found", key))
			return nil, nil, false
		}
		apiError(w, http.StatusInternalServerError, "failed to get team")
		return nil, nil, false
	}
	board, err := h.teams.GetBoardForTeam(r.Context(), orgID, team.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to get board")
		return nil, nil, false
	}
	return team, board, true
}

func (h *Handler) v1ListColumns(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	cols, err := h.boards.ListColumns(r.Context(), orgID, board.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to list columns")
		return
	}
	if cols == nil {
		cols = []model.Column{}
	}
	writeJSON(w, http.StatusOK, cols)
}

func (h *Handler) v1CreateColumn(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		apiError(w, http.StatusBadRequest, "name is required")
		return
	}
	col, err := h.boards.AddColumn(r.Context(), orgID, board.ID, body.Name)
	if err != nil {
		apiServiceError(w, err, "failed to create column")
		return
	}
	writeJSON(w, http.StatusCreated, col)
}

func (h *Handler) v1RenameColumn(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	columnID, ok := pathUUID(w, r, "columnID")
	if !ok {
		return
	}
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		apiError(w, http.StatusBadRequest, "name is required")
		return
	}
	col, err := h.boards.RenameColumn(r.Context(), orgID, board.ID, columnID, body.Name)
	if err != nil {
		apiServiceError(w, err, "failed to rename column")
		return
	}
	writeJSON(w, http.StatusOK, col)
}

func (h *Handler) v1DeleteColumn(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	columnID, ok := pathUUID(w, r, "columnID")
	if !ok {
		return
	}
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	if err := h.boards.DeleteColumn(r.Context(), orgID, board.ID, columnID); err != nil {
		apiServiceError(w, err, "failed to delete column")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) v1MoveColumn(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	columnID, ok := pathUUID(w, r, "columnID")
	if !ok {
		return
	}
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	var body struct {
		Dir string `json:"dir"` // "left" | "right"
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	dir := 1
	if body.Dir == "left" {
		dir = -1
	}
	if err := h.boards.MoveColumn(r.Context(), orgID, board.ID, columnID, dir); err != nil {
		apiServiceError(w, err, "failed to move column")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) v1ListSprints(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	sprints, err := h.boards.ListSprints(r.Context(), orgID, board.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to list sprints")
		return
	}
	if sprints == nil {
		sprints = []model.Sprint{}
	}
	writeJSON(w, http.StatusOK, sprints)
}

func (h *Handler) v1CreateSprint(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	userID := service.UserIDFromContext(r.Context())
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	var body struct {
		Name      string  `json:"name"`
		Goal      string  `json:"goal"`
		StartDate *string `json:"start_date"`
		EndDate   *string `json:"end_date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		apiError(w, http.StatusBadRequest, "name is required")
		return
	}
	start, end := parseOptionalDates(body.StartDate, body.EndDate)
	sp, err := h.boards.CreateSprint(r.Context(), orgID, board.ID, userID, body.Name, body.Goal, start, end)
	if err != nil {
		apiServiceError(w, err, "failed to create sprint")
		return
	}
	writeJSON(w, http.StatusCreated, sp)
}

func parseOptionalDates(startS, endS *string) (*time.Time, *time.Time) {
	var start, end *time.Time
	if startS != nil && *startS != "" {
		if t, err := time.Parse("2006-01-02", *startS); err == nil {
			start = &t
		}
	}
	if endS != nil && *endS != "" {
		if t, err := time.Parse("2006-01-02", *endS); err == nil {
			end = &t
		}
	}
	return start, end
}

func (h *Handler) v1StartSprint(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	sprintID, ok := pathUUID(w, r, "sprintID")
	if !ok {
		return
	}
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	var body struct {
		StartDate *string `json:"start_date"`
		EndDate   *string `json:"end_date"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	start, end := parseOptionalDates(body.StartDate, body.EndDate)
	sp, err := h.boards.StartSprint(r.Context(), orgID, board.ID, sprintID, start, end)
	if err != nil {
		apiServiceError(w, err, "failed to start sprint")
		return
	}
	writeJSON(w, http.StatusOK, sp)
}

func (h *Handler) v1CloseSprint(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	sprintID, ok := pathUUID(w, r, "sprintID")
	if !ok {
		return
	}
	_, board, ok := h.v1TeamBoard(w, r)
	if !ok {
		return
	}
	sp, err := h.boards.CloseSprint(r.Context(), orgID, board.ID, sprintID, actorID)
	if err != nil {
		apiServiceError(w, err, "failed to close sprint")
		return
	}
	writeJSON(w, http.StatusOK, sp)
}

func (h *Handler) v1TicketByRef(w http.ResponseWriter, r *http.Request) (*model.Ticket, bool) {
	orgID := service.OrgIDFromContext(r.Context())
	key, number, err := parseRef(chi.URLParam(r, "ref"))
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	ticket, err := h.tickets.GetByRef(r.Context(), orgID, key, number)
	if err != nil {
		if isNotFound(err) {
			apiError(w, http.StatusNotFound, fmt.Sprintf("%s-%d not found", key, number))
			return nil, false
		}
		apiError(w, http.StatusInternalServerError, "failed to get ticket")
		return nil, false
	}
	return ticket, true
}

func (h *Handler) v1CloseTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
		Note   string `json:"note"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Reason == "" {
		body.Reason = "done"
	}
	updated, err := h.tickets.CloseTicket(r.Context(), orgID, ticket.ID, actorID, body.Reason, body.Note)
	if err != nil {
		apiServiceError(w, err, "failed to close ticket")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) v1ReopenTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	updated, err := h.tickets.ReopenTicket(r.Context(), orgID, ticket.ID, actorID)
	if err != nil {
		apiServiceError(w, err, "failed to reopen ticket")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) v1MoveTicket(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	var body struct {
		ColumnID string `json:"column_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	columnID, err := uuid.Parse(body.ColumnID)
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid column_id")
		return
	}
	updated, err := h.tickets.MoveToColumn(r.Context(), orgID, ticket.ID, columnID, actorID)
	if err != nil {
		apiServiceError(w, err, "failed to move ticket")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) v1AssignSprint(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	var body struct {
		SprintID *string `json:"sprint_id"` // null or omit to clear; "" also clears
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var sprintID *uuid.UUID
	if body.SprintID != nil && *body.SprintID != "" {
		id, err := uuid.Parse(*body.SprintID)
		if err != nil {
			apiError(w, http.StatusBadRequest, "invalid sprint_id")
			return
		}
		sprintID = &id
	}
	if err := h.boards.AssignTicketToSprint(r.Context(), orgID, ticket.ID, sprintID); err != nil {
		apiServiceError(w, err, "failed to assign sprint")
		return
	}
	updated, err := h.tickets.GetTicket(r.Context(), orgID, ticket.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to reload ticket")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) v1ListComments(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	comments, err := h.comments.ListComments(r.Context(), orgID, ticket.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to list comments")
		return
	}
	if comments == nil {
		comments = []model.Comment{}
	}
	if runs, rerr := h.comments.ListAgentRuns(r.Context(), orgID, ticket.ID); rerr == nil {
		service.AttachRunsToComments(comments, runs)
	}
	writeJSON(w, http.StatusOK, comments)
}

func (h *Handler) v1ListRuns(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	runs, err := h.comments.ListAgentRuns(r.Context(), orgID, ticket.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to list runs")
		return
	}
	if runs == nil {
		runs = []model.AgentRun{}
	}
	writeJSON(w, http.StatusOK, runs)
}

func (h *Handler) v1CreateRun(w http.ResponseWriter, r *http.Request) {
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	var in service.AgentRunInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	run, err := h.comments.CreateAgentRun(r.Context(), service.OrgIDFromContext(r.Context()), ticket.ID, service.UserIDFromContext(r.Context()), in)
	if err != nil {
		apiServiceError(w, err, "failed to record agent run")
		return
	}
	writeJSON(w, http.StatusCreated, run)
}

func (h *Handler) v1AgentStats(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	stats, err := h.comments.AgentRunStats(r.Context(), orgID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to load agent stats")
		return
	}
	if stats == nil {
		stats = []model.AgentRunStats{}
	}
	writeJSON(w, http.StatusOK, stats)
}

// v1ParseRun validates optional nested run metadata. Humans' payloads are ignored.
// Returns (nil, true) when there is nothing to record.
func (h *Handler) v1ParseRun(w http.ResponseWriter, r *http.Request, ticketID uuid.UUID, in *service.AgentRunInput) (*model.AgentRun, bool) {
	if !in.HasAny() {
		return nil, true
	}
	if !service.IsAgentFromContext(r.Context()) {
		return nil, true
	}
	run, err := service.ParseAgentRun(
		service.OrgIDFromContext(r.Context()),
		ticketID,
		service.UserIDFromContext(r.Context()),
		*in,
	)
	if err != nil {
		apiServiceError(w, err, "invalid agent run")
		return nil, false
	}
	return run, true
}

func (h *Handler) v1SaveRun(ctx context.Context, run *model.AgentRun) {
	if run == nil {
		return
	}
	_, _ = h.comments.InsertParsedAgentRun(ctx, run)
}

func (h *Handler) v1CreateComment(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	var body struct {
		Body string                 `json:"body"`
		Run  *service.AgentRunInput `json:"run"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Body) == "" {
		apiError(w, http.StatusBadRequest, "body is required")
		return
	}
	parsed, ok := h.v1ParseRun(w, r, ticket.ID, body.Run)
	if !ok {
		return
	}
	c, err := h.comments.CreateComment(r.Context(), orgID, ticket.ID, actorID, body.Body)
	if err != nil {
		apiServiceError(w, err, "failed to create comment")
		return
	}
	if parsed != nil {
		parsed.CommentID = &c.ID
		if run, err := h.comments.InsertParsedAgentRun(r.Context(), parsed); err == nil {
			c.Run = run
		}
	}
	writeJSON(w, http.StatusCreated, c)
}

func (h *Handler) v1UpdateComment(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	role := service.RoleFromContext(r.Context())
	commentID, ok := pathUUID(w, r, "commentID")
	if !ok {
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Body) == "" {
		apiError(w, http.StatusBadRequest, "body is required")
		return
	}
	c, err := h.comments.UpdateComment(r.Context(), orgID, commentID, actorID, role, body.Body)
	if err != nil {
		apiServiceError(w, err, "failed to update comment")
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (h *Handler) v1DeleteComment(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	role := service.RoleFromContext(r.Context())
	commentID, ok := pathUUID(w, r, "commentID")
	if !ok {
		return
	}
	if err := h.comments.DeleteComment(r.Context(), orgID, commentID, actorID, role); err != nil {
		apiServiceError(w, err, "failed to delete comment")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) v1Search(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := 25
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n <= 100 {
		limit = n
	}
	tickets, err := h.tickets.Search(r.Context(), orgID, q, limit)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to search")
		return
	}
	if tickets == nil {
		tickets = []model.Ticket{}
	}
	writeJSON(w, http.StatusOK, tickets)
}

func (h *Handler) v1CreateLink(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	var body struct {
		ToRef    string `json:"to_ref"`
		Relation string `json:"relation"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	key, number, err := parseRef(body.ToRef)
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid to_ref")
		return
	}
	other, err := h.tickets.GetByRef(r.Context(), orgID, key, number)
	if err != nil {
		apiError(w, http.StatusBadRequest, "to_ref not found")
		return
	}
	rel := model.RelationType(body.Relation)
	if rel == "" {
		rel = model.RelationBlocks
	}
	link, err := h.links.CreateLink(r.Context(), orgID, ticket.ID, ticket.ID, other.ID, rel, actorID)
	if err != nil {
		apiServiceError(w, err, "failed to create link")
		return
	}
	writeJSON(w, http.StatusCreated, link)
}

func (h *Handler) v1DeleteLinkAPI(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	linkID, ok := pathUUID(w, r, "linkID")
	if !ok {
		return
	}
	if err := h.links.DeleteLink(r.Context(), orgID, ticket.ID, linkID, actorID); err != nil {
		apiServiceError(w, err, "failed to delete link")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) v1AddTrack(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	var body struct {
		TrackID string `json:"track_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	trackID, err := uuid.Parse(body.TrackID)
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid track_id")
		return
	}
	if err := h.boards.AddTagToTicket(r.Context(), orgID, ticket.ID, trackID); err != nil {
		apiServiceError(w, err, "failed to add track")
		return
	}
	_ = h.tickets.LoadTags(r.Context(), orgID, ticket)
	writeJSON(w, http.StatusOK, ticket)
}

func (h *Handler) v1RemoveTrack(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticket, ok := h.v1TicketByRef(w, r)
	if !ok {
		return
	}
	trackID, ok := pathUUID(w, r, "trackID")
	if !ok {
		return
	}
	if err := h.boards.RemoveTagFromTicket(r.Context(), orgID, ticket.ID, trackID); err != nil {
		apiServiceError(w, err, "failed to remove track")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
