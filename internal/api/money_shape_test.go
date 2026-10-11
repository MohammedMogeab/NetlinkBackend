package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// What a money amount is called on the wire.
//
// ─── Why a test about a field name ───────────────────────────────────────
//
// There were two structs for one idea. `money` sent {"amount": 150000} and
// `moneyResponse` sent {"minor": 150000}, and the field holding each was
// called Amount either way, so nothing in Go looked wrong.
//
// The phone app reads money.amount. Package prices came from `money` and
// rendered correctly; transaction amounts came from `moneyResponse` and
// rendered as
//
//	NaN YER
//
// because Math.round(undefined / 100) is NaN. No error, no crash, no 500 —
// a customer's purchase history simply showed NaN on every row, and the
// screenshot was the first anybody knew of it.
//
// A compiler cannot catch this: both structs compile, both marshal, and the
// app is a different language. The contract test next door checks that every
// route the app calls exists, which is the other half of the same lesson and
// would not have caught this one.
//
// So: the shape is asserted, in the only place it can be.

// Every response the phone app reads a money value out of.
//
// Adding an endpoint that returns money means adding it here. If that feels
// like a chore, it is a smaller one than NaN reaching a customer.
func TestEveryMoneyTheAppReadsIsCalledAmount(t *testing.T) {
	cases := []struct {
		what string
		give any
	}{
		{
			// GET /v1/me/transactions and /v1/me/transactions/{id}
			what: "a transaction",
			give: transactionResponse{
				ID:     "t-1",
				Amount: money{Amount: 150000, Currency: "YER"},
			},
		},
		{
			// POST /v1/orders and the order list
			what: "an order",
			give: orderSummaryResponse{
				ID:        "o-1",
				UnitPrice: money{Amount: 150000, Currency: "YER"},
				Total:     money{Amount: 300000, Currency: "YER"},
			},
		},
		{
			// GET /v1/packages — this one was always right, and is here so
			// that making the others match cannot quietly change it.
			what: "a package price",
			give: packageResponse{
				ID:    "p-1",
				Price: money{Amount: 150000, Currency: "YER"},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			raw, err := json.Marshal(c.give)
			if err != nil {
				t.Fatalf("could not marshal %s: %v", c.what, err)
			}
			got := string(raw)

			if !strings.Contains(got, `"amount":150000`) {
				t.Errorf("%s does not carry its money as \"amount\".\n"+
					"The app reads money.amount and will render NaN.\n"+
					"got: %s", c.what, got)
			}

			// The specific wrong answer, named. A future struct that sends
			// both would pass the check above and still be two shapes.
			if strings.Contains(got, `"minor":`) {
				t.Errorf("%s still sends \"minor\". That is the old "+
					"moneyResponse shape, and the app cannot read it.\n"+
					"got: %s", c.what, got)
			}
		})
	}
}

// The operator portal is deliberately not in the list above.
//
// It has its own moneyJSON with "minor", portal/src/lib/api.ts declares
// Money = { minor, currency }, and the two agree. Changing it to match the
// app would break a working client to tidy a name.
//
// This test says so out loud, so that "make them all the same" is a decision
// somebody takes on purpose rather than a cleanup that breaks the portal.
func TestTheOperatorPortalKeepsItsOwnShapeOnPurpose(t *testing.T) {
	raw, err := json.Marshal(moneyJSON{Minor: 150000, Currency: "YER"})
	if err != nil {
		t.Fatalf("could not marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"minor":150000`) {
		t.Errorf("the operator portal reads money.minor, and this no longer "+
			"sends it. portal/src/lib/api.ts has to change in the same "+
			"commit.\ngot: %s", raw)
	}
}
