package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// A gigabyte costs more at some operators than others.
//
// ─── What these protect ──────────────────────────────────────────────────
//
// A card's balance is measured at the standard rate, so a byte served at an
// operator costing twice the standard has to spend twice as much of it. Get
// that multiplier wrong in either direction and the failure is silent: too
// low and the margin problem this was built for is still there; too high and
// customers are quietly short-changed, which is worse.

// Weighting is off until somebody turns it on, and off means identical.
func TestWithNoStandardRateEveryByteStillSpendsOneByte(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()

	if _, err := a.SetOperatorRate(ctx, audit.System("test"),
		f.operator, 34000, store.Today(), "expensive", true); err != nil {
		t.Fatal(err)
	}

	weights, err := a.Weights(ctx)
	if err != nil {
		t.Fatal(err)
	}

	for _, w := range weights {
		if w.WeightBps != store.WeightUnit {
			t.Errorf("%s weighs %d with no standard rate set, want %d — "+
				"shipping this release must not change what anybody's data "+
				"costs them", w.Name, w.WeightBps, store.WeightUnit)
		}
	}
}

// Turning it on weighs every operator against the standard.
func TestTheStandardRateDecidesWhatEachOperatorsByteCosts(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	if _, err := a.SetOperatorRate(ctx, actor, f.operator, 34000,
		store.Today(), "", true); err != nil {
		t.Fatal(err)
	}

	// 150 YER/GB is what most of the fleet charges, so that is standard.
	standard := int64(15000)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatalf("set policy: %v", err)
	}

	weights, err := a.Weights(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var found bool
	for _, w := range weights {
		if w.OperatorID != f.operator {
			continue
		}
		found = true
		// 34000 / 15000 = 2.2667
		if w.WeightBps != 22666 {
			t.Errorf("weight %d, want 22666 (340 against a 150 standard)",
				w.WeightBps)
		}
	}
	if !found {
		t.Fatal("the operator is not in the weight list")
	}
}

// Turning it off puts everybody back to 1.0.
//
// The undo has to work. This is the one setting that changes what every
// customer in the country receives for their money.
func TestTurningWeightingOffRestoresEveryOperatorToOne(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	if _, err := a.SetOperatorRate(ctx, actor, f.operator, 34000,
		store.Today(), "", true); err != nil {
		t.Fatal(err)
	}
	standard := int64(15000)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetPolicy(ctx, actor, nil); err != nil {
		t.Fatalf("turn off: %v", err)
	}

	weights, err := a.Weights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range weights {
		if w.WeightBps != store.WeightUnit {
			t.Errorf("%s still weighs %d after weighting was turned off",
				w.Name, w.WeightBps)
		}
	}
}

// A rate change moves the weight with it, in the same transaction.
//
// A weight that can lag its rate is a window where customers are charged
// against a price nobody agreed.
func TestChangingARateMovesTheWeightWithIt(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	standard := int64(15000)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetOperatorRate(ctx, actor, f.operator, 30000,
		store.Today(), "", true); err != nil {
		t.Fatal(err)
	}

	weightOf := func() int {
		t.Helper()
		ws, err := a.Weights(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range ws {
			if w.OperatorID == f.operator {
				return w.WeightBps
			}
		}
		t.Fatal("operator missing")
		return 0
	}

	if got := weightOf(); got != 20000 {
		t.Fatalf("weight %d, want 20000 (300 against 150)", got)
	}

	// Renegotiated down, same day.
	if _, err := a.SetOperatorRate(ctx, actor, f.operator, 15000,
		store.Today(), "renegotiated", false); err != nil {
		t.Fatal(err)
	}
	if got := weightOf(); got != store.WeightUnit {
		t.Errorf("weight %d after the rate fell to standard, want %d",
			got, store.WeightUnit)
	}
}

// An absurd weight is refused rather than stored.
//
// The CHECK in migration 0031 caps it at a hundred times standard, and the
// clamp keeps the computation inside that. A card that empties in seconds is
// a support queue nobody can explain.
func TestAnAbsurdRateCannotProduceAnAbsurdWeight(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	standard := int64(1)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetOperatorRate(ctx, actor, f.operator, 99000000,
		store.Today(), "absurd", true); err != nil {
		t.Fatal(err)
	}

	ws, err := a.Weights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ws {
		if w.OperatorID == f.operator && w.WeightBps > 1000000 {
			t.Errorf("weight %d exceeds the cap the schema enforces", w.WeightBps)
		}
	}
}

// ─── The two halves have to agree ────────────────────────────────────────

// What the router is allowed to serve, and what serving it costs the card,
// must be the same amount of coverage.
//
// This is THE test for the whole mechanism. The allowance is computed in
// internal/aaa and divides by the weight; the deduction happens here and
// multiplies by it. Nothing but this checks that the two are inverses — and
// if they drift, the failure is silent in both directions: too generous an
// allowance restores the margin bug, too harsh a deduction short-changes
// customers who have done nothing wrong.
func TestTheAllowanceAndTheDeductionAgree(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")
	now := time.Now().UTC()

	// منصور's real rate against a standard of 150.
	if _, err := a.SetOperatorRate(ctx, actor, f.operator, 34000,
		store.Today(), "", true); err != nil {
		t.Fatal(err)
	}
	standard := int64(15000)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatal(err)
	}

	// A card holding exactly one standard gigabyte.
	const oneGB = int64(1_000_000_000)
	exec(t, f.pool, `UPDATE card_balances
	                 SET data_entitled = $2, data_used = 0 WHERE card_id = $1`,
		f.card, oneGB)

	weight, err := f.pg.WeightOf(ctx, f.operator)
	if err != nil {
		t.Fatal(err)
	}

	// What internal/aaa hands the router: the balance divided by the weight,
	// rounded down. Duplicated here on purpose — if that arithmetic changes,
	// this test is the thing that notices.
	realBytes := oneGB * int64(store.WeightUnit) / int64(weight)

	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "weight-01", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	raw := domain.SessionCounters{InputOctets: uint32(realBytes % (1 << 32)),
		InputGigawords: uint32(realBytes >> 32), SessionSeconds: 600}
	after, err := f.pg.ApplyUsage(ctx, aaa.Usage{
		SessionID: sid, RouterID: f.routerA, OperatorID: f.operator,
		Delta: domain.Delta{InputBytes: realBytes, Seconds: 600},
		Raw:   raw, At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Serving every byte the router was allowed should empty the card, near
	// enough. The tolerance is the two roundings — down for the allowance, up
	// for the deduction — and nothing else.
	const tolerance = int64(2)
	if diff := after.DataUsed - oneGB; diff > tolerance || diff < -tolerance {
		t.Errorf("the router was allowed %d real bytes and serving them "+
			"spent %d of a %d balance (off by %d). The allowance and the "+
			"deduction are not inverses.",
			realBytes, after.DataUsed, oneGB, diff)
	}

	// And the operator really is billed for the real bytes, not the weighted
	// ones — the weight is about the customer's balance, never about what we
	// owe. A gigabyte at 340 costs us 340 whatever a card was charged.
	t.Logf("router served %d real bytes (%.3f GB) and the card spent %d "+
		"standard bytes", realBytes, float64(realBytes)/1e9, after.DataUsed)
}

// Weighting must never touch what an operator is owed.
//
// The weight decides how fast a CUSTOMER's balance drains. What we pay for
// the traffic is the rate times the bytes that actually went down the wire,
// and those bytes are what usage_events records. Confusing the two would
// invoice an operator for coverage they did not provide.
func TestWeightingDoesNotChangeWhatAnOperatorIsOwed(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")
	now := time.Now().UTC()

	if _, err := a.SetOperatorRate(ctx, actor, f.operator, 34000,
		store.Today(), "", true); err != nil {
		t.Fatal(err)
	}
	standard := int64(15000)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatal(err)
	}

	const served = int64(500_000_000)
	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "weight-02", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pg.ApplyUsage(ctx, aaa.Usage{
		SessionID: sid, RouterID: f.routerA, OperatorID: f.operator,
		Delta: domain.Delta{InputBytes: served, Seconds: 600},
		Raw: domain.SessionCounters{InputOctets: uint32(served % (1 << 32)),
			InputGigawords: uint32(served >> 32), SessionSeconds: 600},
		At: now,
	}); err != nil {
		t.Fatal(err)
	}
	// Closing the session is what writes the accumulator out to usage_events.
	//
	// FlushStrandedUsage does not: its own comment says it covers accumulators
	// "left on sessions that are CLOSED" — the gap the other three flushers
	// leave. An open session is not stranded, which is why reaching for it
	// here produced an empty table twice.
	if err := f.pg.CloseSession(ctx, sid, "User-Request",
		now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	var billed int64
	if err := f.pool.QueryRow(ctx,
		`SELECT COALESCE(sum(delta_in_bytes + delta_out_bytes), 0)
		   FROM usage_events WHERE operator_id = $1`, f.operator).
		Scan(&billed); err != nil {
		t.Fatal(err)
	}

	if billed != served {
		t.Errorf("the operator is credited with %d bytes, want %d — the "+
			"weight is about the customer's balance and must never reach "+
			"what we owe", billed, served)
	}
}
