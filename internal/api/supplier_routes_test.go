package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
)

// callWithBody is call() with a body of the test's choosing.
//
// call() always sends `{}`, which is right for the authorisation tests — they
// never get as far as reading it — and useless for the validation tests, which
// are entirely about what the body says.
func callWithBody(t *testing.T, h http.Handler, method, path, token, body string,
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// Who may reach the supplier routes.
//
// These are the only routes in the system that show wholesale prices, which
// are our margin, and the only ones that can move a wallet. So the question
// asked here is not "do they work" — the store tests cover that against a real
// database — but "who is turned away", which is cheap to get wrong and
// expensive to discover.

// Every supplier route, so a guard applied to the wrapper and missed on one
// hand-wired route cannot survive a spot check.
var supplierRoutes = []struct{ method, path string }{
	{"GET", "/v1/supplier/summary"},
	{"GET", "/v1/supplier/wallet"},
	{"GET", "/v1/supplier/wallet/entries"},
	{"POST", "/v1/supplier/wallet/top-ups"},
	{"GET", "/v1/supplier/inventory"},
	{"POST", "/v1/supplier/inventory/purchases"},
	{"POST", "/v1/supplier/distributions"},
	{"GET", "/v1/supplier/distributions"},
	{"GET", "/v1/supplier/distributions/" + uuid.Nil.String()},
	{"POST", "/v1/supplier/distributions/" + uuid.Nil.String() + "/resend"},
	{"GET", "/v1/supplier/customers"},
	{"POST", "/v1/supplier/contacts/match"},
	{"GET", "/v1/supplier/reports"},
}

func supplierMux(t *testing.T, v Verifier) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	// A nil store is safe here: every one of these tests is refused by the
	// middleware before a handler runs. A test that reached the store would
	// panic, which is the loudest possible way to find out the guard is gone.
	NewSupplierHandler(nil, discardLog()).Register(mux, v)
	return mux
}

func TestEverySupplierRouteNeedsAToken(t *testing.T) {
	h := supplierMux(t, stubVerifier{err: auth.ErrMalformed})

	for _, r := range supplierRoutes {
		w := call(t, h, r.method, r.path, "")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d, want 401", r.method, r.path, w.Code)
		}
	}
}

// A customer's token is the right audience and the wrong role.
//
// This is the one that matters most. Every account in the app registers as a
// customer — registration hard-codes the role — so if the role check were
// missing, every customer in the country could read wholesale prices, and
// wholesale is what NetLink earns.
func TestACustomerCannotReachTheSupplierRoutes(t *testing.T) {
	h := supplierMux(t, stubVerifier{
		userID:   uuid.New(),
		role:     "customer",
		audience: auth.AudienceApp,
	})

	for _, r := range supplierRoutes {
		w := call(t, h, r.method, r.path, "a-customers-token")
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d, want 403.\n"+
				"A customer reached a supplier route. Wholesale prices are "+
				"our margin and this is how every customer learns them.",
				r.method, r.path, w.Code)
		}
	}
}

// Staff and admin are refused too, because RequireRole is an exact match with
// no hierarchy.
//
// Deliberate. A staff member who needs to look at a supplier's wallet should do
// it through an admin route that records who looked, not by being quietly
// senior enough to use the supplier's own endpoints.
func TestTheTeamDoesNotInheritSupplierRoutes(t *testing.T) {
	for _, role := range []string{"staff", "admin", "operator"} {
		h := supplierMux(t, stubVerifier{
			userID:   uuid.New(),
			role:     role,
			audience: auth.AudienceApp,
		})

		for _, r := range supplierRoutes {
			w := call(t, h, r.method, r.path, "token")
			if w.Code != http.StatusForbidden {
				t.Errorf("%s: %s %s returned %d, want 403 — RequireRole is an "+
					"exact match and seniority is not supposed to carry here",
					role, r.method, r.path, w.Code)
			}
		}
	}
}

// A supplier token from the dashboard or the operator portal is refused.
//
// The role is right and the door is wrong. A token that leaked out of a
// console session must not be able to spend a wallet.
func TestOnlyAnAppTokenReachesTheSupplierRoutes(t *testing.T) {
	for _, aud := range []string{auth.AudienceConsole, auth.AudienceOperator} {
		h := supplierMux(t, stubVerifier{
			userID:   uuid.New(),
			role:     "supplier",
			audience: aud,
		})

		for _, r := range supplierRoutes {
			w := call(t, h, r.method, r.path, "token")
			if w.Code != http.StatusForbidden {
				t.Errorf("audience %q: %s %s returned %d, want 403",
					aud, r.method, r.path, w.Code)
			}
		}
	}
}

// ─── Input the handler must refuse before it reaches the store ───────────

// The store is nil in these, so anything that gets past validation panics.
// That is the point: each case proves the refusal happens in the handler.
func TestWhatTheSupplierRoutesRefuseOutright(t *testing.T) {
	h := supplierMux(t, stubVerifier{
		userID:   uuid.New(),
		role:     "supplier",
		audience: auth.AudienceApp,
	})

	for _, tc := range []struct {
		name, method, path, body string
		want                     int
	}{
		{
			name: "a top-up of nothing",
			// An amount of zero would sit in the pending list for ever, and
			// orders_topup_is_positive would refuse it at the database anyway.
			method: "POST", path: "/v1/supplier/wallet/top-ups",
			body: `{"amount":{"amount":0,"currency":"YER"},"paymentMethodId":"jaib"}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name:   "a top-up with no payment method",
			method: "POST", path: "/v1/supplier/wallet/top-ups",
			body: `{"amount":{"amount":100000,"currency":"YER"}}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name:   "a negative top-up",
			method: "POST", path: "/v1/supplier/wallet/top-ups",
			body: `{"amount":{"amount":-500,"currency":"YER"},"paymentMethodId":"jaib"}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name:   "stock with no quantity",
			method: "POST", path: "/v1/supplier/inventory/purchases",
			body: `{"packageId":"` + uuid.New().String() + `","quantity":0}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name: "stock in bulk beyond the batch limit",
			// The gateway is one Android handset. A huge batch holds it for
			// hours and every OTP queues behind, so nobody can register.
			method: "POST", path: "/v1/supplier/inventory/purchases",
			body: `{"packageId":"` + uuid.New().String() + `","quantity":5000}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name:   "stock for a package id that is not a uuid",
			method: "POST", path: "/v1/supplier/inventory/purchases",
			body: `{"packageId":"not-a-uuid","quantity":1}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name:   "a distribution to nobody",
			method: "POST", path: "/v1/supplier/distributions",
			body: `{"packageId":"` + uuid.New().String() + `","channel":"sms","recipients":[]}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name:   "a distribution over a channel we do not have",
			method: "POST", path: "/v1/supplier/distributions",
			body: `{"packageId":"` + uuid.New().String() + `","channel":"telegram",` +
				`"recipients":[{"phone":"+967771234567"}]}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name: "a recipient whose number is not E.164",
			// Caught here rather than at the database so a batch of fifty with
			// one typo comes back naming which one.
			method: "POST", path: "/v1/supplier/distributions",
			body: `{"packageId":"` + uuid.New().String() + `","channel":"sms",` +
				`"recipients":[{"phone":"0771234567"}]}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name:   "an empty contact match",
			method: "POST", path: "/v1/supplier/contacts/match",
			body: `{"phoneHashes":[]}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name:   "a delivery id that is not a uuid",
			method: "GET", path: "/v1/supplier/distributions/nonsense",
			body: `{}`,
			want: http.StatusBadRequest,
		},
		{
			name:   "a resend for a delivery id that is not a uuid",
			method: "POST", path: "/v1/supplier/distributions/nonsense/resend",
			body: `{}`,
			want: http.StatusBadRequest,
		},
		{
			name:   "a delivery status that does not exist",
			method: "GET", path: "/v1/supplier/distributions?status=posted",
			body: `{}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name: "a report range the wrong way round",
			// from after to is a scan with no rows and a chart with no axis.
			method: "GET", path: "/v1/supplier/reports?from=2026-10-01&to=2026-09-01",
			body: `{}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name: "a report range of ten years",
			// The report groups in the database, so an unbounded range is an
			// unbounded scan — one supplier's curiosity becoming an outage.
			method: "GET", path: "/v1/supplier/reports?from=2016-01-01&to=2026-01-01",
			body: `{}`,
			want: http.StatusUnprocessableEntity,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := callWithBody(t, h, tc.method, tc.path, "token", tc.body)
			if w.Code != tc.want {
				t.Errorf("%s %s: %d, want %d\nbody: %s",
					tc.method, tc.path, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// A hash batch big enough to be a bulk lookup service is refused.
//
// The obvious abuse of contact matching is to upload a dictionary of every
// Yemeni mobile number and learn which ones are registered.
func TestABulkContactLookupIsRefused(t *testing.T) {
	h := supplierMux(t, stubVerifier{
		userID:   uuid.New(),
		role:     "supplier",
		audience: auth.AudienceApp,
	})

	body := `{"phoneHashes":[`
	for i := 0; i <= maxContactHashes; i++ {
		if i > 0 {
			body += ","
		}
		body += `"0000000000000000000000000000000000000000000000000000000000000000"`
	}
	body += `]}`

	w := callWithBody(t, h, "POST", "/v1/supplier/contacts/match", "token", body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("%d, want 422 — %d hashes in one request is a bulk lookup "+
			"service, not a contact sync", w.Code, maxContactHashes+1)
	}
}

// ─── The report window ──────────────────────────────────────────────────

func TestTheReportWindowDefaultsToThirtyDays(t *testing.T) {
	from, to, ok := reportRange("", "")
	if !ok {
		t.Fatal("an empty range was refused; the app opens this screen with no dates")
	}
	if d := to.Sub(from); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Errorf("default window is %v, want about 30 days", d)
	}
}

func TestAPlainDateAndATimestampAreBothAccepted(t *testing.T) {
	// The app sends a plain date from its picker. A caller sending a full
	// timestamp should not be told its own date is invalid.
	for _, s := range []string{"2026-10-01", "2026-10-01T00:00:00Z"} {
		if _, err := parseReportDate(s); err != nil {
			t.Errorf("parseReportDate(%q): %v", s, err)
		}
	}
	if _, err := parseReportDate("01/10/2026"); err == nil {
		t.Error("an ambiguous date format was accepted")
	}
}

// ─── E.164 ───────────────────────────────────────────────────────────────

func TestLooksLikeE164MatchesTheDatabaseConstraint(t *testing.T) {
	for _, good := range []string{"+967771234567", "+12025550123", "+96777123456"} {
		if !looksLikeE164(good) {
			t.Errorf("%q was rejected", good)
		}
	}
	for _, bad := range []string{
		"",
		"0771234567",        // no plus
		"+0771234567",       // leading zero after the plus
		"+967 771 234 567",  // spaces
		"+9677712",          // 8 characters; the constraint wants 9 at least
		"+9677712345678901", // too long
		"+967abc1234567",    // letters
	} {
		if looksLikeE164(bad) {
			t.Errorf("%q was accepted", bad)
		}
	}
}
