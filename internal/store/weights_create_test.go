package store_test

import (
	"context"
	"testing"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Creating an operator WITH a price must weigh it.
//
// ─── What this protects ──────────────────────────────────────────────────
//
// The weight was only ever computed when a price CHANGED. An operator created
// with the right price, first time, kept the default weight of 1.0 — "this
// one costs exactly the standard" — whatever price was typed, and nothing on
// any screen said otherwise.
//
// So the way to be billed wrong was to do it correctly:
//
//	created at 200/GB, weight 1.0   a 1 GB card served 1000 MB, not 750
//	                                 → paid 200, charged 150, 50 lost a card
//	created at 142/GB, weight 1.0   a 1 GB card served 1000 MB, not 1056
//	                                 → the customer short 56 MB he paid for
//
// Two live operators were in exactly this state when it was found.
func TestCreatingAnOperatorWithAPriceWeighsIt(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	standard := int64(15000)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatalf("set policy: %v", err)
	}

	// Each is a rate the create form can produce, with the weight it implies
	// against a 150 rial standard.
	for _, tc := range []struct {
		name   string
		rate   int64
		expect int
	}{
		{"above standard", 20000, 13333},
		{"exactly standard", 15000, 10000},
		// The one the stored data could not distinguish. A cheap operator is
		// NOT floored at 1.0: 142 against 150 is 0.9466, and a 1 GB card at
		// this operator is worth 1056 MB rather than 1000.
		{"below standard", 14200, 9466},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op, err := a.CreateOperator(ctx, actor, store.NewOperator{
				LegalName:      "Created At " + tc.name,
				RateMinorPerGB: tc.rate,
			})
			if err != nil {
				t.Fatal(err)
			}

			weights, err := a.Weights(ctx)
			if err != nil {
				t.Fatal(err)
			}

			for _, w := range weights {
				if w.OperatorID != op.ID {
					continue
				}
				if w.WeightBps != tc.expect {
					t.Errorf("weight %d, want %d — created at %d against a "+
						"%d standard, and a weight of %d would mean every "+
						"byte here costs what the standard costs",
						w.WeightBps, tc.expect, tc.rate, standard,
						store.WeightUnit)
				}
				return
			}
			t.Fatalf("operator %s is not in the weight list", op.ID)
		})
	}
}

// A price agreed now but effective later must not weigh anything yet.
//
// The weight is what a byte costs TODAY. Applying a future rate the moment it
// is agreed would change every customer's allowance at that operator before
// the day the price was agreed to start.
func TestAFuturePriceDoesNotWeighTheOperatorYet(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	actor := audit.System("test")

	standard := int64(15000)
	if _, err := a.SetPolicy(ctx, actor, &standard); err != nil {
		t.Fatal(err)
	}

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{
		LegalName:      "Starts Next Week",
		RateMinorPerGB: 34000,
		RateFrom:       store.Today().AddDate(0, 0, 7),
	})
	if err != nil {
		t.Fatal(err)
	}

	weights, err := a.Weights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range weights {
		if w.OperatorID != op.ID {
			continue
		}
		if w.WeightBps != store.WeightUnit {
			t.Errorf("weight %d, want %d — the 340 rate does not start for "+
				"a week, so nothing served today costs more than standard",
				w.WeightBps, store.WeightUnit)
		}
		return
	}
	t.Fatalf("operator %s is not in the weight list", op.ID)
}
