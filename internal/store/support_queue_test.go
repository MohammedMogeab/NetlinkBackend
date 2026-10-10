package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The team's side of the help button.
//
// Customers could file tickets and nobody could read them, so these are the
// queries that turn a hole into a queue.

// fileTicket puts one in, the way the app does.
func fileTicket(t *testing.T, f *fixture, userID uuid.UUID,
	subject, category string, age time.Duration) uuid.UUID {
	t.Helper()

	id := id()
	exec(t, f.pool, `INSERT INTO support_tickets
	                 (id, user_id, subject, body, category, created_at, updated_at)
	                 VALUES ($1, $2, $3, 'the body', $4,
	                         now() - $5::interval, now() - $5::interval)`,
		id, userID, subject, category, age.String())
	return id
}

func adminFor(t *testing.T) (*store.Admin, *fixture) {
	t.Helper()
	f := seed(t)
	return f.pg.Admin(), f
}

// ─── The queue ───────────────────────────────────────────────────────────

// Oldest first, which is the opposite of every other list here.
//
// Newest first would put the oldest complaint on the last page, where it is
// never answered — so the customer who has waited longest waits longest.
func TestTheSupportQueueIsOldestFirst(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)

	fileTicket(t, f, user, "newest", "account", time.Hour)
	fileTicket(t, f, user, "oldest", "account", 72*time.Hour)
	fileTicket(t, f, user, "middle", "account", 24*time.Hour)

	list, _, err := a.Tickets(ctx, "", "", "", "", 50)
	if err != nil {
		t.Fatalf("Tickets: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("%d tickets, want 3", len(list))
	}

	want := []string{"oldest", "middle", "newest"}
	for i, s := range want {
		if list[i].Subject != s {
			t.Errorf("position %d is %q, want %q — a queue read newest-first "+
				"never answers its oldest complaint", i, list[i].Subject, s)
		}
	}
}

// The customer's number is on the list, because support calls them back.
func TestTheQueueCarriesWhoToCallBack(t *testing.T) {
	a, f := adminFor(t)
	user := newUser(t, f)
	fileTicket(t, f, user, "help", "connecting", time.Hour)

	list, _, err := a.Tickets(context.Background(), "", "", "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("%d tickets, want 1", len(list))
	}
	if list[0].Phone == "" || list[0].FullName == "" {
		t.Errorf("the queue row has no phone or name (%+v); support's first "+
			"action is to call them back", list[0])
	}
}

func TestTheQueueFiltersAndSearches(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)

	payment := fileTicket(t, f, user, "charged twice", "payment", 2*time.Hour)
	fileTicket(t, f, user, "cannot connect", "connecting", time.Hour)

	exec(t, f.pool, `UPDATE support_tickets SET status = 'resolved' WHERE id = $1`,
		payment)

	t.Run("by status", func(t *testing.T) {
		list, _, err := a.Tickets(ctx, "open", "", "", "", 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Subject != "cannot connect" {
			t.Errorf("got %d tickets, want only the open one", len(list))
		}
	})

	t.Run("by category", func(t *testing.T) {
		list, _, err := a.Tickets(ctx, "", "payment", "", "", 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Subject != "charged twice" {
			t.Errorf("got %d tickets, want only the payment one", len(list))
		}
	})

	t.Run("by reference, which is what a customer reads down the phone", func(t *testing.T) {
		var ref string
		if err := f.pool.QueryRow(ctx,
			`SELECT reference FROM support_tickets WHERE id = $1`, payment).
			Scan(&ref); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(ref, "NL-") {
			t.Fatalf("reference %q does not look like NL-1000", ref)
		}

		list, _, err := a.Tickets(ctx, "", "", ref, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].ID != payment {
			t.Errorf("searching for %q found %d tickets, want the one", ref, len(list))
		}
	})
}

// Paging walks the queue once, in order, with no gaps and no repeats.
func TestTheQueuePagesWithoutLosingATicket(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)

	const total = 7
	for i := 0; i < total; i++ {
		fileTicket(t, f, user, "ticket", "account",
			time.Duration(total-i)*time.Hour)
	}

	seen := map[uuid.UUID]bool{}
	cursor := ""
	for page := 0; page < 10; page++ {
		list, next, err := a.Tickets(ctx, "", "", "", cursor, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, tk := range list {
			if seen[tk.ID] {
				t.Fatalf("ticket %s came back on two pages", tk.ID)
			}
			seen[tk.ID] = true
		}
		if next == "" {
			break
		}
		cursor = next
	}

	if len(seen) != total {
		t.Errorf("walked %d tickets of %d", len(seen), total)
	}
}

// ─── Opening one ─────────────────────────────────────────────────────────

// The attached order's status comes with it, so an agent reading a complaint
// about a failed purchase can see what became of it without going to look.
func TestOpeningATicketShowsWhatTheCustomerWasDoing(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)

	ticket := fileTicket(t, f, user, "my order failed", "buying", time.Hour)
	order := seedOrder(t, f.pool, user, "failed")
	exec(t, f.pool, `UPDATE support_tickets SET order_id = $2 WHERE id = $1`,
		ticket, order)

	d, err := a.Ticket(ctx, ticket)
	if err != nil {
		t.Fatalf("Ticket: %v", err)
	}
	if d.Body == "" {
		t.Error("the body is empty; the whole point of opening it is to read it")
	}
	if d.OrderID == nil || *d.OrderID != order {
		t.Errorf("orderId = %v, want %s", d.OrderID, order)
	}
	if d.OrderStatus != "failed" {
		t.Errorf("orderStatus = %q, want failed", d.OrderStatus)
	}
}

// A ticket about an order outlives the order.
//
// ON DELETE SET NULL rather than CASCADE, or the complaint disappears along
// with the thing being complained about.
func TestATicketSurvivesTheOrderBeingDeleted(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)

	ticket := fileTicket(t, f, user, "about an order", "buying", time.Hour)
	order := seedOrder(t, f.pool, user, "failed")
	exec(t, f.pool, `UPDATE support_tickets SET order_id = $2 WHERE id = $1`,
		ticket, order)

	exec(t, f.pool, `DELETE FROM orders WHERE id = $1`, order)

	d, err := a.Ticket(ctx, ticket)
	if err != nil {
		t.Fatalf("the ticket went with the order: %v", err)
	}
	if d.OrderID != nil {
		t.Errorf("orderId = %v, want nil after the order was deleted", d.OrderID)
	}
}

func TestAnUnknownTicketIsNotFound(t *testing.T) {
	a, _ := adminFor(t)
	if _, err := a.Ticket(context.Background(), uuid.New()); !errors.Is(err, store.ErrNoSuchRow) {
		t.Errorf("got %v, want ErrNoSuchRow", err)
	}
}

// ─── Moving it through ───────────────────────────────────────────────────

// Resolving without saying what was done is refused.
//
// Resolving is the transition that makes a ticket vanish from the queue, and
// "resolved" with no words is indistinguishable from "closed because the list
// was long".
func TestResolvingWithoutANoteIsRefused(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)
	staff := newUser(t, f)

	ticket := fileTicket(t, f, user, "help", "account", time.Hour)

	if _, err := a.SetTicketStatus(ctx, audit.Staff(staff), ticket,
		"resolved", "   "); err == nil {
		t.Fatal("a ticket was resolved with no explanation")
	}

	// And it is still open, so the refusal left nothing half-done.
	d, err := a.Ticket(ctx, ticket)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != "open" {
		t.Errorf("status = %q after a refused resolve, want open", d.Status)
	}
}

// Reopening needs no note: the reason is usually that the customer called
// back, and demanding an explanation to undo a mistake leaves mistakes alone.
func TestReopeningNeedsNoNote(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)
	staff := newUser(t, f)

	ticket := fileTicket(t, f, user, "help", "account", time.Hour)

	if _, err := a.SetTicketStatus(ctx, audit.Staff(staff), ticket,
		"resolved", "sent them a new code"); err != nil {
		t.Fatal(err)
	}
	d, err := a.SetTicketStatus(ctx, audit.Staff(staff), ticket, "open", "")
	if err != nil {
		t.Fatalf("reopening was refused: %v", err)
	}
	if d.Status != "open" {
		t.Errorf("status = %q, want open", d.Status)
	}

	// And the old note survives, because the next agent needs to know what was
	// tried before.
	if d.InternalNote != "sent them a new code" {
		t.Errorf("note = %q; reopening cleared what the last agent did",
			d.InternalNote)
	}
}

// Every status change is recorded with what it changed FROM.
//
// "set to resolved" is a much weaker record than "open -> resolved", which is
// the one that answers "was this ever actually looked at".
func TestAStatusChangeIsRecordedWithBothSides(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)
	staff := newUser(t, f)

	ticket := fileTicket(t, f, user, "help", "account", time.Hour)

	if _, err := a.SetTicketStatus(ctx, audit.Staff(staff), ticket,
		"resolved", "refunded and explained"); err != nil {
		t.Fatal(err)
	}

	var before, after, reason string
	if err := f.pool.QueryRow(ctx, `
		SELECT before ->> 'status', after ->> 'status', COALESCE(reason, '')
		FROM audit_log
		WHERE action = $1 AND target_id = $2`,
		audit.TicketStatusChanged, ticket).Scan(&before, &after, &reason); err != nil {
		t.Fatalf("no audit row for the status change: %v", err)
	}

	if before != "open" || after != "resolved" {
		t.Errorf("recorded %q -> %q, want open -> resolved", before, after)
	}
	if reason != "refunded and explained" {
		t.Errorf("reason = %q, want the note", reason)
	}
}

func TestAnInvalidStatusIsRefused(t *testing.T) {
	a, f := adminFor(t)
	user := newUser(t, f)
	staff := newUser(t, f)
	ticket := fileTicket(t, f, user, "help", "account", time.Hour)

	for _, bad := range []string{"", "closed", "OPEN", "deleted"} {
		if _, err := a.SetTicketStatus(context.Background(), audit.Staff(staff),
			ticket, bad, "a note"); err == nil {
			t.Errorf("%q was accepted as a ticket status", bad)
		}
	}
}

// ─── The badge ───────────────────────────────────────────────────────────

// The oldest open ticket matters more than the count.
//
// A queue of five can sit at five for a month with the same five tickets in
// it and look perfectly healthy.
func TestTheQueueBadgeReportsTheLongestWait(t *testing.T) {
	a, f := adminFor(t)
	ctx := context.Background()
	user := newUser(t, f)

	fileTicket(t, f, user, "recent", "account", time.Hour)
	fileTicket(t, f, user, "ancient", "account", 200*time.Hour)
	done := fileTicket(t, f, user, "done", "account", 500*time.Hour)
	exec(t, f.pool, `UPDATE support_tickets SET status = 'resolved' WHERE id = $1`, done)

	c, err := a.TicketQueueCounts(ctx)
	if err != nil {
		t.Fatalf("TicketQueueCounts: %v", err)
	}
	if c.Open != 2 || c.Resolved != 1 {
		t.Errorf("open = %d, resolved = %d; want 2 and 1", c.Open, c.Resolved)
	}

	// The resolved one is older and must not count: it is not waiting.
	waited := time.Since(c.OldestOpenAt)
	if waited < 199*time.Hour || waited > 210*time.Hour {
		t.Errorf("oldest open waited %v, want about 200h — a resolved ticket "+
			"is not waiting for anybody", waited)
	}
}

func TestAnEmptyQueueHasNoOldestTicket(t *testing.T) {
	a, _ := adminFor(t)

	c, err := a.TicketQueueCounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.Open != 0 {
		t.Errorf("open = %d on an empty queue", c.Open)
	}
	if !c.OldestOpenAt.IsZero() {
		t.Errorf("oldestOpenAt = %v on an empty queue, want the zero time",
			c.OldestOpenAt)
	}
}
