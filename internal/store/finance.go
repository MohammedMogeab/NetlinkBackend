package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
)

// What the company earns, what it pays out, and the difference.
//
// ─── Why this file exists ────────────────────────────────────────────────
//
// Both halves of the business were already recorded correctly and had never
// been subtracted from one another.
//
// Revenue lives on orders. Cost lives on usage_events priced through
// operator_rates. Each is right; neither knew about the other, so a package
// could be sold at 200 YER while the operator serving it was paid 340, every
// day, with nothing anywhere saying so. That was found by hand, in October,
// by adding it up in a terminal.
//
// ─── Why the arithmetic is copied from statements and not simplified ─────
//
// Cost here is computed at exactly the grain BuildStatement uses — per day,
// per router, priced at the rate in force that day, rounded once per line.
//
// It would be shorter to sum a month of bytes and multiply once. It would
// also disagree with the invoices by a few minor units per line, and the
// first time somebody compared this screen with a statement they would be
// right to stop trusting one of them. The arithmetic has to be the same
// arithmetic, so it is.
//
// ─── Why revenue per operator is apportioned, and says so ────────────────
//
// Cost per operator is exact: every usage row carries the operator that
// served it. Revenue per operator cannot be, because an order is not tied to
// an operator — the customer buys once and then roams.
//
// So revenue is attributed in proportion to the bytes an operator served.
// That is an assumption, it is reasonable, and the screen states it. Total
// revenue and total cost are exact; only the split between operators is
// modelled.

// Finance reads the money side. Separated from Admin for the same reason
// Portal is: a different question, a different set of queries, and keeping
// admin.go from becoming the file where everything lives.
type Finance struct {
	p *Postgres
	a *Admin
}

// Finance returns the money queries.
func (p *Postgres) Finance() *Finance { return &Finance{p: p, a: p.Admin()} }

// Finance reached from the admin store, which is what the HTTP handler holds.
//
// Not a separate dependency on AdminHandler: the finance screen is an admin
// screen, it is guarded by an admin permission, and threading a second store
// through NewAdminHandler would mean every test constructing one has to know
// about money.
func (a *Admin) Finance() *Finance { return &Finance{p: a.p, a: a} }

// Period is a half-open range of civil days in Asia/Aden.
//
// Half-open for the same reason billing.Month is: a closed range needs an end
// of 23:59:59.999999, somebody has to decide how many nines, and usage in the
// gap belongs to no month at all.
type Period struct {
	Start time.Time
	End   time.Time
}

// MonthPeriod is one civil month in the billing zone.
func MonthPeriod(year int, month time.Month) Period {
	start, end := billing.Month(year, month, billingLoc)
	return Period{Start: start, End: end}
}

// FinanceSummary is the top of the finance screen.
type FinanceSummary struct {
	Period   Period
	Currency string

	// RevenueMinor is fulfilled orders created in the period. Pending ones are
	// excluded for the same reason CustomerRow.SpentMinor excludes them: an
	// order that was never paid is not money.
	RevenueMinor int64
	Orders       int

	// Buyers is how many distinct customers bought something.
	Buyers int

	// CostMinor is what the operators are owed for the traffic they served,
	// priced day by day at the rate in force.
	CostMinor int64

	// Bytes is everything served. RatedBytes is the part a rate covered.
	//
	// They differ when an operator has no agreed rate, and the difference is
	// not cosmetic: unpriced bytes contribute nothing to CostMinor, so
	// dividing cost by Bytes spreads a real bill over traffic that was never
	// billed and reports a cheaper gigabyte than anybody is actually paying
	// for. On the first month this screen ran, 0.47 GB of unpriced traffic
	// made a 27,711 blended cost read as 20,406 — understated by a quarter,
	// in the direction that makes a package look affordable.
	Bytes      int64
	RatedBytes int64

	// ActiveCards is how many distinct cards moved any traffic. Not the same
	// as Orders: a card bought in October is still being used in November.
	ActiveCards int

	// UnbilledBytes is traffic that matched no card. Migration 0013's table
	// "should be empty" — a number here is a leak, and it belongs on the one
	// screen that is about money.
	UnbilledBytes int64

	// RatelessOperators is how many operators served traffic with no agreed
	// rate covering it. Their cost is NOT in CostMinor, because there is no
	// honest number to put there — and a month containing one cannot be
	// invoiced at all. Surfaced so the total is never quietly short.
	RatelessOperators int
}

// MarginMinor is revenue less cost. Negative is a loss and says so.
func (s FinanceSummary) MarginMinor() int64 { return s.RevenueMinor - s.CostMinor }

// BlendedMinorPerGB is what a gigabyte actually cost across every operator.
//
// The single most useful number on the screen: it is what a package has to
// beat to make money, and no individual operator's rate tells you it.
func (s FinanceSummary) BlendedMinorPerGB() int64 {
	// Priced bytes, never the total. See RatedBytes.
	if s.RatedBytes <= 0 {
		return 0
	}
	return mulDiv(s.CostMinor, billing.BytesPerGB, s.RatedBytes)
}

// mulDiv is a*b/c with the multiplication done first, in int64.
//
// Safe at the sizes here: CostMinor is bounded by a month of invoices and
// BytesPerGB is 10^9, so the product stays well inside int64 for any month
// this company will bill. billing.Amount uses big.Int because it multiplies
// BYTES by a rate, which is the direction that overflows.
func mulDiv(a, b, c int64) int64 {
	if c == 0 {
		return 0
	}
	return a * b / c
}

// FinanceDay is one day of the revenue-against-cost chart.
type FinanceDay struct {
	Day          time.Time
	RevenueMinor int64
	CostMinor    int64
	Bytes        int64
}

// PackageMargin is what one package earned and what serving it cost.
//
// The table that would have shown the 200 YER package being served by a 340
// YER operator, on any Tuesday, instead of in a terminal in October.
type PackageMargin struct {
	PackageID  uuid.UUID
	Name       string
	PriceMinor int64

	// PricePerGBMinor is what this package charges for a gigabyte, which is
	// the only number its cost per gigabyte can honestly be compared against.
	//
	// Zero for an unlimited package: there is no price per gigabyte when
	// there is no limit, and inventing one by dividing by a NULL would be
	// worse than having none.
	//
	// It exists because margin alone hides the thing that matters. A package
	// can show a healthy margin purely because the cards sold have not been
	// used yet, while every gigabyte that eventually IS used loses money.
	// Comparing these two is what sees that coming.
	PricePerGBMinor int64

	Sold         int
	RevenueMinor int64

	// CostMinor is the traffic used by cards issued from this package, priced
	// where it was served. It includes cards sold in earlier months that are
	// still being spent, which is why it can exceed revenue in a quiet month
	// and is not on its own evidence of mispricing.
	CostMinor int64
	Bytes     int64
}

// OperatorCost is one operator's share of the bill.
type OperatorCost struct {
	OperatorID uuid.UUID
	Name       string

	Bytes     int64
	CostMinor int64

	// Customers is distinct cards seen at this operator's routers. Cards, not
	// users: a customer with two codes is two people to an operator's router
	// and the number that matters here is how much traffic arrived.
	Customers int

	// RateMinorPerGB is the rate in force on the last day of the period, for
	// display. nil means no rate was ever agreed — see RatelessOperators.
	RateMinorPerGB *int64

	// Rateless is true when some of this operator's traffic in the period had
	// no rate covering it. CostMinor then counts only the days that did.
	Rateless bool
}

// ─── Revenue ─────────────────────────────────────────────────────────────

// revenueIn totals fulfilled orders created in the period.
//
// By created_at, not by when the status changed: orders has no fulfilled_at,
// updated_at moves for any edit, and the day somebody bought is the day the
// sale happened. A manual settlement days later does not move the sale into
// another month.
const revenueIn = `
	SELECT COALESCE(sum(total_minor), 0)::bigint,
	       count(*)::int,
	       count(DISTINCT user_id)::int
	  FROM orders
	 WHERE status = 'fulfilled'
	   AND created_at >= $1 AND created_at < $2`

// ─── Cost ────────────────────────────────────────────────────────────────

// usageByDayRouter is every day/router pair with traffic in the period.
//
// Grouped exactly as BuildStatement groups it, so the two price the same rows
// the same way and their totals agree.
//
// operator_id comes off the usage row, not from a join to routers, so a router
// later moved to another operator does not rewrite a past month.
const usageByDayRouter = `
	SELECT (u.time AT TIME ZONE $3)::date AS day,
	       u.operator_id,
	       u.router_id,
	       sum(u.delta_in_bytes + u.delta_out_bytes)::bigint,
	       count(DISTINCT u.card_id)::int
	  FROM usage_events u
	 WHERE u.time >= $1 AND u.time < $2
	 GROUP BY 1, 2, 3`

// costRow is one priced line, before it is aggregated whichever way a caller
// wants it.
type costRow struct {
	Day        time.Time
	OperatorID uuid.UUID
	RouterID   uuid.UUID
	Bytes      int64
	Cards      int

	// AmountMinor is zero when no rate covered that day, and Rated says which
	// of the two zeroes this is — "cost nothing" and "cannot be priced" look
	// identical in an int64 and mean opposite things.
	AmountMinor int64
	Rated       bool
}

// pricedUsage reads the period's traffic and prices every line.
//
// One pass, because every screen on the finance page is a different way of
// adding up the same rows: by day for the chart, by operator for the table, by
// package for the margin list. Querying three times would be three chances for
// them to disagree.
func (f *Finance) pricedUsage(ctx context.Context, p Period) ([]costRow, error) {
	rows, err := f.p.db.Query(ctx, usageByDayRouter, p.Start, p.End, billing.Zone)
	if err != nil {
		return nil, fmt.Errorf("read usage: %w", err)
	}
	defer rows.Close()

	var out []costRow
	operators := map[uuid.UUID]bool{}
	for rows.Next() {
		var r costRow
		if err := rows.Scan(&r.Day, &r.OperatorID, &r.RouterID, &r.Bytes, &r.Cards); err != nil {
			return nil, err
		}
		r.Day = dateFromDB(r.Day)
		operators[r.OperatorID] = true
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Rates once per operator, not once per row.
	rates := map[uuid.UUID]map[string]int64{}
	for id := range operators {
		byDay, err := f.a.ratesFor(ctx, f.p.db, id,
			StatementPeriod{Start: p.Start, End: p.End})
		if err != nil {
			return nil, err
		}
		rates[id] = byDay
	}

	for i := range out {
		rate, ok := rates[out[i].OperatorID][dateArg(out[i].Day)]
		if !ok {
			// Left unpriced rather than billed at zero, which is the same
			// decision BuildStatement makes when it refuses to invoice a month
			// with a gap in its rates.
			continue
		}
		out[i].AmountMinor = billing.Amount(out[i].Bytes, rate)
		out[i].Rated = true
	}

	return out, nil
}

// ─── The summary ─────────────────────────────────────────────────────────

// Summary is the four numbers at the top of the finance screen.
func (f *Finance) Summary(ctx context.Context, p Period) (FinanceSummary, error) {
	out := FinanceSummary{Period: p, Currency: "YER"}

	if err := f.p.db.QueryRow(ctx, revenueIn, p.Start, p.End).
		Scan(&out.RevenueMinor, &out.Orders, &out.Buyers); err != nil {
		return FinanceSummary{}, fmt.Errorf("read revenue: %w", err)
	}

	lines, err := f.pricedUsage(ctx, p)
	if err != nil {
		return FinanceSummary{}, err
	}

	rateless := map[uuid.UUID]bool{}
	for _, l := range lines {
		out.Bytes += l.Bytes
		out.CostMinor += l.AmountMinor
		if l.Rated {
			out.RatedBytes += l.Bytes
		} else {
			rateless[l.OperatorID] = true
		}
	}
	out.RatelessOperators = len(rateless)

	// Distinct cards across the whole period, which the per-router counts
	// above cannot be summed into: one card at three routers is one card.
	const active = `
		SELECT count(DISTINCT card_id)::int FROM usage_events
		 WHERE time >= $1 AND time < $2`
	if err := f.p.db.QueryRow(ctx, active, p.Start, p.End).Scan(&out.ActiveCards); err != nil {
		return FinanceSummary{}, fmt.Errorf("count active cards: %w", err)
	}

	const unbilled = `
		SELECT COALESCE(sum(input_bytes + output_bytes), 0)::bigint
		  FROM unattributed_usage
		 WHERE last_seen_at >= $1 AND last_seen_at < $2`
	if err := f.p.db.QueryRow(ctx, unbilled, p.Start, p.End).
		Scan(&out.UnbilledBytes); err != nil {
		return FinanceSummary{}, fmt.Errorf("read unattributed usage: %w", err)
	}

	return out, nil
}

// ─── The chart ───────────────────────────────────────────────────────────

// Daily is revenue against cost, day by day.
//
// Every day in the period appears, including the ones with nothing on them. A
// chart that silently omits empty days draws a continuous line through a
// weekend the service was down.
func (f *Finance) Daily(ctx context.Context, p Period) ([]FinanceDay, error) {
	byDay := map[string]*FinanceDay{}
	var order []string
	for d := p.Start; d.Before(p.End); d = d.AddDate(0, 0, 1) {
		key := dateArg(d)
		byDay[key] = &FinanceDay{Day: d}
		order = append(order, key)
	}

	if err := f.fillDailyRevenue(ctx, p, byDay); err != nil {
		return nil, err
	}

	lines, err := f.pricedUsage(ctx, p)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		if d, ok := byDay[dateArg(l.Day)]; ok {
			d.CostMinor += l.AmountMinor
			d.Bytes += l.Bytes
		}
	}

	out := make([]FinanceDay, 0, len(order))
	for _, key := range order {
		out = append(out, *byDay[key])
	}
	return out, nil
}

// ─── By operator ─────────────────────────────────────────────────────────

// ByOperator is what each operator served and is owed.
func (f *Finance) ByOperator(ctx context.Context, p Period) ([]OperatorCost, error) {
	lines, err := f.pricedUsage(ctx, p)
	if err != nil {
		return nil, err
	}

	agg := map[uuid.UUID]*OperatorCost{}
	for _, l := range lines {
		o, ok := agg[l.OperatorID]
		if !ok {
			o = &OperatorCost{OperatorID: l.OperatorID}
			agg[l.OperatorID] = o
		}
		o.Bytes += l.Bytes
		o.CostMinor += l.AmountMinor
		if !l.Rated {
			o.Rateless = true
		}
	}
	if len(agg) == 0 {
		return []OperatorCost{}, nil
	}

	if err := f.fillOperatorDetail(ctx, p, agg); err != nil {
		return nil, err
	}

	out := make([]OperatorCost, 0, len(agg))
	for _, o := range agg {
		out = append(out, *o)
	}
	sortByCostDesc(out)
	return out, nil
}

func sortByCostDesc(in []OperatorCost) {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && in[j].CostMinor > in[j-1].CostMinor; j-- {
			in[j], in[j-1] = in[j-1], in[j]
		}
	}
}

// ─── By package ──────────────────────────────────────────────────────────

// ByPackage is what each package earned and what serving it cost.
//
// The cost side joins usage back to the card's package_id, which cards carries
// precisely so that "a mis-sold package can be stopped". This is the other use
// of that column: finding out it was mis-priced.
func (f *Finance) ByPackage(ctx context.Context, p Period, locale string) ([]PackageMargin, error) {
	// Sales first, so a package that sold and was never used still appears.
	const sales = `
		SELECT p.id, p.name ->> $3, p.price_minor,
		       CASE WHEN p.data_limit_bytes > 0
		            THEN (p.price_minor * 1000000000) / p.data_limit_bytes
		            ELSE 0 END,
		       count(o.id)::int,
		       COALESCE(sum(o.total_minor), 0)::bigint
		  FROM packages p
		  LEFT JOIN orders o
		    ON o.package_id = p.id AND o.status = 'fulfilled'
		   AND o.created_at >= $1 AND o.created_at < $2
		 GROUP BY p.id, p.name, p.price_minor, p.data_limit_bytes
		 ORDER BY 6 DESC`

	rows, err := f.p.db.Query(ctx, sales, p.Start, p.End, locale)
	if err != nil {
		return nil, fmt.Errorf("read package sales: %w", err)
	}
	defer rows.Close()

	agg := map[uuid.UUID]*PackageMargin{}
	var order []uuid.UUID
	for rows.Next() {
		var m PackageMargin
		var name *string
		if err := rows.Scan(&m.PackageID, &name, &m.PriceMinor,
			&m.PricePerGBMinor, &m.Sold, &m.RevenueMinor); err != nil {
			return nil, err
		}
		if name != nil {
			m.Name = *name
		}
		agg[m.PackageID] = &m
		order = append(order, m.PackageID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Cost: the same day/router grain again, with the card's package carried
	// through, so each line is priced identically to the statement it will
	// appear on.
	const usage = `
		SELECT (u.time AT TIME ZONE $3)::date AS day,
		       u.operator_id,
		       c.package_id,
		       sum(u.delta_in_bytes + u.delta_out_bytes)::bigint
		  FROM usage_events u
		  JOIN cards c ON c.id = u.card_id
		 WHERE u.time >= $1 AND u.time < $2 AND c.package_id IS NOT NULL
		 GROUP BY 1, 2, 3`

	urows, err := f.p.db.Query(ctx, usage, p.Start, p.End, billing.Zone)
	if err != nil {
		return nil, fmt.Errorf("read package usage: %w", err)
	}
	defer urows.Close()

	type line struct {
		day      time.Time
		operator uuid.UUID
		pkg      uuid.UUID
		bytes    int64
	}
	var lines []line
	operators := map[uuid.UUID]bool{}
	for urows.Next() {
		var l line
		if err := urows.Scan(&l.day, &l.operator, &l.pkg, &l.bytes); err != nil {
			return nil, err
		}
		l.day = dateFromDB(l.day)
		operators[l.operator] = true
		lines = append(lines, l)
	}
	if err := urows.Err(); err != nil {
		return nil, err
	}

	rates := map[uuid.UUID]map[string]int64{}
	for id := range operators {
		byDay, err := f.a.ratesFor(ctx, f.p.db, id,
			StatementPeriod{Start: p.Start, End: p.End})
		if err != nil {
			return nil, err
		}
		rates[id] = byDay
	}

	for _, l := range lines {
		m, ok := agg[l.pkg]
		if !ok {
			// A card from a package deleted since. Its cost is real and is in
			// the summary total; there is simply no row here to put it on.
			continue
		}
		m.Bytes += l.bytes
		if rate, ok := rates[l.operator][dateArg(l.day)]; ok {
			m.CostMinor += billing.Amount(l.bytes, rate)
		}
	}

	out := make([]PackageMargin, 0, len(order))
	for _, id := range order {
		out = append(out, *agg[id])
	}
	return out, nil
}

// ─── Everything the finance screen needs, in two passes ──────────────────

// FinanceOverview is the whole screen.
type FinanceOverview struct {
	Summary   FinanceSummary
	Days      []FinanceDay
	Operators []OperatorCost
	Packages  []PackageMargin
}

// Overview reads a month once.
//
// ─── Why this is not four calls ──────────────────────────────────────────
//
// Summary, Daily and ByOperator are three ways of adding up the same priced
// lines. Called separately they scan usage_events three times and fetch the
// rate history three times, for one screen — on the fastest-growing table in
// the system.
//
// So the scan happens once here and the three are assembled from it. The
// individual methods remain, because they are the honest unit under test and
// because a caller wanting only one of them should not pay for the rest.
//
// ByPackage needs its own pass: it joins usage to cards to reach package_id,
// which changes the grouping. Two scans, not four.
func (f *Finance) Overview(ctx context.Context, p Period, locale string) (FinanceOverview, error) {
	var out FinanceOverview

	out.Summary = FinanceSummary{Period: p, Currency: "YER"}
	if err := f.p.db.QueryRow(ctx, revenueIn, p.Start, p.End).Scan(
		&out.Summary.RevenueMinor, &out.Summary.Orders,
		&out.Summary.Buyers); err != nil {
		return FinanceOverview{}, fmt.Errorf("read revenue: %w", err)
	}

	lines, err := f.pricedUsage(ctx, p)
	if err != nil {
		return FinanceOverview{}, err
	}

	// Every day in the period, including empty ones. A chart that omits them
	// draws a straight line through an outage.
	byDay := map[string]*FinanceDay{}
	var order []string
	for d := p.Start; d.Before(p.End); d = d.AddDate(0, 0, 1) {
		key := dateArg(d)
		byDay[key] = &FinanceDay{Day: d}
		order = append(order, key)
	}

	byOperator := map[uuid.UUID]*OperatorCost{}
	rateless := map[uuid.UUID]bool{}

	for _, l := range lines {
		out.Summary.Bytes += l.Bytes
		out.Summary.CostMinor += l.AmountMinor
		if l.Rated {
			out.Summary.RatedBytes += l.Bytes
		} else {
			rateless[l.OperatorID] = true
		}

		if d, ok := byDay[dateArg(l.Day)]; ok {
			d.CostMinor += l.AmountMinor
			d.Bytes += l.Bytes
		}

		o, ok := byOperator[l.OperatorID]
		if !ok {
			o = &OperatorCost{OperatorID: l.OperatorID}
			byOperator[l.OperatorID] = o
		}
		o.Bytes += l.Bytes
		o.CostMinor += l.AmountMinor
		if !l.Rated {
			o.Rateless = true
		}
	}
	out.Summary.RatelessOperators = len(rateless)

	if err := f.fillDailyRevenue(ctx, p, byDay); err != nil {
		return FinanceOverview{}, err
	}

	out.Days = make([]FinanceDay, 0, len(order))
	for _, key := range order {
		out.Days = append(out.Days, *byDay[key])
	}

	if err := f.fillOperatorDetail(ctx, p, byOperator); err != nil {
		return FinanceOverview{}, err
	}
	out.Operators = make([]OperatorCost, 0, len(byOperator))
	for _, o := range byOperator {
		out.Operators = append(out.Operators, *o)
	}
	sortByCostDesc(out.Operators)

	const active = `
		SELECT count(DISTINCT card_id)::int FROM usage_events
		 WHERE time >= $1 AND time < $2`
	if err := f.p.db.QueryRow(ctx, active, p.Start, p.End).
		Scan(&out.Summary.ActiveCards); err != nil {
		return FinanceOverview{}, fmt.Errorf("count active cards: %w", err)
	}

	const unbilled = `
		SELECT COALESCE(sum(input_bytes + output_bytes), 0)::bigint
		  FROM unattributed_usage
		 WHERE last_seen_at >= $1 AND last_seen_at < $2`
	if err := f.p.db.QueryRow(ctx, unbilled, p.Start, p.End).
		Scan(&out.Summary.UnbilledBytes); err != nil {
		return FinanceOverview{}, fmt.Errorf("read unattributed usage: %w", err)
	}

	out.Packages, err = f.ByPackage(ctx, p, locale)
	if err != nil {
		return FinanceOverview{}, err
	}

	return out, nil
}

// fillDailyRevenue writes fulfilled-order totals onto days already in the map.
//
// Days absent from the map are dropped rather than added: the map is the
// period, and a row outside it means the query and the loop disagree about
// what month this is — which is better caught by a missing bar than by a
// chart that silently grows an extra day.
func (f *Finance) fillDailyRevenue(ctx context.Context, p Period,
	byDay map[string]*FinanceDay) error {

	const q = `
		SELECT (created_at AT TIME ZONE $3)::date AS day,
		       COALESCE(sum(total_minor), 0)::bigint
		  FROM orders
		 WHERE status = 'fulfilled' AND created_at >= $1 AND created_at < $2
		 GROUP BY 1`

	rows, err := f.p.db.Query(ctx, q, p.Start, p.End, billing.Zone)
	if err != nil {
		return fmt.Errorf("read daily revenue: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var day time.Time
		var amount int64
		if err := rows.Scan(&day, &amount); err != nil {
			return err
		}
		if d, ok := byDay[dateArg(dateFromDB(day))]; ok {
			d.RevenueMinor = amount
		}
	}
	return rows.Err()
}

// fillOperatorDetail adds names, rates and customer counts to cost rows.
func (f *Finance) fillOperatorDetail(ctx context.Context, p Period,
	agg map[uuid.UUID]*OperatorCost) error {

	if len(agg) == 0 {
		return nil
	}

	ids := make([]uuid.UUID, 0, len(agg))
	for id := range agg {
		ids = append(ids, id)
	}

	// The rate shown is the one in force on the LAST day of the period, not
	// today. A screen about October must not display November's price beside
	// October's cost.
	const detail = `
		SELECT o.id, o.legal_name,
		       (SELECT r.minor_per_gb FROM operator_rates r
		         WHERE r.operator_id = o.id AND r.effective_from < $2::date
		         ORDER BY r.effective_from DESC LIMIT 1)
		  FROM operators o
		 WHERE o.id = ANY($1)`

	rows, err := f.p.db.Query(ctx, detail, ids, dateArg(p.End))
	if err != nil {
		return fmt.Errorf("read operators: %w", err)
	}
	for rows.Next() {
		var id uuid.UUID
		var name string
		var rate *int64
		if err := rows.Scan(&id, &name, &rate); err != nil {
			rows.Close()
			return err
		}
		if o, ok := agg[id]; ok {
			o.Name = name
			o.RateMinorPerGB = rate
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// Distinct cards per operator, which cannot be summed from the per-router
	// counts: one card at three of an operator's routers is one customer.
	const cards = `
		SELECT operator_id, count(DISTINCT card_id)::int
		  FROM usage_events
		 WHERE time >= $1 AND time < $2
		 GROUP BY 1`

	crows, err := f.p.db.Query(ctx, cards, p.Start, p.End)
	if err != nil {
		return fmt.Errorf("count cards per operator: %w", err)
	}
	defer crows.Close()

	for crows.Next() {
		var id uuid.UUID
		var n int
		if err := crows.Scan(&id, &n); err != nil {
			return err
		}
		if o, ok := agg[id]; ok {
			o.Customers = n
		}
	}
	return crows.Err()
}

// ─── The two drill-downs ─────────────────────────────────────────────────
//
// Both answer the same question from opposite ends, and both are exact —
// usage_events carries card_id AND operator_id on every row, so "who used this
// operator" and "where did this customer's data go" are the same join read in
// two directions. Neither apportions anything.

// CustomerAtOperator is one customer's traffic at one operator.
type CustomerAtOperator struct {
	UserID   uuid.UUID
	FullName string
	Phone    string

	// Cards is how many distinct codes of theirs were seen here. More than one
	// is ordinary: a customer may hold a code for each handset.
	Cards int

	Bytes     int64
	CostMinor int64
}

// CustomersAt is who used one operator's routers in the period.
//
// Ordered by cost, because the question an operator's page is asked is "who is
// driving this bill" and the answer is the top of that list.
func (f *Finance) CustomersAt(ctx context.Context, operatorID uuid.UUID,
	p Period) ([]CustomerAtOperator, error) {

	// Day and router again, so each line is priced exactly as the invoice
	// prices it. Grouping only by customer would round once per customer and
	// the column would not add up to the operator's total.
	const q = `
		SELECT (u.time AT TIME ZONE $4)::date AS day,
		       c.owner_user_id,
		       sum(u.delta_in_bytes + u.delta_out_bytes)::bigint,
		       count(DISTINCT u.card_id)::int
		  FROM usage_events u
		  JOIN cards c ON c.id = u.card_id
		 WHERE u.operator_id = $1 AND u.time >= $2 AND u.time < $3
		   AND c.owner_user_id IS NOT NULL
		 GROUP BY 1, 2`

	rows, err := f.p.db.Query(ctx, q, operatorID, p.Start, p.End, billing.Zone)
	if err != nil {
		return nil, fmt.Errorf("read customers at operator: %w", err)
	}

	type line struct {
		day   time.Time
		user  uuid.UUID
		bytes int64
		cards int
	}
	var lines []line
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.day, &l.user, &l.bytes, &l.cards); err != nil {
			rows.Close()
			return nil, err
		}
		l.day = dateFromDB(l.day)
		lines = append(lines, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return []CustomerAtOperator{}, nil
	}

	rates, err := f.a.ratesFor(ctx, f.p.db, operatorID,
		StatementPeriod{Start: p.Start, End: p.End})
	if err != nil {
		return nil, err
	}

	agg := map[uuid.UUID]*CustomerAtOperator{}
	cardsSeen := map[uuid.UUID]int{}
	for _, l := range lines {
		c, ok := agg[l.user]
		if !ok {
			c = &CustomerAtOperator{UserID: l.user}
			agg[l.user] = c
		}
		c.Bytes += l.bytes
		if rate, ok := rates[dateArg(l.day)]; ok {
			c.CostMinor += billing.Amount(l.bytes, rate)
		}
		// The most codes seen on any single day, not the sum: a customer using
		// one code every day for a week is one code, not seven.
		if l.cards > cardsSeen[l.user] {
			cardsSeen[l.user] = l.cards
		}
	}

	ids := make([]uuid.UUID, 0, len(agg))
	for id := range agg {
		ids = append(ids, id)
		agg[id].Cards = cardsSeen[id]
	}

	const who = `
		SELECT id, full_name, phone_e164 FROM users WHERE id = ANY($1)`

	urows, err := f.p.db.Query(ctx, who, ids)
	if err != nil {
		return nil, fmt.Errorf("read customer names: %w", err)
	}
	defer urows.Close()

	for urows.Next() {
		var id uuid.UUID
		var name, phone string
		if err := urows.Scan(&id, &name, &phone); err != nil {
			return nil, err
		}
		if c, ok := agg[id]; ok {
			c.FullName = name
			c.Phone = phone
		}
	}
	if err := urows.Err(); err != nil {
		return nil, err
	}

	out := make([]CustomerAtOperator, 0, len(agg))
	for _, c := range agg {
		out = append(out, *c)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].CostMinor > out[j-1].CostMinor; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// OperatorUsedByCustomer is where one customer's data went.
type OperatorUsedByCustomer struct {
	OperatorID uuid.UUID
	Name       string
	Bytes      int64
	CostMinor  int64

	// Rateless means some of it could not be priced, so CostMinor is short.
	Rateless bool
}

// CustomerUsage is one customer's traffic, split by the operator that served
// it, with what they paid in the same period.
//
// This is the row that makes a customer's margin visible: a customer who paid
// 200 YER and whose gigabyte was served at an operator charging 340 cost more
// than they paid, and until this existed there was no way to see one.
func (f *Finance) CustomerUsage(ctx context.Context, userID uuid.UUID,
	p Period) ([]OperatorUsedByCustomer, int64, error) {

	const q = `
		SELECT (u.time AT TIME ZONE $4)::date AS day,
		       u.operator_id,
		       sum(u.delta_in_bytes + u.delta_out_bytes)::bigint
		  FROM usage_events u
		  JOIN cards c ON c.id = u.card_id
		 WHERE c.owner_user_id = $1 AND u.time >= $2 AND u.time < $3
		 GROUP BY 1, 2`

	rows, err := f.p.db.Query(ctx, q, userID, p.Start, p.End, billing.Zone)
	if err != nil {
		return nil, 0, fmt.Errorf("read customer usage: %w", err)
	}

	type line struct {
		day      time.Time
		operator uuid.UUID
		bytes    int64
	}
	var lines []line
	operators := map[uuid.UUID]bool{}
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.day, &l.operator, &l.bytes); err != nil {
			rows.Close()
			return nil, 0, err
		}
		l.day = dateFromDB(l.day)
		operators[l.operator] = true
		lines = append(lines, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	// What they paid in the same period, from fulfilled orders. Exact, and
	// the only honest thing to compare the cost above against.
	var paid int64
	const spend = `
		SELECT COALESCE(sum(total_minor), 0)::bigint FROM orders
		 WHERE user_id = $1 AND status = 'fulfilled'
		   AND created_at >= $2 AND created_at < $3`
	if err := f.p.db.QueryRow(ctx, spend, userID, p.Start, p.End).Scan(&paid); err != nil {
		return nil, 0, fmt.Errorf("read customer spend: %w", err)
	}

	if len(lines) == 0 {
		return []OperatorUsedByCustomer{}, paid, nil
	}

	rates := map[uuid.UUID]map[string]int64{}
	for id := range operators {
		byDay, err := f.a.ratesFor(ctx, f.p.db, id,
			StatementPeriod{Start: p.Start, End: p.End})
		if err != nil {
			return nil, 0, err
		}
		rates[id] = byDay
	}

	agg := map[uuid.UUID]*OperatorUsedByCustomer{}
	for _, l := range lines {
		o, ok := agg[l.operator]
		if !ok {
			o = &OperatorUsedByCustomer{OperatorID: l.operator}
			agg[l.operator] = o
		}
		o.Bytes += l.bytes
		if rate, ok := rates[l.operator][dateArg(l.day)]; ok {
			o.CostMinor += billing.Amount(l.bytes, rate)
		} else {
			o.Rateless = true
		}
	}

	ids := make([]uuid.UUID, 0, len(agg))
	for id := range agg {
		ids = append(ids, id)
	}

	const names = `SELECT id, legal_name FROM operators WHERE id = ANY($1)`
	nrows, err := f.p.db.Query(ctx, names, ids)
	if err != nil {
		return nil, 0, fmt.Errorf("read operator names: %w", err)
	}
	defer nrows.Close()

	for nrows.Next() {
		var id uuid.UUID
		var name string
		if err := nrows.Scan(&id, &name); err != nil {
			return nil, 0, err
		}
		if o, ok := agg[id]; ok {
			o.Name = name
		}
	}
	if err := nrows.Err(); err != nil {
		return nil, 0, err
	}

	out := make([]OperatorUsedByCustomer, 0, len(agg))
	for _, o := range agg {
		out = append(out, *o)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].CostMinor > out[j-1].CostMinor; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, paid, nil
}
