package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// A price promised for a package somebody built himself.
//
// ─── What these are guarding ─────────────────────────────────────────────
//
// A quote is the only place in the system where a price is decided once and
// charged later. Everything that can go wrong with that shape is here: the
// promise outliving the rate behind it, the same promise spent twice, and
// one customer spending another's.

const aDay = 86400

func quotedUser(t *testing.T, f *fixture) uuid.UUID {
	t.Helper()
	return financeSeed(t, f, time.Now(), 0, 0)
}

// onSale with a cost under it, which the price floor requires.
func sellingAt(t *testing.T, f *fixture, costPerGB, pricePerGB int64) {
	t.Helper()
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	if _, err := a.SetPolicy(ctx, actor, &costPerGB); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetCustomPricing(ctx, actor, &pricePerGB, nil); err != nil {
		t.Fatal(err)
	}
}

// The price a customer is quoted is the price the dashboard showed.
//
// Both go through CustomPricing.Quote. A second implementation on either
// side is how the number an admin approved and the number a customer is
// charged begin to differ, which is the kind of difference nobody notices
// until a month of them is added up.
func TestAQuoteChargesWhatTheDashboardSaysItWill(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	sellingAt(t, f, 15000, 22500) // costs 150, sells for 225

	user := quotedUser(t, f)

	q, err := f.pg.CreateQuote(ctx, store.QuoteRequest{
		UserID:          user,
		DataBytes:       billingGB,
		ValiditySeconds: aDay,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1 GB x 225 x 1.00, rounded to the nearest fifty.
	if q.UnitPriceMinor != 22500 {
		t.Errorf("quoted %d for one gigabyte for a day, want 22500",
			q.UnitPriceMinor)
	}

	// And the same number the admin screen's example table would print.
	pricing, err := f.pg.Admin().CustomPricing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	shown, err := pricing.Quote(billingGB, 1)
	if err != nil {
		t.Fatal(err)
	}
	if shown != q.UnitPriceMinor {
		t.Errorf("the dashboard would show %d and the customer is charged %d",
			shown, q.UnitPriceMinor)
	}
}

// A duration between two priced ones is priced on the line between them.
//
// The app's duration used to be four buttons and is now a slider, so 14 days
// is a thing a customer can ask for. Refusing it would make most of the
// slider dead; guessing at it would sell a fortnight at the week's price.
func TestADurationBetweenTwoPricedOnesIsPricedBetweenThem(t *testing.T) {
	f := seed(t)
	sellingAt(t, f, 15000, 22500)

	pricing, err := f.pg.Admin().CustomPricing(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// Seeded: 7 days is 1.15, 30 days is 1.35.
	//   1.15 + (14-7)/(30-7) x (1.35-1.15) = 1.2108...
	got, err := pricing.FactorFor(14)
	if err != nil {
		t.Fatal(err)
	}
	if got != 12108 {
		t.Errorf("14 days priced at %d bps, want 12108 — between the 11500 "+
			"of a week and the 13500 of a month", got)
	}

	// The anchors themselves are untouched by the interpolation.
	for _, c := range []struct{ days, want int }{
		{1, 10000}, {7, 11500}, {30, 13500}, {90, 16000},
	} {
		got, err := pricing.FactorFor(c.days)
		if err != nil {
			t.Fatalf("%d days: %v", c.days, err)
		}
		if got != c.want {
			t.Errorf("%d days is %d bps, want the %d that was set",
				c.days, got, c.want)
		}
	}
}

// Past the longest priced duration it is still refused.
//
// Extrapolating from a curve that stops at ninety days invents a price, and
// a card lasting longer than anything priced is the case most worth refusing
// rather than guessing at.
func TestALongerCardThanAnybodyPricedIsRefused(t *testing.T) {
	f := seed(t)
	sellingAt(t, f, 15000, 22500)

	pricing, err := f.pg.Admin().CustomPricing(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pricing.FactorFor(120); err == nil {
		t.Error("priced 120 days, which is past the 90 anybody set a factor for")
	}
}

// A quote stops being good.
func TestAnExpiredQuoteCannotBeSpent(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	sellingAt(t, f, 15000, 22500)

	user := quotedUser(t, f)
	q, err := f.pg.CreateQuote(ctx, store.QuoteRequest{
		UserID:          user,
		DataBytes:       billingGB,
		ValiditySeconds: aDay,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pushed into the past rather than waiting fifteen minutes for it.
	// created_at moves with it, because quotes_expiry_after_creation refuses
	// a row that expired before it was made — which is the constraint doing
	// its job, not something to work around.
	exec(t, f.pool,
		`UPDATE package_quotes
		    SET created_at = now() - interval '20 minutes',
		        expires_at = now() - interval '1 minute'
		  WHERE id = $1`, q.ID)

	if _, err := f.pg.QuoteFor(ctx, q.ID, user); !errors.Is(err, store.ErrQuoteGone) {
		t.Errorf("spent an expired quote, got %v", err)
	}
}

// One customer cannot spend another customer's price.
//
// The check is in the query, so this is really asserting that nobody has
// since moved it out into a caller where the next caller can forget it.
func TestAQuoteBelongsToTheCustomerWhoAskedForIt(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	sellingAt(t, f, 15000, 22500)

	mine := quotedUser(t, f)
	yours := financeSeed(t, f, time.Now().Add(-time.Hour), 0, 0)

	q, err := f.pg.CreateQuote(ctx, store.QuoteRequest{
		UserID:          mine,
		DataBytes:       billingGB,
		ValiditySeconds: aDay,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.pg.QuoteFor(ctx, q.ID, yours); !errors.Is(err, store.ErrQuoteGone) {
		t.Errorf("one customer read another's quote, got %v", err)
	}

	// And the owner still can, so the test above is not passing because the
	// quote is simply broken.
	if _, err := f.pg.QuoteFor(ctx, q.ID, mine); err != nil {
		t.Errorf("the customer who asked for it cannot use it: %v", err)
	}
}

// A promise buys one card.
//
// Without the unique index and the conditional update behind it, replaying
// one quote into a second order is a second card at a price promised once —
// and the replay needs nothing but the id the app was already given.
func TestAQuoteCanOnlyBeSpentOnce(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	sellingAt(t, f, 15000, 22500)

	user := quotedUser(t, f)
	q, err := f.pg.CreateQuote(ctx, store.QuoteRequest{
		UserID:          user,
		DataBytes:       5 * billingGB,
		ValiditySeconds: 7 * aDay,
	})
	if err != nil {
		t.Fatal(err)
	}

	os := ordersStore(t, f)
	quoteID := q.ID

	first := orders.Order{
		ID: uuid.New(), UserID: user, Status: "pending", Quantity: 1,
		PackageID: store.CustomPackageID, QuoteID: &quoteID,
		UnitPriceMinor: q.UnitPriceMinor, TotalMinor: q.TotalMinor,
		Currency: q.Currency, PaymentMethod: "manual", CreatedAt: time.Now(),
	}
	if err := os.CreateOrder(ctx, first); err != nil {
		t.Fatalf("the first order against a fresh quote: %v", err)
	}

	second := first
	second.ID = uuid.New()
	if err := os.CreateOrder(ctx, second); err == nil {
		t.Error("the same quote bought a second card at a price promised once")
	}

	// The losing order must not be left behind either: a row with a price
	// and no quote is one somebody would later try to fulfil.
	var n int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM orders WHERE id = $1`, second.ID).
		Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("the refused order was written anyway")
	}
}

// The custom package row exists, and both packages agree on its id.
//
// store.CustomPackageID and orders.CustomPackageID are deliberately separate
// constants so that orders keeps no dependency on store. Separate constants
// drift; this is what stops them.
func TestTheCustomPackageIsRealAndBothPackagesAgreeOnIt(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	if store.CustomPackageID != orders.CustomPackageID {
		t.Fatalf("store says %s and orders says %s",
			store.CustomPackageID, orders.CustomPackageID)
	}

	var active bool
	if err := f.pool.QueryRow(ctx,
		`SELECT is_active FROM packages WHERE id = $1`,
		store.CustomPackageID).Scan(&active); err != nil {
		t.Fatalf("the custom package row is missing: %v", err)
	}
	if active {
		t.Error("the custom package is on sale; it would appear in the " +
			"catalogue as a package with no data and no price")
	}
}

// Nothing can be quoted before somebody sets a price.
func TestNothingIsQuotedUntilACustomPriceIsSet(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	user := quotedUser(t, f)
	if _, err := f.pg.CreateQuote(ctx, store.QuoteRequest{
		UserID:          user,
		DataBytes:       billingGB,
		ValiditySeconds: aDay,
	}); err == nil {
		t.Error("quoted a price before anybody had decided one")
	}
}

// What a promise costs us is recorded when it is made.
//
// The standard rate moves. A quote honoured after it moves was priced under
// the old one, and without this column there is no way to say so afterwards
// — the margin on that order would look wrong and be unexplainable.
func TestAQuoteRecordsWhatItCostUsAtTheTime(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	sellingAt(t, f, 15000, 22500)

	user := quotedUser(t, f)
	q, err := f.pg.CreateQuote(ctx, store.QuoteRequest{
		UserID:          user,
		DataBytes:       2 * billingGB,
		ValiditySeconds: aDay,
	})
	if err != nil {
		t.Fatal(err)
	}

	if q.CostMinor == nil {
		t.Fatal("no cost was recorded against the quote")
	}
	if *q.CostMinor != 30000 { // 2 GB at 150
		t.Errorf("recorded a cost of %d, want 30000", *q.CostMinor)
	}
}
