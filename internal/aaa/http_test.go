package aaa

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// These tests pin the contract with FreeRADIUS.
//
// rlm_rest decides what to do from the HTTP status code, so the status is
// part of the contract, not an implementation detail. A 401 becomes
// Access-Reject; a 200 becomes Access-Accept with the attributes we returned.

func newHandler(t *testing.T, f *fakeStore) http.Handler {
	t.Helper()
	return NewHandler(newService(t, f),
		slog.New(slog.NewTextHandler(io.Discard, nil))).Routes()
}

func post(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func attrs(t *testing.T, rec *httptest.ResponseRecorder) map[string]attr {
	t.Helper()
	var out map[string]attr
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not valid rlm_rest json: %v\n%s", err, rec.Body)
	}
	return out
}

func intAttr(t *testing.T, a map[string]attr, key string) int64 {
	t.Helper()
	v, ok := a[key]
	if !ok {
		t.Fatalf("%s is missing from the reply", key)
	}
	if len(v.Value) != 1 {
		t.Fatalf("%s has %d values, want 1", key, len(v.Value))
	}
	f, ok := v.Value[0].(float64) // json numbers decode as float64
	if !ok {
		t.Fatalf("%s is %T, want a number", key, v.Value[0])
	}
	return int64(f)
}

const authBody = `{
	"User-Name":      "NLAHMED0000@free",
	"User-Password":  "NLAHMED0000",
	"NAS-Identifier": "R1"
}`

func TestAuthorizeAcceptReturns200WithAttributes(t *testing.T) {
	rec := post(t, newHandler(t, goodStore(t)), "/radius/authorize", authBody)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. rlm_rest reads the status, not the body.", rec.Code)
	}

	a := attrs(t, rec)

	// Without this, FreeRADIUS has no Auth-Type and falls through.
	if got := a["control:Auth-Type"]; len(got.Value) == 0 || got.Value[0] != "Accept" {
		t.Errorf("control:Auth-Type = %v, want Accept", got.Value)
	}

	if got := a["reply:Mikrotik-Rate-Limit"]; len(got.Value) == 0 || got.Value[0] != "2M/4M" {
		t.Errorf("Mikrotik-Rate-Limit = %v, want 2M/4M", got.Value)
	}

	// Seconds, not a Go duration string. Sending "4h0m0s" would be ignored.
	//
	// Compared against the constant, not a literal. This said 60 while the
	// routers were provisioned for 300, and a literal is exactly the kind of
	// assertion that keeps passing while the thing it describes is wrong.
	want := int64(DefaultInterimInterval / time.Second)
	if got := intAttr(t, a, "reply:Acct-Interim-Interval"); got != want {
		t.Errorf("Acct-Interim-Interval = %d, want %d", got, want)
	}
	if got := intAttr(t, a, "reply:Session-Timeout"); got <= 0 {
		t.Errorf("Session-Timeout = %d, must be positive", got)
	}
}

// The 4 GB fix, all the way out to the wire.
func TestAuthorizeSendsBothHalvesOfTheDataLimit(t *testing.T) {
	// 5 GiB entitled, 1 GiB used → 4 GiB left, which does not fit in one
	// 32-bit attribute.
	rec := post(t, newHandler(t, goodStore(t)), "/radius/authorize", authBody)
	a := attrs(t, rec)

	low := intAttr(t, a, "reply:Mikrotik-Total-Limit")
	giga := intAttr(t, a, "reply:Mikrotik-Total-Limit-Gigawords")

	if giga == 0 {
		t.Fatal("Gigawords is 0 for a 4 GiB quota. The router would receive " +
			"a wrapped, much smaller number and cut the customer off early.")
	}

	got := domain.CombineCounter(uint32(low), uint32(giga))
	if want := fiveGiB - oneGiB; got != want {
		t.Errorf("the two attributes rebuild to %d, want %d", got, want)
	}
}

func TestAuthorizeSendsNoDataLimitForUnlimited(t *testing.T) {
	f := goodStore(t)
	f.rec.Balance.DataEntitled = nil

	a := attrs(t, post(t, newHandler(t, f), "/radius/authorize", authBody))

	if _, ok := a["reply:Mikrotik-Total-Limit"]; ok {
		t.Error("a data limit was sent for an unlimited package. " +
			"The router would cut the customer off immediately.")
	}
	if _, ok := a["reply:Mikrotik-Total-Limit-Gigawords"]; ok {
		t.Error("Gigawords was sent for an unlimited package")
	}
}

func TestAuthorizeRejectReturns401(t *testing.T) {
	f := goodStore(t)
	f.rec.Balance.DataUsed = fiveGiB // nothing left

	rec := post(t, newHandler(t, f), "/radius/authorize", authBody)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401. rlm_rest turns 401 into Access-Reject.", rec.Code)
	}
	// The reason is a header so it reaches the FreeRADIUS log without
	// needing a body on a rejection.
	if got := rec.Header().Get("X-NetLink-Reason"); got != string(domain.ReasonNoData) {
		t.Errorf("X-NetLink-Reason = %q, want %q", got, domain.ReasonNoData)
	}
}

func TestAuthorizeRejectsBadJSON(t *testing.T) {
	rec := post(t, newHandler(t, goodStore(t)), "/radius/authorize", `{"User-Name": `)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// ─── Accounting ──────────────────────────────────────────────────────────

// FreeRADIUS sends counters as JSON strings, and both halves of every pair.
func TestAccountingReadsBothHalvesOfTheCounters(t *testing.T) {
	body := `{
		"Acct-Status-Type":      "Interim-Update",
		"User-Name":             "NLAHMED0000@free",
		"Acct-Session-Id":       "8a2f0001",
		"NAS-Identifier":        "R1",
		"Acct-Input-Octets":     "1073741824",
		"Acct-Input-Gigawords":  "1",
		"Acct-Output-Octets":    "500",
		"Acct-Output-Gigawords": "0",
		"Acct-Session-Time":     "3600"
	}`

	rec := post(t, newHandler(t, goodStore(t)), "/radius/accounting", body)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204. Body: %s", rec.Code, rec.Body)
	}
}

func TestAccountingHandlesMissingCounters(t *testing.T) {
	// An Accounting-Start carries no counters at all. It must not fail —
	// a 500 would make the router keep resending it forever.
	body := `{
		"Acct-Status-Type": "Start",
		"User-Name":        "NLAHMED0000@free",
		"Acct-Session-Id":  "8a2f0002",
		"NAS-Identifier":   "R1"
	}`

	rec := post(t, newHandler(t, goodStore(t)), "/radius/accounting", body)
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204. Body: %s", rec.Code, rec.Body)
	}
}

func TestParsingNumbers(t *testing.T) {
	// FreeRADIUS substitutes an empty string when an attribute is absent.
	// That must read as zero, not throw the whole packet away.
	cases := []struct {
		in   string
		want uint32
	}{
		{"0", 0},
		{"", 0},
		{"4294967295", 4294967295},
		{"not a number", 0},
		{"-1", 0},
	}
	for _, tc := range cases {
		if got := u32(tc.in); got != tc.want {
			t.Errorf("u32(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	newHandler(t, goodStore(t)).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}
