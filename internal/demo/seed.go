package demo

import (
	"context"
	"fmt"
	"time"

	"github.com/allmend/docket/internal/model"
	"github.com/allmend/docket/internal/service"
	"github.com/allmend/docket/internal/store"
	"github.com/google/uuid"
)

const (
	low    = model.PriorityLow
	medium = model.PriorityMedium
	high   = model.PriorityHigh
	urgent = model.PriorityCritical
)

// Users are the sample accounts that can sign in. They share one password; the
// first is the admin. A sixth, erik, is deactivated.
var Users = []string{"admin", "maja", "jonas", "priya", "sam"}

// Seed fills an empty database with the sample data: the same content every
// time, with dates relative to now. It returns ErrNotEmpty when the database
// has an org. A failure part way leaves the database partly filled.
func Seed(ctx context.Context, st *store.Store, password string) error {
	if err := service.ValidatePassword(password); err != nil {
		return err
	}
	notifs := service.NewNotificationService(st)
	boards := service.NewBoardService(st)
	tickets := service.NewTicketService(st, notifs)
	b := &builder{
		ctx: ctx, st: st,
		auth:     service.NewAuthService(st, ""),
		teams:    service.NewTeamService(st, boards),
		boards:   boards,
		tickets:  tickets,
		comments: service.NewCommentService(st),
		links:    service.NewLinkService(st),
		retros:   service.NewRetroService(st, tickets, boards),
		notifs:   notifs,
		users:    map[string]uuid.UUID{},
		spaces:   map[string]*workspace{},
		refs:     map[string]*model.Ticket{},
	}

	exists, err := b.auth.OrgExists(ctx)
	if err != nil {
		return err
	}
	if exists {
		return ErrNotEmpty
	}
	admin, err := b.auth.CreateOrgWithAdmin(ctx, "Nordlys Outdoor", "nordlys", "admin", "Alex Admin", "admin@example.com", password)
	if err != nil {
		return fmt.Errorf("create org: %w", err)
	}
	b.org = admin.OrgID
	b.users["admin"] = admin.ID

	b.people(password)
	b.webshop()
	b.platform()
	b.design()
	b.days(3)
	b.sprint1()
	b.sprint2()
	b.sprint3()
	b.sprint4()
	return b.err
}

func (b *builder) people(password string) {
	b.member("maja", "Maja Lind", password)
	b.member("jonas", "Jonas Berg", password)
	b.member("priya", "Priya Nair", password)
	b.member("sam", "Sam Okafor", password)   // no tickets
	b.member("erik", "Erik Åström", password) // deactivated in sprint 3

	b.workspace("WEB", "Webshop", "The storefront and checkout", model.BoardModeScrum, "maja", "jonas", "priya", "sam", "erik")
	b.workspace("OPS", "Platform", "Infrastructure and deploys", model.BoardModeKanban, "jonas", "priya", "erik")
	b.workspace("DSN", "Design", "Sketches and research", model.BoardModeBlank, "maja")
	b.workspace("APP", "Mobile app", "", model.BoardModeScrum) // new and empty
}

// --- What exists before the first sprint ---

func (b *builder) webshop() {
	b.tag("WEB", "checkout", "#39C5CF", "Cart, payment and receipts")
	b.tag("WEB", "ui", "#DB61A2", "Look and feel")
	b.tag("WEB", "bug", "#F85149", "Something is broken")
	b.tag("WEB", "tech debt", "#768390", "Clean-up")
	b.tag("WEB", "unused", "#D29922", "")
	b.dod("WEB", "Reviewed by someone else", "Tests pass", "Works on a phone")
	b.do("team capacity", func() error {
		_, err := b.teams.UpdateTeamCapacity(b.ctx, b.org, b.space("WEB").team.ID, 24)
		return err
	})

	b.epic("checkout", "WEB", "maja", "maja", "New checkout",
		"Replace the four-step checkout with a single page.\n\n**Done when**\n\n- Card and Swish payments work\n- Fewer than 2% of payments fail")
	b.epic("a11y", "WEB", "admin", "", "Accessibility pass", "WCAG 2.2 AA on the pages customers use most.")
	b.epic("giftcards", "WEB", "admin", "", "Gift cards", "") // no tickets
	b.epic("speed", "WEB", "jonas", "jonas", "Faster product pages", "Product pages load in under two seconds on 4G.")

	b.add("WEB",
		// Sprint 1
		ticket{name: "sketch", by: "maja", title: "Sketch the one-page checkout", priority: high, points: 3, who: []string{"maja"}, tags: []string{"ui"}, epic: "checkout"},
		ticket{name: "address", by: "maja", title: "Validate addresses while typing", priority: medium, points: 5, who: []string{"jonas"}, tags: []string{"checkout"}, epic: "checkout"},
		ticket{name: "rounding", by: "priya", title: "Cart total is off by one öre", body: "Three items at 33.33 give 99.98.", priority: urgent, points: 2, who: []string{"priya"}, tags: []string{"bug", "checkout"}},
		ticket{name: "images", by: "jonas", title: "Resize product images on upload", priority: high, points: 5, who: []string{"jonas"}, epic: "speed"},
		// Sprint 2
		ticket{name: "lazy", by: "jonas", title: "Load images when they scroll into view", priority: medium, points: 3, who: []string{"erik"}, epic: "speed"},
		ticket{name: "cache", by: "jonas", title: "Cache the product list", priority: medium, points: 3, who: []string{"jonas"}, tags: []string{"tech debt"}, epic: "speed"},
		ticket{name: "order-api", by: "maja", title: "Create orders through the new API", priority: high, points: 8, who: []string{"priya", "jonas"}, tags: []string{"checkout"}, epic: "checkout"},
		ticket{name: "focus", by: "maja", title: "Visible focus on all buttons", priority: high, points: 2, who: []string{"priya"}, tags: []string{"ui"}, epic: "a11y"},
		// Sprint 3
		ticket{name: "summary", by: "maja", title: "Order summary updates while you edit the cart", priority: medium, points: 3, who: []string{"maja"}, tags: []string{"ui"}, epic: "checkout"},
		ticket{name: "keyboard", by: "priya", title: "Menu works with the keyboard", priority: medium, points: 3, who: []string{"priya"}, tags: []string{"ui"}, epic: "a11y"},
		ticket{name: "search-aao", by: "sam", title: "Search ignores å, ä and ö", body: "Searching for `tält` finds nothing. `talt` does.", priority: high, points: 3, who: []string{"jonas"}, tags: []string{"bug"}},
		ticket{name: "fax", by: "erik", title: "Pay by fax", priority: low, points: 1, epic: "checkout"},
		// Sprint 4
		ticket{name: "card", by: "maja", title: "Card payment on the new page", priority: urgent, points: 8, who: []string{"maja", "jonas"}, tags: []string{"checkout"}, epic: "checkout",
			body:     "Use the payment provider's hosted fields, so card numbers never reach our server.\n\nThe order is created by #WEB-11.",
			criteria: []string{"3-D Secure works", "A declined card shows a clear message", "The order is created only once"}},
		ticket{name: "swish", by: "maja", title: "Swish payment", priority: high, points: 5, who: []string{"priya"}, tags: []string{"checkout"}, epic: "checkout"},
		ticket{name: "receipt", by: "maja", title: "Email receipt after payment", priority: medium, points: 3, who: []string{"maja"}, tags: []string{"checkout"}, epic: "checkout"},
		ticket{name: "twice", by: "priya", title: "Product images load twice on mobile", priority: medium, points: 2, who: []string{"jonas"}, tags: []string{"bug"}},
		ticket{name: "typo", by: "sam", title: "Typo on the returns page", priority: low, zeroPoints: true, tags: []string{"ui"}}, // nobody assigned
		// Sprint 5
		ticket{name: "contrast", by: "priya", title: "Text contrast on sale badges", priority: medium, points: 1, tags: []string{"ui"}, epic: "a11y"},
		ticket{name: "old-checkout", by: "jonas", title: "Remove the old checkout code", priority: low, points: 5, tags: []string{"tech debt", "checkout"}, epic: "checkout"},
		// Backlog
		ticket{name: "alt", by: "priya", title: "Alt texts for product images", priority: medium, points: 3, tags: []string{"ui"}, epic: "a11y"},
		ticket{name: "wishlist", by: "sam", title: "Save a wishlist", priority: low},
		ticket{name: "bare", by: "sam", title: "Stock level"}, // only a title
		ticket{name: "long", by: "erik", title: "When a customer changes the delivery address after paying but before the parcel has left the warehouse, the confirmation email still shows the old address and customer service has to correct it by hand", priority: medium, points: 5},
		ticket{name: "escape", by: "priya", title: `Names like <b>O'Brien & "Søn"</b> break the receipt 🧾`, body: "The PDF stops at the first `<`.", priority: high, points: 2, tags: []string{"bug", "checkout", "tech debt", "ui"}},
		ticket{name: "markdown", by: "maja", title: "Returns: rules and flow", priority: medium, points: 8,
			who: []string{"maja", "jonas", "priya", "admin"}, body: returnsBody,
			criteria: []string{"A customer can start a return without logging in", "The refund uses the original payment method"}},
	)
	for i, title := range []string{
		"Filter products by weight", "Compare two tents side by side", "Show delivery time in the cart", "Sort reviews by newest",
		"Remember the chosen size", "Print a packing list", "Sizes in EU and US", "Share a cart with a link", "Pre-order products",
		"Show related products", "Pick up in store", "Newsletter sign-up in the footer", "Bulk discount", "Order history for guests",
		"Search by product number", "Show carbon footprint per product",
	} {
		b.add("WEB", ticket{name: fmt.Sprintf("web-backlog-%d", i), by: Users[i%4], title: title, priority: []model.Priority{low, medium, low, ""}[i%4], points: []float64{0, 3, 5, 0.5}[i%4]})
	}
}

const returnsBody = `## Rules

| Reason | Days | Who pays |
|---|---|---|
| Changed my mind | 30 | Customer |
| Damaged | 365 | Us |

## Flow

1. The customer enters the order number
2. They pick the items
3. We send a label

- [x] Agreed with customer service
- [ ] Agreed with the warehouse

> A return never needs an account.

` + "```go\nfunc refundable(days int, damaged bool) bool {\n\treturn days <= 30 || damaged && days <= 365\n}\n```" + `

Builds on #WEB-11. See the [returns policy](https://example.com/returns), and ask @priya about labels.`

func (b *builder) platform() {
	b.tag("OPS", "kubernetes", "#58A6FF", "Cluster work")
	b.tag("OPS", "security", "#F85149", "Patches and access")
	b.tag("OPS", "observability", "#A3E635", "Metrics, logs and alerts")

	b.epic("cluster", "OPS", "jonas", "jonas", "Move to the new cluster", "Every service runs on the new cluster and the old one is switched off.")
	b.epic("backups", "OPS", "priya", "priya", "Tested backups", "Restore from backup is tested and documented.")

	b.add("OPS",
		ticket{name: "new-cluster", by: "jonas", title: "Set up the new cluster", priority: high, who: []string{"jonas"}, tags: []string{"kubernetes"}, epic: "cluster"},
		ticket{name: "restore", by: "priya", title: "Restore the database from last night", priority: high, who: []string{"priya"}, epic: "backups"},
		ticket{name: "restore-doc", by: "priya", title: "Write down the restore steps", priority: medium, who: []string{"priya"}, epic: "backups"},
		ticket{name: "cert", by: "erik", title: "Renew the wildcard certificate", priority: high, who: []string{"erik"}, tags: []string{"security"}},
		ticket{name: "logs", by: "erik", title: "Ship logs to one place", priority: medium, who: []string{"erik"}, tags: []string{"observability"}},
		ticket{name: "move-tools", by: "jonas", title: "Move the internal tools", priority: medium, who: []string{"priya"}, tags: []string{"kubernetes"}, epic: "cluster"},
		ticket{name: "move-shop", by: "jonas", title: "Move the webshop", priority: high, who: []string{"jonas"}, tags: []string{"kubernetes"}, epic: "cluster"},
		ticket{name: "off", by: "jonas", title: "Switch off the old cluster", priority: low, tags: []string{"kubernetes"}, epic: "cluster"},
		// In an epic of another workspace
		ticket{name: "secrets", by: "priya", title: "Secrets for the payment provider", priority: urgent, who: []string{"priya"}, tags: []string{"security"}, epic: "checkout"},
		ticket{name: "pay-alert", by: "maja", title: "Alert when payments fail", priority: high, who: []string{"jonas"}, tags: []string{"observability"}, epic: "checkout"},
		ticket{name: "disk", by: "jonas", title: "Disk usage dashboard", priority: low, tags: []string{"observability"}},
		ticket{name: "disk-2", by: "erik", title: "Dashboard for disk usage", tags: []string{"observability"}},
	)
	for i, title := range []string{
		"Rotate database passwords", "Patch the VPN gateway", "Limit who can deploy on Fridays", "Alert on failed cron jobs",
		"Remove unused DNS records", "Tag cloud resources by team", "Test failover between zones", "Shorter log retention for debug logs",
	} {
		b.add("OPS", ticket{name: fmt.Sprintf("ops-backlog-%d", i), by: []string{"jonas", "priya"}[i%2], title: title, priority: []model.Priority{medium, high, "", low}[i%4]})
	}
}

// design is a Blank board without a Done column.
func (b *builder) design() {
	for _, c := range []string{"Ideas", "Sketching", "Ready"} {
		b.column("DSN", c)
	}
	b.add("DSN",
		ticket{name: "icons", by: "maja", title: "New icon set", priority: medium, who: []string{"maja"}},
		ticket{name: "interviews", by: "maja", title: "Interview five customers about returns", priority: high, who: []string{"maja"}},
		ticket{name: "dark", by: "admin", title: "Dark theme"},
		ticket{name: "logo", by: "admin", title: "Rounder logo", priority: low},
	)
}

// --- Six weeks of finished sprints and one in progress ---

func (b *builder) sprint1() {
	s := b.plan("WEB", "Sprint 1", "Agree on the new checkout", 0, "sketch", "address", "rounding", "images")
	b.capacity(s, "sam", 0)
	b.start(s)
	b.move("sketch", "In Progress", "maja")
	b.move("rounding", "In Progress", "priya")
	b.move("new-cluster", "In Progress", "jonas")
	b.days(2)
	b.comment("rounding", "priya", "The total is summed after rounding each line. Summing first fixes it.")
	b.move("rounding", "In Review", "priya")
	b.move("restore", "In Progress", "priya")
	b.days(2)
	b.finish("jonas", "rounding")
	b.move("address", "In Progress", "jonas")
	b.move("images", "In Progress", "jonas")
	b.finish("priya", "restore")
	b.days(4)
	b.finish("maja", "sketch")
	b.finish("priya", "restore-doc")
	b.finish("admin", "backups")
	b.comment("checkout", "maja", "The sketch is approved. Orders go through the new API first, then card and Swish.")
	b.days(4)
	b.finish("jonas", "address", "images", "new-cluster")
	b.days(1)
	b.endSprint(s)
	b.retro("WEB", s, true,
		card{by: "maja", column: model.RetroWentWell, text: "The sketch settled a lot of questions early"},
		card{by: "jonas", column: model.RetroDidntGoWell, text: "Two tickets were started on day four"},
		card{by: "priya", column: model.RetroDidntGoWell, text: "Too much in progress at once", onto: "Two tickets were started on day four"},
		card{by: "admin", column: model.RetroActionItem, text: "Limit work in progress to two each", owner: "maja"},
	)
	b.days(1)
}

func (b *builder) sprint2() {
	s := b.plan("WEB", "Sprint 2", "Orders through the new API", 0, "lazy", "cache", "order-api", "focus")
	b.start(s)
	b.move("order-api", "In Progress", "priya")
	b.move("lazy", "In Progress", "erik")
	b.move("cert", "In Progress", "erik")
	b.days(3)
	b.finish("erik", "cert")
	b.move("focus", "In Progress", "priya")
	b.move("cache", "In Progress", "jonas")
	b.close("disk-2", "jonas", model.CloseReasonDuplicate, "")
	b.link("disk", model.RelationDuplicates, "disk-2", "jonas")
	b.days(4)
	b.finish("erik", "lazy")
	b.finish("jonas", "cache")
	b.comment("order-api", "jonas", "Orders are created twice when the customer double-clicks. @priya, can we use an idempotency key?")
	b.close("logo", "maja", model.CloseReasonWontDo, "")
	b.days(4)
	b.finish("priya", "focus")
	b.finish("jonas", "speed")
	b.finish("erik", "logs")
	b.days(2)
	b.endSprint(s) // order-api is not finished and returns to the backlog
	b.retro("WEB", s, true,
		card{by: "erik", column: model.RetroWentWell, text: "Product pages load in 1.4 seconds"},
		card{by: "priya", column: model.RetroDidntGoWell, text: "The order API was bigger than eight points"},
		card{by: "maja", column: model.RetroActionItem, text: "Split anything above five points", owner: "priya"},
	)
	b.days(1)
}

func (b *builder) sprint3() {
	s := b.plan("WEB", "Sprint 3", "The new checkout page is usable", 0, "order-api", "summary", "keyboard", "search-aao", "fax")
	b.capacity(s, "maja", 50)
	b.start(s)
	b.move("order-api", "In Progress", "priya")
	b.move("summary", "In Progress", "maja")
	b.move("secrets", "In Progress", "priya")
	b.move("move-tools", "In Progress", "priya")
	b.days(3)
	b.comment("order-api", "priya", "Idempotency key is in. The same click now returns the same order.")
	b.finish("priya", "order-api")
	b.close("fax", "maja", model.CloseReasonWontDo, "")
	b.move("search-aao", "In Progress", "jonas")
	b.days(3)
	b.do("deactivate erik", func() error {
		return b.auth.SetMemberActive(b.ctx, b.org, b.user("admin"), b.user("erik"), false)
	})
	b.finish("maja", "summary")
	b.move("move-shop", "In Progress", "jonas")
	b.finish("jonas", "search-aao")
	b.close("web-backlog-15", "admin", model.CloseReasonNotRelevant, "")
	b.close("web-backlog-14", "admin", model.CloseReasonOther, "Moved to the supplier's backlog")
	b.days(4)
	b.finish("priya", "keyboard")
	b.reopen("search-aao", "sam") // the fix missed one page
	b.days(2)
	b.finish("jonas", "search-aao")
	b.days(1)
	b.endSprint(s)
	b.retro("WEB", s, false, // still open
		card{by: "maja", column: model.RetroWentWell, text: "Everything we planned got done"},
		card{by: "jonas", column: model.RetroWentWell, text: "The idempotency key fixed the double orders"},
		card{by: "sam", column: model.RetroDidntGoWell, text: "The search fix came back once"},
		card{by: "priya", column: model.RetroActionItem, text: "Test search on every page that has it"}, // no owner yet
	)
	b.days(1)
}

// sprint4 is the active sprint, on day eight of fourteen.
func (b *builder) sprint4() {
	s := b.plan("WEB", "Sprint 4", "A customer can pay on the new page", 0, "card", "swish", "receipt", "twice")
	b.capacity(s, "sam", 20)
	b.start(s)
	b.move("card", "In Progress", "maja")
	b.link("card", model.RelationDependsOn, "secrets", "maja")
	b.link("receipt", model.RelationDependsOn, "card", "maja")
	b.link("move-shop", model.RelationBlocks, "off", "jonas")
	b.link("swish", model.RelationRelatesTo, "pay-alert", "priya")
	b.days(2)
	b.finish("priya", "secrets")
	b.assign(s, "typo", "escape") // unplanned work
	b.move("escape", "In Progress", "priya")
	b.move("twice", "In Progress", "jonas")
	b.move("interviews", "Sketching", "maja")
	b.move("icons", "Ready", "maja")
	b.comment("cluster", "jonas", "We keep the old cluster for two weeks after the last move.")
	b.readInbox("maja")
	b.days(2)
	b.finish("jonas", "twice")
	b.move("escape", "In Review", "priya")
	b.move("pay-alert", "In Progress", "jonas")
	b.add("WEB", ticket{name: "merchant", by: "priya", title: "Sign the Swish merchant agreement", priority: urgent, who: []string{"admin"}, tags: []string{"checkout"}})
	b.link("merchant", model.RelationBlocks, "swish", "priya")
	b.move("swish", "In Progress", "priya")
	b.days(2)
	b.check("card", 0)
	b.comment("card", "maja", "3-D Secure works in the test environment. The error messages are next.")
	b.comment("swish", "priya", "@admin, the bank needs a signature before we get test access.")
	b.move("pay-alert", "In Review", "jonas")
	b.do("change priority", func() error {
		_, err := b.tickets.UpdatePriority(b.ctx, b.org, b.ref("receipt").ID, b.user("maja"), high)
		return err
	})
	b.pass(21 * time.Hour)
	b.comment("card", "jonas", "I can take the error messages.\n\n- Declined card\n- Timeout\n- Wrong code")
	b.plan("WEB", "Sprint 5", "Receipts and clean-up", 8, "contrast", "old-checkout")
	b.pass(2 * time.Hour)
	b.move("move-tools", "In Review", "priya")
	b.pass(time.Hour)
}
