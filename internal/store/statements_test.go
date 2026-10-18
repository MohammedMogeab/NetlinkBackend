package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// What we owe an operator for a month.
//
// This is the number that leaves the company, so most of what follows is about
// the ways it could be quietly wrong: a rate that changed mid-month, a month
// boundary three hours out, a total that does not match its own breakdown.

const gb = int64(1_000_000_000) // 10^9, the agreed GB

// lastMonth is a finished month, so Issue will accept it.
func lastMonth() store.StatementPeriod { return store.LastMonth() }

// usage writes one usage_events row for a router at a moment.
func usage(t *testing.T, f *fixture, router uuid.UUID, at time.Time, in, out int64) {
	t.Helper()
	exec(t, f.pool, `
		INSERT INTO usage_events
		    (time, card_id, router_id, operator_id, session_id,
		     delta_in_bytes, delta_out_bytes, delta_seconds)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 60)`,
		at, f.card, router, f.operator, uuid.New(), in, out)
}

// rate agrees a price per GB from a date, using the fixture's operator.
//
// Acknowledged, deliberately. These tests are about effective dates and how a
// month is priced, and the fixture's "5 GB" package works out at 27,939 per GB
// — so a 30,000 rate is above retail and SetOperatorRate is right to refuse it
// unless somebody says they meant it.
//
// Passing false here instead would make every statement test depend on the
// fixture's package price, which is a relationship none of them is about and
// all of them would break on the day somebody changed it.
func rate(t *testing.T, f *fixture, a *store.Admin, minorPerGB int64, from time.Time) {
	t.Helper()
	if _, err := a.SetOperatorRate(context.Background(), staffActor(t),
		f.operator, minorPerGB, from, "", true); err != nil {
		t.Fatal(err)
	}
}

// statementFixture is the seeded fixture plus an Admin sharing its pool.
func statementFixture(t *testing.T) (*fixture, *store.Admin) {
	t.Helper()
	f := seed(t)
	return f, store.New(f.pool).Admin()
}

// ─── The arithmetic ──────────────────────────────────────────────────────

func TestAStatementBillsUploadAndDownloadTogether(t *testing.T) {
	// Both halves, because that is what the operator's own upstream charges them
	// and therefore what they invoice us for.
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start) // 150.00 YER per GB
	usage(t, f, f.routerA, p.Start.Add(12*time.Hour), 3*gb, 1*gb)

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}

	if got.TotalBytes != 4*gb {
		t.Errorf("total = %d bytes, want %d (3 GB in plus 1 GB out). Billing "+
			"download only would give %d.", got.TotalBytes, 4*gb, 3*gb)
	}
	// 4 GB at 150.00 is 600.00 YER, which is 60000 minor units.
	if got.AmountMinor != 60000 {
		t.Errorf("amount = %d, want 60000", got.AmountMinor)
	}
}

// The reason operator_rates is a table instead of a column.
func TestARateChangingMidMonthPricesEachDayAtItsOwnRate(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)                   // 150.00 from the 1st
	rate(t, f, a, 30000, p.Start.AddDate(0, 0, 14)) // 300.00 from the 15th

	// One GB on the 2nd, one GB on the 20th.
	usage(t, f, f.routerA, p.Start.AddDate(0, 0, 1).Add(10*time.Hour), gb, 0)
	usage(t, f, f.routerA, p.Start.AddDate(0, 0, 19).Add(10*time.Hour), gb, 0)

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}

	// 150 + 300 = 450.00 YER. Billing the whole month at either single rate
	// gives 300.00 or 600.00, and both are wrong by a third.
	if got.AmountMinor != 45000 {
		t.Errorf("amount = %d, want 45000. At one rate for the whole month this "+
			"would be 30000 or 60000 — the effective date is the difference.",
			got.AmountMinor)
	}

	if len(got.Lines) != 2 {
		t.Fatalf("%d lines, want 2", len(got.Lines))
	}
	for _, l := range got.Lines {
		day := l.Day.Day()
		want := int64(15000)
		if day >= 15 {
			want = 30000
		}
		if l.MinorPerGB != want {
			t.Errorf("day %d billed at %d, want %d", day, l.MinorPerGB, want)
		}
	}
}

// A rate takes effect on its own date, not the day after.
func TestARateAppliesOnTheDayItStarts(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	fifteenth := p.Start.AddDate(0, 0, 14)
	rate(t, f, a, 30000, fifteenth)

	usage(t, f, f.routerA, fifteenth.Add(9*time.Hour), gb, 0)

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Lines) != 1 {
		t.Fatalf("%d lines, want 1", len(got.Lines))
	}
	if got.Lines[0].MinorPerGB != 30000 {
		t.Errorf("the 15th was billed at %d, want 30000 — a rate effective on a "+
			"day applies that day, not the next one", got.Lines[0].MinorPerGB)
	}
}

// The total has to equal the sum of the lines, or an operator adding up the
// breakdown by hand reaches a different number and thinks we made an error.
func TestTheTotalIsExactlyTheSumOfTheLines(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)

	// Many small, awkward amounts across days and two routers, which is where a
	// total computed separately from the lines drifts.
	for day := 0; day < 20; day++ {
		for i, r := range []uuid.UUID{f.routerA, f.routerB} {
			at := p.Start.AddDate(0, 0, day).Add(time.Duration(6+i) * time.Hour)
			usage(t, f, r, at, int64(333_333_333+day*7), int64(111_111_111+i))
		}
	}

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Lines) != 40 {
		t.Fatalf("%d lines, want 40", len(got.Lines))
	}

	var sum, bytes int64
	for _, l := range got.Lines {
		sum += l.AmountMinor
		bytes += l.Bytes()
	}
	if got.AmountMinor != sum {
		t.Errorf("total %d does not equal the sum of its %d lines, %d",
			got.AmountMinor, len(got.Lines), sum)
	}
	if got.TotalBytes != bytes {
		t.Errorf("total bytes %d does not equal the sum of the lines, %d",
			got.TotalBytes, bytes)
	}
}

// ─── The month boundary ──────────────────────────────────────────────────

// Yemen is UTC+3. Traffic at 01:00 on the 1st in Aden is 22:00 on the last day
// of the previous month in UTC, and a boundary taken in UTC bills it to the
// wrong month — every month, on both sides of an invoice.
func TestUsageIsAssignedToTheAdenMonthNotTheUTCMonth(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	loc := billing.MustLocation()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start.AddDate(0, -1, 0))

	// 01:00 on the first day of the month, Aden time — which is still the
	// previous month in UTC.
	justInside := time.Date(p.Start.Year(), p.Start.Month(), 1, 1, 0, 0, 0, loc)
	if justInside.UTC().Day() == 1 {
		t.Fatal("this test needs a moment that is the 1st in Aden and not in UTC")
	}
	usage(t, f, f.routerA, justInside, gb, 0)

	// And 23:00 on the last day, Aden time, which is the next month in UTC.
	lastDay := p.End.AddDate(0, 0, -1)
	justBefore := time.Date(lastDay.Year(), lastDay.Month(), lastDay.Day(), 23, 0, 0, 0, loc)
	usage(t, f, f.routerA, justBefore, gb, 0)

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalBytes != 2*gb {
		t.Errorf("total = %d bytes, want %d. Both edges of the month belong to "+
			"it in Aden time; a UTC boundary pushes one into a neighbouring month.",
			got.TotalBytes, 2*gb)
	}
}

func TestUsageOutsideThePeriodIsNotBilled(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start.AddDate(0, -2, 0))

	usage(t, f, f.routerA, p.Start.Add(-2*time.Hour), 5*gb, 0) // before
	usage(t, f, f.routerA, p.Start.Add(10*time.Hour), gb, 0)   // inside
	usage(t, f, f.routerA, p.End.Add(2*time.Hour), 5*gb, 0)    // after

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalBytes != gb {
		t.Errorf("total = %d bytes, want %d — only what is inside the half-open "+
			"period counts", got.TotalBytes, gb)
	}
}

// The exact boundary instant, which is the only moment that tells a half-open
// period from a closed one.
//
// Midnight on the 1st of the next month belongs to the next month. Billed with
// `time <= end` instead of `time <` it lands on both statements, so we pay for
// it twice — and usage two hours either side of the boundary cannot show that,
// because it falls outside both readings.
func TestTheInstantTheMonthEndsBelongsToTheNextMonth(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start.AddDate(0, -1, 0))

	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0) // inside
	usage(t, f, f.routerA, p.End, 7*gb, 0)                  // exactly the end

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalBytes != gb {
		t.Errorf("total = %d bytes, want %d. The instant the period ends is the "+
			"first instant of the next one, so counting it here bills it on two "+
			"statements.", got.TotalBytes, gb)
	}

	// And it does land on the next month, rather than falling in a gap between
	// the two.
	next := store.StatementPeriod{Start: p.End, End: p.End.AddDate(0, 1, 0)}
	after, err := a.Preview(ctx, f.operator, next)
	if err != nil {
		t.Fatal(err)
	}
	if after.TotalBytes != 7*gb {
		t.Errorf("the next month has %d bytes, want %d — half-open periods must "+
			"leave no gap either", after.TotalBytes, 7*gb)
	}
}

// ─── What must be refused ────────────────────────────────────────────────

// An operator with no rate for a day that has usage cannot be invoiced. Billing
// it at zero would make the month look settled for nothing.
func TestUsageWithNoAgreedRateRefusesToBill(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	// A rate that only starts halfway through, and usage before it.
	rate(t, f, a, 15000, p.Start.AddDate(0, 0, 20))
	usage(t, f, f.routerA, p.Start.Add(5*time.Hour), gb, 0)

	_, err := a.Preview(ctx, f.operator, p)
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid. Usage on a day with no agreed rate "+
			"must refuse, not bill zero — a zero line looks like a settled month.",
			err)
	}
}

func TestAMonthThatHasNotFinishedCannotBeIssued(t *testing.T) {
	// A partial number, frozen for good, is the worst of both.
	f, a := statementFixture(t)
	ctx := context.Background()

	thisMonth := store.MonthOf(time.Now())
	rate(t, f, a, 15000, thisMonth.Start)

	_, err := a.Issue(ctx, staffActor(t), f.operator, thisMonth, "")
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid for a month still in progress", err)
	}
}

func TestAMonthCannotBeIssuedTwice(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0)

	if _, err := a.Issue(ctx, staffActor(t), f.operator, p, ""); err != nil {
		t.Fatal(err)
	}

	_, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if !errors.Is(err, store.ErrAlreadyIssued) {
		t.Fatalf("err = %v, want ErrAlreadyIssued. Two statements for one month "+
			"means paying twice, and the second looks as official as the first.",
			err)
	}
}

// ─── Issuing freezes it ──────────────────────────────────────────────────

func TestAnIssuedStatementDoesNotChangeWhenLateUsageArrives(t *testing.T) {
	// The whole reason a statement is a stored row rather than a query. A late
	// Accounting-Stop, the stale-session reaper, or a corrected rate must not
	// move a number the operator is holding on paper.
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0)

	issued, err := a.Issue(ctx, staffActor(t), f.operator, p, "September")
	if err != nil {
		t.Fatal(err)
	}
	if issued.AmountMinor != 15000 {
		t.Fatalf("amount = %d, want 15000", issued.AmountMinor)
	}

	// A late packet lands in the month that was just invoiced.
	usage(t, f, f.routerA, p.Start.Add(7*time.Hour), 10*gb, 0)

	again, err := a.StatementByID(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.AmountMinor != 15000 {
		t.Errorf("the issued amount changed to %d after late usage arrived. An "+
			"invoice already sent must not move.", again.AmountMinor)
	}
	if again.TotalBytes != gb {
		t.Errorf("the issued byte total changed to %d", again.TotalBytes)
	}

	// A fresh preview does see it, which is how the difference gets noticed.
	preview, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}
	if preview.TotalBytes != 11*gb {
		t.Errorf("preview = %d bytes, want %d — a preview is live by design",
			preview.TotalBytes, 11*gb)
	}
}

func TestAnIssuedLineKeepsTheRouterNameItHadAtTheTime(t *testing.T) {
	// A frozen invoice that changes what it says because somebody renamed a
	// router is not frozen, and one that cannot be read because the router was
	// removed is worse.
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0)

	issued, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	exec(t, f.pool, `UPDATE routers SET name = 'Renamed Later' WHERE id = $1`, f.routerA)

	got, err := a.StatementByID(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Lines) != 1 {
		t.Fatalf("%d lines, want 1", len(got.Lines))
	}
	if got.Lines[0].RouterName == "Renamed Later" {
		t.Error("the statement line followed a later rename, so an old invoice " +
			"no longer says what it said when it was sent")
	}
	if got.Lines[0].RouterName != "R1" {
		t.Errorf("router name = %q, want R1", got.Lines[0].RouterName)
	}
}

func TestIssuingRecordsTheBreakdown(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	for day := 0; day < 3; day++ {
		usage(t, f, f.routerA, p.Start.AddDate(0, 0, day).Add(6*time.Hour), gb, 0)
		usage(t, f, f.routerB, p.Start.AddDate(0, 0, day).Add(7*time.Hour), gb, 0)
	}

	issued, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.StatementByID(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Lines) != 6 {
		t.Fatalf("%d lines stored, want 6 (three days, two routers)", len(got.Lines))
	}

	var sum int64
	for _, l := range got.Lines {
		sum += l.AmountMinor
		if l.MinorPerGB != 15000 {
			t.Errorf("line rate = %d, want the 15000 frozen at issue", l.MinorPerGB)
		}
	}
	if sum != got.AmountMinor {
		t.Errorf("stored lines sum to %d but the statement says %d",
			sum, got.AmountMinor)
	}
}

// ─── Traffic nobody could be charged for ─────────────────────────────────

func TestTheStatementShowsUsageThatCouldNotBeCharged(t *testing.T) {
	// We pay the operator for it either way, so this is the moment somebody can
	// still ask why it happened.
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0)

	exec(t, f.pool, `
		INSERT INTO unattributed_usage
		    (id, router_id, operator_id, acct_session_id,
		     input_bytes, output_bytes, duration_seconds,
		     first_seen_at, last_seen_at)
		VALUES ($1, $2, $3, 'orphan', $4, 0, 60, $5, $5)`,
		uuid.New(), f.routerA, f.operator, 2*gb, p.Start.Add(8*time.Hour))

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}

	if got.UnattributedBytes != 2*gb {
		t.Errorf("unattributed = %d, want %d", got.UnattributedBytes, 2*gb)
	}
	// Not added to the amount. It is context, not a charge: the operator bills
	// us from their own counters regardless.
	if got.AmountMinor != 15000 {
		t.Errorf("amount = %d, want 15000 — unattributed bytes must not be "+
			"added twice", got.AmountMinor)
	}
}

// ─── One operator's bill is not another's ────────────────────────────────

func TestAStatementOnlyCountsItsOwnOperatorsTraffic(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0)

	// A second operator with its own router and its own traffic.
	other := uuid.New()
	otherSite := uuid.New()
	otherRouter := uuid.New()
	exec(t, f.pool, `INSERT INTO operators (id, legal_name, status)
	                 VALUES ($1, 'Someone Else', 'active')`, other)
	exec(t, f.pool, `INSERT INTO sites (id, operator_id, name, city)
	                 VALUES ($1, $2, 'Their Site', 'Aden')`, otherSite, other)
	exec(t, f.pool, `INSERT INTO routers
	                 (id, site_id, operator_id, name, nas_identifier, status)
	                 VALUES ($1, $2, $3, 'Theirs', 'nl-other-01', 'live')`,
		otherRouter, otherSite, other)
	exec(t, f.pool, `
		INSERT INTO usage_events
		    (time, card_id, router_id, operator_id, session_id,
		     delta_in_bytes, delta_out_bytes, delta_seconds)
		VALUES ($1, $2, $3, $4, $5, $6, 0, 60)`,
		p.Start.Add(6*time.Hour), f.card, otherRouter, other, uuid.New(), 50*gb)

	got, err := a.Preview(ctx, f.operator, p)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalBytes != gb {
		t.Errorf("total = %d bytes, want %d — another operator's traffic must "+
			"never appear on this bill", got.TotalBytes, gb)
	}
}

// ─── Paid and disputed ───────────────────────────────────────────────────

func TestMarkingAStatementPaidRecordsWhen(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0)
	issued, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.SetStatementStatus(ctx, staffActor(t), issued.ID, "paid")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "paid" {
		t.Errorf("status = %q, want paid", got.Status)
	}
	if got.PaidAt == nil {
		t.Error("paid with no date, so nobody can tell when the money left")
	}
}

func TestADisputeDoesNotChangeTheAmount(t *testing.T) {
	// A disagreement is recorded beside an invoice, not by editing it. An
	// invoice that changes when somebody complains is not a record of anything.
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0)
	issued, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.SetStatementStatus(ctx, staffActor(t), issued.ID, "disputed")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "disputed" {
		t.Errorf("status = %q, want disputed", got.Status)
	}
	if got.AmountMinor != issued.AmountMinor {
		t.Errorf("the amount changed from %d to %d when disputed",
			issued.AmountMinor, got.AmountMinor)
	}
	if got.PaidAt != nil {
		t.Error("a disputed statement has a paid date")
	}
}

func TestAnUnknownStatementIsNotFound(t *testing.T) {
	_, a := statementFixture(t)
	ctx := context.Background()

	if _, err := a.StatementByID(ctx, uuid.New()); !errors.Is(err, store.ErrNoStatement) {
		t.Errorf("err = %v, want ErrNoStatement", err)
	}
	if _, err := a.SetStatementStatus(ctx, staffActor(t), uuid.New(), "paid"); !errors.Is(err, store.ErrNoStatement) {
		t.Errorf("err = %v, want ErrNoStatement", err)
	}
}

// ─── Listing ─────────────────────────────────────────────────────────────

func TestListingStatementsCanBeScopedToOneOperator(t *testing.T) {
	// The shape the operator dashboard needs: their statements and nobody
	// else's. Ownership is still checked above this, but a list that cannot be
	// scoped at all could never be used for it.
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), gb, 0)
	if _, err := a.Issue(ctx, staffActor(t), f.operator, p, ""); err != nil {
		t.Fatal(err)
	}

	all, err := a.ListStatements(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("%d statements, want 1", len(all))
	}
	if all[0].OperatorName != "Test Operator" {
		t.Errorf("operator name = %q, want Test Operator", all[0].OperatorName)
	}

	mine, err := a.ListStatements(ctx, &f.operator)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 {
		t.Fatalf("%d statements for the operator, want 1", len(mine))
	}

	someoneElse := uuid.New()
	none, err := a.ListStatements(ctx, &someoneElse)
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Errorf("%d statements for an operator with none, want 0", len(none))
	}
}

// A list does not carry the breakdown: twelve months of four hundred lines each
// is not a list.
func TestListingDoesNotLoadEveryLine(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	for day := 0; day < 5; day++ {
		usage(t, f, f.routerA, p.Start.AddDate(0, 0, day).Add(6*time.Hour), gb, 0)
	}
	if _, err := a.Issue(ctx, staffActor(t), f.operator, p, ""); err != nil {
		t.Fatal(err)
	}

	list, err := a.ListStatements(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("%d statements, want 1", len(list))
	}
	if len(list[0].Lines) != 0 {
		t.Errorf("the list carried %d lines", len(list[0].Lines))
	}

	full, err := a.StatementByID(ctx, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Lines) != 5 {
		t.Errorf("%d lines when asked for one statement, want 5", len(full.Lines))
	}
}
