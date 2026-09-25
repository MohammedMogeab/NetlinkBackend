package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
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
	log *slog.Logger
}

func NewOrderHandler(svc *orders.Service, log *slog.Logger) *OrderHandler {
	return &OrderHandler{svc: svc, log: log}
}

func (h *OrderHandler) Register(mux *http.ServeMux, verifier Verifier) {
	auth := Authenticated(verifier)
	staff := func(next http.Handler) http.Handler {
		return auth(RequireRole("staff")(next))
	}

	mux.Handle("POST /v1/orders", auth(http.HandlerFunc(h.create)))
	mux.Handle("GET /v1/orders/{id}", auth(http.HandlerFunc(h.get)))
	mux.Handle("POST /v1/orders/{id}/settle", staff(http.HandlerFunc(h.settle)))
}

type createOrderRequest struct {
	PackageID     string  `json:"packageId"`
	PaymentMethod string  `json:"paymentMethod"`
	TopUp         bool    `json:"topUp"`
	TopUpCardID   *string `json:"topUpCardId"`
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

	pkgID, err := uuid.Parse(req.PackageID)
	if err != nil {
		Fail(w, r, BadRequest, "That package id is not valid.")
		return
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
		PaymentMethod: req.PaymentMethod,
		TopUp:         req.TopUp,
		TopUpCardID:   cardID,
	})
	if err != nil {
		h.failCreate(w, r, err)
		return
	}

	OK(w, toOrder(o, ""))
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
		CardID:        cardID,
		// rfc3339, not a hand-written layout. wire.go already has it, it is
		// UTC with a Z as API.md section 1.2 requires, and it returns empty for
		// a zero time instead of the year 1.
		CreatedAt: rfc3339(o.CreatedAt),
	}
}
