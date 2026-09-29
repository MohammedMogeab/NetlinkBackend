package store_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// What the operator invoices, against what we counted.
//
// The two are never expected to match: a router counts its own interface, we
// count what sessions reported, and traffic before a customer logs in belongs to
// no session at all. So none of this looks for zero — it looks for the difference
// being recorded, signed the right way round, and measurable.

// issued makes one issued statement worth a known amount.
func issued(t *testing.T, f *fixture, a *store.Admin, bytes int64) store.Statement {
	t.Helper()
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(6*time.Hour), bytes, 0)

	s, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRecordingAClaimLeavesOurNumbersAlone(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)

	got, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID,
		110*gb, 165000, "invoice 4471")
	if err != nil {
		t.Fatal(err)
	}

	if got.TotalBytes != s.TotalBytes {
		t.Errorf("our byte total changed from %d to %d when their claim was "+
			"recorded", s.TotalBytes, got.TotalBytes)
	}
	if got.AmountMinor != s.AmountMinor {
		t.Errorf("our amount changed from %d to %d", s.AmountMinor, got.AmountMinor)
	}

	if got.ClaimedBytes == nil || *got.ClaimedBytes != 110*gb {
		t.Errorf("claimed bytes = %v, want %d", got.ClaimedBytes, 110*gb)
	}
	if got.ClaimedAmountMinor == nil || *got.ClaimedAmountMinor != 165000 {
		t.Errorf("claimed amount = %v, want 165000", got.ClaimedAmountMinor)
	}
	if got.ClaimRecordedAt == nil {
		t.Error("no date recorded, so nobody can tell when the invoice arrived")
	}
	if got.ClaimNote != "invoice 4471" {
		t.Errorf("note = %q, want the invoice reference", got.ClaimNote)
	}
}

// No claim is not a claim of zero. One is waiting for an invoice; the other is a
// disagreement about the whole month.
func TestNoClaimIsNotAClaimOfZero(t *testing.T) {
	f, a := statementFixture(t)

	s := issued(t, f, a, 100*gb)

	if s.ClaimedBytes != nil {
		t.Errorf("a fresh statement already had a claim of %d", *s.ClaimedBytes)
	}
	if _, ok := s.ByteDrift(); ok {
		t.Error("ByteDrift reported a comparison with nothing to compare against")
	}
	if _, ok := s.DriftPercent(); ok {
		t.Error("DriftPercent reported a figure with no claim")
	}
	if _, ok := s.AmountDrift(); ok {
		t.Error("AmountDrift reported a figure with no claim")
	}
}

// ─── The sign is the meaning ─────────────────────────────────────────────

func TestDriftIsPositiveWhenTheOperatorClaimsMore(t *testing.T) {
	// The usual direction, and not by itself wrong.
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)
	got, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 110*gb, 165000, "")
	if err != nil {
		t.Fatal(err)
	}

	drift, ok := got.ByteDrift()
	if !ok {
		t.Fatal("no drift reported")
	}
	if drift != 10*gb {
		t.Errorf("drift = %d, want %d (theirs minus ours)", drift, 10*gb)
	}

	pct, _ := got.DriftPercent()
	if math.Abs(pct-10) > 0.001 {
		t.Errorf("drift = %.4f%%, want 10%%", pct)
	}
}

func TestDriftIsNegativeWhenWeCountedMore(t *testing.T) {
	// Rarer and more interesting: it usually means we are counting something
	// twice. A helper that returned an absolute value would hide it.
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)
	got, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 90*gb, 135000, "")
	if err != nil {
		t.Fatal(err)
	}

	drift, _ := got.ByteDrift()
	if drift != -10*gb {
		t.Errorf("drift = %d, want %d", drift, -10*gb)
	}
	pct, _ := got.DriftPercent()
	if math.Abs(pct-(-10)) > 0.001 {
		t.Errorf("drift = %.4f%%, want -10%%", pct)
	}
}

// Bytes agreeing while amounts do not means the rate was applied differently,
// which is a different conversation from the counters disagreeing.
func TestTheAmountCanDriftWhileTheBytesAgree(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb) // 100 GB at 150.00 is 15000.00 YER

	// They agree on the bytes and bill double the rate.
	got, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID,
		s.TotalBytes, s.AmountMinor*2, "billed at 300")
	if err != nil {
		t.Fatal(err)
	}

	if drift, _ := got.ByteDrift(); drift != 0 {
		t.Errorf("byte drift = %d, want 0", drift)
	}
	amount, ok := got.AmountDrift()
	if !ok {
		t.Fatal("no amount drift reported")
	}
	if amount != s.AmountMinor {
		t.Errorf("amount drift = %d, want %d — the bytes agreeing must not hide "+
			"a rate applied differently", amount, s.AmountMinor)
	}
}

// A month where we recorded nothing and they claim something is the most
// interesting disagreement there is, so it must not divide by zero.
func TestAClaimAgainstNothingRecordedDoesNotDivideByZero(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	s, err := a.Issue(ctx, staffActor(t), f.operator, p, "no usage at all")
	if err != nil {
		t.Fatal(err)
	}
	if s.TotalBytes != 0 {
		t.Fatalf("this test needs an empty month; got %d bytes", s.TotalBytes)
	}

	got, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 50*gb, 7500, "")
	if err != nil {
		t.Fatal(err)
	}

	pct, ok := got.DriftPercent()
	if !ok {
		t.Fatal("no drift reported")
	}
	if math.IsInf(pct, 0) || math.IsNaN(pct) {
		t.Fatalf("drift = %v — dividing by an empty month must not produce "+
			"infinity or NaN, because both break every alert downstream", pct)
	}
	if pct != 100 {
		t.Errorf("drift = %v%%, want 100", pct)
	}
}

func TestAnEmptyMonthWithNoClaimedUsageDoesNotDrift(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	s, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 0, 0, "nothing served")
	if err != nil {
		t.Fatal(err)
	}
	pct, ok := got.DriftPercent()
	if !ok || pct != 0 {
		t.Errorf("drift = %v (ok=%v), want 0 — both sides agreeing on nothing is "+
			"agreement, not a 100%% disagreement", pct, ok)
	}
}

// ─── Corrections ─────────────────────────────────────────────────────────

func TestAClaimCanBeCorrected(t *testing.T) {
	// An invoice arrives, gets withdrawn, and arrives again. Refusing the second
	// would leave the system holding a number the operator no longer stands by.
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)

	if _, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 200*gb, 300000, "wrong"); err != nil {
		t.Fatal(err)
	}
	got, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 110*gb, 165000, "corrected")
	if err != nil {
		t.Fatalf("a corrected invoice was refused: %v", err)
	}

	if got.ClaimedBytes == nil || *got.ClaimedBytes != 110*gb {
		t.Errorf("claimed bytes = %v, want the corrected %d", got.ClaimedBytes, 110*gb)
	}
	if got.ClaimNote != "corrected" {
		t.Errorf("note = %q, want corrected", got.ClaimNote)
	}
}

func TestANegativeClaimIsRefused(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)

	if _, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, -1, 100, ""); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid for negative bytes", err)
	}
	if _, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 100, -1, ""); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid for a negative amount", err)
	}
}

func TestAClaimOnAnUnknownStatementIsNotFound(t *testing.T) {
	_, a := statementFixture(t)
	ctx := context.Background()

	_, err := a.RecordOperatorClaim(ctx, staffActor(t), uuid.New(), gb, 15000, "")
	if !errors.Is(err, store.ErrNoStatement) {
		t.Errorf("err = %v, want ErrNoStatement", err)
	}
}

// ─── What the job publishes ──────────────────────────────────────────────

func TestWorstClaimDriftIgnoresMonthsWithNoClaim(t *testing.T) {
	// A statement nobody has invoiced for must not count as agreeing. Averaged in
	// as zero it would hide a real disagreement behind months of silence.
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)

	pct, n, err := a.WorstClaimDrift(ctx, lastMonth().Start.AddDate(0, -6, 0))
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("counted %d claims, want 0 — nothing has been invoiced yet", n)
	}
	if pct != 0 {
		t.Errorf("drift = %v with no claims, want 0", pct)
	}

	if _, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 110*gb, 165000, ""); err != nil {
		t.Fatal(err)
	}

	pct, n, err = a.WorstClaimDrift(ctx, lastMonth().Start.AddDate(0, -6, 0))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("counted %d claims, want 1", n)
	}
	if math.Abs(pct-10) > 0.001 {
		t.Errorf("worst drift = %.4f%%, want 10%%", pct)
	}
}

// Absolute value, so an operator claiming far less is as visible as one claiming
// far more.
func TestWorstClaimDriftReportsUnderClaimingToo(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)
	if _, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 70*gb, 105000, ""); err != nil {
		t.Fatal(err)
	}

	pct, _, err := a.WorstClaimDrift(ctx, lastMonth().Start.AddDate(0, -6, 0))
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(pct-30) > 0.001 {
		t.Errorf("worst drift = %.4f%%, want 30%% — under-claiming by 30%% is as "+
			"far out as over-claiming by 30%% and usually means we double-counted",
			pct)
	}
}

func TestWorstClaimDriftIgnoresMonthsBeforeTheWindow(t *testing.T) {
	// So that one bad month two years ago does not hold an alert on for ever.
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)
	if _, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 200*gb, 300000, ""); err != nil {
		t.Fatal(err)
	}

	// A window that starts after the statement's month.
	future := lastMonth().Start.AddDate(0, 2, 0)
	pct, n, err := a.WorstClaimDrift(ctx, future)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 || pct != 0 {
		t.Errorf("drift = %v over %d claims, want nothing — the month is outside "+
			"the window", pct, n)
	}
}

func TestStatementsAwaitingClaimCountsWhatWeHaveNotBeenBilledFor(t *testing.T) {
	f, a := statementFixture(t)
	ctx := context.Background()

	s := issued(t, f, a, 100*gb)

	n, err := a.StatementsAwaitingClaim(ctx, store.Today())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d statements awaiting a claim, want 1", n)
	}

	if _, err := a.RecordOperatorClaim(ctx, staffActor(t), s.ID, 100*gb, 150000, ""); err != nil {
		t.Fatal(err)
	}

	n, err = a.StatementsAwaitingClaim(ctx, store.Today())
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d statements awaiting a claim after one was recorded, want 0", n)
	}
}
