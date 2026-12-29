package model

import (
	"testing"
	"time"
)

func TestEpicProgress(t *testing.T) {
	for _, tc := range []struct {
		p        EpicProgress
		pct      int
		complete bool
	}{
		{EpicProgress{}, 0, false},
		{EpicProgress{Dropped: 2}, 0, false},
		{EpicProgress{Done: 1, Total: 3}, 33, false},
		{EpicProgress{Done: 199, Total: 200}, 99, false},
		{EpicProgress{Done: 3, Total: 3, Dropped: 1}, 100, true},
	} {
		if got := tc.p.Pct(); got != tc.pct {
			t.Errorf("%+v: Pct() = %d, want %d", tc.p, got, tc.pct)
		}
		if got := tc.p.Complete(); got != tc.complete {
			t.Errorf("%+v: Complete() = %v, want %v", tc.p, got, tc.complete)
		}
	}
}

func TestSplitEpics(t *testing.T) {
	now := time.Now()
	e := func(title string, closed bool) EpicSummary {
		s := EpicSummary{Ticket: Ticket{Title: title, Kind: KindEpic}}
		if closed {
			s.ClosedAt = &now
		}
		return s
	}
	open, closed := SplitEpics([]EpicSummary{e("a", false), e("b", true), e("c", false)})
	if len(open) != 2 || open[0].Title != "a" || open[1].Title != "c" || len(closed) != 1 || closed[0].Title != "b" {
		t.Fatalf("open %+v, closed %+v", open, closed)
	}
}
