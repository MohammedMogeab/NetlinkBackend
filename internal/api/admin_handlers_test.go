package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Who is allowed to call what, at the HTTP level.
//
// These routes replace SSH logins on the machine that holds every RADIUS secret
// and every code key in the country. The role check is the whole of the
// protection, so it is worth more tests than the handlers themselves.
//
// The store is nil throughout. Every case here must be refused by middleware
// before a handler runs, so reaching the store would be the bug — and it fails
// loudly as a 500 rather than passing quietly, because a nil store panics and
// Recover turns that into a 500 that does not match the expected 403.

// adminMux registers every admin route, including enrolment.
//
// The enroller is a stub that panics. That is deliberate: every case in this
// file must be refused by middleware before a handler runs, so a panic here
// means the role check let something through. It surfaces as a 500, which
// matches no expected status and fails the test.
//
// It used to pass nil, which left the three router routes unregistered - so they
// answered 404 and the role tests below skipped over them in silence. The route
// that returns a RouterOS config containing the RADIUS shared secret and the
// WireGuard preshared key in the clear had no role test at all. Found by
// TestEveryRegisteredRouteIsInTheRoleTable.
func adminMux(t *testing.T, v Verifier) http.Handler {
	t.Helper()
	return adminMuxWith(t, v, stubEnroller{})
}

// adminMuxWithoutEnrolment is the deployment that has no provisioning keys.
func adminMuxWithoutEnrolment(t *testing.T, v Verifier) http.Handler {
	t.Helper()
	return adminMuxWith(t, v, nil)
}

func adminMuxWith(t *testing.T, v Verifier, enrol AdminEnroller) http.Handler {
	t.Helper()

	log := slog.New(slog.NewTextHandler(nopWriter{}, nil))
	srv := NewServer(log, DefaultMetaConfig(), metrics.NewRegistry(), healthyDB{})

	NewAdminHandler(nil, enrol, log).
		Register(srv.Mux(), v, nil, srv.Metrics())

	return srv.Handler()
}

// stubEnroller satisfies AdminEnroller and must never be called.
type stubEnroller struct{}

func (stubEnroller) Enrol(context.Context, audit.Actor, provision.Request) (provision.Enrolment, error) {
	panic("the role check let a request reach Enrol")
}

func (stubEnroller) Confirm(context.Context, audit.Actor, uuid.UUID, string) error {
	panic("the role check let a request reach Confirm")
}

func (stubEnroller) GoLive(context.Context, audit.Actor, uuid.UUID) error {
	panic("the role check let a request reach GoLive")
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }

// adminRoutes is every route these tests check, and the lowest role that may
// call it. Written out rather than derived, so adding a route without deciding
// its role is a missing line here rather than an accident in production.
var adminRoutes = []struct {
	method string
	path   string
	lowest string // "staff" or "admin"
}{
	// Broadcasts.
	//
	// staff, gated by notifications.send, which nobody holds until an admin
	// grants it. Admin-only would mean every marketing message needs an
	// administrator, and that ends with somebody being made admin to do
	// their job — which is the failure this whole permission system exists
	// to avoid.
	{"POST", "/v1/admin/notifications/preview", "staff"},
	{"POST", "/v1/admin/notifications", "staff"},

	{"GET", "/v1/admin/operators/" + uuid.Nil.String() + "/usage", "staff"},
	{"GET", "/v1/admin/operators/" + uuid.Nil.String() + "/customers", "staff"},
	{"GET", "/v1/admin/users/" + uuid.Nil.String() + "/usage", "staff"},

	{"GET", "/v1/admin/custom-pricing", "staff"},
	{"PUT", "/v1/admin/custom-pricing", "staff"},
	{"PATCH", "/v1/admin/packages/" + uuid.Nil.String() + "/price", "staff"},

	// Reading what a gigabyte of balance is worth is finance.read; changing
	// it is admin. Nothing else in the system alters what every customer
	// receives for their money with one number.
	{"GET", "/v1/admin/billing-policy", "staff"},
	{"PUT", "/v1/admin/billing-policy", "admin"},

	// staff, narrowed by finance.read. Not admin: the person who needs to see
	// whether a package is losing money is whoever prices the packages, and
	// making that admin-only is how everyone ends up an admin.
	{"GET", "/v1/admin/finance", "staff"},

	// Any console account may ask what it is allowed to do. No permission
	// guards it: requiring one to read your own permissions is the loop that
	// leaves a new staff member with a blank dashboard and no way to find out
	// why.
	{"GET", "/v1/admin/me", "staff"},

	// Permissions.
	//
	// admin for all three, and not negotiable: whoever can grant permissions
	// can grant themselves anything, so this cannot sit behind a permission
	// without becoming grantable. Reading the catalogue is admin too — the
	// descriptions name what each key exposes, and a staff member cannot act
	// on a list of things they may not ask for.
	{"GET", "/v1/admin/permissions", "admin"},
	{"GET", "/v1/admin/users/" + uuid.Nil.String() + "/permissions", "admin"},
	{"PUT", "/v1/admin/users/" + uuid.Nil.String() + "/permissions", "admin"},

	// Customers.
	//
	// staff for both, and the reasoning is the same as the support queue:
	// answering "where did my gigabytes go" needs the cards, and the queue
	// already hands staff this customer's name, phone and card id.
	//
	// What keeps it at staff rather than admin is what the response leaves
	// out. It carries no code — there is no password in this system, so a
	// code is the whole credential and a staff member who could read one
	// could use that customer's internet indistinguishably from them. With
	// the code absent, this is the same class of information staff already
	// hold, and putting it behind admin would only push support to ask an
	// admin to read it out loud instead.
	{"GET", "/v1/admin/users", "staff"},
	{"GET", "/v1/admin/users/" + uuid.Nil.String(), "staff"},

	// Operators.
	//
	// These four were admin-only, and that is what changed here. Being
	// admin-only made them ungrantable: an admin who wanted one person to
	// keep the operator list tidy had no way to say so, and the only move
	// available was to make that person an admin — which is exactly how
	// admin stops meaning anything.
	//
	// So the floor is staff and operators.write decides. Nobody holds that
	// key until an admin ticks it — migration 30 backfilled the read keys
	// only. The money is still protected, by the key rather than by the role.
	{"POST", "/v1/admin/operators", "staff"},
	{"GET", "/v1/admin/operators", "staff"},
	{"GET", "/v1/admin/operators/" + uuid.Nil.String(), "staff"},
	{"PATCH", "/v1/admin/operators/" + uuid.Nil.String(), "staff"},

	// The rate decides every invoice we ever pay an operator. It sits under
	// operators.write with the rest of the operator writes rather than taking
	// a key of its own: somebody trusted to create an operator and agree
	// terms is the same person who sets the rate, and splitting them would
	// produce a permission that is always ticked together with another.
	{"POST", "/v1/admin/operators/" + uuid.Nil.String() + "/rates", "staff"},
	{"GET", "/v1/admin/operators/" + uuid.Nil.String() + "/rates", "staff"},

	// Statements.
	//
	// Issuing freezes a number the company will pay and there is no undo;
	// marking one paid is a claim about whether money actually moved. Both now
	// sit behind statements.write rather than the admin role, because "the
	// bookkeeper may invoice, and may not enrol routers" was not a sentence
	// this system could say while the two lived on the same role.
	//
	// statements.write is in no backfill. It is held by nobody until it is
	// ticked, so this change takes nothing away and grants nothing.
	//
	// staff to preview and to read: checking a month before it is invoiced is
	// ordinary work, and looking up an issued one is how somebody answers an
	// operator asking about their bill.
	{"GET", "/v1/admin/operators/" + uuid.Nil.String() + "/statements/preview", "staff"},
	{"POST", "/v1/admin/operators/" + uuid.Nil.String() + "/statements", "staff"},
	{"GET", "/v1/admin/statements", "staff"},
	{"GET", "/v1/admin/statements/" + uuid.Nil.String(), "staff"},
	{"PATCH", "/v1/admin/statements/" + uuid.Nil.String(), "staff"},
	{"PUT", "/v1/admin/statements/" + uuid.Nil.String() + "/claim", "staff"},

	// The support queue.
	//
	// staff for all four, including the write. Answering support is the most
	// ordinary work there is, and putting it behind the role that can also set
	// an operator's revenue share means either nobody answers tickets or
	// everybody is an admin — and the second is how admin stops meaning
	// anything.
	//
	// Reading one exposes a customer's phone number and the words they wrote,
	// which is a real exposure. The justification is narrow and holds: the
	// person whose data it is sent us a message asking to be contacted.
	{"GET", "/v1/admin/support/queue", "staff"},
	{"GET", "/v1/admin/support/tickets", "staff"},
	{"GET", "/v1/admin/support/tickets/" + uuid.Nil.String(), "staff"},
	{"PATCH", "/v1/admin/support/tickets/" + uuid.Nil.String(), "staff"},

	// The operator's own login.
	//
	// This is the ONLY path to the 'operator' role — registration clamps to
	// customer and SetUserRole cannot reach it — and what it grants is the
	// right to read what we owe somebody. That danger did not go away; it
	// moved from the role onto operators.write.
	//
	// The password reset is the exception, and the reason the danger tier
	// exists at all. It is operators.credentials, not operators.write, so
	// that "may correct a misspelled shop name" and "may lock a shop owner
	// out of his own portal" are two separate ticks. A reset takes effect
	// immediately, and that person finds out by failing to sign in.
	//
	// staff to read, because "can he log in?" is a support question twice a
	// week and the answer is a name and a phone number we already hold.
	{"GET", "/v1/admin/operators/" + uuid.Nil.String() + "/contact", "staff"},
	{"POST", "/v1/admin/operators/" + uuid.Nil.String() + "/contact", "staff"},
	{"PUT", "/v1/admin/operators/" + uuid.Nil.String() + "/contact", "staff"},
	{"POST", "/v1/admin/operators/" + uuid.Nil.String() + "/contact/password", "staff"},

	// Requests to join, from the public form on netlinks.dev.
	//
	// staff to read and to mark that somebody rang them: that is the daily
	// work, and it stops two people calling the same shop on the same day.
	//
	// Deciding is the danger tier: applications.decide, not applications.write.
	// Approving creates an operator, agrees a price and creates a portal login
	// in one transaction, which makes it the largest single thing one button
	// does anywhere in the system. Rejecting is final, and the applicant is a
	// shop owner who will ring and ask why.
	//
	// Splitting it from .write is the whole point: the person who rings the
	// shops all day holds applications.write and records who they spoke to,
	// without also being able to sign a deal.
	{"GET", "/v1/admin/applications", "staff"},
	{"POST", "/v1/admin/applications/" + uuid.Nil.String() + "/contacted", "staff"},
	{"POST", "/v1/admin/applications/" + uuid.Nil.String() + "/approve", "staff"},
	{"POST", "/v1/admin/applications/" + uuid.Nil.String() + "/reject", "staff"},

	{"POST", "/v1/admin/sites", "staff"},
	{"GET", "/v1/admin/sites", "staff"},

	{"GET", "/v1/admin/routers", "staff"},
	{"GET", "/v1/admin/routers/" + uuid.Nil.String(), "staff"},

	// Field work, so staff. Enrolling happens every week.
	//
	// POST /v1/admin/routers answers with a RouterOS config that carries the
	// RADIUS shared secret and the WireGuard preshared key in the clear, which
	// makes "who may call this" the most consequential role line in the file.
	{"POST", "/v1/admin/routers", "staff"},
	{"POST", "/v1/admin/routers/" + uuid.Nil.String() + "/confirm", "staff"},
	{"POST", "/v1/admin/routers/" + uuid.Nil.String() + "/golive", "staff"},

	// packages.write to create one and set prices; packages.retire to stop
	// one, because retiring removes a package from the app for every customer
	// at once. Cards already bought from it keep working — which is why it is
	// retire and not delete, and why nothing in this API deletes a package.
	{"POST", "/v1/admin/packages", "staff"},
	{"GET", "/v1/admin/packages", "staff"},
	{"POST", "/v1/admin/packages/" + uuid.Nil.String() + "/retire", "staff"},
	{"PATCH", "/v1/admin/packages/" + uuid.Nil.String(), "staff"},

	{"POST", "/v1/admin/staff", "admin"},

	// admin, not staff. A supplier sees wholesale prices, so this route decides
	// who can see our margin — the same "it is money" line as packages.
	{"POST", "/v1/admin/users/" + uuid.Nil.String() + "/role", "admin"},

	{"GET", "/v1/admin/audit", "admin"},
	{"GET", "/v1/admin/audit/verify", "admin"},
}

func call(t *testing.T, h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestEveryAdminRouteNeedsAToken(t *testing.T) {
	h := adminMux(t, stubVerifier{err: errors.New("no")})

	for _, r := range adminRoutes {
		w := call(t, h, r.method, r.path, "")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with no token: %d, want 401", r.method, r.path, w.Code)
		}
	}
}

func TestACustomerTokenReachesNoAdminRoute(t *testing.T) {
	h := adminMux(t, stubVerifier{userID: uuid.New(), role: "customer"})

	for _, r := range adminRoutes {
		w := call(t, h, r.method, r.path, "customer-token")
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s as a customer: %d, want 403", r.method, r.path, w.Code)
		}
	}
}

// A supplier must reach nothing here, and it is worth its own test rather than
// being folded into the customer case, because "supplier" sounds internal and is
// not — it is a reseller outside the company.
//
// This comment used to say the role was self-assignable at registration, which
// was true and is the bug internal/auth.Register and store.SetUserRole now fix.
// It is a granted role: admin only, audited. The test stays either way, because
// "the role is harder to get" is not the same as "the role may do this".
func TestASupplierTokenReachesNoAdminRoute(t *testing.T) {
	h := adminMux(t, stubVerifier{userID: uuid.New(), role: "supplier"})

	for _, r := range adminRoutes {
		w := call(t, h, r.method, r.path, "supplier-token")
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s as a supplier: %d, want 403", r.method, r.path, w.Code)
		}
	}
}

// The line that matters most. Staff run sites and routers every week; setting an
// operator's revenue share decides who gets paid how much, and creating a login
// decides who can do any of this at all.
func TestStaffCannotReachTheAdminOnlyRoutes(t *testing.T) {
	h := adminMux(t, stubVerifier{userID: uuid.New(), role: "staff"})

	for _, r := range adminRoutes {
		if r.lowest != "admin" {
			continue
		}
		w := call(t, h, r.method, r.path, "staff-token")
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s as staff: %d, want 403 — this route can move money",
				r.method, r.path, w.Code)
		}
	}
}

// And the other direction: an admin must not be locked out of operational work
// by a role list that forgot to include them. A team of two where the admin
// cannot enrol a router is a team that shares one login.
func TestAnAdminTokenPassesTheRoleCheckEverywhere(t *testing.T) {
	h := adminMux(t, stubVerifier{userID: uuid.New(), role: "admin"})

	for _, r := range adminRoutes {
		w := call(t, h, r.method, r.path, "admin-token")
		if w.Code == http.StatusForbidden {
			t.Errorf("%s %s as an admin: 403, want the role check to pass",
				r.method, r.path)
		}
		// 500 is expected here and not checked: the store is nil, so anything
		// that gets past the role check panics. That is the point — it proves the
		// request reached a handler.
	}
}

// Router enrolment is not registered at all without the provisioning
// configuration. An absent route is easier to diagnose than one that exists and
// always returns 500.
func TestEnrolmentRoutesAreAbsentWithoutProvisioningConfig(t *testing.T) {
	h := adminMuxWithoutEnrolment(t, stubVerifier{userID: uuid.New(), role: "admin"})

	for _, path := range []string{
		"/v1/admin/routers",
		"/v1/admin/routers/" + uuid.Nil.String() + "/confirm",
		"/v1/admin/routers/" + uuid.Nil.String() + "/golive",
	} {
		w := call(t, h, "POST", path, "admin-token")
		if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s with no enroller: %d, want 404 or 405", path, w.Code)
		}
	}
}

// ─── RequireAnyRole ──────────────────────────────────────────────────────

func TestRequireAnyRoleFailsClosed(t *testing.T) {
	reached := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })

	cases := []struct {
		name  string
		roles []string
		has   string
		allow bool
	}{
		{"the role matches", []string{"staff"}, "staff", true},
		{"one of several matches", []string{"staff", "admin"}, "admin", true},
		{"no role at all", []string{"staff"}, "", false},
		{"a different role", []string{"admin"}, "staff", false},
		// A route whose role list was emptied by a bad edit must close, not open.
		{"no roles listed", nil, "admin", false},
		// "" must never match, even if "" somehow ends up in the list, or a
		// request with no token would pass every route on it.
		{"empty string listed", []string{""}, "", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reached = false

			h := RequireAnyRole(c.roles...)(next)
			req := httptest.NewRequest("GET", "/", nil)
			req = req.WithContext(withUser(req.Context(), uuid.New(), c.has,
				auth.AudienceConsole, ""))

			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			if reached != c.allow {
				t.Errorf("reached = %v, want %v (status %d)", reached, c.allow, w.Code)
			}
			if !c.allow && w.Code != http.StatusForbidden {
				t.Errorf("status %d, want 403", w.Code)
			}
		})
	}
}

// ─── Idempotency ─────────────────────────────────────────────────────────

type fakeIdem struct {
	stored   *store.Stored
	beginErr error

	finished   int
	released   int
	lastKey    string
	lastBody   []byte
	lastEnd    string
	lastStatus int
}

func (f *fakeIdem) Begin(_ context.Context, _ uuid.UUID, key, endpoint string,
	body []byte) (*store.Stored, error) {
	f.lastKey, f.lastEnd, f.lastBody = key, endpoint, body
	return f.stored, f.beginErr
}

func (f *fakeIdem) Finish(_ context.Context, _ uuid.UUID, _ string, status int,
	_ []byte) error {
	f.finished++
	f.lastStatus = status
	return nil
}

func (f *fakeIdem) Release(context.Context, uuid.UUID, string) error {
	f.released++
	return nil
}

// idemHandler wraps a handler with the middleware and a signed-in user.
func idemHandler(f *fakeIdem, inner http.Handler) http.Handler {
	log := slog.New(slog.NewTextHandler(nopWriter{}, nil))
	m := metrics.NewRegistry()

	wrapped := Idempotent(f, m, log)(inner)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(withUser(r.Context(), uuid.New(), "admin",
			auth.AudienceConsole, ""))
		RequestID(wrapped).ServeHTTP(w, r)
	})
}

func postWithKey(key, body string) *http.Request {
	r := httptest.NewRequest("POST", "/v1/admin/operators", strings.NewReader(body))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	return r
}

// No key means no guarantee asked for. Requiring one would break every existing
// client for a property it was not using.
func TestWithoutAKeyTheRequestJustRuns(t *testing.T) {
	f := &fakeIdem{}
	ran := 0

	h := idemHandler(f, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran++
		OK(w, map[string]string{"ok": "yes"})
	}))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, postWithKey("", `{"legalName":"Shop"}`))

	if ran != 1 || w.Code != http.StatusOK {
		t.Fatalf("ran %d times, status %d", ran, w.Code)
	}
	if f.finished != 0 || f.lastKey != "" {
		t.Error("a request with no key was recorded anyway")
	}
}

func TestACompletedRequestIsReplayedWithoutRunningAgain(t *testing.T) {
	f := &fakeIdem{stored: &store.Stored{
		Status: http.StatusCreated,
		Body:   json.RawMessage(`{"id":"the-first-one"}`),
	}}
	ran := 0

	h := idemHandler(f, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		ran++
	}))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, postWithKey("key-1", `{"legalName":"Shop"}`))

	if ran != 0 {
		t.Error("the work was done a second time")
	}
	if w.Code != http.StatusCreated {
		t.Errorf("status %d, want the stored 201", w.Code)
	}
	if got := w.Body.String(); !strings.Contains(got, "the-first-one") {
		t.Errorf("body %q is not the stored response", got)
	}
	// So a client debugging a double submit can see which request did the work.
	if w.Header().Get("Idempotent-Replay") != "true" {
		t.Error("a replay is not marked as one")
	}
}

func TestAnInFlightRetryIsToldToWait(t *testing.T) {
	f := &fakeIdem{beginErr: store.ErrInFlight}
	ran := 0

	h := idemHandler(f, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran++ }))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, postWithKey("key-1", `{}`))

	if ran != 0 {
		t.Error("the work ran while the first attempt was still going")
	}
	if w.Code != http.StatusConflict {
		t.Errorf("status %d, want 409", w.Code)
	}
	// Without this a client retries immediately and makes the queue it is
	// waiting behind longer.
	if w.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After on an in-flight answer")
	}
}

func TestTheSameKeyWithADifferentRequestIsRefused(t *testing.T) {
	f := &fakeIdem{beginErr: store.ErrKeyReused}
	ran := 0

	h := idemHandler(f, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran++ }))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, postWithKey("key-1", `{"legalName":"A different shop"}`))

	if ran != 0 {
		t.Error("one key was allowed to stand for two different actions")
	}
	if w.Code != http.StatusConflict {
		t.Errorf("status %d, want 409", w.Code)
	}
}

// The handler still has to be able to read the body after the middleware has
// hashed it. This is the part that would break silently: the request would
// arrive with an empty body and be refused as invalid.
func TestTheHandlerCanStillReadTheBody(t *testing.T) {
	f := &fakeIdem{}
	var seen string

	h := idemHandler(f, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			LegalName string `json:"legalName"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("handler could not read the body: %v", err)
		}
		seen = body.LegalName
		Created(w, body)
	}))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, postWithKey("key-1", `{"legalName":"Al-Noor"}`))

	if seen != "Al-Noor" {
		t.Errorf("handler saw %q, want Al-Noor", seen)
	}
	if f.finished != 1 || f.lastStatus != http.StatusCreated {
		t.Errorf("recorded %d responses, last status %d", f.finished, f.lastStatus)
	}
	// The endpoint is the registered pattern, not the path, or a key would be
	// scoped to one id and the reuse check would never fire.
	if f.lastEnd == "" {
		t.Error("no endpoint was recorded against the key")
	}
}

// A 5xx must release the claim. A stored 500 would answer every retry with the
// same failure for ever, and the caller could never get past it.
func TestAFailedRequestCanBeRetried(t *testing.T) {
	f := &fakeIdem{}

	h := idemHandler(f, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, postWithKey("key-1", `{}`))

	if f.released != 1 {
		t.Errorf("released %d claims after a 500, want 1", f.released)
	}
	if f.finished != 0 {
		t.Error("a 500 was stored for replay")
	}
}

// A 4xx is stored. It is a decision about the request, it will not change, and
// replaying it is cheaper than re-deciding it.
func TestARefusedRequestIsStored(t *testing.T) {
	f := &fakeIdem{}

	h := idemHandler(f, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Fail(w, r, ValidationFailed, "an Arabic name is required")
	}))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, postWithKey("key-1", `{}`))

	if f.finished != 1 {
		t.Errorf("recorded %d responses after a 422, want 1", f.finished)
	}
	if f.released != 0 {
		t.Error("a 422 released its claim, so a retry would run the work again")
	}
}

// TestEveryRegisteredRouteIsInTheRoleTable closes a gap in the comment above it.
//
// adminRoutes says "adding a route without deciding its role is a missing line
// here rather than an accident in production" — but nothing made that true.
// A new mux.Handle with no line in the table simply went unchecked by all four
// role tests, silently, which is the same shape of problem as an audit action
// with no writer.
//
// http.ServeMux cannot be asked what was registered on it, so this reads the
// source. Cruder than reflection and it works, which is the same trade-off
// cmd/netlinkctl's guide tests already make.
func TestEveryRegisteredRouteIsInTheRoleTable(t *testing.T) {
	src, err := os.ReadFile("admin_handlers.go")
	if err != nil {
		t.Fatal(err)
	}

	// mux.Handle("POST /v1/admin/operators", ...)
	re := regexp.MustCompile(`mux\.Handle\("(GET|POST|PATCH|PUT|DELETE) (/v1/admin/[^"]*)"`)
	found := re.FindAllStringSubmatch(string(src), -1)

	if len(found) < len(adminRoutes) {
		t.Fatalf("found %d registered routes in the source but the table has %d. "+
			"This check is reading the wrong thing — has Register moved?",
			len(found), len(adminRoutes))
	}

	// The table spells ids out; the source has {id}. Compare on shape.
	normalise := func(p string) string {
		p = regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(p, ":id")
		return regexp.MustCompile(
			`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`).
			ReplaceAllString(p, ":id")
	}

	inTable := map[string]bool{}
	for _, r := range adminRoutes {
		inTable[r.method+" "+normalise(r.path)] = true
	}

	for _, m := range found {
		key := m[1] + " " + normalise(m[2])
		if !inTable[key] {
			t.Errorf("%s is registered in admin_handlers.go but is not in "+
				"adminRoutes, so no test checks which role may call it.\n"+
				"Add it to the table and decide: staff, or admin because it "+
				"touches money?", key)
		}
	}
}
