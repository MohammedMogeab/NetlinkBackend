package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The Connect tab, the order list and support — the rest of what the app
// calls. As in me_test.go, most of these are about refusing somebody else's
// rows rather than returning your own.

// ─── Orders ──────────────────────────────────────────────────────────────

// seedOrder writes an order directly. The orders service is tested elsewhere;
// these tests are about reading and cancelling, so the fixture is the row.
//
// A quote_id rather than a package_id, because orders_one_source requires
// exactly one of the two and a package would need a packages row as well.
// Nothing here reads the package, so the cheaper of the two is right — and
// the constraint caught the first attempt, which set neither.
func seedOrder(t *testing.T, db store.Execer, userID uuid.UUID, status string) uuid.UUID {
	t.Helper()

	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}

	// kind has to agree with which source column is populated. Migration 0024
	// replaced the two-way orders_one_source with a three-way one tied to kind,
	// so a quote-sourced order left at the default kind of 'package' is now
	// refused — which is the constraint doing its job, and is how this fixture
	// was found to be only half-describing the row it writes.
	const q = `
		INSERT INTO orders (id, user_id, status, kind, quote_id, quantity,
		                    unit_price_minor, total_minor, currency,
		                    payment_method, is_top_up)
		VALUES ($1, $2, $3, 'quote', gen_random_uuid(), 1, 150000, 150000, 'YER',
		        'manual', false)`

	if _, err := db.Exec(context.Background(), q, id, userID, status); err != nil {
		t.Fatalf("seed order: %v", err)
	}
	return id
}

func TestAnUnpaidOrderCanBeCancelled(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967773030303")

	for _, status := range []string{"pending", "awaitingPayment"} {
		id := seedOrder(t, db, u.ID, status)

		if err := me.CancelOrder(ctx, u.ID, id); err != nil {
			t.Fatalf("cancelling a %s order: %v", status, err)
		}

		got, err := me.Order(ctx, u.ID, id, "en")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "cancelled" {
			t.Errorf("status %q after cancelling, want cancelled", got.Status)
		}
	}
}

// The whole safety of CancelOrder is its status list. An order that reached
// 'paid' has money against it and one that reached 'fulfilled' has issued a
// card somebody may be using — neither is a refund decision a phone should be
// able to make by tapping.
func TestAPaidOrFulfilledOrderCannotBeCancelled(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967773131313")

	for _, status := range []string{"paid", "fulfilled", "refunded"} {
		id := seedOrder(t, db, u.ID, status)

		err := me.CancelOrder(ctx, u.ID, id)
		if !errors.Is(err, store.ErrOrderNotCancellable) {
			t.Errorf("cancelling a %s order: err = %v, want ErrOrderNotCancellable",
				status, err)
		}

		got, _ := me.Order(ctx, u.ID, id, "en")
		if got.Status != status {
			t.Errorf("a %s order became %q", status, got.Status)
		}
	}
}

// "Not yours" and "too late" are different answers and the app shows
// different things for each, so they must not collapse into one.
func TestCancellingAStrangersOrderIsNotFound(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	owner := makeUser(t, a, "+967773232323")
	attacker := makeUser(t, a, "+967773333333")
	id := seedOrder(t, db, owner.ID, "pending")

	if err := me.CancelOrder(ctx, attacker.ID, id); !errors.Is(err, store.ErrNoSuchRow) {
		t.Fatalf("err = %v, want ErrNoSuchRow — a stranger cancelled an order", err)
	}

	got, err := me.Order(ctx, owner.ID, id, "en")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "pending" {
		t.Errorf("the owner's order is %q; a stranger changed it", got.Status)
	}
}

func TestTheOrderListIsOnlyYourOwn(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	mine := makeUser(t, a, "+967773434343")
	theirs := makeUser(t, a, "+967773535353")

	seedOrder(t, db, mine.ID, "fulfilled")
	seedOrder(t, db, mine.ID, "pending")
	seedOrder(t, db, theirs.ID, "fulfilled")

	list, _, err := me.Orders(ctx, mine.ID, "en", "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d orders, want 2 — somebody else's order is in the list", len(list))
	}

	only, _, err := me.Orders(ctx, mine.ID, "en", "pending", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(only) != 1 || only[0].Status != "pending" {
		t.Errorf("the status filter returned %d rows", len(only))
	}
}

// ─── The Connect tab ─────────────────────────────────────────────────────

// Nothing connected is the ordinary state of that screen, not a failure.
func TestNoLiveSessionIsNotAnError(t *testing.T) {
	me, a, _ := newMeStore(t)

	u := makeUser(t, a, "+967773636363")
	_, err := me.LiveSessionFor(context.Background(), u.ID)
	if !errors.Is(err, store.ErrNoSuchRow) {
		t.Errorf("err = %v, want ErrNoSuchRow", err)
	}
}

// ─── Support ─────────────────────────────────────────────────────────────

func TestATicketGetsAReferenceAPersonCanReadAloud(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967773737373")

	first, err := me.CreateTicket(ctx, store.NewTicket{
		UserID: u.ID, Subject: "No code", Body: "I paid and got nothing",
		Category: "payment",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(first.Reference) < 4 || first.Reference[:3] != "NL-" {
		t.Errorf("reference %q — this is what somebody reads down a phone line",
			first.Reference)
	}
	if first.Status != "open" {
		t.Errorf("status %q, want open", first.Status)
	}

	second, err := me.CreateTicket(ctx, store.NewTicket{
		UserID: u.ID, Subject: "Again", Body: "Still nothing", Category: "payment",
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Reference == first.Reference {
		t.Errorf("two tickets share the reference %q", first.Reference)
	}
}

func TestTheTicketListIsOnlyYourOwn(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	mine := makeUser(t, a, "+967773838383")
	theirs := makeUser(t, a, "+967773939393")

	for _, u := range []uuid.UUID{mine.ID, mine.ID, theirs.ID} {
		if _, err := me.CreateTicket(ctx, store.NewTicket{
			UserID: u, Subject: "s", Body: "b", Category: "account",
		}); err != nil {
			t.Fatal(err)
		}
	}

	list, err := me.Tickets(ctx, mine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("got %d tickets, want 2 — somebody else's is in the list", len(list))
	}
}

// A ticket about an order has to outlive the order, or the complaint vanishes
// with the thing being complained about. Hence ON DELETE SET NULL.
func TestATicketSurvivesTheOrderItIsAbout(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967774040404")
	order := seedOrder(t, db, u.ID, "failed")

	created, err := me.CreateTicket(ctx, store.NewTicket{
		UserID: u.ID, Subject: "Order failed", Body: "why",
		Category: "payment", OrderID: &order,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec(ctx, `DELETE FROM orders WHERE id = $1`, order); err != nil {
		t.Fatalf("deleting the order was refused, so the ticket would block it: %v", err)
	}

	list, err := me.Tickets(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Error("the ticket went with the order it was about")
	}
}

// The database refuses a ticket with nothing in it. The handler trims and
// checks too, but a row with an empty body is one support cannot act on and
// the constraint is what makes that true for every future writer.
func TestAnEmptyTicketIsRefused(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967774141414")

	for _, c := range []store.NewTicket{
		{UserID: u.ID, Subject: "   ", Body: "b", Category: "account"},
		{UserID: u.ID, Subject: "s", Body: "\t\n ", Category: "account"},
		{UserID: u.ID, Subject: "s", Body: "b", Category: "not-a-category"},
	} {
		if _, err := me.CreateTicket(ctx, c); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}

// ─── Paging, on a second list ────────────────────────────────────────────

func TestOrderPagingSeesEveryRowExactlyOnce(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967774242424")

	const total = 17
	for i := 0; i < total; i++ {
		seedOrder(t, db, u.ID, "fulfilled")
	}

	seen := map[uuid.UUID]int{}
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate")
		}
		list, next, err := me.Orders(ctx, u.ID, "en", "", cursor, 5)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range list {
			seen[o.ID]++
		}
		if next == "" {
			break
		}
		cursor = next
	}

	if len(seen) != total {
		t.Errorf("saw %d distinct orders, want %d", len(seen), total)
	}
	for id, times := range seen {
		if times != 1 {
			t.Errorf("order %v appeared %d times", id, times)
		}
	}
}

// Orders created inside the same millisecond. uuid v7 is time-ordered, so
// these differ only in their random tail — exactly the case where a cursor on
// created_at alone would drop or repeat a row.
func TestPagingIsStableWhenOrdersShareATimestamp(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967774343434")

	at := time.Now().UTC().Truncate(time.Millisecond)
	for i := 0; i < 6; i++ {
		id := seedOrder(t, db, u.ID, "fulfilled")
		if _, err := db.Exec(ctx,
			`UPDATE orders SET created_at = $2 WHERE id = $1`, id, at); err != nil {
			t.Fatal(err)
		}
	}

	seen := map[uuid.UUID]int{}
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		list, next, err := me.Orders(ctx, u.ID, "en", "", cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range list {
			seen[o.ID]++
		}
		if next == "" {
			break
		}
		cursor = next
	}

	if len(seen) != 6 {
		t.Errorf("saw %d of 6 orders that share a timestamp — the cursor needs "+
			"the id to break the tie", len(seen))
	}
}
