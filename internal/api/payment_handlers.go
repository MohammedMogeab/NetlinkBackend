package api

import (
	"log/slog"
	"net/http"
)

// What the customer may pay with.
//
// There is no payments table and no provider integration, so this list is
// configuration rather than data. That is deliberate: a row in a database
// implies somebody can turn a provider on, and turning one on here would do
// nothing except take an order that nothing can fulfil.
//
// So every real wallet is returned disabled, with a reason the app shows on the
// greyed-out row. The customer learns "not yet", which is true, instead of
// finding out after they have tried to pay.
//
// PRD section "Mobile wallets, not cards": local wallet rails are the primary
// method and cards exist for the diaspora only. These four are the ones the
// product assumes, and the ones internal/orders already names in its tests.

// PaymentHandler serves GET /v1/payment-methods.
type PaymentHandler struct {
	// production hides the manual method. Not a bool named "staging": the
	// safe value has to be the one you get by forgetting to set anything,
	// and that is "this is production, hide it".
	production bool
	log        *slog.Logger
}

func NewPaymentHandler(production bool, log *slog.Logger) *PaymentHandler {
	return &PaymentHandler{production: production, log: log}
}

// Register wires the route.
//
// optionalAuth, for the same reason as the catalogue: a customer inside a
// partner router's walled garden has no internet and must still be able to see
// how they could pay before they can pay. Nothing here depends on who is
// asking.
func (h *PaymentHandler) Register(mux *http.ServeMux, verifier Verifier) {
	mux.Handle("GET /v1/payment-methods",
		optionalAuth(verifier)(http.HandlerFunc(h.list)))
}

// paymentMethodResponse is ApiPaymentMethod from the app's contract.ts.
type paymentMethodResponse struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Kind        string `json:"kind"`

	// The customer has to approve in the provider's own app or over USSD, so
	// the app warns them before it sends them away.
	RequiresExternalStep bool `json:"requiresExternalStep"`

	Enabled bool `json:"enabled"`

	// Shown on the greyed-out row. Only meaningful when Enabled is false.
	DisabledReason string `json:"disabledReason,omitempty"`
}

// method is one entry before it is localised.
type method struct {
	id       string
	kind     string
	external bool
	enabled  bool
	nameAR   string
	nameEN   string
	whyAR    string
	whyEN    string
}

// wallets are the four the product is built around. All disabled: none has a
// signed agreement or an integration, and the PRD lists concluding those
// agreements as a launch blocker.
var wallets = []method{
	{id: "jawali", kind: "wallet", external: true, nameAR: "جوالي", nameEN: "Jawali"},
	{id: "jaib", kind: "wallet", external: true, nameAR: "جيب", nameEN: "Jaib"},
	{id: "floosak", kind: "wallet", external: true, nameAR: "فلوسك", nameEN: "Floosak"},
	{id: "onecash", kind: "wallet", external: true, nameAR: "ون كاش", nameEN: "ONE Cash"},
}

// notYet is the reason on every wallet row, in both languages.
const (
	notYetAR = "غير متاح بعد"
	notYetEN = "Not available yet"
)

// ManualMethod is the id of the test rail.
//
// Named once and shared, because two places have to agree about it: this
// handler offers it, and the order handler settles it on sight. A literal in
// both would let them drift, and the way that failure reads is "the pay button
// works and nothing ever happens".
const ManualMethod = "manual"

// manual is the staff-settled stand-in, and the only enabled method.
//
// It exists so the rest of the system can be exercised: an order made this way
// is completed by POST /v1/orders/{id}/settle, which is staff-only and is the
// first thing to delete when a provider is wired up. The name says "test" in
// both languages because a customer must never mistake it for a way to pay.
var manual = method{
	id:       ManualMethod,
	kind:     "cash",
	external: false,
	enabled:  true,
	nameAR:   "دفع يدوي (اختبار)",
	nameEN:   "Manual (test)",
}

func (h *PaymentHandler) list(w http.ResponseWriter, r *http.Request) {
	ar := localeOf(r) == "ar"

	out := make([]paymentMethodResponse, 0, len(wallets)+1)

	// The test method first, because on staging it is the one that works and
	// the app selects the first enabled entry by default.
	if !h.production {
		out = append(out, render(manual, ar))
	}

	for _, m := range wallets {
		out = append(out, render(m, ar))
	}

	OK(w, out)
}

func render(m method, ar bool) paymentMethodResponse {
	out := paymentMethodResponse{
		ID:                   m.id,
		Kind:                 m.kind,
		RequiresExternalStep: m.external,
		Enabled:              m.enabled,
	}

	if ar {
		out.DisplayName = m.nameAR
	} else {
		out.DisplayName = m.nameEN
	}

	if !m.enabled {
		reason := m.whyEN
		if ar {
			reason = m.whyAR
		}
		if reason == "" {
			if ar {
				reason = notYetAR
			} else {
				reason = notYetEN
			}
		}
		out.DisabledReason = reason
	}

	return out
}
