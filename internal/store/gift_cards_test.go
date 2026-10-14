package store_test

import (
	"context"
	"crypto/rand"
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
