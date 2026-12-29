package api

import (
	"github.com/google/uuid"
	"net/http"

	"github.com/allmend/docket/internal/service"
)

func (h *Handler) CreateColumn(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	boardID, ok := pathUUID(w, r, "boardID")
	if !ok {
		return
	}

	if !parseForm(w, r) {
		return
	}

	name := r.FormValue("name")
	if name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	_, err := h.boards.AddColumn(r.Context(), orgID, boardID, name)
	if err != nil {
		serviceError(w, err, "failed to create column")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) RenameColumn(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	columnID, ok := pathUUID(w, r, "columnID")
	if !ok {
		return
	}

	if !parseForm(w, r) {
		return
	}
	name := r.FormValue("name")
	if name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	if _, err := h.boards.RenameColumn(r.Context(), orgID, columnID, name); err != nil {
		serviceError(w, err, "failed to rename column")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	w.WriteHeader(http.StatusNoContent)
}

// ReorderColumns saves the board's column order: form field column_ids, one per
// column, left to right.
func (h *Handler) ReorderColumns(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	boardID, ok := pathUUID(w, r, "boardID")
	if !ok {
		return
	}
	if !parseForm(w, r) {
		return
	}
	var ids []uuid.UUID
	for _, raw := range r.Form["column_ids"] {
		id, err := uuid.Parse(raw)
		if err != nil {
			http.Error(w, "invalid column_ids", http.StatusBadRequest)
			return
		}
		ids = append(ids, id)
	}
	if err := h.boards.ReorderColumns(r.Context(), orgID, boardID, ids); err != nil {
		serviceError(w, err, "failed to reorder columns")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) DeleteColumn(w http.ResponseWriter, r *http.Request) {
	orgID := service.OrgIDFromContext(r.Context())
	columnID, ok := pathUUID(w, r, "columnID")
	if !ok {
		return
	}

	if err := h.boards.DeleteColumn(r.Context(), orgID, columnID); err != nil {
		serviceError(w, err, "failed to delete column")
		return
	}
	w.Header().Set("HX-Trigger", "boardUpdated")
	w.WriteHeader(http.StatusNoContent)
}
