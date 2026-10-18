package store_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"

	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// What we pay each operator per GB.
//
// This replaced operators.revenue_share_bps, which could not express the
// business at all: we buy bandwidth per GB rather than share revenue, and a
// percentage cannot hold "150 YER per GB".
//
// The reason it is a table and not a column is that a single column silently
// rewrites history — raise a price on the 15th and every day already billed is
// re-priced. Most of what follows is about that.

func TestAnOperatorCanBeCreatedWithARate(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()

	op, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{
		LegalName: "Al-Noor Internet", RateMinorPerGB: 15000,
	})
	if err != nil {
		t.Fatal(err)
	}

	if op.RateMinorPerGB == nil {
		t.Fatal("the rate it was created with came back nil")
	}
	if *op.RateMinorPerGB != 15000 {
		t.Errorf("rate = %d, want 15000", *op.RateMinorPerGB)
	}

	// And it is readable back, not just returned once.
	again, err := a.GetOperator(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.RateMinorPerGB == nil || *again.RateMinorPerGB != 15000 {
		t.Errorf("read back %v, want 15000", again.RateMinorPerGB)
	}
}

// No rate is a real state and must not read as zero.
//
// An operator with no agreed price cannot be invoiced at all. Zero would produce
// a month's invoice worth nothing and look settled.
func TestAnOperatorWithNoRateReportsNoRateNotZero(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()

	op, err := a.CreateOperator(ctx, staffActor(t),
		store.NewOperator{LegalName: "Price Not Agreed Yet"})
	if err != nil {
		t.Fatal(err)
	}

	if op.RateMinorPerGB != nil {
		t.Errorf("rate = %d, want nil — an operator with no agreed price must "+
			"not look like one we pay nothing", *op.RateMinorPerGB)
	}

	_, ok, err := a.RateOn(ctx, op.ID, store.Today())
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("RateOn found a rate that was never set")
	}

	// Every read path, not just the one create returned. Reading NULL as 0 in a
	// query would make an operator who cannot be invoiced look like one we have
	// agreed to pay nothing — and a zero invoice looks like a settled month.
	got, err := a.GetOperator(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RateMinorPerGB != nil {
		t.Errorf("GetOperator reported rate %d, want nil", *got.RateMinorPerGB)
	}

	list, err := a.ListOperators(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, o := range list {
		if o.ID != op.ID {
			continue
		}
		found = true
		if o.RateMinorPerGB != nil {
			t.Errorf("ListOperators reported rate %d, want nil", *o.RateMinorPerGB)
		}
	}
	if !found {
		t.Fatal("the operator was not in the list")
	}
}

// "changed to 300 YER" is not evidence of anything without the price it
// replaced. This is the one field a dispute turns on.
func TestChangingARateRecordsWhatItWas(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Correction"})
	if err != nil {
		t.Fatal(err)
	}

	// Set it, then correct it on the same day, which is the case that has a
	// previous value to record.
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 15000, store.Today(), "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 30000, store.Today(),
		"renegotiated", false); err != nil {
		t.Fatal(err)
	}

	var before, after *int64
	err = pool.QueryRow(ctx, `
		SELECT (before->>'minorPerGb')::bigint, (after->>'minorPerGb')::bigint
		FROM audit_log
		WHERE target_id = $1 AND action = 'operator.rate_set'
		  AND before IS NOT NULL
		ORDER BY at DESC, id DESC LIMIT 1`, op.ID).Scan(&before, &after)
	if err != nil {
		t.Fatalf("no audit row recorded a rate change with a previous value: %v", err)
	}

	if before == nil || *before != 15000 {
		t.Errorf("before = %v, want the rate it replaced (15000). Without it "+
			"there is no way to prove what we were paying.", before)
	}
	if after == nil || *after != 30000 {
		t.Errorf("after = %v, want 30000", after)
	}
}

// ─── The reason this is effective-dated ──────────────────────────────────

// A new rate must not re-price days that are already settled.
func TestANewRateDoesNotChangeWhatAnOlderDayCost(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{
		LegalName: "Renegotiated",
		// 150 YER/GB from the 1st of last month.
		RateMinorPerGB: 15000,
		RateFrom:       store.Today().AddDate(0, -1, 0),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Then 300 from today.
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 30000, store.Today(),
		"price went up", false); err != nil {
		t.Fatal(err)
	}

	// Today costs the new rate.
	now, ok, err := a.RateOn(ctx, op.ID, store.Today())
	if err != nil || !ok {
		t.Fatalf("no rate today: %v", err)
	}
	if now.MinorPerGB != 30000 {
		t.Errorf("today's rate = %d, want 30000", now.MinorPerGB)
	}

	// Last week still costs the old one. This is the whole point: a single
	// column would have re-priced it to 30000 and changed what we owed for days
	// that are already settled.
	then, ok, err := a.RateOn(ctx, op.ID, store.Today().AddDate(0, 0, -7))
	if err != nil || !ok {
		t.Fatalf("no rate last week: %v", err)
	}
	if then.MinorPerGB != 15000 {
		t.Errorf("last week's rate = %d, want 15000 — a past day must keep the "+
			"price it was billed at", then.MinorPerGB)
	}
}

func TestARateDoesNotApplyBeforeItStarts(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor,
		store.NewOperator{LegalName: "Starts Tomorrow"})
	if err != nil {
		t.Fatal(err)
	}

	tomorrow := store.Today().AddDate(0, 0, 1)
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 15000, tomorrow, "", false); err != nil {
		t.Fatal(err)
	}

	if _, ok, err := a.RateOn(ctx, op.ID, store.Today()); err != nil {
		t.Fatal(err)
	} else if ok {
		t.Error("a rate that starts tomorrow was in force today")
	}

	if _, ok, err := a.RateOn(ctx, op.ID, tomorrow); err != nil {
		t.Fatal(err)
	} else if !ok {
		t.Error("the rate was not in force on the day it starts")
	}
}

// The newest rate on or before the date wins, not the newest row written.
func TestTheRateInForceIsTheNewestOnOrBeforeTheDateNotTheLastWritten(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Out Of Order"})
	if err != nil {
		t.Fatal(err)
	}

	// Written newest first, deliberately: ordering by created_at instead of
	// effective_from would pick the wrong one.
	for _, r := range []struct {
		rate int64
		days int
	}{
		{30000, 0},   // from today
		{15000, -30}, // from a month ago, written second
	} {
		if _, err := a.SetOperatorRate(ctx, actor, op.ID, r.rate,
			store.Today().AddDate(0, 0, r.days), "", false); err != nil {
			t.Fatal(err)
		}
	}

	got, ok, err := a.RateOn(ctx, op.ID, store.Today())
	if err != nil || !ok {
		t.Fatalf("no rate: %v", err)
	}
	if got.MinorPerGB != 30000 {
		t.Errorf("rate today = %d, want 30000. Picking the most recently "+
			"written row rather than the newest effective date gives 15000.",
			got.MinorPerGB)
	}
}

// ─── History is not editable ─────────────────────────────────────────────

func TestARateAlreadyInThePastCannotBeChanged(t *testing.T) {
	// It may already have been billed at, and rewriting it changes what we owed
	// for a settled day. A new rate from a later date is always allowed, which
	// is how a renegotiation is recorded.
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Settled"})
	if err != nil {
		t.Fatal(err)
	}

	lastWeek := store.Today().AddDate(0, 0, -7)
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 15000, lastWeek, "", false); err != nil {
		t.Fatal(err)
	}

	_, err = a.SetOperatorRate(ctx, actor, op.ID, 99000, lastWeek, "trying to rewrite", false)
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid — a past rate must not be editable", err)
	}

	// And it really did not change.
	got, ok, err := a.RateOn(ctx, op.ID, lastWeek)
	if err != nil || !ok {
		t.Fatalf("no rate: %v", err)
	}
	if got.MinorPerGB != 15000 {
		t.Errorf("rate = %d, want the original 15000", got.MinorPerGB)
	}
}

func TestTodaysRateCanStillBeCorrected(t *testing.T) {
	// Nothing has been billed with it yet, so a typo must be fixable without
	// waiting a day to do it.
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Typo"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 150000, store.Today(),
		"one zero too many", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 15000, store.Today(),
		"corrected", false); err != nil {
		t.Fatalf("today's rate could not be corrected: %v", err)
	}

	got, ok, err := a.RateOn(ctx, op.ID, store.Today())
	if err != nil || !ok {
		t.Fatalf("no rate: %v", err)
	}
	if got.MinorPerGB != 15000 {
		t.Errorf("rate = %d, want the corrected 15000", got.MinorPerGB)
	}

	// One row for the day, not two. The UNIQUE constraint is what guarantees
	// "the rate in force" is never ambiguous.
	rates, err := a.OperatorRates(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rates) != 1 {
		t.Errorf("%d rates for one day, want 1 — two rows for the same date "+
			"makes the rate in force a coin toss", len(rates))
	}
}

// ─── The history itself ──────────────────────────────────────────────────

func TestTheRateHistoryComesBackNewestFirst(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Three Rates"})
	if err != nil {
		t.Fatal(err)
	}

	for _, days := range []int{-60, -30, 0} {
		if _, err := a.SetOperatorRate(ctx, actor, op.ID, 15000,
			store.Today().AddDate(0, 0, days), "", false); err != nil {
			t.Fatal(err)
		}
	}

	rates, err := a.OperatorRates(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rates) != 3 {
		t.Fatalf("%d rates, want 3", len(rates))
	}
	for i := 1; i < len(rates); i++ {
		if !rates[i].EffectiveFrom.Before(rates[i-1].EffectiveFrom) {
			t.Errorf("rates are not newest first: %v then %v",
				rates[i-1].EffectiveFrom, rates[i].EffectiveFrom)
		}
	}
}

func TestOneOperatorsRatesAreNotAnothers(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	cheap, err := a.CreateOperator(ctx, actor, store.NewOperator{
		LegalName: "Cheap", RateMinorPerGB: 15000,
	})
	if err != nil {
		t.Fatal(err)
	}
	dear, err := a.CreateOperator(ctx, actor, store.NewOperator{
		LegalName: "Expensive", RateMinorPerGB: 30000,
	})
	if err != nil {
		t.Fatal(err)
	}

	got, _, err := a.RateOn(ctx, cheap.ID, store.Today())
	if err != nil {
		t.Fatal(err)
	}
	if got.MinorPerGB != 15000 {
		t.Errorf("cheap operator's rate = %d, want 15000", got.MinorPerGB)
	}

	got, _, err = a.RateOn(ctx, dear.ID, store.Today())
	if err != nil {
		t.Fatal(err)
	}
	if got.MinorPerGB != 30000 {
		t.Errorf("expensive operator's rate = %d, want 30000", got.MinorPerGB)
	}
}

// ─── The date is a date in Asia/Aden ─────────────────────────────────────

func TestTheEffectiveDateIsNormalisedToADateInAden(t *testing.T) {
	// Yemen is UTC+3. A caller sending a timestamp late on the 30th in UTC means
	// the 1st in Aden, and storing the UTC date would start the rate a day early
	// — which at a month boundary is a day of traffic billed at the wrong price.
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Boundary"})
	if err != nil {
		t.Fatal(err)
	}

	// 22:00 on 30 September UTC is 01:00 on 1 October in Aden.
	utcLate := time.Date(2026, time.September, 30, 22, 0, 0, 0, time.UTC)
	rate, err := a.SetOperatorRate(ctx, actor, op.ID, 15000, utcLate, "", false)
	if err != nil {
		t.Fatal(err)
	}

	if got := rate.EffectiveFrom.Format("2006-01-02"); got != "2026-10-01" {
		t.Errorf("effective_from = %s, want 2026-10-01 — the date is a civil "+
			"date in Asia/Aden, and using the UTC date starts the rate a day "+
			"early", got)
	}
}

// ─── A rate above what we sell for ───────────────────────────────────────

// The rule that did not exist in October.
//
// A rate of 340 YER/GB was agreed while a package was on sale at 200, the API
// accepted it in silence, and every gigabyte served under it lost 140 YER for
// weeks. Nothing anywhere expressed "we must never pay more for a gigabyte
// than we sold it for" — so nothing could object.
func TestARateAboveTheCheapestPackageIsRefused(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	// A gigabyte on sale for 200 YER. The real package, at the real price.
	exec(t, f.pool, `UPDATE packages
	                 SET price_minor = 20000, data_limit_bytes = 1000000000
	                 WHERE id = $1`, f.pkg)

	_, err := f.pg.Admin().SetOperatorRate(ctx, audit.System("test"),
		f.operator, 34000, store.Today(), "منصور", false)

	if err == nil {
		t.Fatal("a rate of 340 per GB was accepted against a package selling " +
			"a gigabyte for 200 — this is the exact bug the check exists for")
	}

	ceiling, ok := store.AboveRetail(err)
	if !ok {
		t.Fatalf("refused with %v, want an AboveRetail refusal carrying the numbers", err)
	}
	if ceiling.RateMinorPerGB != 34000 {
		t.Errorf("rate reported as %d, want 34000", ceiling.RateMinorPerGB)
	}
	if ceiling.CeilingMinorPerGB != 20000 {
		t.Errorf("ceiling reported as %d, want 20000 — the package sells a "+
			"gigabyte for exactly that", ceiling.CeilingMinorPerGB)
	}

	// And nothing was written.
	var rows int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*) FROM operator_rates WHERE operator_id = $1`,
		f.operator).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("%d rate rows written, want 0 — a refused rate must not be stored", rows)
	}
}

// A rate at or below the ceiling is ordinary business and must not be blocked.
func TestARateBelowTheCheapestPackageIsAccepted(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	exec(t, f.pool, `UPDATE packages
	                 SET price_minor = 20000, data_limit_bytes = 1000000000
	                 WHERE id = $1`, f.pkg)

	if _, err := f.pg.Admin().SetOperatorRate(ctx, audit.System("test"),
		f.operator, 15000, store.Today(), "ordinary", false); err != nil {
		t.Fatalf("150 per GB against a 200 package was refused: %v", err)
	}
}

// Deliberately agreeing a loss-making rate is allowed, and recorded.
//
// There are real reasons to want one — expensive backhaul in a new area, an
// agreement signed before a price change. A check that cannot express those
// is a check somebody deletes. So it can be overridden, and the audit row
// says somebody knowingly did it.
func TestALossMakingRateCanBeAgreedDeliberatelyAndIsRecorded(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	exec(t, f.pool, `UPDATE packages
	                 SET price_minor = 20000, data_limit_bytes = 1000000000
	                 WHERE id = $1`, f.pkg)

	if _, err := f.pg.Admin().SetOperatorRate(ctx, audit.System("test"),
		f.operator, 34000, store.Today(), "expensive backhaul", true); err != nil {
		t.Fatalf("acknowledged rate was still refused: %v", err)
	}

	var after []byte
	if err := f.pool.QueryRow(ctx,
		`SELECT after FROM audit_log
		  WHERE action = 'operator.rate_set' ORDER BY at DESC LIMIT 1`).
		Scan(&after); err != nil {
		t.Fatalf("read audit row: %v", err)
	}
	if !bytes.Contains(after, []byte("acknowledgedAboveRetail")) {
		t.Errorf("the audit row does not record that this was knowingly "+
			"agreed above retail: %s", after)
	}
}

// Unlimited packages set no ceiling.
//
// A package with no data limit has no price per gigabyte. Dividing by its
// NULL limit would either error or invent a ceiling out of nothing, and an
// operator rate must not be refused by arithmetic nobody can explain.
func TestAnUnlimitedPackageSetsNoCeiling(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	exec(t, f.pool, `UPDATE packages
	                 SET price_minor = 20000, data_limit_bytes = NULL
	                 WHERE id = $1`, f.pkg)

	if _, err := f.pg.Admin().SetOperatorRate(ctx, audit.System("test"),
		f.operator, 99000, store.Today(), "no ceiling to breach", false); err != nil {
		t.Fatalf("refused against an unlimited package: %v", err)
	}
}
