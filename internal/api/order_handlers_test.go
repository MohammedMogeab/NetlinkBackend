package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
)

// HTTP level, because routing, the token check and the staff-only guard are all
// things that exist only once a request has been through the mux. A handler
// tested by calling its method directly proves none of them.

type stubVerifier struct {
	userID uuid.UUID
	role   string
	err    error
}

func (s stubVerifier) Verify(string) (uuid.UUID, string, error) {
	if s.err != nil {
		return uuid.Nil, "", s.err
	}
	return s.userID, s.role, nil
}

type stubOrderStore struct {
	saved map[uuid.UUID]orders.Order
}

func newStubStore() *stubOrderStore {
	return &stubOrderStore{saved: map[uuid.UUID]orders.Order{}}
}

func (s *stubOrderStore) CreateOrder(_ context.Context, o orders.Order) error {
	s.saved[o.ID] = o
	return nil
}

func (s *stubOrderStore) OrderByID(_ context.Context, id uuid.UUID) (orders.Order, error) {
	o, ok := s.saved[id]
	if !ok {
		return orders.Order{}, orders.ErrNoOrder
	}
	return o, nil
}

func (s *stubOrderStore) SetOrderStatus(_ context.Context, id uuid.UUID, st string) error {
	o := s.saved[id]
	o.Status = st
	s.saved[id] = o
	return nil
}

func (s *stubOrderStore) RecordPayment(context.Context, uuid.UUID, string, string, int64) error {
	return nil
}

func (s *stubOrderStore) CardForTopUp(context.Context, uuid.UUID, *uuid.UUID) (
	orders.CardRecord, error) {
	return orders.CardRecord{}, orders.ErrNothingToTopUp
}

func (s *stubOrderStore) OrderForUser(_ context.Context, userID, orderID uuid.UUID) (
	orders.Order, *uuid.UUID, error) {
	o, ok := s.saved[orderID]
	if !ok || o.UserID != userID {
		return orders.Order{}, nil, orders.ErrNoOrder
	}
	return o, nil, nil
}

func (s *stubOrderStore) IssueCard(_ context.Context, in orders.Issue) (uuid.UUID, error) {
	o := s.saved[in.OrderID]
	o.Status = "fulfilled"
	s.saved[in.OrderID] = o
	return uuid.New(), nil
}

type stubCatalog struct{ pkg catalog.Package }

func (c stubCatalog) Get(context.Context, uuid.UUID, bool) (catalog.Package, error) {
	return c.pkg, nil
}

func orderTestServer(t *testing.T, caller uuid.UUID, role string) (
	http.Handler, *stubOrderStore, catalog.Package) {
	t.Helper()

	pkg := catalog.Package{
		ID:              uuid.New(),
		Price:           catalog.Money{Amount: 150000, Currency: "YER"},
		ValiditySeconds: 30 * 86400,
		IsActive:        true,
	}

	store := newStubStore()
	svc := orders.NewService(store, stubCatalog{pkg: pkg})

	mux := http.NewServeMux()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	NewOrderHandler(svc, log).Register(mux, stubVerifier{userID: caller, role: role})

	return mux, store, pkg
}

func post(t *testing.T, h http.Handler, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestBuyingNeedsAToken(t *testing.T) {
	h, _, pkg := orderTestServer(t, uuid.New(), "customer")

	w := post(t, h, "/v1/orders",
		`{"packageId":"`+pkg.ID.String()+`","paymentMethod":"jaib"}`, "")

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status %d, want 401 — anyone could buy in somebody's name", w.Code)
	}
}

func TestBuyingReturnsTheServersPrice(t *testing.T) {
	caller := uuid.New()
	h, store, pkg := orderTestServer(t, caller, "customer")

	// A price in the request, which must be ignored entirely.
	w := post(t, h, "/v1/orders",
		`{"packageId":"`+pkg.ID.String()+`","paymentMethod":"jaib","totalMinor":1}`,
		"token")

	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}

	var got orderResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}

	if got.TotalMinor != 150000 {
		t.Errorf("total %d, want 150000 — the client's number was used", got.TotalMinor)
	}
	if got.Status != "pending" {
		t.Errorf("status %q, want pending", got.Status)
	}
	if got.CreatedAt == "" || !strings.HasSuffix(got.CreatedAt, "Z") {
		t.Errorf("createdAt %q is not UTC with a Z", got.CreatedAt)
	}

	// And it was recorded against the caller, not against whoever the body
	// might have named.
	for _, o := range store.saved {
		if o.UserID != caller {
			t.Errorf("order saved against %v, want the caller %v", o.UserID, caller)
		}
	}
}

func TestAnUnknownPackageIsNotFound(t *testing.T) {
	h, _, _ := orderTestServer(t, uuid.New(), "customer")

	w := post(t, h, "/v1/orders", `{"packageId":"not-a-uuid","paymentMethod":"jaib"}`, "token")
	if w.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400 for a malformed id", w.Code)
	}
}

// A top-up with no card must come back as something the app can act on, not as
// a 500. The customer's next step is a different screen.
func TestATopUpWithNoCardIsNotAnInternalError(t *testing.T) {
	h, _, pkg := orderTestServer(t, uuid.New(), "customer")

	w := post(t, h, "/v1/orders",
		`{"packageId":"`+pkg.ID.String()+`","paymentMethod":"jaib","topUp":true}`,
		"token")

	if w.Code == http.StatusInternalServerError {
		t.Fatalf("a known refusal came back as 500: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ORDER_NOT_FULFILLABLE") {
		t.Errorf("body does not carry the code the app switches on: %s", w.Body.String())
	}
}

// Route-level authentication says who is calling. It says nothing about whose
// order this is, and an order names a package and a price.
func TestACustomerCannotReadAnotherCustomersOrder(t *testing.T) {
	owner := uuid.New()
	h, store, pkg := orderTestServer(t, owner, "customer")

	w := post(t, h, "/v1/orders",
		`{"packageId":"`+pkg.ID.String()+`","paymentMethod":"jaib"}`, "token")
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %s", w.Body.String())
	}
	var created orderResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	// Now a different caller, same order id.
	stranger := uuid.New()
	mux := http.NewServeMux()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := orders.NewService(store, stubCatalog{pkg: pkg})
	NewOrderHandler(svc, log).Register(mux, stubVerifier{userID: stranger, role: "customer"})

	r := httptest.NewRequest("GET", "/v1/orders/"+created.ID, nil)
	r.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404 — a stranger read somebody's order", rec.Code)
	}
}

// settle stands in for a payment provider. A customer being able to call it
// would be free internet for anybody who reads the route list.
func TestACustomerCannotSettleTheirOwnOrder(t *testing.T) {
	caller := uuid.New()
	h, _, pkg := orderTestServer(t, caller, "customer")

	w := post(t, h, "/v1/orders",
		`{"packageId":"`+pkg.ID.String()+`","paymentMethod":"jaib"}`, "token")
	var created orderResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	got := post(t, h, "/v1/orders/"+created.ID+"/settle", "", "token")
	if got.Code != http.StatusForbidden {
		t.Errorf("status %d, want 403 — a customer paid for his own order", got.Code)
	}
}

func TestStaffCanSettleAnOrder(t *testing.T) {
	staff := uuid.New()
	h, store, pkg := orderTestServer(t, staff, "staff")

	w := post(t, h, "/v1/orders",
		`{"packageId":"`+pkg.ID.String()+`","paymentMethod":"manual"}`, "token")
	if w.Code != http.StatusOK {
		t.Fatalf("setup failed: %s", w.Body.String())
	}
	var created orderResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	got := post(t, h, "/v1/orders/"+created.ID+"/settle", "", "token")
	if got.Code != http.StatusOK {
		t.Fatalf("status %d: %s", got.Code, got.Body.String())
	}
	if !strings.Contains(got.Body.String(), "cardId") {
		t.Errorf("no card came back: %s", got.Body.String())
	}

	id, _ := uuid.Parse(created.ID)
	if store.saved[id].Status != "fulfilled" {
		t.Errorf("order is %q, want fulfilled", store.saved[id].Status)
	}
}

func TestAnExpiredTokenSaysSo(t *testing.T) {
	mux := http.NewServeMux()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := orders.NewService(newStubStore(), stubCatalog{})
	NewOrderHandler(svc, log).Register(mux,
		stubVerifier{err: ErrTokenExpired{Err: errors.New("expired")}})

	w := post(t, mux, "/v1/orders", `{"packageId":"x","paymentMethod":"jaib"}`, "token")

	// TOKEN_EXPIRED, not UNAUTHORIZED: it tells the app to refresh and retry
	// once instead of sending the customer back to the sign-in screen.
	if !strings.Contains(w.Body.String(), "TOKEN_EXPIRED") {
		t.Errorf("body does not say the token expired: %s", w.Body.String())
	}
}
