package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
)

// What a token minted at one client can reach at another.
//
// The role tests next door ask "is this person allowed". These ask "does it
// matter where their token came from", which is a different question and the
// one that was never asked before internal/auth/audience.go.

// The reason the whole change exists.
//
// A staff member signs into the phone app. The role on the token is still
// staff, so RequireAnyRole waves them through every admin route — including
// POST /v1/admin/routers, which answers with the RADIUS shared secret and the
// WireGuard preshared key in the clear. The audience is what stops it.
//
// Every admin route is checked, not a sample. A guard applied to the wrapper
// but missed on one hand-wired route is exactly the kind of gap that survives
// a spot check.
func TestAStaffTokenFromThePhoneAppCannotReachTheAdminAPI(t *testing.T) {
	h := adminMux(t, stubVerifier{
		userID:   uuid.New(),
		role:     "admin", // the highest role there is …
		audience: auth.AudienceApp,
	}) // … on a token minted at the phone app.

	for _, r := range adminRoutes {
		w := call(t, h, r.method, r.path, "token-off-a-lost-phone")
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d, want 403.\n"+
				"An admin token minted in the phone app reached the admin API. "+
				"A lost phone is then a lost router fleet.",
				r.method, r.path, w.Code)
		}
	}
}

// The same in the other direction: the dashboard's token must not be a way to
// hold customer credit, and the portal's must not be either.
func TestOnlyAnAppTokenReachesTheCustomerRoutes(t *testing.T) {
	customerRoutes := []struct{ method, path string }{
		{"GET", "/v1/cards"},
		{"GET", "/v1/cards/active"},
		{"GET", "/v1/cards/" + uuid.Nil.String()},
		{"GET", "/v1/cards/" + uuid.Nil.String() + "/usage"},
		{"GET", "/v1/orders/" + uuid.Nil.String()},
	}

	for _, aud := range []string{auth.AudienceConsole, auth.AudienceOperator} {
		mux := http.NewServeMux()
		NewCardHandler(nil, discardLog()).Register(mux, stubVerifier{
			userID: uuid.New(), role: "customer", audience: aud,
		})
		NewOrderHandler(nil, false, discardLog()).Register(mux, stubVerifier{
			userID: uuid.New(), role: "customer", audience: aud,
		})

		for _, r := range customerRoutes {
			w := call(t, mux, r.method, r.path, "token")
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s with a %q token: %d, want 403",
					r.method, r.path, aud, w.Code)
			}
		}
	}
}

// And the ordinary case still works, which is the test that would catch
// turning the guard on everywhere and locking out the people it is for.
func TestAnAppTokenStillReachesTheCustomerRoutes(t *testing.T) {
	mux := http.NewServeMux()
	NewCardHandler(nil, discardLog()).Register(mux, stubVerifier{
		userID: uuid.New(), role: "customer", audience: auth.AudienceApp,
	})

	// nil store, so reaching the handler panics and Recover turns it into a
	// 500. Anything that is not 403 proves the audience check passed, which
	// is all this asserts — 500 is the expected shape of "it got through".
	w := call(t, Recover(discardLog())(mux), "GET", "/v1/cards", "token")
	if w.Code == http.StatusForbidden {
		t.Error("an app token was refused at /v1/cards; customers cannot see their own cards")
	}
}

// ─── RequireAudience on its own ──────────────────────────────────────────

func TestRequireAudienceFailsClosed(t *testing.T) {
	cases := []struct {
		name      string
		allowed   []string
		has       string
		reachable bool
	}{
		{"the one listed", []string{auth.AudienceConsole}, auth.AudienceConsole, true},
		{"one of several", []string{"app", "console"}, "console", true},
		{"not listed", []string{auth.AudienceConsole}, auth.AudienceApp, false},

		// The three ways this could fail open.
		{"no list at all", nil, auth.AudienceConsole, false},
		{"empty list", []string{}, auth.AudienceApp, false},
		{"no audience on the token", []string{auth.AudienceApp}, "", false},
		{"empty string listed", []string{""}, "", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reached := false
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				reached = true
			})

			req := httptest.NewRequest("GET", "/", nil)
			req = req.WithContext(withUser(req.Context(), uuid.New(), "admin", c.has, ""))

			w := httptest.NewRecorder()
			RequireAudience(c.allowed...)(next).ServeHTTP(w, req)

			if reached != c.reachable {
				t.Errorf("reached = %v, want %v (status %d)", reached, c.reachable, w.Code)
			}
		})
	}
}

// The refusal must not say which of the two locks stopped the caller. Somebody
// probing with a stolen phone learns that the door is shut and nothing else.
func TestTheAudienceRefusalLooksLikeTheRoleRefusal(t *testing.T) {
	byRole := adminMux(t, stubVerifier{userID: uuid.New(), role: "customer"})
	byAudience := adminMux(t, stubVerifier{
		userID: uuid.New(), role: "admin", audience: auth.AudienceApp,
	})

	a := call(t, byRole, "GET", "/v1/admin/operators", "t")
	b := call(t, byAudience, "GET", "/v1/admin/operators", "t")

	// Code and message only. requestId is different on every request by
	// design and carries nothing about why this one was refused.
	type body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	var ra, rb body
	if err := json.Unmarshal(a.Body.Bytes(), &ra); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b.Body.Bytes(), &rb); err != nil {
		t.Fatal(err)
	}

	if a.Code != b.Code || ra != rb {
		t.Errorf("the two refusals are distinguishable:\n role:     %d %+v\n audience: %d %+v",
			a.Code, ra.Error, b.Code, rb.Error)
	}
}
