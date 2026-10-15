package store_test

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// A code bought for somebody else must not become the buyer's own code.
//
// ─── The bug ─────────────────────────────────────────────────────────────
//
// ActiveForUser is what the Home screen and the كودي screen read. It returned
// the active card, or failing that THE NEWEST unused one.
//
// A customer buys a package, does not connect yet — so his card is 'unused' —
// then buys a second package for his brother and sends him the code. The
// brother's card is newer. From that moment the buyer's own Home screen
// showed the brother's code as his, and his own code appeared on no screen in
// the app. Nothing failed, nothing was logged, and the data he paid for was
// still there behind a code he could not see.
//
// These tests are against a real database because the fix IS the ORDER BY. A
// fake store cannot get a sort wrong.

// giftStore is the pieces needed to write cards the way a purchase does.
type giftFixture struct {
	f  *fixture
	o  *store.OrdersStore
	c  *store.Cards
	ks keys
}

type keys struct {
	hasher *code.Hasher
	vault  *code.Vault
}

func giftStore(t *testing.T) *giftFixture {
	t.Helper()
	f := seed(t)

	var hk, vk [32]byte
	if _, err := io.ReadFull(rand.Reader, hk[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(rand.Reader, vk[:]); err != nil {
		t.Fatal(err)
	}
	hasher, err := code.NewHasher(hk[:])
	if err != nil {
		t.Fatal(err)
	}
	vault, err := code.NewVault(vk[:])
	if err != nil {
		t.Fatal(err)
	}

	// One key pair for both stores. The orders store writes the card and the
	// cards store reads it back, which is the real arrangement — two different
	// keys here would fail for a reason that has nothing to do with the test.
	return &giftFixture{
		f:  f,
		o:  store.NewOrdersStore(f.pg, hasher, vault),
		c:  store.NewCardsStore(f.pg, hasher, vault),
		ks: keys{hasher: hasher, vault: vault},
	}
}

// buy issues a card through the same path a real purchase takes.
func (g *giftFixture) buy(t *testing.T, user uuid.UUID, forSomeoneElse bool) uuid.UUID {
	t.Helper()
	ctx := context.Background()

	o := orders.Order{
		ID: id(), UserID: user, Status: "pending", Quantity: 1,
		PackageID: g.f.pkg, UnitPriceMinor: 150000, TotalMinor: 150000,
		Currency: "YER", PaymentMethod: "jaib",
		ForSomeoneElse: forSomeoneElse,
		CreatedAt:      time.Now(),
	}
	if err := g.o.CreateOrder(ctx, o); err != nil {
		t.Fatal(err)
	}
	if err := g.o.RecordPayment(ctx, o.ID, "jaib",
		"ref-"+o.ID.String()[:8], 150000); err != nil {
		t.Fatal(err)
	}
	if err := g.o.SetOrderStatus(ctx, o.ID, "paid"); err != nil {
		t.Fatal(err)
	}

	// Read the order back rather than reusing the struct, because that is what
	// Fulfil does: the card is written in a later request from a payment
	// webhook, and the flag has to have survived the round trip through the
	// orders table to be there at all.
	stored, err := g.o.OrderByID(ctx, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ForSomeoneElse != forSomeoneElse {
		t.Fatalf("the order came back with forSomeoneElse=%v, want %v. "+
			"The flag did not survive the write, so fulfilment can never see it.",
			stored.ForSomeoneElse, forSomeoneElse)
	}

	in := issueFor(stored, g.f.pkg)
	in.ForSomeoneElse = stored.ForSomeoneElse

	cardID, err := g.o.IssueCard(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	return cardID
}

// TestAGiftDoesNotTakeOverTheBuyersHomeScreen is the regression.
//
// Mutation to prove it: remove `c.for_someone_else` from the ORDER BY in
// ActiveForUser and this fails with the brother's card id.
func TestAGiftDoesNotTakeOverTheBuyersHomeScreen(t *testing.T) {
	g := giftStore(t)
	ctx := context.Background()
	buyer := newUser(t, g.f)

	// His own, bought first and never connected with — so it stays 'unused',
	// which is the state that made this bug reachable.
	own := g.buy(t, buyer, false)

	// The brother's, bought afterwards. Newer by created_at, which is exactly
	// what the old ordering preferred.
	gift := g.buy(t, buyer, true)

	rec, err := g.c.ActiveForUser(ctx, buyer, "en")
	if err != nil {
		t.Fatalf("ActiveForUser: %v", err)
	}

	if rec.Card.ID == gift {
		t.Fatalf("Home shows the gift card %s.\n"+
			"The buyer's own code %s is now on no screen in the app, and the "+
			"data he paid for is behind it.", gift, own)
	}
	if rec.Card.ID != own {
		t.Fatalf("Home shows %s, want the buyer's own card %s", rec.Card.ID, own)
	}
}

// The buyer's own card still wins once it is active, which is the ordinary
// case and the one that must not regress while fixing the other.
func TestAnActiveCardStillWinsOverAGift(t *testing.T) {
	g := giftStore(t)
	ctx := context.Background()
	buyer := newUser(t, g.f)

	own := g.buy(t, buyer, false)
	if _, err := g.f.pool.Exec(ctx,
		`UPDATE cards SET status = 'active', activated_at = now(),
		                  expires_at = now() + interval '30 days'
		 WHERE id = $1`, own); err != nil {
		t.Fatal(err)
	}

	g.buy(t, buyer, true)

	rec, err := g.c.ActiveForUser(ctx, buyer, "en")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Card.ID != own {
		t.Errorf("Home shows %s, want the active card %s", rec.Card.ID, own)
	}
}

// TestAGiftIsStillShownWhenItIsTheOnlyCard is why this is a sort and not a
// filter.
//
// Somebody can buy for his brother before ever buying for himself. A WHERE
// clause would leave him looking at "you have no package" while holding a code
// he paid for — a worse bug than the one being fixed, and introduced by the
// fix.
func TestAGiftIsStillShownWhenItIsTheOnlyCard(t *testing.T) {
	g := giftStore(t)
	buyer := newUser(t, g.f)

	gift := g.buy(t, buyer, true)

	rec, err := g.c.ActiveForUser(context.Background(), buyer, "en")
	if err != nil {
		t.Fatalf("ActiveForUser: %v, but this customer owns a card he paid for", err)
	}
	if rec.Card.ID != gift {
		t.Errorf("got %s, want the only card there is, %s", rec.Card.ID, gift)
	}
}

// The flag reaches the app, so a list of codes can say which one is a gift.
//
// Without this the screen built on top of it shows four identical rows and the
// customer is back to not knowing which code is his.
func TestTheCardSaysWhetherItWasBoughtForSomebodyElse(t *testing.T) {
	g := giftStore(t)
	ctx := context.Background()
	buyer := newUser(t, g.f)

	own := g.buy(t, buyer, false)
	gift := g.buy(t, buyer, true)

	for _, tc := range []struct {
		name string
		card uuid.UUID
		want bool
	}{
		{"his own", own, false},
		{"the gift", gift, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, err := g.c.ByID(ctx, tc.card, "en")
			if err != nil {
				t.Fatal(err)
			}
			if rec.Card.ForSomeoneElse != tc.want {
				t.Errorf("ForSomeoneElse = %v, want %v",
					rec.Card.ForSomeoneElse, tc.want)
			}
		})
	}
}

// The package name on a card follows the caller's language.
//
// ─── What this is about ──────────────────────────────────────────────────
//
// cardColumns read `pk.name ->> 'ar'` with no fallback to the caller's
// locale, so every card in the app showed its package name in Arabic — "1
// غيغا" sitting in an English list of codes, and the same in all eight of
// the other languages the app now ships.
//
// It was invisible for the usual reason: the orders query and the
// notifications query both take a locale, so the SAME package name was
// correct on the transactions screen and wrong on the codes screen. Anyone
// comparing the two would assume the codes screen was simply untranslated.
func TestACardsPackageNameFollowsTheRequestedLanguage(t *testing.T) {
	g := giftStore(t)
	ctx := context.Background()
	buyer := newUser(t, g.f)

	// The fixture package is {"en":"5 GB"}. Give it an Arabic name too, so
	// the two locales have genuinely different answers to choose between.
	if _, err := g.f.pool.Exec(ctx,
		`UPDATE packages SET name = '{"en":"5 GB","ar":"٥ غيغا"}' WHERE id = $1`,
		g.f.pkg); err != nil {
		t.Fatal(err)
	}

	card := g.buy(t, buyer, false)

	for _, tc := range []struct {
		locale string
		want   string
	}{
		{"en", "5 GB"},
		{"ar", "٥ غيغا"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			rec, err := g.c.ByID(ctx, card, tc.locale)
			if err != nil {
				t.Fatal(err)
			}
			if rec.Card.PackageName != tc.want {
				t.Errorf("locale %q gave package name %q, want %q",
					tc.locale, rec.Card.PackageName, tc.want)
			}
		})
	}

	// A language we hold no name for falls back to English, not to Arabic.
	// Swedish has no key here, and a Swedish speaker can read "5 GB".
	rec, err := g.c.ByID(ctx, card, "sv")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Card.PackageName != "5 GB" {
		t.Errorf("an unknown locale gave %q, want the English name", rec.Card.PackageName)
	}
}

// ─── The customers screen ────────────────────────────────────────────────

// What the dashboard shows about a customer, and the arithmetic behind it.
//
// ─── Why this is tested against a real database ──────────────────────────
//
// The whole value of the screen is three aggregates — cards held, data left,
// money spent — and every one of them is a subquery that can be wrong in a
// way that still renders. A join instead of a subquery multiplies rows and
// inflates the spend; counting every card instead of live ones tells support
// a customer has eleven codes when two of them were replaced by top-ups.
//
// A fake store cannot get SQL arithmetic wrong, so a fake store proves
// nothing here.
func TestTheCustomersScreenCountsWhatItSays(t *testing.T) {
	g := giftStore(t)
	ctx := context.Background()
	a := g.f.pg.Admin()
	buyer := newUser(t, g.f)

	// Two live cards and one that a top-up replaced. The replaced one must
	// not be counted as held, and its balance must not be counted as left.
	live := g.buy(t, buyer, false)
	g.buy(t, buyer, true)
	dead := g.buy(t, buyer, false)

	// Both columns, because cards_replaced_points_forward refuses a replaced
	// card with no successor. The first draft of this test set only the
	// status and the database stopped it — which is the constraint doing
	// exactly its job: a replaced card that points nowhere is a customer
	// whose balance went somewhere nobody can name.
	if _, err := g.f.pool.Exec(ctx,
		`UPDATE cards SET status = 'replaced', replaced_by_card_id = $2
		 WHERE id = $1`, dead, live); err != nil {
		t.Fatal(err)
	}

	rows, total, err := a.ListCustomers(ctx, "", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total < 1 {
		t.Fatalf("total = %d, want at least the customer we just made", total)
	}

	var got *store.CustomerRow
	for i := range rows {
		if rows[i].ID == buyer {
			got = &rows[i]
		}
	}
	if got == nil {
		t.Fatal("the customer we just created is not in the list")
	}

	if got.LiveCards != 2 {
		t.Errorf("liveCards = %d, want 2 — a replaced card is not one the "+
			"customer holds, and counting it tells support they have a code "+
			"that stopped working", got.LiveCards)
	}

	// Three purchases at 150000 each. IssueCard marks the order fulfilled in
	// the same transaction that writes the card — orders.go:274 — so all
	// three count.
	//
	// The first draft of this test asserted zero, on the assumption that buy()
	// left the orders at 'paid'. It did not; the test was wrong and the code
	// was right. Worth leaving the correction visible: "spent" is the one
	// number on this screen somebody will quote back to a customer, and a
	// test that agrees with a wrong guess is worse than no test.
	if got.SpentMinor != 450000 {
		t.Errorf("spent = %d, want 450000 (3 fulfilled orders at 150000)",
			got.SpentMinor)
	}

	// And a card that was replaced must not add its balance to what is left.
	if got.DataRemaining == nil {
		t.Fatal("dataRemaining is nil, but no card here is unlimited")
	}
	if want := int64(2) << 30; *got.DataRemaining != want {
		t.Errorf("dataRemaining = %d, want %d — two live cards at 1 GiB. "+
			"Counting the replaced one would tell support the customer has "+
			"data behind a code that stopped working.", *got.DataRemaining, want)
	}
}

// Searching is how anybody reaches a customer at all.
func TestCustomersCanBeFoundByPhoneAndName(t *testing.T) {
	g := giftStore(t)
	ctx := context.Background()
	a := g.f.pg.Admin()
	buyer := newUser(t, g.f)

	var name, phone string
	if err := g.f.pool.QueryRow(ctx,
		`SELECT full_name, phone_e164 FROM users WHERE id = $1`, buyer).
		Scan(&name, &phone); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		what  string
		query string
	}{
		{"the whole phone number", phone},
		// The last digits are what somebody reads off a support chat.
		{"part of the phone number", phone[len(phone)-6:]},
		{"the name", name},
	} {
		t.Run(tc.what, func(t *testing.T) {
			rows, _, err := a.ListCustomers(ctx, tc.query, "", 50, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range rows {
				if r.ID == buyer {
					return
				}
			}
			t.Errorf("searching %q did not find the customer", tc.query)
		})
	}
}

// The detail screen shows every card, including the dead ones.
//
// "Where did my gigabytes go" is answered by the replaced card sitting above
// the current one, so filtering history out of the history would remove the
// reason to open the page.
func TestACustomersDetailKeepsTheirWholeCardHistory(t *testing.T) {
	g := giftStore(t)
	ctx := context.Background()
	a := g.f.pg.Admin()
	buyer := newUser(t, g.f)

	live := g.buy(t, buyer, false)
	dead := g.buy(t, buyer, false)
	if _, err := g.f.pool.Exec(ctx,
		`UPDATE cards SET status = 'replaced', replaced_by_card_id = $2
		 WHERE id = $1`, dead, live); err != nil {
		t.Fatal(err)
	}

	d, err := a.CustomerByID(ctx, buyer, "en")
	if err != nil {
		t.Fatal(err)
	}

	if len(d.Cards) != 2 {
		t.Fatalf("%d cards on the detail screen, want 2 including the replaced one", len(d.Cards))
	}
	if d.LiveCards != 1 {
		t.Errorf("liveCards = %d, want 1", d.LiveCards)
	}

	seen := map[uuid.UUID]string{}
	for _, c := range d.Cards {
		seen[c.ID] = c.Status
	}
	if seen[live] != "unused" {
		t.Errorf("the live card reads %q", seen[live])
	}
	if seen[dead] != "replaced" {
		t.Errorf("the replaced card reads %q", seen[dead])
	}
}

// A customer who does not exist is not found, rather than an empty page.
func TestAnUnknownCustomerIsNotFound(t *testing.T) {
	g := giftStore(t)
	_, err := g.f.pg.Admin().CustomerByID(context.Background(), uuid.New(), "en")
	if !errors.Is(err, store.ErrNoUser) {
		t.Errorf("got %v, want ErrNoUser", err)
	}
}
