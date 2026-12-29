package model

// TicketKind tells ordinary tickets from epics, which are containers for them.
type TicketKind string

const (
	KindTicket TicketKind = "ticket"
	KindEpic   TicketKind = "epic"
)

// IsEpic reports whether the ticket is an epic: a container that other tickets
// are part of. Epics are never on a board or in a sprint and have no points.
func (t Ticket) IsEpic() bool { return t.Kind == KindEpic }

// EpicProgress counts an epic's tickets. Tickets closed for another reason than
// done (duplicate, won't do, …) are in Dropped only: they are neither finished
// nor left to do.
type EpicProgress struct {
	Done        int     `json:"done"`
	Total       int     `json:"total"`
	Dropped     int     `json:"dropped"`
	DonePoints  float64 `json:"done_points"`
	TotalPoints float64 `json:"total_points"`
}

// Pct is the share of tickets done, rounded down so that 100 means all of them.
func (p EpicProgress) Pct() int {
	if p.Total == 0 {
		return 0
	}
	return p.Done * 100 / p.Total
}

// Complete reports whether the epic has tickets and all of them are done.
func (p EpicProgress) Complete() bool { return p.Total > 0 && p.Done == p.Total }

// EpicSummary is an epic with its progress.
type EpicSummary struct {
	Ticket
	Progress EpicProgress `json:"progress"`
}

// SplitEpics separates open epics from closed ones, keeping their order.
func SplitEpics(epics []EpicSummary) (open, closed []EpicSummary) {
	for _, e := range epics {
		if e.ClosedAt == nil {
			open = append(open, e)
		} else {
			closed = append(closed, e)
		}
	}
	return open, closed
}
