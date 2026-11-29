package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Buying, over HTTP.
//
// Three routes and one of them is not for customers:
//
//	POST /v1/orders            buy a package, or top up
//	GET  /v1/orders/{id}       where has my order got to
//	POST /v1/orders/{id}/settle  staff only, see below
//
// The settle route exists because no payment provider is chosen yet. Without it
// an order can be created and never paid, so no card can ever be issued and
// nothing downstream can be tested — including whether a real router lets a real
// customer online. It is staff-only, and it is the first thing to delete when a
// provider is wired up.

type OrderHandler struct {
	svc *orders.Service

	// production stops the test rail settling itself. Same flag and same
	// default as PaymentHandler: forgetting to set ENV must mean production,
	// because the thing being guarded hands out something worth money.
	production bool

	log *slog.Logger
}

func NewOrderHandler(svc *orders.Service, production bool, log *slog.Logger) *OrderHandler {
	return &OrderHandler{svc: svc, production: production, log: log}
}

func (h *OrderHandler) Register(mux *http.ServeMux, verifier Verifier) {
	authed := Authenticated(verifier)

	// Buying is the app's. A console or operator token has no business
	// creating an order: those accounts are not customers, and a purchase
	// made by one would land in revenue data that nothing filters by role.
	app := func(next http.Handler) http.Handler {
		return authed(RequireAudience(auth.AudienceApp)(next))
	}
	// Both roles, the same way admin_handlers.go spells it.
	//
	// This said RequireRole("staff") and therefore excluded admins, while a
	// wrapper of the same name in admin_handlers.go allows both. An admin
	// could create packages, set prices and retire them, and could not mark
	// a customer's order as paid — which is the only way a purchase can
	// complete at all while there is no payment provider.
	//
	// RequireAnyRole is deliberately a list and not a hierarchy, for the
	// reason written where it lives: "admin implies staff" is the kind of
	// inference somebody eventually relies on in the one place it is not
	// true. The cost of that choice is that every route has to say both, and
	// this one said one. Found by an admin account getting FORBIDDEN while
	// settling a test order.
	staff := func(next http.Handler) http.Handler {
		return authed(RequireAudience(auth.AudienceConsole)(
			RequireAnyRole("staff", "admin")(next)))
	}

	mux.Handle("POST /v1/orders", app(http.HandlerFunc(h.create)))
	mux.Handle("GET /v1/orders/{id}", app(http.HandlerFunc(h.get)))
	mux.Handle("POST /v1/orders/{id}/settle", staff(http.HandlerFunc(h.settle)))
}

type createOrderRequest struct {
	PackageID string `json:"packageId"`

	// QuoteID buys a package the customer built himself, at the price he was
	// quoted. Exactly one of this and PackageID, which the app has stated in
	// its own contract since before either end could honour it.
	//
	// No price travels with it. The quote is read back from the database by
	// id, and what the phone believes it costs is never consulted.
	QuoteID string `json:"quoteId"`

	PaymentMethod string  `json:"paymentMethod"`
	TopUp         bool    `json:"topUp"`
	TopUpCardID   *string `json:"topUpCardId"`

	// ForSomeoneElse is the checkout row that reads "a new code of its own,
	// for someone else". Two things follow from it and neither can be guessed
	// from the absence of TopUp: the card never displaces the buyer's own on
	// his Home screen, and the person he gives the code to can claim it.
	ForSomeoneElse bool `json:"forSomeoneElse"`
}

type orderResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`

	PackageID string `json:"packageId"`

	// The price the SERVER decided. Echoed back so the app can show what will
	// be charged rather than what it guessed, and so a mismatch is visible to
	// the customer before he pays rather than after.
	TotalMinor int64  `json:"totalMinor"`
	Currency   string `json:"currency"`

	PaymentMethod string `json:"paymentMethod"`
	IsTopUp       bool   `json:"isTopUp"`

	// ForSomeoneElse is echoed so the success screen can say "send this code
	// to them" instead of "this is your new code". The buyer has just paid
	// and is looking at a code that is deliberately not his; the screen is
	// the one place that is worth saying.
	ForSomeoneElse bool `json:"forSomeoneElse"`

	// CardID is set once the order has been fulfilled.
	CardID string `json:"cardId,omitempty"`

	CreatedAt string `json:"createdAt"`
}

func (h *OrderHandler) create(w http.ResponseWriter, r *http.Request) {
	var req createOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		Fail(w, r, BadRequest, "We could not read that request.")
		return
	}

	if (req.PackageID == "") == (req.QuoteID == "") {
		Fail(w, r, BadRequest,
			"An order is for either a package or a quote, not both and not "+
				"neither.")
		return
	}

	var pkgID uuid.UUID
	var quoteID *uuid.UUID

	if req.PackageID != "" {
		id, err := uuid.Parse(req.PackageID)
		if err != nil {
			Fail(w, r, BadRequest, "That package id is not valid.")
			return
		}
		pkgID = id
	} else {
		id, err := uuid.Parse(req.QuoteID)
		if err != nil {
			Fail(w, r, BadRequest, "That quote id is not valid.")
			return
		}
		quoteID = &id
	}

	var cardID *uuid.UUID
	if req.TopUpCardID != nil && *req.TopUpCardID != "" {
		id, err := uuid.Parse(*req.TopUpCardID)
		if err != nil {
			Fail(w, r, BadRequest, "That card id is not valid.")
			return
		}
		cardID = &id
	}

	// No price is read from the request. The catalog decides, on the server.
	o, err := h.svc.Create(r.Context(), orders.Request{
		UserID:        UserIDOf(r.Context()),
		PackageID:     pkgID,
		QuoteID:       quoteID,
		PaymentMethod: req.PaymentMethod,
		TopUp:         req.TopUp,
		TopUpCardID:   cardID,

		ForSomeoneElse: req.ForSomeoneElse,
	})
	if err != nil {
		h.failCreate(w, r, err)
		return
	}

	// The test rail pays itself.
	//
	// "manual" is the staff-settled stand-in, and a staff member calling
	// settle by hand for every purchase makes the app untestable: the payment
	// screen polls until the order reaches a terminal status, so without this
	// it spins for ever and the rest of the chain — card, code, router — can
	// never be reached by one person.
	//
	// Two guards, and both are required. PaymentHandler only OFFERS this
	// method off production, and this refuses to act on it on production even
	// if a caller names it anyway. Either alone is one edit away from issuing
	// a card nobody paid for.
	if !h.production && req.PaymentMethod == ManualMethod {
		h.settleTestOrder(w, r, o)
		return
	}

	OK(w, toOrder(o, ""))
}

// settleTestOrder marks a test order paid and fulfils it, in the same request.
//
// This is settle's body without the staff check, and it stays a separate method
// so the two cannot drift: when a real provider arrives, both this and the
// settle route go, together.
func (h *OrderHandler) settleTestOrder(w http.ResponseWriter, r *http.Request,
	o orders.Order) {

	ctx := r.Context()

	// "manual-test" as the provider, so these are distinguishable for ever
	// from the ones a staff member settled by hand, which are themselves
	// distinguishable from a real payment.
	if err := h.svc.MarkPaid(ctx, o.ID, "manual-test", o.ID.String()); err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	// audit.System, not the customer who tapped Pay. Nobody approved this
	// payment; a test rail did, and the reason says so. An audit row reading
	// "order settled" against a customer's id would be a false record of
	// somebody having paid.
	cardID, err := h.svc.Fulfil(ctx,
		audit.System("manual test payment; no money moved"), o.ID)
	if err != nil {
		switch {
		case errors.Is(err, orders.ErrAlreadyDone):
			Fail(w, r, OrderNotFulfillable, "That order has already been fulfilled.")
		case errors.Is(err, orders.ErrNothingToTopUp):
			Fail(w, r, OrderNotFulfillable, "There is no card to top up any more.")
		default:
			FailInternal(w, r, h.log, err)
		}
		return
	}

	// Read it back so the response carries status "fulfilled" rather than the
	// "pending" this function was handed. The app branches on that string.
	full, err := h.svc.Get(ctx, UserIDOf(ctx), o.ID)
	if err != nil {
		// The card exists, which is the part that matters. Answer with what we
		// know; the payment screen polls and will see the status next tick.
		h.log.Warn("test order settled but could not be read back",
			"orderId", o.ID, "err", err)
		OK(w, toOrder(o, cardID.String()))
		return
	}

	OK(w, toOrder(full.Order, cardID.String()))
}

// failCreate turns each refusal into something the app can act on.
//
// A customer who is told "something went wrong" retries the same thing and gets
// the same answer. Each of these has a different next step, so each gets a
// different code.
func (h *OrderHandler) failCreate(w http.ResponseWriter, r *http.Request, err error) {
	// The specific codes, not the generic ones. errors.go already defines a
	// code for each of these situations, and they exist because the app does
	// something different with each: PACKAGE_UNAVAILABLE means refresh the
	// list, ORDER_NOT_FULFILLABLE means go to a different screen. CONFLICT for
	// both would tell it only that something disagreed.
	switch {
	case errors.Is(err, orders.ErrNoPackage):
		Fail(w, r, NotFound, "That package no longer exists.")
	case errors.Is(err, orders.ErrPackageRetired):
		Fail(w, r, PackageUnavailable, "That package is no longer on sale.")
	case errors.Is(err, store.ErrQuoteGone):
		// A quote is a promise with a clock on it, and the only way forward
		// is a fresh one. CONFLICT rather than NOT_FOUND: the quote existed,
		// and saying it did not would send the app looking for a bug.
		Fail(w, r, Conflict,
			"That price has expired. Please choose your package again.")
	case errors.Is(err, orders.ErrNothingToTopUp):
		// The app offered a top-up for a card that cannot take one. Buying a
		// new card is the way forward, which is a different screen.
		Fail(w, r, OrderNotFulfillable,
			"There is no card to top up. Buy a new one instead.")
	default:
		FailInternal(w, r, h.log, err)
	}
}

func (h *OrderHandler) get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, BadRequest, "That order id is not valid.")
		return
	}

	o, err := h.svc.Get(r.Context(), UserIDOf(r.Context()), id)
	if err != nil {
		if errors.Is(err, orders.ErrNoOrder) {
			// Deliberately the same answer as somebody else's order. Saying
			// "that exists but is not yours" tells a stranger which ids are
			// real — API.md section 12.5.
			Fail(w, r, NotFound, "We cannot find that order.")
			return
		}
		FailInternal(w, r, h.log, err)
		return
	}

	OK(w, toOrder(o.Order, o.CardID))
}

// settle marks an order paid and fulfils it, in one call.
//
// Staff only, and temporary. It stands in for a payment provider so that the
// rest of the system can be exercised end to end — a card with a real code is
// the only way to find out whether a router, a tunnel and RADIUS actually let a
// customer online.
//
// It is not a shortcut anybody should keep. When a provider is wired up, the
// webhook calls MarkPaid and Fulfil and this route goes away.
func (h *OrderHandler) settle(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, BadRequest, "That order id is not valid.")
		return
	}

	// "manual" as the provider, and the order id as the reference, so these are
	// distinguishable from real payments in the payments table for ever.
	if err := h.svc.MarkPaid(r.Context(), id, "manual", id.String()); err != nil {
		if errors.Is(err, orders.ErrNoOrder) {
			Fail(w, r, NotFound, "We cannot find that order.")
			return
		}
		FailInternal(w, r, h.log, err)
		return
	}

	// actorOf, so the audit row names the staff member who handed out a card
	// with no real payment behind it. That is the whole reason this route is
	// worth recording: it is the one place somebody can create something worth
	// money by typing.
	cardID, err := h.svc.Fulfil(r.Context(), actorOf(r), id)
	if err != nil {
		switch {
		case errors.Is(err, orders.ErrAlreadyDone):
			Fail(w, r, OrderNotFulfillable, "That order has already been fulfilled.")
		case errors.Is(err, orders.ErrNothingToTopUp):
			Fail(w, r, OrderNotFulfillable, "There is no card to top up any more.")
		default:
			FailInternal(w, r, h.log, err)
		}
		return
	}

	o, err := h.svc.Get(r.Context(), UserIDOf(r.Context()), id)
	if err != nil {
		// The card exists, which is the part that matters. Answer with what we
		// know rather than failing a request that succeeded.
		OK(w, map[string]string{"orderId": id.String(), "cardId": cardID.String()})
		return
	}

	OK(w, toOrder(o.Order, cardID.String()))
}

func toOrder(o orders.Order, cardID string) orderResponse {
	return orderResponse{
		ID:            o.ID.String(),
		Status:        o.Status,
		PackageID:     o.PackageID.String(),
		TotalMinor:    o.TotalMinor,
		Currency:      o.Currency,
		PaymentMethod: o.PaymentMethod,
		IsTopUp:       o.IsTopUp,

		ForSomeoneElse: o.ForSomeoneElse,

		CardID: cardID,
		// rfc3339, not a hand-written layout. wire.go already has it, it is
		// UTC with a Z as API.md section 1.2 requires, and it returns empty for
		// a zero time instead of the year 1.
		CreatedAt: rfc3339(o.CreatedAt),
	}
}
