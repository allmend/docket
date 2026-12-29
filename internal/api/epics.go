package api

import (
	"errors"
	"net/http"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/google/uuid"
)

// --- Epic handlers ---

// formUUID reads an optional UUID form value: empty is nil, anything that is
// not a UUID is an error.
func formUUID(r *http.Request, field string) (*uuid.UUID, error) {
	v := r.FormValue(field)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, errors.New("invalid " + field)
	}
	return &id, nil
}

// CreateEpic handles the New epic form on the roadmap, then opens the epic.
func (h *Handler) CreateEpic(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	team, ok := h.teamBySlug(w, r, orgID)
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	leadID, err := formUUID(r, "lead_id")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	epic, err := h.tickets.CreateEpic(r.Context(), orgID, team.ID, service.UserIDFromContext(r.Context()), r.FormValue("title"), r.FormValue("body"), leadID)
	if err != nil {
		serviceError(w, err, "failed to create epic")
		return
	}
	w.Header().Set("HX-Redirect", "/tickets/"+epic.DisplayID())
	w.WriteHeader(http.StatusNoContent)
}

// renderEpicPage is TicketPage for an epic: same URL, different page.
func (h *Handler) renderEpicPage(w http.ResponseWriter, r *http.Request, orgID uuid.UUID, epic *model.Ticket, board *model.Board, team *model.Team) {
	tickets, progress, err := h.tickets.EpicTickets(r.Context(), orgID, epic.ID)
	if err != nil {
		http.Error(w, "failed to load epic", http.StatusInternalServerError)
		return
	}
	var members []model.User
	if team != nil {
		members, _ = h.teams.ListTeamMembers(r.Context(), orgID, team.ID)
	}
	comments, _ := h.comments.ListComments(r.Context(), orgID, epic.ID)
	h.stampCommentsEditable(r, comments)
	history, _ := h.comments.ListHistory(r.Context(), orgID, epic.ID)
	links, _ := h.links.ListLinks(r.Context(), orgID, epic.ID)

	h.render(w, "epic-page.html", h.pageData(r, map[string]any{
		"Ticket":   epic,
		"Board":    board,
		"Team":     team,
		"Tickets":  tickets,
		"Progress": progress,
		"Members":  withLead(members, epic),
		"Links":    links,
		"Activity": model.MergeActivity(history, comments),
	}))
}

// withLead makes sure an epic's current lead is among the people its lead
// picker offers, also when they are not (or no longer) in the workspace.
func withLead(members []model.User, epic *model.Ticket) []model.User {
	if epic.AssigneeID == nil {
		return members
	}
	for _, u := range members {
		if u.ID == *epic.AssigneeID {
			return members
		}
	}
	return append(members, model.User{ID: *epic.AssigneeID, Name: derefStr(epic.AssigneeName)})
}

// SetEpicLead changes who leads an epic. An empty lead_id clears it.
func (h *Handler) SetEpicLead(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	epicID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	leadID, err := formUUID(r, "lead_id")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := h.tickets.SetEpicLead(r.Context(), orgID, epicID, leadID, service.UserIDFromContext(r.Context())); err != nil {
		serviceError(w, err, "failed to set lead")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	w.WriteHeader(http.StatusNoContent)
}

// SearchTicketsForEpic lists open tickets to add to the epic in the path.
func (h *Handler) SearchTicketsForEpic(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	epicID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	tickets, err := h.tickets.SearchTicketsForEpic(r.Context(), orgID, epicID, r.URL.Query().Get("q"))
	if err != nil {
		http.Error(w, "search failed", http.StatusInternalServerError)
		return
	}
	h.render(w, "epic-search-results.html", map[string]any{"EpicID": epicID, "Tickets": tickets})
}

// SetTicketEpic makes the ticket in the path part of an epic, and re-renders
// its "Part of" field. An empty epic_id takes it out of its epic.
func (h *Handler) SetTicketEpic(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	ticketID, ok := pathUUID(w, r, "ticketID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	epicID, err := formUUID(r, "epic_id")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := h.tickets.SetEpic(r.Context(), orgID, ticketID, epicID, service.UserIDFromContext(r.Context())); err != nil {
		serviceError(w, err, "failed to set epic")
		return
	}
	ticket, ok := h.reloadTicket(w, r, orgID, ticketID)
	if !ok {
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	h.render(w, "ticket-epic.html", map[string]any{
		"Ticket": ticket,
		"Epics":  h.epicOptions(r, orgID, ticket),
	})
}

func (h *Handler) reloadTicket(w http.ResponseWriter, r *http.Request, orgID, ticketID uuid.UUID) (*model.Ticket, bool) {
	ticket, err := h.tickets.GetTicket(r.Context(), orgID, ticketID)
	if err != nil {
		http.Error(w, "ticket not found", http.StatusNotFound)
		return nil, false
	}
	return ticket, true
}

// epicOptions lists the epics a ticket's "Part of" field offers: every open
// epic, plus the ticket's own when that one is closed.
func (h *Handler) epicOptions(r *http.Request, orgID uuid.UUID, ticket *model.Ticket) []model.Ticket {
	epics, _ := h.tickets.ListOpenEpics(r.Context(), orgID)
	if ticket.EpicID == nil {
		return epics
	}
	for _, e := range epics {
		if e.ID == *ticket.EpicID {
			return epics
		}
	}
	if own, err := h.tickets.GetTicket(r.Context(), orgID, *ticket.EpicID); err == nil {
		epics = append(epics, *own)
	}
	return epics
}
