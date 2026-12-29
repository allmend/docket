package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// v1Epic is one epic with its tickets, from any workspace in the org.
type v1Epic struct {
	model.EpicSummary
	Tickets []model.Ticket `json:"tickets"`
}

// v1EpicID resolves the epic ref a ticket should be part of, from a request
// body. Empty is nil. A ref that isn't an epic writes a 400 and returns false,
// and so does a closed epic unless it is current, the one the ticket is in:
// a client may send back what it read.
func (h *Handler) v1EpicID(w http.ResponseWriter, r *http.Request, orgID uuid.UUID, ref string, current *uuid.UUID) (*uuid.UUID, bool) {
	if ref == "" {
		return nil, true
	}
	key, number, err := parseRef(ref)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	epic, err := h.tickets.GetByRef(r.Context(), orgID, key, number)
	switch {
	case isNotFound(err) || (err == nil && !epic.IsEpic()):
		apiError(w, http.StatusBadRequest, fmt.Sprintf("%s-%d is not an epic", key, number))
		return nil, false
	case err != nil:
		apiError(w, http.StatusInternalServerError, "failed to get epic")
		return nil, false
	case epic.ClosedAt != nil && (current == nil || *current != epic.ID):
		apiError(w, http.StatusBadRequest, fmt.Sprintf("epic %s-%d is closed", key, number))
		return nil, false
	}
	return &epic.ID, true
}

// v1EpicFromPath loads the epic named by {ref}. A ticket that isn't an epic is
// a 404 here.
func (h *Handler) v1EpicFromPath(w http.ResponseWriter, r *http.Request, orgID uuid.UUID) (*model.Ticket, bool) {
	key, number, err := parseRef(chi.URLParam(r, "ref"))
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	epic, err := h.tickets.GetByRef(r.Context(), orgID, key, number)
	if isNotFound(err) || (err == nil && !epic.IsEpic()) {
		apiError(w, http.StatusNotFound, fmt.Sprintf("epic %s-%d not found", key, number))
		return nil, false
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to get epic")
		return nil, false
	}
	return epic, true
}

func (h *Handler) v1TeamFromPath(w http.ResponseWriter, r *http.Request, orgID uuid.UUID) (*model.Team, bool) {
	key := strings.ToUpper(chi.URLParam(r, "key"))
	team, err := h.teams.GetTeamByKey(r.Context(), orgID, key)
	if isNotFound(err) {
		apiError(w, http.StatusNotFound, fmt.Sprintf("team %q not found", key))
		return nil, false
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to get team")
		return nil, false
	}
	return team, true
}

// parseLead reads lead_id from a request body: "" is no lead.
func parseLead(raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// writeEpic responds with an epic, its progress and its tickets.
func (h *Handler) writeEpic(w http.ResponseWriter, r *http.Request, status int, orgID, epicID uuid.UUID) {
	epic, err := h.tickets.GetTicket(r.Context(), orgID, epicID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to get epic")
		return
	}
	tickets, progress, err := h.tickets.EpicTickets(r.Context(), orgID, epicID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to list the epic's tickets")
		return
	}
	if tickets == nil {
		tickets = []model.Ticket{}
	}
	writeJSON(w, status, v1Epic{model.EpicSummary{Ticket: *epic, Progress: progress}, tickets})
}

func (h *Handler) v1ListEpics(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	team, ok := h.v1TeamFromPath(w, r, orgID)
	if !ok {
		return
	}
	epics := []model.EpicSummary{}
	board, err := h.boards.GetBoardByTeam(r.Context(), orgID, team.ID)
	if err == nil {
		var found []model.EpicSummary
		if found, err = h.tickets.ListEpics(r.Context(), orgID, board.ID); len(found) > 0 {
			epics = found
		}
	}
	if err != nil && !isNotFound(err) { // no board, no epics
		apiError(w, http.StatusInternalServerError, "failed to list epics")
		return
	}
	writeJSON(w, http.StatusOK, epics)
}

func (h *Handler) v1GetEpic(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	if epic, ok := h.v1EpicFromPath(w, r, orgID); ok {
		h.writeEpic(w, r, http.StatusOK, orgID, epic.ID)
	}
}

func (h *Handler) v1CreateEpic(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	team, ok := h.v1TeamFromPath(w, r, orgID)
	if !ok {
		return
	}
	var body struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		LeadID string `json:"lead_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	leadID, err := parseLead(body.LeadID)
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid lead_id")
		return
	}
	epic, err := h.tickets.CreateEpic(r.Context(), orgID, team.ID, service.UserIDFromContext(r.Context()), body.Title, body.Body, leadID)
	if err != nil {
		apiServiceError(w, err, "failed to create epic")
		return
	}
	h.writeEpic(w, r, http.StatusCreated, orgID, epic.ID)
}

func (h *Handler) v1UpdateEpic(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	actorID := service.UserIDFromContext(r.Context())
	epic, ok := h.v1EpicFromPath(w, r, orgID)
	if !ok {
		return
	}
	// Omitted fields keep their value; "" clears body or lead_id.
	var body struct {
		Title  string  `json:"title"`
		Body   *string `json:"body"`
		LeadID *string `json:"lead_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	// The lead goes first: it is the change that can be refused, and a refused
	// request should change nothing.
	if body.LeadID != nil {
		leadID, err := parseLead(*body.LeadID)
		if err != nil {
			apiError(w, http.StatusBadRequest, "invalid lead_id")
			return
		}
		if err := h.tickets.SetEpicLead(r.Context(), orgID, epic.ID, leadID, actorID); err != nil {
			apiServiceError(w, err, "failed to set lead")
			return
		}
	}
	title, text := epic.Title, epic.Body
	if body.Title != "" {
		title = body.Title
	}
	if body.Body != nil {
		text = *body.Body
	}
	if _, err := h.tickets.UpdateTicket(r.Context(), orgID, epic.ID, actorID, title, text, epic.Priority, nil); err != nil {
		apiServiceError(w, err, "failed to update epic")
		return
	}
	h.writeEpic(w, r, http.StatusOK, orgID, epic.ID)
}

func (h *Handler) v1DeleteEpic(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	epic, ok := h.v1EpicFromPath(w, r, orgID)
	if !ok {
		return
	}
	if err := h.tickets.DeleteTicket(r.Context(), orgID, epic.ID, service.UserIDFromContext(r.Context())); err != nil {
		apiError(w, http.StatusInternalServerError, "failed to delete epic")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
