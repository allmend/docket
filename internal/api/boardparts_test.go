package api

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/allmend/docket/internal/model"
)

func testBoardData(mode model.BoardMode, titles ...string) map[string]any {
	cols := make([]model.ColumnView, len(titles))
	for i, title := range titles {
		id := uuid.NewSHA1(uuid.Nil, []byte{byte(i)})
		cols[i] = model.ColumnView{
			Column:  model.Column{ID: id, Name: "Column"},
			Tickets: []model.Ticket{{ID: uuid.NewSHA1(id, nil), ColumnID: id, Title: title}},
		}
	}
	return map[string]any{
		"Board": model.Board{Mode: mode}, "Team": (*model.Team)(nil), "Columns": cols,
		"ActiveSprint": &model.Sprint{Name: "Sprint 1"}, "BoardTags": []model.Tag(nil),
		"ShowAllDone": false, "FirstColumnID": cols[0].Column.ID,
	}
}

func TestBoardRefreshSendsWhatChanged(t *testing.T) {
	tmpls, err := parseTemplates("../../templates")
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{tmpls: tmpls}

	refresh := func(t *testing.T, data map[string]any, have string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/?have="+url.QueryEscape(have), nil)
		if err := h.renderBoardRefresh(w, r, data); err != nil {
			t.Fatal(err)
		}
		return w
	}
	versions := func(t *testing.T, data map[string]any) string {
		t.Helper()
		p, err := h.renderBoardParts(data)
		if err != nil {
			t.Fatal(err)
		}
		v := []string{p.HeadVersion}
		for _, c := range p.Columns {
			v = append(v, c.Version)
		}
		return strings.Join(v, ",")
	}

	for _, mode := range []model.BoardMode{model.BoardModeScrum, model.BoardModeKanban} {
		t.Run(string(mode), func(t *testing.T) {
			have := versions(t, testBoardData(mode, "one", "two", "three"))

			if w := refresh(t, testBoardData(mode, "one", "two", "three"), have); w.Code != 204 || w.Body.Len() != 0 {
				t.Errorf("unchanged: got %d with %d bytes, want an empty 204", w.Code, w.Body.Len())
			}

			w := refresh(t, testBoardData(mode, "one", "edited", "three"), have)
			body := w.Body.String()
			if w.Header().Get("HX-Reswap") != "none" || strings.Count(body, "hx-swap-oob") != 1 ||
				!strings.Contains(body, "edited") || strings.Contains(body, "three") {
				t.Errorf("one column changed: want only that column, got HX-Reswap %q and\n%s", w.Header().Get("HX-Reswap"), body)
			}

			// A forgotten version is an empty one.
			parts := strings.Split(have, ",")
			parts[3] = ""
			if body := refresh(t, testBoardData(mode, "one", "two", "three"), strings.Join(parts, ",")).Body.String(); strings.Count(body, "hx-swap-oob") != 1 || !strings.Contains(body, "three") {
				t.Errorf("forgotten version: want that column, got\n%s", body)
			}

			for name, w := range map[string]*httptest.ResponseRecorder{
				"no versions":   refresh(t, testBoardData(mode, "one", "two", "three"), ""),
				"column added":  refresh(t, testBoardData(mode, "one", "two", "three", "four"), have),
				"other version": refresh(t, testBoardData(mode, "one", "two", "three"), "x,y,z,w"),
			} {
				body := w.Body.String()
				if w.Header().Get("HX-Reswap") != "" || strings.Contains(body, "hx-swap-oob") || !strings.Contains(body, "data-board-head") {
					t.Errorf("%s: want the whole board", name)
				}
			}
		})
	}
}
