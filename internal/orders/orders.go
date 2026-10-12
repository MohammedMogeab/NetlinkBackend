package orders

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// Buying, in three steps that are deliberately separate.
//
//	Create   an order exists, nothing is owed yet
//	MarkPaid money arrived
//	Fulfil   a card exists and the customer can get online
//
// They are separate because the gap between them is where money is lost. A
// customer who has paid and has no card cannot fix it himself and will not wait
// quietly; orders_pending_idx exists so those can be found, and its comment
// says why: "A customer who paid and got no card cannot recover on their own,
// so we have to find them."
//
// Fulfil is therefore safe to run again on an order already paid, and does
// nothing to one already fulfilled.

var (
	ErrNoPackage      = errors.New("package does not exist")
	ErrPackageRetired = errors.New("package is not on sale")
	ErrNoOrder        = errors.New("order does not exist")
	ErrNotPaid        = errors.New("order has not been paid")
	ErrAlreadyDone    = errors.New("order is already fulfilled")
	ErrNothingToTopUp = errors.New("no card to top up")
	ErrWrongOwner     = errors.New("that card belongs to somebody else")

	// ErrBadActor means nobody was named for a card that is about to exist.
	//
	// Refused rather than recorded as unknown. A card is worth money, so "who
	// issued this" has to have an answer — and a payment webhook has one too:
	// audit.System("jaib webhook").
	ErrBadActor = errors.New("no actor for the audit record")
)

// Order is one purchase.
type Order struct {
	ID       uuid.UUID
	UserID   uuid.UUID
	Status   string
	Quantity int

	PackageID uuid.UUID

	UnitPriceMinor int64
	TotalMinor     int64
	Currency       string

	PaymentMethod string
	IsTopUp       bool

	// ForSomeoneElse is what the buyer said at checkout: this code is a gift
	// and not his own. It has to live on the order, not just in the request,
	// because fulfilment is a separate request — a payment webhook — and by
	// then the app that knew the answer is long gone.
	ForSomeoneElse bool

	CreatedAt time.Time
}

// Request is what the customer asks for.
//
// There is deliberately no price in here. The price comes from the catalog on
// the server: a client that could name its own price would, and "the app sent
// 0" is not a thing anybody should be able to say.
type Request struct {
	UserID        uuid.UUID
	PackageID     uuid.UUID
	PaymentMethod string

	// TopUpCardID, when set, says which card this purchase extends. The
	// customer's active card is used if it is nil and TopUp is true.
	TopUp       bool
	TopUpCardID *uuid.UUID

	// ForSomeoneElse marks the card as a gift. See Order.ForSomeoneElse.
	//
	// Not the inverse of TopUp. "Do not add this to my balance" and "this is
	// for my brother" are different statements: a customer may want a second
	// code for a second handset of his own, and that code is his. Treating
	// the absence of a top-up as a gift would hand his own card to whoever
	// typed the code, which is exactly what the gift rule in store.Claim
	// allows.
	ForSomeoneElse bool
}

// CardRecord is the little a fulfilment needs to know about an existing card.
type CardRecord struct {
	ID        uuid.UUID
	OwnerID   uuid.UUID
	Status    domain.CardStatus
	Balance   domain.Balance
	ExpiresAt *time.Time

	// Vanity is the part of the code the customer recognises. It survives a
	// top-up; only the random tail changes.
	Vanity string
	Realm  string
}

// Issue is everything the store needs to create a card in one transaction.
type Issue struct {
	OrderID uuid.UUID
	UserID  uuid.UUID

	// Actor is who caused this card to exist, recorded in audit_log inside the
	// same transaction that writes the card.
	//
	// It is here rather than logged by the caller afterwards because a card is
	// the only thing in this system that is worth money the moment it exists. A
	// row written after the commit is a row that goes missing exactly when the
	// process dies between the two — which is the case somebody would later be
	// asked to explain.
	Actor audit.Actor

	// PackageID is what was bought, kept on the card for reporting and so that
	// a mis-sold package can be stopped.
	PackageID uuid.UUID

	Grant Grant

	// Replaces is set on a top-up. The old card becomes 'replaced' and points
	// at the new one, in the same transaction, so there is never a moment when
	// both work or neither does.
	Replaces  *uuid.UUID
	Vanity    string
	Realm     string
	Status    domain.CardStatus
	ExpiresAt *time.Time

	// ForSomeoneElse is written onto the card. See Order.ForSomeoneElse.
	ForSomeoneElse bool

	Now time.Time
}

type Store interface {
	CreateOrder(ctx context.Context, o Order) error
	OrderByID(ctx context.Context, id uuid.UUID) (Order, error)
	SetOrderStatus(ctx context.Context, id uuid.UUID, status string) error
	RecordPayment(ctx context.Context, orderID uuid.UUID, provider, ref string,
		amountMinor int64) error

	// CardForTopUp returns the card a top-up should extend.
	CardForTopUp(ctx context.Context, userID uuid.UUID, cardID *uuid.UUID) (CardRecord, error)

	// OrderForUser returns the order only if it belongs to this user, and the
	// card it issued if it has been fulfilled. The ownership check is in the
	// query rather than after it, so there is no version of this that forgets.
	OrderForUser(ctx context.Context, userID, orderID uuid.UUID) (Order, *uuid.UUID, error)

	// IssueCard writes the card, its entitlement, its balance, the replacement
	// link and the order's new status — in ONE transaction. Split across
	// several, a crash in the middle leaves a customer who paid with no card,
	// or two cards from one payment.
	IssueCard(ctx context.Context, in Issue) (uuid.UUID, error)
}

type Catalog interface {
	Get(ctx context.Context, id uuid.UUID, wholesale bool) (catalog.Package, error)
}

type Service struct {
	store Store
	cat   Catalog
	now   func() time.Time
}

func NewService(store Store, cat Catalog) *Service {
	return &Service{store: store, cat: cat, now: time.Now}
}

// Create records the intention to buy, at the server's price.
func (s *Service) Create(ctx context.Context, req Request) (Order, error) {
	if req.UserID == uuid.Nil {
		return Order{}, errors.New("no user")
	}
	if req.PaymentMethod == "" {
		return Order{}, errors.New("no payment method")
	}

	pkg, err := s.cat.Get(ctx, req.PackageID, false)
	if err != nil {
		return Order{}, fmt.Errorf("%w: %s", ErrNoPackage, req.PackageID)
	}

	// A package withdrawn from sale cannot be bought. This is not the same as
	// stopping cards already issued from it — those were paid for and keep
	// working. cards.package_id carries the comment that spells out the
	// difference.
	if !pkg.IsActive {
		return Order{}, fmt.Errorf("%w: %s", ErrPackageRetired, req.PackageID)
	}

	// Checked before any money is taken. A top-up with nothing to top up would
	// otherwise fail at fulfilment — after payment, which is the one place a
	// failure costs a customer rather than inconveniencing him.
	if req.TopUp {
		if _, err := s.store.CardForTopUp(ctx, req.UserID, req.TopUpCardID); err != nil {
			return Order{}, err
		}
	}

	o := Order{
		ID:             uuid.New(),
		UserID:         req.UserID,
		Status:         "pending",
		Quantity:       1,
		PackageID:      pkg.ID,
		UnitPriceMinor: pkg.Price.Amount,
		TotalMinor:     pkg.Price.Amount,
		Currency:       pkg.Price.Currency,
		PaymentMethod:  req.PaymentMethod,
		IsTopUp:        req.TopUp,

		// A top-up wins. The two cannot both be true — a top-up adds to the
		// buyer's own balance, so there is no gift to give — and if a client
		// sends both, honouring the gift flag would mark the customer's own
		// topped-up card as claimable by anybody holding the code. Dropping
		// it is the safe direction, and the top-up is the one with a card id
		// and a balance attached to prove what was meant.
		ForSomeoneElse: req.ForSomeoneElse && !req.TopUp,

		CreatedAt: s.now(),
	}

	if err := s.store.CreateOrder(ctx, o); err != nil {
		return Order{}, fmt.Errorf("create order: %w", err)
	}
	return o, nil
}

// MarkPaid records that money arrived.
//
// provider and ref identify it on the other side. payments has a unique index
// on (provider, provider_ref), so the same provider reference cannot be
// recorded twice — which is what makes a webhook delivered three times, as they
// are, harmless.
func (s *Service) MarkPaid(ctx context.Context, orderID uuid.UUID,
	provider, ref string) error {

	o, err := s.store.OrderByID(ctx, orderID)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrNoOrder, orderID)
	}

	switch o.Status {
	case "paid", "fulfilled":
		// Already known. Saying so is not an error: a provider that retries a
		// webhook is behaving correctly, and treating the retry as a failure
		// makes it retry harder.
		return nil
	case "cancelled", "refunded", "failed":
		return fmt.Errorf("order %s is %s and cannot be paid", orderID, o.Status)
	}

	if err := s.store.RecordPayment(ctx, orderID, provider, ref, o.TotalMinor); err != nil {
		return fmt.Errorf("record payment: %w", err)
	}
	return s.store.SetOrderStatus(ctx, orderID, "paid")
}

// Fulfil turns a paid order into a card the customer can use.
//
// Safe to call again. An order already fulfilled returns ErrAlreadyDone rather
// than issuing a second card from one payment.
//
// actor is who to record. A staff member using the settle route is
// audit.Staff(their id); a payment provider's webhook is audit.System with the
// provider's name. Either way the row is written in the same transaction as the
// card.
func (s *Service) Fulfil(ctx context.Context, actor audit.Actor,
	orderID uuid.UUID) (uuid.UUID, error) {

	// Checked before the order is even read, so a call with nobody named cannot
	// have a side effect. This is the same order as every other write in the
	// system: refuse an unattributable action first, then do the work.
	if !actor.Valid() {
		return uuid.Nil, ErrBadActor
	}

	o, err := s.store.OrderByID(ctx, orderID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %s", ErrNoOrder, orderID)
	}

	switch o.Status {
	case "fulfilled":
		return uuid.Nil, fmt.Errorf("%w: %s", ErrAlreadyDone, orderID)
	case "paid":
		// the only status we can work from
	default:
		return uuid.Nil, fmt.Errorf("%w: %s is %s", ErrNotPaid, orderID, o.Status)
	}

	pkg, err := s.cat.Get(ctx, o.PackageID, false)
	if err != nil {
		// Deliberately not ErrPackageRetired: a package withdrawn between
		// payment and fulfilment must still be delivered. He paid for it.
		return uuid.Nil, fmt.Errorf("%w: %s", ErrNoPackage, o.PackageID)
	}

	bought := FromPackage(pkg)
	now := s.now()

	in := Issue{
		OrderID:   o.ID,
		UserID:    o.UserID,
		Actor:     actor,
		PackageID: pkg.ID,
		Grant:     bought,
		Realm:     "nl",
		Status:    domain.CardUnused,

		// Read off the order, not off a request. The buyer stated this when he
		// paid; this code runs later, from a webhook, with nothing else to ask.
		ForSomeoneElse: o.ForSomeoneElse,

		Now: now,
	}

	if o.IsTopUp {
		old, err := s.store.CardForTopUp(ctx, o.UserID, nil)
		if err != nil {
			return uuid.Nil, err
		}
		if old.OwnerID != o.UserID {
			return uuid.Nil, ErrWrongOwner
		}

		in.Grant = Add(Remaining(old.Balance), bought)
		in.Replaces = &old.ID

		// The vanity part survives, so the customer keeps a code he
		// recognises. Only the random tail changes.
		in.Vanity = old.Vanity
		if old.Realm != "" {
			in.Realm = old.Realm
		}

		// A top-up of a card already in use produces a card already in use.
		// Making it 'unused' would restart the validity clock at the next
		// login and quietly give away days.
		if old.Status == domain.CardActive {
			in.Status = domain.CardActive
		}
		in.ExpiresAt = ExpiryAfterTopUp(old.ExpiresAt,
			time.Duration(bought.ValiditySeconds)*time.Second, now)
	}

	cardID, err := s.store.IssueCard(ctx, in)
	if err != nil {
		return uuid.Nil, fmt.Errorf("issue card: %w", err)
	}
	return cardID, nil
}

// View is an order plus the card it produced, if it has produced one yet.
type View struct {
	Order
	CardID string
}

// Get returns one of this user's orders.
//
// userID is not decoration. Route-level authentication proves who is calling;
// it says nothing about whether the thing being read belongs to them. Without
// this check any signed-in customer could read every order in the system by
// guessing ids — and an order names a package and a price, which is somebody
// else's business.
//
// An order belonging to somebody else returns ErrNoOrder, the same as one that
// does not exist. Distinguishing them would confirm which ids are real.
func (s *Service) Get(ctx context.Context, userID, orderID uuid.UUID) (View, error) {
	o, cardID, err := s.store.OrderForUser(ctx, userID, orderID)
	if err != nil {
		return View{}, err
	}

	v := View{Order: o}
	if cardID != nil {
		v.CardID = cardID.String()
	}
	return v, nil
}
