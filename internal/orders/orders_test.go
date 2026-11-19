package orders_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
)

// A fake store, because what is being tested here is the sequence: what may
// follow what, and what must never happen twice. The SQL that writes a card and
// its entitlement in one transaction is tested against a real PostgreSQL
// separately — a fake cannot prove a transaction.

// testActor is a staff member with a stable enough identity to assert on.
func testActor(t *testing.T) audit.Actor {
	t.Helper()
	return audit.Staff(uuid.MustParse("11111111-1111-1111-1111-111111111111"))
}

type fakeStore struct {
	orders   map[uuid.UUID]orders.Order
	payments []string // provider|ref, to catch a payment recorded twice
	issued   []orders.Issue
	topUp    *orders.CardRecord
	topUpErr error

	// A package the customer built himself. spentQuotes records what the
	// service consumed, so a test can assert a quote buys one card and not
	// two.
	quotes      map[uuid.UUID]orders.Quoted
	quoteErr    error
	spentQuotes []uuid.UUID
}

func newFake() *fakeStore {
	return &fakeStore{
		orders: map[uuid.UUID]orders.Order{},
		quotes: map[uuid.UUID]orders.Quoted{},
	}
}

func (f *fakeStore) QuoteToSpend(_ context.Context,
	quoteID, _ uuid.UUID) (orders.Quoted, error) {

	if f.quoteErr != nil {
		return orders.Quoted{}, f.quoteErr
	}
	q, ok := f.quotes[quoteID]
	if !ok {
		return orders.Quoted{}, errors.New("no such quote")
	}
	return q, nil
}

func (f *fakeStore) QuoteByID(_ context.Context,
	quoteID uuid.UUID) (orders.Quoted, error) {

	q, ok := f.quotes[quoteID]
	if !ok {
		return orders.Quoted{}, errors.New("no such quote")
	}
	return q, nil
}

func (f *fakeStore) CreateOrder(_ context.Context, o orders.Order) error {
	f.orders[o.ID] = o
	return nil
}

func (f *fakeStore) OrderByID(_ context.Context, id uuid.UUID) (orders.Order, error) {
	o, ok := f.orders[id]
	if !ok {
		return orders.Order{}, errors.New("not found")
	}
	return o, nil
}

func (f *fakeStore) SetOrderStatus(_ context.Context, id uuid.UUID, status string) error {
	o, ok := f.orders[id]
	if !ok {
		return errors.New("not found")
	}
	o.Status = status
	f.orders[id] = o
	return nil
}

func (f *fakeStore) RecordPayment(_ context.Context, _ uuid.UUID,
	provider, ref string, _ int64) error {
	f.payments = append(f.payments, provider+"|"+ref)
	return nil
}

func (f *fakeStore) CardForTopUp(_ context.Context, _ uuid.UUID,
	_ *uuid.UUID) (orders.CardRecord, error) {
	if f.topUpErr != nil {
		return orders.CardRecord{}, f.topUpErr
	}
	if f.topUp == nil {
		return orders.CardRecord{}, orders.ErrNothingToTopUp
	}
	return *f.topUp, nil
}

func (f *fakeStore) IssueCard(_ context.Context, in orders.Issue) (uuid.UUID, error) {
	f.issued = append(f.issued, in)
	id := uuid.New()
	// A real store marks the order fulfilled inside the same transaction.
	o := f.orders[in.OrderID]
	o.Status = "fulfilled"
	f.orders[in.OrderID] = o
	return id, nil
}

type fakeCatalog struct {
	pkg catalog.Package
	err error
}

func (f fakeCatalog) Get(_ context.Context, _ uuid.UUID, _ bool) (catalog.Package, error) {
	if f.err != nil {
		return catalog.Package{}, f.err
	}
	return f.pkg, nil
}

func onePackage() catalog.Package {
	return catalog.Package{
		ID:              uuid.New(),
		Price:           catalog.Money{Amount: 150000, Currency: "YER"},
		DataLimitBytes:  i64(gb),
		ValiditySeconds: 30 * 86400,
		UploadBps:       2_000_000,
		DownloadBps:     4_000_000,
		IsActive:        true,
	}
}

func newService(t *testing.T, pkg catalog.Package) (*orders.Service, *fakeStore) {
	t.Helper()
	f := newFake()
	return orders.NewService(f, fakeCatalog{pkg: pkg}), f
}

// The price must come from the catalog. A client that could name its own would.
func TestThePriceComesFromTheServer(t *testing.T) {
	pkg := onePackage()
	s, _ := newService(t, pkg)

	got, err := s.Create(context.Background(), orders.Request{
		UserID:        uuid.New(),
		PackageID:     pkg.ID,
		PaymentMethod: "jaib",
	})
	if err != nil {
		t.Fatal(err)
	}

	if got.TotalMinor != 150000 {
		t.Errorf("total %d, want 150000", got.TotalMinor)
	}
	if got.Currency != "YER" {
		t.Errorf("currency %q, want YER", got.Currency)
	}
	if got.Status != "pending" {
		t.Errorf("status %q, want pending", got.Status)
	}
}

func TestARetiredPackageCannotBeBought(t *testing.T) {
	pkg := onePackage()
	pkg.IsActive = false
	s, _ := newService(t, pkg)

	_, err := s.Create(context.Background(), orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	if !errors.Is(err, orders.ErrPackageRetired) {
		t.Fatalf("sold a withdrawn package: %v", err)
	}
}

// A top-up with nothing to top up must fail BEFORE payment. Failing after is
// the one case where the customer is out of pocket.
func TestATopUpWithNoCardFailsBeforePaying(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	f.topUp = nil // the customer has no card

	_, err := s.Create(context.Background(), orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib", TopUp: true,
	})
	if !errors.Is(err, orders.ErrNothingToTopUp) {
		t.Fatalf("accepted a top-up with no card: %v", err)
	}
	if len(f.orders) != 0 {
		t.Error("an order was created for a top-up that cannot work")
	}
}

// One payment, one card. Fulfilling twice must not issue a second.
func TestOnePaymentCannotBecomeTwoCards(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, err := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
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

	_, err = s.Fulfil(ctx, testActor(t), o.ID)
	if !errors.Is(err, orders.ErrAlreadyDone) {
		t.Fatalf("second fulfilment gave %v, want ErrAlreadyDone", err)
	}
	if len(f.issued) != 1 {
		t.Errorf("%d cards issued from one payment", len(f.issued))
	}
}

// An unpaid order must not produce a card. This is free internet if it does.
func TestAnUnpaidOrderGetsNothing(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, err := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Fulfil(ctx, testActor(t), o.ID); !errors.Is(err, orders.ErrNotPaid) {
		t.Fatalf("fulfilled an unpaid order: %v", err)
	}
	if len(f.issued) != 0 {
		t.Error("a card was issued without payment")
	}
}

// A card is the only thing in this system that is worth money the moment it
// exists, so one that nobody can be held responsible for must not be creatable.
func TestACardCannotBeIssuedWithNobodyNamed(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, _ := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	if err := s.MarkPaid(ctx, o.ID, "jaib", "ref-1"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Fulfil(ctx, audit.Actor{}, o.ID); !errors.Is(err, orders.ErrBadActor) {
		t.Fatalf("issued a card with no actor: %v", err)
	}
	if len(f.issued) != 0 {
		t.Error("a card was issued with nobody recorded as issuing it")
	}

	// And the order is untouched, so the real caller can still settle it. A
	// refusal that consumed the order would turn a programming mistake into a
	// customer who paid and can never be given a card.
	if got := f.orders[o.ID].Status; got != "paid" {
		t.Errorf("the order is now %q; the refusal should have changed nothing", got)
	}
}

// A system actor is not a person, and a payment provider's webhook is exactly
// that. It has to work, or the route that replaces `settle` cannot be built.
func TestAWebhookCanIssueACardAsTheSystem(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, _ := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	if err := s.MarkPaid(ctx, o.ID, "jaib", "ref-1"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Fulfil(ctx, audit.System("jaib webhook"), o.ID); err != nil {
		t.Fatalf("a webhook could not issue a card: %v", err)
	}
	if len(f.issued) != 1 {
		t.Fatalf("issued %d cards, want 1", len(f.issued))
	}
	if got := f.issued[0].Actor.Type; got != audit.ActorSystem {
		t.Errorf("recorded actor type %q, want %q", got, audit.ActorSystem)
	}
}

// The actor has to reach the store, because the store is where the audit row is
// written — inside the transaction that writes the card. If it stopped at the
// service, the row would be written by nobody or not at all.
func TestTheActorReachesTheStore(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, _ := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	if err := s.MarkPaid(ctx, o.ID, "jaib", "ref-1"); err != nil {
		t.Fatal(err)
	}

	want := testActor(t)
	if _, err := s.Fulfil(ctx, want, o.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.issued) != 1 {
		t.Fatalf("issued %d cards, want 1", len(f.issued))
	}

	got := f.issued[0].Actor
	if got.ID == nil || *got.ID != *want.ID {
		t.Errorf("the store was given actor %v, want %v", got.ID, want.ID)
	}
	if got.Type != want.Type {
		t.Errorf("actor type %q, want %q", got.Type, want.Type)
	}
}

// Payment providers deliver webhooks more than once. That is correct behaviour
// on their side, so it must be harmless on ours.
func TestPayingTwiceIsNotAnError(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, _ := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})

	if err := s.MarkPaid(ctx, o.ID, "jaib", "ref-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPaid(ctx, o.ID, "jaib", "ref-1"); err != nil {
		t.Fatalf("a repeated webhook was treated as a failure: %v", err)
	}

	if len(f.payments) != 1 {
		t.Errorf("payment recorded %d times", len(f.payments))
	}
}

// A first purchase is a fresh card: unused, no expiry, no replacement link.
// Validity starts at first login, so an unused voucher loses no days.
func TestAFirstPurchaseIsAnUnusedCard(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	o, _ := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	_ = s.MarkPaid(ctx, o.ID, "jaib", "r")
	if _, err := s.Fulfil(ctx, testActor(t), o.ID); err != nil {
		t.Fatal(err)
	}

	in := f.issued[0]
	if in.Status != domain.CardUnused {
		t.Errorf("status %q, want unused", in.Status)
	}
	if in.ExpiresAt != nil {
		t.Errorf("an unused card was given an expiry: %v", in.ExpiresAt)
	}
	if in.Replaces != nil {
		t.Error("a first purchase claims to replace a card")
	}
	if in.Grant.DataBytes == nil || *in.Grant.DataBytes != gb {
		t.Errorf("granted %v, want %d", in.Grant.DataBytes, gb)
	}
}

// The whole point of the top-up design: the remainder carries over, the old
// card is replaced, and the customer keeps the code he recognises.
func TestATopUpCarriesTheRemainderAndReplacesTheOldCard(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	user := uuid.New()
	oldID := uuid.New()
	expiry := time.Now().Add(5 * 24 * time.Hour)
	f.topUp = &orders.CardRecord{
		ID:      oldID,
		OwnerID: user,
		Status:  domain.CardActive,
		Vanity:  "AHMED",
		Realm:   "nl",
		Balance: domain.Balance{
			DataEntitled: i64(gb),
			DataUsed:     700 * mb,
		},
		ExpiresAt: &expiry,
	}

	o, err := s.Create(ctx, orders.Request{
		UserID: user, PackageID: pkg.ID, PaymentMethod: "jaib", TopUp: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.MarkPaid(ctx, o.ID, "jaib", "r")
	if _, err := s.Fulfil(ctx, testActor(t), o.ID); err != nil {
		t.Fatal(err)
	}

	in := f.issued[0]

	if in.Replaces == nil || *in.Replaces != oldID {
		t.Errorf("the old card is not being replaced: %v", in.Replaces)
	}
	if want := (gb - 700*mb) + gb; in.Grant.DataBytes == nil || *in.Grant.DataBytes != want {
		t.Errorf("granted %v, want %d — the remainder was lost", in.Grant.DataBytes, want)
	}
	if in.Vanity != "AHMED" {
		t.Errorf("vanity %q, want AHMED — the customer lost the code he knows", in.Vanity)
	}
	// A card in use stays in use. Making it unused would restart the validity
	// clock at the next login and give away days.
	if in.Status != domain.CardActive {
		t.Errorf("status %q, want active", in.Status)
	}
	if in.ExpiresAt == nil {
		t.Fatal("an active card lost its expiry")
	}
	if want := expiry.Add(30 * 24 * time.Hour); !in.ExpiresAt.Equal(want) {
		t.Errorf("expiry %v, want %v", in.ExpiresAt, want)
	}
}

// Topping up an unused card must not start the clock.
func TestToppingUpAnUnusedCardDoesNotStartTheClock(t *testing.T) {
	pkg := onePackage()
	s, f := newService(t, pkg)
	ctx := context.Background()

	user := uuid.New()
	f.topUp = &orders.CardRecord{
		ID: uuid.New(), OwnerID: user, Status: domain.CardUnused,
		Balance:   domain.Balance{DataEntitled: i64(gb)},
		ExpiresAt: nil,
	}

	o, _ := s.Create(ctx, orders.Request{
		UserID: user, PackageID: pkg.ID, PaymentMethod: "jaib", TopUp: true,
	})
	_ = s.MarkPaid(ctx, o.ID, "jaib", "r")
	if _, err := s.Fulfil(ctx, testActor(t), o.ID); err != nil {
		t.Fatal(err)
	}

	in := f.issued[0]
	if in.Status != domain.CardUnused {
		t.Errorf("status %q, want unused", in.Status)
	}
	if in.ExpiresAt != nil {
		t.Errorf("the clock started on an unused card: %v", in.ExpiresAt)
	}
	if want := 2 * gb; in.Grant.DataBytes == nil || *in.Grant.DataBytes != want {
		t.Errorf("granted %v, want %d", in.Grant.DataBytes, want)
	}
}

// A package withdrawn between payment and fulfilment must still be delivered.
// He paid for it.
func TestAPackageWithdrawnAfterPaymentIsStillDelivered(t *testing.T) {
	pkg := onePackage()
	f := newFake()
	cat := &mutableCatalog{pkg: pkg}
	s := orders.NewService(f, cat)
	ctx := context.Background()

	o, err := s.Create(ctx, orders.Request{
		UserID: uuid.New(), PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPaid(ctx, o.ID, "jaib", "r"); err != nil {
		t.Fatal(err)
	}

	cat.pkg.IsActive = false // withdrawn from sale after he paid

	if _, err := s.Fulfil(ctx, testActor(t), o.ID); err != nil {
		t.Fatalf("a paid order was not delivered because the package was withdrawn: %v", err)
	}
	if len(f.issued) != 1 {
		t.Error("no card issued for a paid order")
	}
}

type mutableCatalog struct{ pkg catalog.Package }

func (m *mutableCatalog) Get(_ context.Context, _ uuid.UUID, _ bool) (catalog.Package, error) {
	return m.pkg, nil
}

func (f *fakeStore) OrderForUser(_ context.Context, userID, orderID uuid.UUID) (
	orders.Order, *uuid.UUID, error) {

	o, ok := f.orders[orderID]
	// The ownership check is part of what is being faked: a store that returned
	// somebody else's order would make TestAnotherCustomerCannotReadMyOrder
	// pass against a fake that does not enforce it.
	if !ok || o.UserID != userID {
		return orders.Order{}, nil, orders.ErrNoOrder
	}
	return o, nil, nil
}

// An order names a package and a price. Route-level authentication proves who is
// calling and says nothing about whose order this is.
func TestAnotherCustomerCannotReadMyOrder(t *testing.T) {
	pkg := onePackage()
	s, _ := newService(t, pkg)
	ctx := context.Background()

	mine := uuid.New()
	o, err := s.Create(ctx, orders.Request{
		UserID: mine, PackageID: pkg.ID, PaymentMethod: "jaib",
	})
	if err != nil {
		t.Fatal(err)
	}

	// The owner can read it.
	if _, err := s.Get(ctx, mine, o.ID); err != nil {
		t.Fatalf("the owner cannot read his own order: %v", err)
	}

	// A stranger gets the same answer as for an order that does not exist.
	stranger := uuid.New()
	_, err = s.Get(ctx, stranger, o.ID)
	if !errors.Is(err, orders.ErrNoOrder) {
		t.Fatalf("a stranger read somebody else's order: %v", err)
	}
}
