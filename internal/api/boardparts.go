package api

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"html/template"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/allmend/docket/internal/model"
)

// boardPart is one rendered column. Version changes when its HTML does.
type boardPart struct {
	ID      uuid.UUID
	HTML    template.HTML
	Version string
}

// boardParts is a rendered board. HeadVersion covers everything except what is
// in the columns: the head, and which columns there are in what order.
type boardParts struct {
	Head        template.HTML
	HeadVersion string
	Columns     []boardPart
}

func partVersion(parts ...string) string {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return fmt.Sprintf("%016x", h.Sum64())
}

// renderBoardParts renders the board described by data, which is from boardData.
func (h *Handler) renderBoardParts(data map[string]any) (*boardParts, error) {
	set := h.tmpls["board-columns.html"]
	run := func(name string, d any) (template.HTML, error) {
		var b bytes.Buffer
		if err := set.ExecuteTemplate(&b, name, d); err != nil {
			return "", err
		}
		return template.HTML(b.String()), nil //nolint:gosec // output of html/template
	}

	head, err := run("board-head", data)
	if err != nil {
		return nil, err
	}
	parts := &boardParts{Head: head}
	shape := []string{string(head)}

	board := data["Board"].(model.Board)
	for _, col := range data["Columns"].([]model.ColumnView) {
		name, d := "kanban-column", map[string]any{
			"Board": board, "Col": col.Column, "IsDone": col.IsDone, "Tickets": col.Tickets,
			"HiddenDone": col.HiddenDone, "ShowAllDone": data["ShowAllDone"],
		}
		if board.Mode.IsScrum() {
			name, d = "board-column", map[string]any{
				"Board": board, "Col": col.Column, "IsDone": col.IsDone, "Tickets": col.Tickets,
				"Mode": "active", "FirstColumnID": data["FirstColumnID"], "Points": col.TotalPoints(),
			}
		}
		html, err := run(name, d)
		if err != nil {
			return nil, err
		}
		parts.Columns = append(parts.Columns, boardPart{ID: col.Column.ID, HTML: html, Version: partVersion(string(html))})
		shape = append(shape, col.Column.ID.String())
	}
	parts.HeadVersion = partVersion(shape...)
	return parts, nil
}

// changedSince returns the columns that differ from the versions a page has:
// the head's and then each column's, separated by commas. ok is false when the
// page needs the whole board, because the head or the set of columns differs.
func (p *boardParts) changedSince(have string) (changed []boardPart, ok bool) {
	versions := strings.Split(have, ",")
	if versions[0] != p.HeadVersion || len(versions) != len(p.Columns)+1 {
		return nil, false
	}
	for i, col := range p.Columns {
		if col.Version != versions[i+1] {
			changed = append(changed, col)
		}
	}
	return changed, true
}

// renderBoardRefresh answers a page refreshing its board. The page says which versions it has in
// ?have=, and gets the columns that changed as out-of-band swaps, or 204 when
// none did. Otherwise it gets the whole content of #board-columns.
func (h *Handler) renderBoardRefresh(w http.ResponseWriter, r *http.Request, data map[string]any) error {
	parts, err := h.renderBoardParts(data)
	if err != nil {
		return err
	}
	changed, ok := parts.changedSince(r.URL.Query().Get("have"))
	switch {
	case !ok:
		data["Parts"] = parts
		h.render(w, "board-columns.html", data)
	case len(changed) == 0:
		w.WriteHeader(http.StatusNoContent)
	default:
		// The response has nothing for #board-columns itself, which a normal
		// swap would empty.
		w.Header().Set("HX-Reswap", "none")
		h.render(w, "board-columns-changed.html", map[string]any{"Changed": changed})
	}
	return nil
}
