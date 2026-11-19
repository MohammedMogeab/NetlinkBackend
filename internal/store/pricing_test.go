package store_test

import (
	"context"
	"testing"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// What we charge for a package somebody builds themselves, and the floor
// nothing may be priced under.
//
// ─── Why the floor is the point ──────────────────────────────────────────
//
// The "1 giga" package sold a gigabyte for 200 while serving one cost 237,
// and nothing anywhere objected — it ran for weeks and was found by adding
// it up by hand. These tests are the thing that objects.

func onSale(t *testing.T, a *store.Admin, minorPerGB int64) store.CustomPricing {
	t.Helper()
	ctx := context.Background()

	p, err := a.SetCustomPricing(ctx, audit.System("test"), &minorPerGB, nil)
	if err != nil {
		t.Fatalf("set custom pricing to %d: %v", minorPerGB, err)
	}
	return p
}

// The four validity factors the migration seeds are there and in order.
func TestACustomPackageHasAPriceForEveryValidityTheAppOffers(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	p, err := f.pg.Admin().CustomPricing(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// CustomPackageScreen.tsx offers exactly these. A duration with no factor
	// cannot be quoted, so the two lists have to match.
	want := []int{1, 7, 30, 90}
	if len(p.Validity) != len(want) {
		t.Fatalf("got %d validity factors, want %d", len(p.Validity), len(want))
	}
	for i, days := range want {
		if p.Validity[i].Days != days {
			t.Errorf("factor %d is for %d days, want %d",
				i, p.Validity[i].Days, days)
		}
	}
}

// Nothing is on sale until somebody sets a price.
func TestCustomPackagesAreNotOnSaleUntilAPriceIsSet(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	p, err := f.pg.Admin().CustomPricing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.OnSale() {
		t.Error("custom packages are on sale with no price set")
	}

	if _, err := p.Quote(billingGB, 7); err == nil {
		t.Error("quoted a package with no price; it should refuse and say why")
	}
}

const billingGB = 1_000_000_000

// The price is what the admin typed, times the validity factor, rounded.
func TestACustomPackageIsPricedByTheGigabyteAndTheValidity(t *testing.T) {
	f := seed(t)
	a := f.pg.Admin()

	p := onSale(t, a, 30000) // 300 YER per GB

	for _, c := range []struct {
		gb, days int
		want     int64
	}{
		// 1 GB × 300 × 1.00 = 300.00
		{1, 1, 30000},
		// 5 GB × 300 × 1.15 = 1,725.00
		{5, 7, 172500},
		// 10 GB × 300 × 1.35 = 4,050.00
		{10, 30, 405000},
	} {
		got, err := p.Quote(int64(c.gb)*billingGB, c.days)
		if err != nil {
			t.Fatalf("%d GB / %d days: %v", c.gb, c.days, err)
		}
		if got != c.want {
			t.Errorf("%d GB for %d days priced at %d, want %d",
				c.gb, c.days, got, c.want)
		}
	}
}

// A duration past the longest anybody priced cannot be quoted.
//
// ─── Why this test changed ───────────────────────────────────────────────
//
// It used to assert that 14 days was refused, and while the app offered four
// fixed buttons that was right: a silent fallback to the nearest factor
// would have sold a fortnight at the week's price with nothing saying so.
//
// The app offers a slider now, so 14 days is a thing a customer can ask for,
// and the four factors are no longer a menu — they are anchors on a curve.
// Between two of them the price is the line joining them, which
// quotes_test.go pins to the riyal.
//
// Outside them nothing changed. Extrapolating past ninety days invents a
// price from a curve that stops there, and a card lasting longer than
// anything priced is the case most worth refusing rather than guessing at.
func TestAValidityPastTheLongestPricedOneIsRefused(t *testing.T) {
	f := seed(t)
	p := onSale(t, f.pg.Admin(), 30000)

	if _, err := p.Quote(billingGB, 120); err == nil {
		t.Error("quoted 120 days, which is past the 90 anybody priced")
	}

	// And a duration inside the anchors is priced rather than refused, so
	// this is not passing because quoting is simply broken.
	if _, err := p.Quote(billingGB, 14); err != nil {
		t.Errorf("refused 14 days, which sits between the 7 and the 30 that "+
			"were priced: %v", err)
	}
}

// The floor: a custom gigabyte may not sell for what it costs, or less.
func TestACustomPriceAtOrBelowCostIsRefused(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	// A gigabyte costs 150 to serve.
	standard := int64(15000)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatal(err)
	}

	for _, price := range []int64{10000, 15000} { // 100 and 150
		p := price
		if _, err := a.SetCustomPricing(ctx, actor, &p, nil); err == nil {
			t.Errorf("accepted a custom price of %d against a cost of %d — "+
				"every gigabyte sold that way loses money", price, standard)
		}
	}

	// And just above it is fine.
	above := int64(15001)
	if _, err := a.SetCustomPricing(ctx, actor, &above, nil); err != nil {
		t.Errorf("refused %d, which is above the %d cost: %v",
			above, standard, err)
	}
}

// Taking custom packages off sale has to work.
func TestCustomPackagesCanBeTakenOffSale(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()

	onSale(t, a, 30000)

	p, err := a.SetCustomPricing(ctx, audit.System("test"), nil, nil)
	if err != nil {
		t.Fatalf("take off sale: %v", err)
	}
	if p.OnSale() {
		t.Error("still on sale after the price was removed")
	}
}

// ─── Correcting a package price ──────────────────────────────────────────

// The thing that could not be done at all until now.
func TestAPackagePriceCanBeCorrected(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()

	// The real mistake: 150000 minor units is 1,500 YER for a gigabyte,
	// sitting beside a package selling the same gigabyte for 200.
	exec(t, f.pool, `UPDATE packages
	                 SET price_minor = 150000, data_limit_bytes = 1000000000
	                 WHERE id = $1`, f.pkg)

	if err := a.SetPackagePrice(ctx, audit.System("test"), f.pkg,
		30000, false); err != nil {
		t.Fatalf("correct the price: %v", err)
	}

	var after int64
	if err := f.pool.QueryRow(ctx,
		`SELECT price_minor FROM packages WHERE id = $1`, f.pkg).
		Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != 30000 {
		t.Errorf("price is %d, want 30000", after)
	}
}

// Correcting a price must not rewrite what anybody already paid.
//
// The receipt is the order, not the shop window. A customer who paid 200
// yesterday still paid 200 after the price moves today — and every figure on
// the finance screen is built from orders, so this is what keeps last month
// from changing when somebody edits a price.
func TestCorrectingAPriceDoesNotChangeWhatPastCustomersPaid(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	_, at := octoberIn(t)

	exec(t, f.pool, `UPDATE packages
	                 SET price_minor = 20000, data_limit_bytes = 1000000000
	                 WHERE id = $1`, f.pkg)

	user := financeSeed(t, f, at, 0, 0)
	order(t, f, user, at, 20000, "fulfilled")

	if err := a.SetPackagePrice(ctx, audit.System("test"), f.pkg,
		50000, false); err != nil {
		t.Fatal(err)
	}

	var paid int64
	if err := f.pool.QueryRow(ctx,
		`SELECT total_minor FROM orders WHERE user_id = $1`, user).
		Scan(&paid); err != nil {
		t.Fatal(err)
	}
	if paid != 20000 {
		t.Errorf("the past order now says %d; the customer paid 20000", paid)
	}
}

// A package price below cost is refused, and can be forced deliberately.
func TestAPackagePriceBelowCostIsRefusedUnlessAcknowledged(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	standard := int64(15000) // a gigabyte costs 150
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatal(err)
	}
	exec(t, f.pool, `UPDATE packages SET data_limit_bytes = 1000000000
	                 WHERE id = $1`, f.pkg)

	// 100 YER for a gigabyte that costs 150.
	if err := a.SetPackagePrice(ctx, actor, f.pkg, 10000, false); err == nil {
		t.Error("accepted a package priced below what it costs to serve")
	}

	// There are real reasons to want one — a promotion, a loss leader — so
	// it is possible, deliberate, and recorded.
	if err := a.SetPackagePrice(ctx, actor, f.pkg, 10000, true); err != nil {
		t.Errorf("acknowledged price was still refused: %v", err)
	}
}
