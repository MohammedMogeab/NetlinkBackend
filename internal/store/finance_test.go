package store_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The money screen, and the one property that decides whether anybody can
// trust it.
//
// ─── Why the first test compares against Preview ─────────────────────────
//
// Because the finance screen sits beside the invoices. If it says an operator
// cost 9,200 and their statement says 9,198, somebody has to work out which
// is wrong — and the honest answer would be "neither, they round at different
// grains", which is not an answer anybody accepts about money.
//
// So the arithmetic is deliberately the same arithmetic, and this is the test
// that keeps it the same. It is the reason Finance.pricedUsage groups by day
// AND router when summing by day alone would have been shorter.

// octoberIn returns a fixed month in the billing zone, so the tests do not
// drift into a different month depending on when they run.
func octoberIn(t *testing.T) (store.Period, time.Time) {
	t.Helper()
	loc := billing.MustLocation()
	p := store.MonthPeriod(2026, time.October)
	// A moment comfortably inside the month, for writing usage rows.
	return p, time.Date(2026, time.October, 15, 12, 0, 0, 0, loc)
}

// financePhone hands out a distinct phone number per buyer.
//
// users.phone_e164 has a CHECK that it is digits, and a UNIQUE index. A uuid
// sliced into the number satisfies neither — it contains letters and dashes,
// and the leading characters of a v7 uuid are a timestamp two rows made in the
// same millisecond would share.
var financePhone atomic.Int64

// financeSeed adds a buyer, a rate and some usage to the standard fixture.
func financeSeed(t *testing.T, f *fixture, at time.Time, bytes int64, rate int64) uuid.UUID {
	t.Helper()

	user := id()
	// phone_hash carries the whole uuid, not its first characters: that column
	// is unique too, and the leading characters of a v7 uuid are a timestamp
	// two rows made in the same millisecond would share.
	exec(t, f.pool, `INSERT INTO users
	                 (id, phone_e164, phone_hash, full_name, role, status,
	                  password_hash)
	                 VALUES ($1, $2, $3, 'Buyer', 'customer', 'active', 'x')`,
		user, fmt.Sprintf("+9677%08d", financePhone.Add(1)%100000000),
		[]byte("hash-"+user.String()))

	exec(t, f.pool, `UPDATE cards SET owner_user_id = $1 WHERE id = $2`, user, f.card)

	if rate > 0 {
		exec(t, f.pool, `INSERT INTO operator_rates
		                 (id, operator_id, minor_per_gb, currency, effective_from)
		                 VALUES ($1, $2, $3, 'YER', $4)`,
			id(), f.operator, rate, "2026-10-01")
	}

	if bytes > 0 {
		exec(t, f.pool, `INSERT INTO usage_events
		                 (time, card_id, router_id, operator_id, session_id,
		                  delta_in_bytes, delta_out_bytes, delta_seconds)
		                 VALUES ($1, $2, $3, $4, $5, $6, 0, 60)`,
			at, f.card, f.routerA, f.operator, id(), bytes)
	}

	return user
}

// order writes a purchase. status is given so the "pending orders are not
// revenue" case can be written without a second helper.
func order(t *testing.T, f *fixture, user uuid.UUID, at time.Time,
	minor int64, status string) {
	t.Helper()

	exec(t, f.pool, `INSERT INTO orders
	                 (id, user_id, status, package_id, quantity,
	                  unit_price_minor, total_minor, currency, payment_method,
	                  created_at)
	                 VALUES ($1, $2, $3, $4, 1, $5, $5, 'YER', 'manual', $6)`,
		id(), user, status, f.pkg, minor, at)
}

// THE test. The finance screen and the invoice must reach the same number.
func TestTheFinanceScreenAgreesWithTheInvoice(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	// An awkward byte count on purpose: one that does not divide cleanly by a
	// gigabyte, so rounding has somewhere to go wrong.
	const bytes = 1_234_567_891
	const rate = 34000 // 340 YER/GB, the real منصور rate

	financeSeed(t, f, at, bytes, rate)

	// A second day, and a SECOND ROUTER on the same day.
	//
	// Both matter. The second day proves the month is not priced as one lump.
	// The second router proves the grain is day-AND-router: an invoice has a
	// line per router per day and rounds each one, so a finance screen that
	// grouped by day alone would round two half-units into one and disagree
	// with the invoice by a unit or two — exactly the kind of difference
	// nobody can explain later.
	for _, u := range []struct {
		at     time.Time
		router uuid.UUID
		bytes  int64
	}{
		{at.AddDate(0, 0, 1), f.routerA, 987_654_321},
		{at, f.routerB, 555_555_555},
		{at.AddDate(0, 0, 1), f.routerB, 333_333_333},
	} {
		exec(t, f.pool, `INSERT INTO usage_events
		                 (time, card_id, router_id, operator_id, session_id,
		                  delta_in_bytes, delta_out_bytes, delta_seconds)
		                 VALUES ($1, $2, $3, $4, $5, $6, 0, 60)`,
			u.at, f.card, u.router, f.operator, id(), u.bytes)
	}

	invoice, err := f.pg.Admin().Preview(ctx, f.operator,
		store.StatementPeriod{Start: period.Start, End: period.End})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}

	data, err := f.pg.Finance().Overview(ctx, period, "en")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}

	if data.Summary.CostMinor != invoice.AmountMinor {
		t.Errorf("finance says the month cost %d, the invoice says %d — "+
			"these sit on screens next to each other and must agree",
			data.Summary.CostMinor, invoice.AmountMinor)
	}
	if data.Summary.Bytes != invoice.TotalBytes {
		t.Errorf("finance counted %d bytes, the invoice counted %d",
			data.Summary.Bytes, invoice.TotalBytes)
	}

	if len(data.Operators) != 1 {
		t.Fatalf("got %d operators, want 1", len(data.Operators))
	}
	if data.Operators[0].CostMinor != invoice.AmountMinor {
		t.Errorf("the operator row says %d, the invoice says %d",
			data.Operators[0].CostMinor, invoice.AmountMinor)
	}
}

// The bug this whole screen exists for: a package sold for less than it costs
// to serve.
func TestAPackageSoldBelowCostShowsANegativeMargin(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	// Exactly the live situation found in October: a 200 YER package served by
	// an operator charging 340 YER/GB.
	user := financeSeed(t, f, at, billing.BytesPerGB, 34000)
	order(t, f, user, at, 20000, "fulfilled")

	data, err := f.pg.Finance().Overview(ctx, period, "en")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}

	if data.Summary.RevenueMinor != 20000 {
		t.Errorf("revenue %d, want 20000", data.Summary.RevenueMinor)
	}
	if data.Summary.CostMinor != 34000 {
		t.Errorf("cost %d, want 34000", data.Summary.CostMinor)
	}
	if got := data.Summary.MarginMinor(); got != -14000 {
		t.Errorf("margin %d, want -14000 — this is the number nobody could see", got)
	}
	if got := data.Summary.BlendedMinorPerGB(); got != 34000 {
		t.Errorf("blended cost %d per GB, want 34000", got)
	}

	var found bool
	for _, p := range data.Packages {
		if p.PackageID != f.pkg {
			continue
		}
		found = true
		if p.RevenueMinor-p.CostMinor >= 0 {
			t.Errorf("package margin %d, want negative",
				p.RevenueMinor-p.CostMinor)
		}
	}
	if !found {
		t.Error("the package that lost money is not in the package table")
	}
}

// An order that was never paid is not revenue.
func TestOnlyFulfilledOrdersCountAsRevenue(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	user := financeSeed(t, f, at, 0, 0)
	order(t, f, user, at, 20000, "fulfilled")
	order(t, f, user, at, 99900, "pending")
	order(t, f, user, at, 50000, "cancelled")

	data, err := f.pg.Finance().Overview(ctx, period, "en")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}

	if data.Summary.RevenueMinor != 20000 {
		t.Errorf("revenue %d, want 20000 — a pending order is not money",
			data.Summary.RevenueMinor)
	}
	if data.Summary.Orders != 1 {
		t.Errorf("orders %d, want 1", data.Summary.Orders)
	}
}

// Traffic with no agreed rate is left unpriced and SAID to be unpriced.
//
// Billing it at zero would make the month look settled for nothing, which is
// the same refusal BuildStatement makes. The difference here is that the
// finance screen still has to render, so the total is short — and the count
// is what stops the screen implying it is complete.
func TestTrafficWithNoRateIsNotSilentlyFree(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	financeSeed(t, f, at, billing.BytesPerGB, 0) // no rate at all

	data, err := f.pg.Finance().Overview(ctx, period, "en")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}

	if data.Summary.CostMinor != 0 {
		t.Errorf("cost %d, want 0 — there is no rate to price it with",
			data.Summary.CostMinor)
	}
	if data.Summary.RatelessOperators != 1 {
		t.Errorf("ratelessOperators %d, want 1 — otherwise the screen shows a "+
			"confident total that is missing a whole operator",
			data.Summary.RatelessOperators)
	}
	if data.Summary.Bytes != billing.BytesPerGB {
		t.Errorf("bytes %d, want %d: the traffic happened either way",
			data.Summary.Bytes, int64(billing.BytesPerGB))
	}
	if len(data.Operators) != 1 || !data.Operators[0].Rateless {
		t.Error("the operator row does not say its traffic could not be priced")
	}
}

// Every day of the month appears, including the empty ones.
func TestTheChartHasEveryDayOfTheMonth(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	user := financeSeed(t, f, at, billing.BytesPerGB, 15000)
	order(t, f, user, at, 20000, "fulfilled")

	data, err := f.pg.Finance().Overview(ctx, period, "en")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}

	// October has 31 days. A chart that omitted the quiet ones would draw a
	// straight line through an outage.
	if len(data.Days) != 31 {
		t.Fatalf("got %d days, want 31", len(data.Days))
	}

	var revenue, cost int64
	for _, d := range data.Days {
		revenue += d.RevenueMinor
		cost += d.CostMinor
	}
	if revenue != data.Summary.RevenueMinor {
		t.Errorf("the daily rows add to %d, the summary says %d",
			revenue, data.Summary.RevenueMinor)
	}
	if cost != data.Summary.CostMinor {
		t.Errorf("the daily costs add to %d, the summary says %d",
			cost, data.Summary.CostMinor)
	}
}

// Usage outside the month is not in the month.
func TestUsageFromAnotherMonthIsNotCounted(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	financeSeed(t, f, at, billing.BytesPerGB, 15000)

	// A gigabyte in September, which must not appear in October's cost. The
	// boundary is computed in Asia/Aden; in UTC this instant is still
	// September, which is exactly the three-hour error billing.Zone exists
	// to prevent.
	exec(t, f.pool, `INSERT INTO usage_events
	                 (time, card_id, router_id, operator_id, session_id,
	                  delta_in_bytes, delta_out_bytes, delta_seconds)
	                 VALUES ($1, $2, $3, $4, $5, $6, 0, 60)`,
		at.AddDate(0, -1, 0), f.card, f.routerA, f.operator, id(),
		int64(billing.BytesPerGB))

	data, err := f.pg.Finance().Overview(ctx, period, "en")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}

	if data.Summary.Bytes != billing.BytesPerGB {
		t.Errorf("bytes %d, want %d — September leaked into October",
			data.Summary.Bytes, int64(billing.BytesPerGB))
	}
}

// ─── The drill-downs ─────────────────────────────────────────────────────

// Where one customer's data went, and what each operator charged for it.
//
// This is the roaming case, which is the whole product and the whole problem:
// one code, one balance, spent across operators whose prices differ by more
// than twice. A customer can pay 200 YER and cost 340 without anybody seeing
// it, and this is the query that sees it.
func TestOneCustomersDataIsSplitByTheOperatorThatServedIt(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	// Two operators at different prices: the real spread, 150 against 340.
	cheap := f.operator
	user := financeSeed(t, f, at, 0, 15000)

	dear := id()
	dearSite := id()
	dearRouter := id()
	exec(t, f.pool, `INSERT INTO operators (id, legal_name, status)
	                 VALUES ($1, 'منصور', 'active')`, dear)
	exec(t, f.pool, `INSERT INTO sites (id, operator_id, name, city)
	                 VALUES ($1, $2, 'Dear Site', 'Taiz')`, dearSite, dear)
	exec(t, f.pool, `INSERT INTO routers
	                 (id, site_id, operator_id, name, nas_identifier, status)
	                 VALUES ($1, $2, $3, 'R-dear', 'R-dear', 'live')`,
		dearRouter, dearSite, dear)
	exec(t, f.pool, `INSERT INTO operator_rates
	                 (id, operator_id, minor_per_gb, currency, effective_from)
	                 VALUES ($1, $2, 34000, 'YER', '2026-10-01')`, id(), dear)

	// He pays 200 YER, then spends a quarter of a gigabyte at each.
	order(t, f, user, at, 20000, "fulfilled")
	for _, u := range []struct {
		router, operator uuid.UUID
	}{{f.routerA, cheap}, {dearRouter, dear}} {
		exec(t, f.pool, `INSERT INTO usage_events
		                 (time, card_id, router_id, operator_id, session_id,
		                  delta_in_bytes, delta_out_bytes, delta_seconds)
		                 VALUES ($1, $2, $3, $4, $5, 250000000, 0, 60)`,
			at, f.card, u.router, u.operator, id())
	}

	split, paid, err := f.pg.Finance().CustomerUsage(ctx, user, period)
	if err != nil {
		t.Fatalf("customer usage: %v", err)
	}

	if paid != 20000 {
		t.Errorf("paid %d, want 20000", paid)
	}
	if len(split) != 2 {
		t.Fatalf("got %d operators, want 2", len(split))
	}

	// Sorted by cost, so the expensive one is first — which is the point of
	// the ordering: the row that explains the bill is at the top.
	if split[0].CostMinor != 8500 {
		t.Errorf("the expensive operator cost %d, want 8500 (0.25 GB × 34000)",
			split[0].CostMinor)
	}
	if split[1].CostMinor != 3750 {
		t.Errorf("the cheap operator cost %d, want 3750 (0.25 GB × 15000)",
			split[1].CostMinor)
	}

	// Half a gigabyte sold at 200 YER cost 122.50. The same half gigabyte
	// entirely at the cheap operator would have cost 75.
	var cost int64
	for _, o := range split {
		cost += o.CostMinor
	}
	if cost != 12250 {
		t.Errorf("total cost %d, want 12250", cost)
	}
}

// Who drove one operator's bill, priced the way their invoice prices it.
func TestTheCustomersAtAnOperatorAddUpToItsBill(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	financeSeed(t, f, at, 400000000, 15000)

	// A second customer with their own card at the same operator, so the
	// list has somebody to sort.
	other := id()
	otherCard := id()
	exec(t, f.pool, `INSERT INTO users
	                 (id, phone_e164, phone_hash, full_name, role, status,
	                  password_hash)
	                 VALUES ($1, $2, $3, 'Second Buyer', 'customer', 'active', 'x')`,
		other, fmt.Sprintf("+9677%08d", financePhone.Add(1)%100000000),
		[]byte("hash-"+other.String()))
	exec(t, f.pool, `INSERT INTO cards
	                 (id, code_mac, code_lookup, realm, status, package_id,
	                  owner_user_id)
	                 VALUES ($1, $2, $3, 'nl', 'active', $4, $5)`,
		otherCard, []byte("mac2"), []byte("lookup-value-17b"), f.pkg, other)
	exec(t, f.pool, `INSERT INTO usage_events
	                 (time, card_id, router_id, operator_id, session_id,
	                  delta_in_bytes, delta_out_bytes, delta_seconds)
	                 VALUES ($1, $2, $3, $4, $5, 600000000, 0, 60)`,
		at, otherCard, f.routerA, f.operator, id())

	list, err := f.pg.Finance().CustomersAt(ctx, f.operator, period)
	if err != nil {
		t.Fatalf("customers at operator: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d customers, want 2", len(list))
	}

	// Biggest first: the row that explains the bill.
	if list[0].FullName != "Second Buyer" {
		t.Errorf("first row is %q, want the customer who used the most",
			list[0].FullName)
	}

	// And the column adds up to the invoice, which is what makes it usable in
	// a conversation with the operator.
	invoice, err := f.pg.Admin().Preview(ctx, f.operator,
		store.StatementPeriod{Start: period.Start, End: period.End})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}

	var total int64
	for _, c := range list {
		total += c.CostMinor
	}
	if total != invoice.AmountMinor {
		t.Errorf("the customers add up to %d, the invoice says %d",
			total, invoice.AmountMinor)
	}
}

// Unpriced traffic must not make a gigabyte look cheaper than it is.
//
// The screen's headline cost per GB is what a package price has to beat. An
// operator with no agreed rate contributes no cost, so including its bytes in
// the denominator spreads a real bill over traffic nobody billed — and reports
// a cheaper gigabyte than anybody is paying for.
//
// On the first month this ran live, 0.47 GB of unpriced traffic turned a
// 27,711 blended cost into 20,406. Understated by a quarter, in the direction
// that makes a package look affordable.
func TestUnpricedTrafficDoesNotDiluteTheCostOfAGigabyte(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	// One gigabyte at 20,000, priced.
	financeSeed(t, f, at, billing.BytesPerGB, 20000)

	// And one gigabyte at an operator with no rate at all.
	free := id()
	freeSite := id()
	freeRouter := id()
	exec(t, f.pool, `INSERT INTO operators (id, legal_name, status)
	                 VALUES ($1, 'No Rate', 'active')`, free)
	exec(t, f.pool, `INSERT INTO sites (id, operator_id, name, city)
	                 VALUES ($1, $2, 'Free Site', 'Taiz')`, freeSite, free)
	exec(t, f.pool, `INSERT INTO routers
	                 (id, site_id, operator_id, name, nas_identifier, status)
	                 VALUES ($1, $2, $3, 'R-free', 'R-free', 'live')`,
		freeRouter, freeSite, free)
	exec(t, f.pool, `INSERT INTO usage_events
	                 (time, card_id, router_id, operator_id, session_id,
	                  delta_in_bytes, delta_out_bytes, delta_seconds)
	                 VALUES ($1, $2, $3, $4, $5, $6, 0, 60)`,
		at, f.card, freeRouter, free, id(), int64(billing.BytesPerGB))

	data, err := f.pg.Finance().Overview(ctx, period, "en")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}

	// Two gigabytes served, one of them priced.
	if data.Summary.Bytes != 2*billing.BytesPerGB {
		t.Errorf("bytes %d, want %d", data.Summary.Bytes, int64(2*billing.BytesPerGB))
	}
	if data.Summary.RatedBytes != billing.BytesPerGB {
		t.Errorf("rated bytes %d, want %d", data.Summary.RatedBytes,
			int64(billing.BytesPerGB))
	}

	// The gigabyte that was paid for cost 20,000. Dividing by both would say
	// 10,000 — half the truth, and cheap enough to price a package under.
	if got := data.Summary.BlendedMinorPerGB(); got != 20000 {
		t.Errorf("blended cost %d per GB, want 20000; dividing by every byte "+
			"instead of the priced ones would report 10000", got)
	}
}

// A package can look profitable and still lose money on every gigabyte.
//
// This is the case the margin column cannot see: cards sold and not yet used.
// Seventeen sold at 200 YER is 3,400 of revenue against almost no cost, so the
// margin reads 91% — while the gigabytes that eventually get used cost more
// than the package charges for them.
func TestAPackageCanShowAHealthyMarginAndStillBeSoldBelowCost(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	period, at := octoberIn(t)

	// A gigabyte sells for 200 YER.
	exec(t, f.pool, `UPDATE packages
	                 SET price_minor = 20000, data_limit_bytes = 1000000000
	                 WHERE id = $1`, f.pkg)

	// Served at 340 YER/GB — above what it sells for.
	user := financeSeed(t, f, at, 100000000, 34000) // only 0.1 GB used

	// Ten sales, barely any consumption: the shape that hides the problem.
	for i := 0; i < 10; i++ {
		order(t, f, user, at, 20000, "fulfilled")
	}

	data, err := f.pg.Finance().Overview(ctx, period, "en")
	if err != nil {
		t.Fatalf("overview: %v", err)
	}

	var found bool
	for _, p := range data.Packages {
		if p.PackageID != f.pkg {
			continue
		}
		found = true

		// The margin looks fine...
		if p.RevenueMinor-p.CostMinor <= 0 {
			t.Errorf("margin %d, expected it to LOOK healthy — that is the "+
				"whole point of this test", p.RevenueMinor-p.CostMinor)
		}

		// ...and the package still charges less for a gigabyte than one costs.
		if p.PricePerGBMinor != 20000 {
			t.Errorf("price per GB %d, want 20000", p.PricePerGBMinor)
		}
		costPerGB := p.CostMinor * billing.BytesPerGB / p.Bytes
		if costPerGB <= p.PricePerGBMinor {
			t.Errorf("cost per GB %d is not above the price %d; this test "+
				"cannot prove what it is for", costPerGB, p.PricePerGBMinor)
		}
	}
	if !found {
		t.Fatal("the package is missing from the table")
	}
}
