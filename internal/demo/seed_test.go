package demo

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/allmend/docket/internal/service"
	"github.com/allmend/docket/internal/store"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func emptyDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Postgres")
	}
	ctx := context.Background()
	ctr, err := postgres.Run(ctx, "postgres:16-alpine",
		postgres.WithDatabase("docket_test"), postgres.WithUsername("test"), postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(60*time.Second)))
	if err != nil {
		if os.Getenv("DOCKET_TEST_REQUIRE_DB") != "" {
			t.Fatal(err)
		}
		t.Skip("Postgres testcontainer unavailable: ", err)
	}
	t.Cleanup(func() { _ = ctr.Terminate(ctx) })
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.New("file://../../migrations", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Up(); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestSeed(t *testing.T) {
	pool := emptyDatabase(t)
	ctx := context.Background()
	st := store.New(pool, pool)
	if err := Seed(ctx, st, "sample-data-password"); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, st, "sample-data-password"); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("second run: got %v, want ErrNotEmpty", err)
	}

	auth := service.NewAuthService(st, "")
	for _, u := range Users {
		if _, _, err := auth.LoginSingleOrg(ctx, u, "sample-data-password"); err != nil {
			t.Errorf("%s cannot sign in: %v", u, err)
		}
	}
	if _, _, err := auth.LoginSingleOrg(ctx, "erik", "sample-data-password"); err == nil {
		t.Error("erik is deactivated but can sign in")
	}

	count := func(query string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, query).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}

	// Scenarios other tests and people rely on.
	for name, query := range map[string]string{
		"scrum, kanban and blank boards": `SELECT (COUNT(DISTINCT mode) = 3)::int FROM boards`,
		"empty workspace":                `SELECT COUNT(*) FROM boards b WHERE NOT EXISTS (SELECT 1 FROM tickets WHERE board_id = b.id)`,
		"board without a Done column":    `SELECT COUNT(*) FROM boards b WHERE NOT EXISTS (SELECT 1 FROM columns WHERE board_id = b.id AND LOWER(name) = 'done')`,
		"three completed sprints":        `SELECT (COUNT(*) = 3)::int FROM sprints WHERE status = 'completed' AND completed_points > 0`,
		"active sprint half way":         `SELECT COUNT(*) FROM sprints WHERE status = 'active' AND CURRENT_DATE - start_date BETWEEN 6 AND 8 AND end_date > CURRENT_DATE`,
		"planned sprint with tickets":    `SELECT COUNT(*) FROM sprints s WHERE status = 'planning' AND EXISTS (SELECT 1 FROM tickets WHERE sprint_id = s.id)`,
		"open and closed retros":         `SELECT (COUNT(DISTINCT status) = 2)::int FROM retro_boards`,
		"stacked retro card":             `SELECT COUNT(*) FROM retro_cards WHERE parent_id IS NOT NULL`,
		"action item with a ticket":      `SELECT COUNT(*) FROM retro_cards WHERE ticket_id IS NOT NULL`,
		"every priority":                 `SELECT (COUNT(DISTINCT priority) = 5)::int FROM tickets WHERE kind = 'ticket'`,
		"every close reason":             `SELECT (COUNT(DISTINCT close_reason) = 5)::int FROM tickets`,
		"reopened ticket":                `SELECT COUNT(*) FROM ticket_history WHERE field = 'reopened'`,
		"blocked ticket":                 `SELECT COUNT(*) FROM ticket_links l JOIN tickets t ON t.id = l.from_ticket_id WHERE relation_type = 'blocks' AND t.closed_at IS NULL`,
		"ticket waiting for another":     `SELECT COUNT(*) FROM ticket_links l JOIN tickets t ON t.id = l.to_ticket_id WHERE relation_type = 'depends_on' AND t.closed_at IS NULL`,
		"ticket with four assignees":     `SELECT COUNT(*) FROM (SELECT 1 FROM ticket_assignees GROUP BY ticket_id HAVING COUNT(*) >= 4) x`,
		"unassigned ticket in the sprint": `SELECT COUNT(*) FROM tickets t JOIN sprints s ON s.id = t.sprint_id
			WHERE s.status = 'active' AND NOT EXISTS (SELECT 1 FROM ticket_assignees WHERE ticket_id = t.id)`,
		"zero and half points":         `SELECT (COUNT(DISTINCT story_points) = 2)::int FROM tickets WHERE story_points IN (0, 0.5)`,
		"half-checked criteria":        `SELECT COUNT(*) FROM tickets WHERE acceptance_criteria LIKE '%[x]%' AND acceptance_criteria LIKE '%[ ]%'`,
		"epic without tickets":         `SELECT COUNT(*) FROM tickets e WHERE kind = 'epic' AND NOT EXISTS (SELECT 1 FROM tickets WHERE epic_id = e.id)`,
		"closed epic":                  `SELECT COUNT(*) FROM tickets WHERE kind = 'epic' AND closed_at IS NOT NULL`,
		"epic across workspaces":       `SELECT COUNT(*) FROM tickets t JOIN tickets e ON e.id = t.epic_id WHERE t.board_id <> e.board_id`,
		"unused tag":                   `SELECT COUNT(*) FROM tags g WHERE NOT EXISTS (SELECT 1 FROM ticket_tags WHERE tag_id = g.id)`,
		"deactivated member":           `SELECT COUNT(*) FROM users WHERE deactivated_at IS NOT NULL`,
		"read and unread inbox":        `SELECT (COUNT(DISTINCT read_at IS NULL) = 2)::int FROM notifications`,
		"every notification type":      `SELECT (COUNT(DISTINCT type) = 3)::int FROM notifications`,
		"done more than 14 days ago":   `SELECT COUNT(*) FROM tickets t JOIN boards b ON b.id = t.board_id WHERE b.mode = 'kanban' AND closed_at < NOW() - INTERVAL '14 days'`,
		"done in the last 14 days":     `SELECT COUNT(*) FROM tickets t JOIN boards b ON b.id = t.board_id WHERE b.mode = 'kanban' AND closed_at > NOW() - INTERVAL '14 days'`,
		"backlog longer than a screen": `SELECT (COUNT(*) >= 20)::int FROM tickets t JOIN teams m ON m.id = t.team_id WHERE m.key = 'WEB' AND sprint_id IS NULL AND closed_at IS NULL AND kind = 'ticket'`,
	} {
		if count(query) == 0 {
			t.Errorf("missing scenario: %s", name)
		}
	}

	// The history has to add up.
	for name, query := range map[string]string{
		"events in the future":              `SELECT COUNT(*) FROM ticket_history WHERE created_at > NOW()`,
		"tickets closed before they exist":  `SELECT COUNT(*) FROM tickets WHERE closed_at < created_at`,
		"history before the ticket":         `SELECT COUNT(*) FROM ticket_history h JOIN tickets t ON t.id = h.ticket_id WHERE h.created_at < t.created_at`,
		"tickets done outside their sprint": `SELECT COUNT(*) FROM tickets t JOIN sprints s ON s.id = t.sprint_id WHERE s.status = 'completed' AND (closed_at::date < start_date OR closed_at::date > end_date + 1)`,
		"overlapping sprints":               `SELECT COUNT(*) FROM sprints a JOIN sprints b ON a.id <> b.id AND a.start_date < b.start_date AND a.end_date >= b.start_date`,
		"wrong reference to WEB-11":         `SELECT COUNT(*) FROM tickets t JOIN teams m ON m.id = t.team_id WHERE m.key = 'WEB' AND number = 11 AND title <> 'Create orders through the new API'`,
	} {
		if n := count(query); n != 0 {
			t.Errorf("%s: %d", name, n)
		}
	}
}
