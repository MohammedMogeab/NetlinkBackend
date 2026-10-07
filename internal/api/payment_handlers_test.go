package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// discardLog keeps test output to the failures. Same shape the order handler
// tests use inline.
func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// The test rail must never be offered to a real customer.
//
// This is the whole reason the handler takes a flag instead of reading the
// environment itself: an order made against "manual" can only be completed by
// a staff member calling settle, so on production it is a payment method that
// takes money nowhere.
func TestTheManualMethodIsHiddenInProduction(t *testing.T) {
	for _, tc := range []struct {
		name       string
		production bool
		wantManual bool
	}{
		{"production hides it", true, false},
		{"staging offers it", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := listMethods(t, tc.production, "en")

			_, found := find(got, "manual")
			if found != tc.wantManual {
				t.Errorf("manual present = %v, want %v", found, tc.wantManual)
			}
		})
	}
}

// Nothing may be enabled on production. If this ever fails, a customer is
// being offered a way to pay that cannot take their money.
func TestNothingIsPayableInProduction(t *testing.T) {
	for _, m := range listMethods(t, true, "en") {
		if m.Enabled {
			t.Errorf("%q is enabled on production, but no provider is integrated", m.ID)
		}
	}
}

// A disabled row without a reason renders as a dead entry the customer cannot
// explain. The app shows disabledReason on the greyed-out row, so it has to be
// there.
func TestEveryDisabledMethodSaysWhy(t *testing.T) {
	for _, locale := range []string{"ar", "en"} {
		for _, m := range listMethods(t, false, locale) {
			if m.Enabled {
				continue
			}
			if m.DisabledReason == "" {
				t.Errorf("%s/%s: disabled with no reason", locale, m.ID)
			}
			if m.DisplayName == "" {
				t.Errorf("%s/%s: no display name", locale, m.ID)
			}
		}
	}
}

// Arabic is the default, as it is everywhere else in this package: an absent
// or unrecognised Accept-Language is a Yemeni customer, not an English one.
func TestNamesFollowAcceptLanguage(t *testing.T) {
	ar, ok := find(listMethods(t, false, ""), "jawali")
	if !ok {
		t.Fatal("jawali missing")
	}
	if ar.DisplayName != "جوالي" {
		t.Errorf("no Accept-Language gave %q, want the Arabic name", ar.DisplayName)
	}

	en, ok := find(listMethods(t, false, "en"), "jawali")
	if !ok {
		t.Fatal("jawali missing")
	}
	if en.DisplayName != "Jawali" {
		t.Errorf("Accept-Language: en gave %q, want Jawali", en.DisplayName)
	}
}

// The app picks the first enabled entry as the default selection, so on
// staging the one that works has to come first. If a wallet were ever enabled
// and sorted above it, checkout would default to a provider that cannot pay.
func TestTheWorkingMethodIsFirstOffProduction(t *testing.T) {
	got := listMethods(t, false, "en")
	if len(got) == 0 {
		t.Fatal("no methods returned")
	}
	if got[0].ID != "manual" {
		t.Errorf("first method is %q, want manual", got[0].ID)
	}
	if !got[0].Enabled {
		t.Error("the first method is not enabled, so checkout has no default")
	}
}

// ─── helpers ─────────────────────────────────────────────────────────────

func listMethods(t *testing.T, production bool, locale string) []paymentMethodResponse {
	t.Helper()

	mux := http.NewServeMux()
	NewPaymentHandler(production, discardLog()).Register(mux, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/payment-methods", nil)
	if locale != "" {
		req.Header.Set("Accept-Language", locale)
	}

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", w.Code)
	}

	var out []paymentMethodResponse
	if err := json.NewDecoder(w.Body).Decode(&out); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	return out
}

func find(list []paymentMethodResponse, id string) (paymentMethodResponse, bool) {
	for _, m := range list {
		if m.ID == id {
			return m, true
		}
	}
	return paymentMethodResponse{}, false
}
