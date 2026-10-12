package orders_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
)

// Buying a code for somebody else.
//
// What makes this worth its own file is the one rule that is not obvious:
// "for somebody else" is NOT the opposite of "add to my balance", and the
// server has to refuse to treat it as such. The consequence of getting it
// wrong is that a customer's own card becomes claimable by anyone holding the
// code — see the gift branch in store.Cards.Claim.

// The flag reaches the order, so it is still there at fulfilment.
//
// Fulfilment is a different request: a payment webhook, minutes later, with no
// app in the loop. If the flag only lived in the request it would be gone by
// the time the card was written, which is precisely how `topUp` managed to be
// read by the server and sent by nobody for months.
func TestAGiftPurchaseIsRecordedOnTheOrder(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)

	got, err := s.Create(context.Background(), orders.Request{
		UserID:         uuid.New(),
		PackageID:      pkg.ID,
		PaymentMethod:  "jaib",
		ForSomeoneElse: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	if !got.ForSomeoneElse {
		t.Error("the returned order does not say it is for somebody else")
	}
	if stored := f.orders[got.ID]; !stored.ForSomeoneElse {
		t.Error("the stored order does not say it is for somebody else, so " +
			"fulfilment will write an ordinary card and the person it was " +
			"bought for can never claim it")
	}
}

// And it reaches the card.
func TestAGiftPurchaseMarksTheCard(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, err := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
		ForSomeoneElse: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPaid(ctx, o.ID, "jaib", "ref-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fulfil(ctx, testActor(t), o.ID); err != nil {
		t.Fatal(err)
	}

	if len(f.issued) != 1 {
		t.Fatalf("%d cards issued, want 1", len(f.issued))
	}
	if !f.issued[0].ForSomeoneElse {
		t.Error("the card was issued without the gift flag. It will sit on " +
			"the buyer's Home screen as if it were his, and the brother he " +
			"sent the code to cannot claim it.")
	}
}

// An ordinary purchase is not a gift, and the default has to be the safe one.
//
// Stated as a test because the whole point of the column is that false means
// "mine". A default that drifted the other way would make every card in the
// system claimable by anyone who learned its code.
func TestAnOrdinaryPurchaseIsNotAGift(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, err := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	if err != nil {
		t.Fatal(err)
	}
	if o.ForSomeoneElse {
		t.Fatal("a plain purchase was recorded as a gift")
	}

	if err := s.MarkPaid(ctx, o.ID, "jaib", "ref-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fulfil(ctx, testActor(t), o.ID); err != nil {
		t.Fatal(err)
	}
	if f.issued[0].ForSomeoneElse {
		t.Error("a plain purchase produced a card anybody holding the code " +
			"could take off the owner")
	}
}

// A top-up can never be a gift, whatever the client sends.
//
// ─── Why this is refused rather than trusted ─────────────────────────────
//
// A top-up adds to the buyer's own balance and replaces his own code. There is
// no gift in it. But the two fields are independent booleans on the wire, and
// an app with a stale checkout screen — or a bug in one branch of it — can set
// both.
//
// If the gift flag won, the customer's own topped-up card, carrying every
// gigabyte he has left, would become claimable by anyone who ever saw the code.
// He would have no way to know and no way back: Claim moves ownership and
// nothing moves it back.
//
// So the top-up wins. It is the request with a card id and a balance attached,
// which makes it the one that can be checked against reality.
func TestATopUpIsNeverAGift(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)

	// The customer has a card, so the top-up is allowed to proceed.
	f.topUp = &orders.CardRecord{ID: uuid.New()}

	user := uuid.New()
	f.topUp.OwnerID = user

	got, err := s.Create(context.Background(), orders.Request{
		UserID:        user,
		PackageID:     pkg.ID,
		PaymentMethod: "jaib",

		// Both. This is the shape a confused client sends.
		TopUp:          true,
		ForSomeoneElse: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	if !got.IsTopUp {
		t.Error("the top-up was dropped; that is the field with a card behind it")
	}
	if got.ForSomeoneElse {
		t.Fatal("a top-up was recorded as a gift. The customer's own card, " +
			"with his whole remaining balance carried onto it, is now " +
			"claimable by anybody holding the code.")
	}
	if stored := f.orders[got.ID]; stored.ForSomeoneElse {
		t.Error("the stored order says the top-up was a gift")
	}
}
