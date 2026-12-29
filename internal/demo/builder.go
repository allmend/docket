// Package demo fills an empty database with sample data for development, tests
// and demos. It goes through the services, so it can only create states the app
// itself allows.
package demo

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/allmend/docket/internal/store"
	"github.com/google/uuid"
)

// ErrNotEmpty is returned when the database already has an org.
var ErrNotEmpty = errors.New("the database already has data; sample data needs an empty one")

// workspace is a created workspace and what tickets in it refer to by name.
type workspace struct {
	team    *model.Team
	board   *model.Board
	columns map[string]uuid.UUID
	first   uuid.UUID
	tags    map[string]uuid.UUID
}

// builder creates the sample data. The first error sticks: every later call
// does nothing, and Seed returns it.
type builder struct {
	ctx context.Context
	err error

	st       *store.Store
	auth     *service.AuthService
	teams    *service.TeamService
	boards   *service.BoardService
	tickets  *service.TicketService
	comments *service.CommentService
	links    *service.LinkService
	retros   *service.RetroService
	notifs   *service.NotificationService

	org     uuid.UUID
	users   map[string]uuid.UUID
	spaces  map[string]*workspace
	refs    map[string]*model.Ticket // by the name the data uses, not the ticket number
	elapsed time.Duration
}

// do runs f unless an earlier step failed.
func (b *builder) do(what string, f func() error) {
	if b.err != nil {
		return
	}
	// f may have set b.err itself, for an unknown name: that is the cause.
	if err := f(); err != nil && b.err == nil {
		b.err = fmt.Errorf("%s: %w", what, err)
	}
}

// pass lets time go by: everything so far moves back by d.
func (b *builder) pass(d time.Duration) {
	const day = 24 * time.Hour
	days := int((b.elapsed+d)/day) - int(b.elapsed/day)
	b.elapsed += d
	b.do("rewind", func() error { return b.st.RewindOrg(b.ctx, b.org, d, days) })
}

func (b *builder) days(n int) { b.pass(time.Duration(n) * 24 * time.Hour) }

func (b *builder) user(username string) uuid.UUID {
	id, ok := b.users[username]
	if !ok && b.err == nil {
		b.err = fmt.Errorf("unknown user %q", username)
	}
	return id
}

func (b *builder) space(key string) *workspace {
	w, ok := b.spaces[key]
	if !ok {
		if b.err == nil {
			b.err = fmt.Errorf("unknown workspace %q", key)
		}
		return &workspace{team: &model.Team{}, board: &model.Board{}}
	}
	return w
}

func (b *builder) ref(name string) *model.Ticket {
	t, ok := b.refs[name]
	if !ok {
		if b.err == nil {
			b.err = fmt.Errorf("unknown ticket %q", name)
		}
		return &model.Ticket{}
	}
	return t
}

func (b *builder) member(username, name, password string) {
	b.do("member "+username, func() error {
		u, err := b.auth.CreateLocalUser(b.ctx, b.org, username, name, username+"@example.com", password, "member")
		if err == nil {
			b.users[username] = u.ID
		}
		return err
	})
}

func (b *builder) workspace(key, name, description string, mode model.BoardMode, members ...string) {
	b.do("workspace "+key, func() error {
		team, board, err := b.teams.CreateTeam(b.ctx, b.org, b.user("admin"), name, key, description, mode)
		if err != nil {
			return err
		}
		b.spaces[key] = &workspace{team: team, board: board, tags: map[string]uuid.UUID{}}
		for _, m := range members {
			if err := b.teams.AddTeamMember(b.ctx, b.org, team.ID, b.user(m)); err != nil {
				return err
			}
		}
		return b.loadColumns(key)
	})
}

func (b *builder) loadColumns(key string) error {
	w := b.space(key)
	cols, err := b.boards.ListColumns(b.ctx, b.org, w.board.ID)
	if err != nil {
		return err
	}
	w.columns = map[string]uuid.UUID{}
	for i, c := range cols {
		w.columns[c.Name] = c.ID
		if i == 0 {
			w.first = c.ID
		}
	}
	return nil
}

func (b *builder) column(key, name string) {
	b.do("column "+name, func() error {
		if _, err := b.boards.AddColumn(b.ctx, b.org, b.space(key).board.ID, name); err != nil {
			return err
		}
		return b.loadColumns(key)
	})
}

func (b *builder) tag(key, name, color, description string) {
	b.do("tag "+name, func() error {
		w := b.space(key)
		t, err := b.boards.CreateTag(b.ctx, b.org, w.board.ID, name, color, description)
		if err == nil {
			w.tags[name] = t.ID
		}
		return err
	})
}

func (b *builder) dod(key string, items ...string) {
	for _, text := range items {
		b.do("definition of done", func() error {
			_, err := b.boards.CreateDodItem(b.ctx, b.org, b.space(key).board.ID, text)
			return err
		})
	}
}

func (b *builder) epic(name, key, by, lead, title, body string) {
	b.do("epic "+name, func() error {
		var leadID *uuid.UUID
		if lead != "" {
			id := b.user(lead)
			leadID = &id
		}
		t, err := b.tickets.CreateEpic(b.ctx, b.org, b.space(key).team.ID, b.user(by), title, body, leadID)
		if err == nil {
			b.refs[name] = t
		}
		return err
	})
}

// ticket is the description of one sample ticket. Only name, by and title are
// required.
type ticket struct {
	name, by, title, body string
	priority              model.Priority
	points                float64 // 0 is not estimated; use zeroPoints for an estimate of 0
	zeroPoints            bool
	who, tags, criteria   []string
	epic                  string
}

func (b *builder) add(key string, list ...ticket) {
	for _, t := range list {
		b.do("ticket "+t.name, func() error { return b.create(key, t) })
	}
}

func (b *builder) create(key string, t ticket) error {
	w, by := b.space(key), b.user(t.by)
	if _, taken := b.refs[t.name]; taken {
		return errors.New("name used twice")
	}
	created, err := b.tickets.CreateTicket(b.ctx, b.org, w.board.ID, w.first, by, t.title, t.body, t.priority)
	if err != nil {
		return err
	}
	b.refs[t.name] = created
	if t.points > 0 || t.zeroPoints {
		if _, err := b.tickets.UpdatePoints(b.ctx, b.org, created.ID, by, &t.points, false); err != nil {
			return err
		}
	}
	for _, u := range t.who {
		if err := b.tickets.AddAssignee(b.ctx, b.org, created.ID, b.user(u), by); err != nil {
			return err
		}
	}
	for _, name := range t.tags {
		id, ok := w.tags[name]
		if !ok {
			return fmt.Errorf("unknown tag %q", name)
		}
		if err := b.boards.AddTagToTicket(b.ctx, b.org, created.ID, id); err != nil {
			return err
		}
	}
	for _, text := range t.criteria {
		if _, err := b.tickets.AddACItem(b.ctx, b.org, created.ID, text); err != nil {
			return err
		}
	}
	if t.epic != "" {
		id := b.ref(t.epic).ID
		return b.tickets.SetEpic(b.ctx, b.org, created.ID, &id, by)
	}
	return nil
}

func (b *builder) move(name, column, by string) {
	b.do("move "+name, func() error {
		t := b.ref(name)
		for _, w := range b.spaces {
			if w.board.ID == t.BoardID {
				id, ok := w.columns[column]
				if !ok {
					return fmt.Errorf("unknown column %q", column)
				}
				_, err := b.tickets.MoveToColumn(b.ctx, b.org, t.ID, id, b.user(by))
				return err
			}
		}
		return errors.New("unknown board")
	})
}

func (b *builder) close(name, by, reason, note string) {
	b.do("close "+name, func() error {
		_, err := b.tickets.CloseTicket(b.ctx, b.org, b.ref(name).ID, b.user(by), reason, note)
		return err
	})
}

// finish closes tickets as done.
func (b *builder) finish(by string, names ...string) {
	for _, n := range names {
		b.close(n, by, model.CloseReasonDone, "")
	}
}

func (b *builder) reopen(name, by string) {
	b.do("reopen "+name, func() error {
		_, err := b.tickets.ReopenTicket(b.ctx, b.org, b.ref(name).ID, b.user(by))
		return err
	})
}

func (b *builder) check(name string, criteria ...int) {
	for _, i := range criteria {
		b.do("criterion on "+name, func() error {
			_, err := b.tickets.ToggleACCheckbox(b.ctx, b.org, b.ref(name).ID, i)
			return err
		})
	}
}

func (b *builder) link(from string, relation model.RelationType, to, by string) {
	b.do("link "+from+" to "+to, func() error {
		id := b.ref(from).ID
		_, err := b.links.CreateLink(b.ctx, b.org, id, id, b.ref(to).ID, relation, b.user(by))
		return err
	})
}

var mention = regexp.MustCompile(`@(\w+)`)

// comment also writes the history entry and the notifications, which the
// comment handler does when a comment comes from the app.
func (b *builder) comment(name, by, body string) {
	b.do("comment on "+name, func() error {
		t, author := b.ref(name), b.user(by)
		c, err := b.comments.CreateComment(b.ctx, b.org, t.ID, author, body)
		if err != nil {
			return err
		}
		if err := b.comments.AppendHistory(b.ctx, b.org, t.ID, author, c.AuthorName, "comment", "", ""); err != nil {
			return err
		}
		assignees, err := b.tickets.ListAssignees(b.ctx, b.org, t.ID)
		if err != nil {
			return err
		}
		for _, a := range assignees {
			if a.ID != author {
				b.notifs.Notify(b.ctx, b.org, a.ID, &t.ID, &author, c.AuthorName, "comment")
			}
		}
		for _, m := range mention.FindAllStringSubmatch(body, -1) {
			if id := b.user(m[1]); id != author {
				b.notifs.Notify(b.ctx, b.org, id, &t.ID, &author, c.AuthorName, "mentioned")
			}
		}
		return b.err
	})
}

// plan creates a two-week sprint that starts in startsIn days and puts tickets
// in it.
func (b *builder) plan(key, name, goal string, startsIn int, tickets ...string) uuid.UUID {
	var id uuid.UUID
	b.do("plan "+name, func() error {
		start := time.Now().AddDate(0, 0, startsIn)
		end := start.AddDate(0, 0, 13)
		sp, err := b.boards.CreateSprint(b.ctx, b.org, b.space(key).board.ID, b.user("admin"), name, goal, &start, &end)
		if err != nil {
			return err
		}
		id = sp.ID
		return nil
	})
	b.assign(id, tickets...)
	return id
}

func (b *builder) assign(sprint uuid.UUID, tickets ...string) {
	for _, n := range tickets {
		b.do("assign "+n, func() error {
			return b.boards.AssignTicketToSprint(b.ctx, b.org, b.ref(n).ID, &sprint)
		})
	}
}

func (b *builder) capacity(sprint uuid.UUID, username string, pct int) {
	b.do("capacity", func() error {
		return b.boards.SetMemberCapacity(b.ctx, b.org, sprint, b.user(username), pct)
	})
}

func (b *builder) start(sprint uuid.UUID) {
	b.do("start sprint", func() error {
		start := time.Now()
		end := start.AddDate(0, 0, 13)
		_, err := b.boards.StartSprint(b.ctx, b.org, sprint, &start, &end)
		return err
	})
}

func (b *builder) endSprint(sprint uuid.UUID) {
	b.do("close sprint", func() error {
		_, err := b.boards.CloseSprint(b.ctx, b.org, sprint, b.user("admin"))
		return err
	})
}

// card is one retro card. onto stacks it on the card with that text; owner
// turns an action item into a ticket.
type card struct {
	by, text    string
	column      model.RetroColumn
	onto, owner string
}

func (b *builder) retro(key string, sprint uuid.UUID, closed bool, cards ...card) {
	b.do("retro", func() error {
		rb, err := b.retros.GetOrCreateRetroBoard(b.ctx, b.org, b.space(key).board.ID, &sprint)
		if err != nil {
			return err
		}
		ids := map[string]uuid.UUID{}
		for _, c := range cards {
			made, err := b.retros.CreateCard(b.ctx, b.org, rb.ID, b.user(c.by), c.column, c.text)
			if err != nil {
				return err
			}
			ids[c.text] = made.ID
			if c.onto != "" {
				if err := b.retros.StackCard(b.ctx, b.org, made.ID, ids[c.onto]); err != nil {
					return err
				}
			}
			if c.owner != "" {
				if _, err := b.retros.AssignActionItemOwner(b.ctx, b.org, made.ID, b.user(c.owner), b.user(c.by)); err != nil {
					return err
				}
			}
		}
		if !closed {
			return nil
		}
		return b.retros.CloseRetroBoard(b.ctx, b.org, rb.ID, b.user("admin"))
	})
}

// readInbox marks everything a user has been notified about as read.
func (b *builder) readInbox(username string) {
	b.do("inbox", func() error { return b.notifs.MarkAllRead(b.ctx, b.org, b.user(username)) })
}
