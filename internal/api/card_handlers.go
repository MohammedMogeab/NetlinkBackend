package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/cards"
	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// CatalogHandler serves the package list. Public, deliberately.
type CatalogHandler struct {
	svc *catalog.Service
	log *slog.Logger
}

func NewCatalogHandler(svc *catalog.Service, log *slog.Logger) *CatalogHandler {
	return &CatalogHandler{svc: svc, log: log}
}

// Register wires the catalogue routes.
//
// These are readable without a token, and that is load-bearing rather than
// a convenience. A customer standing inside a partner router's walled
// garden has no internet and must be able to see prices before they can
// pay. API.md section 5.1, and the same reason these paths are on the
// allowlist every router has to carry.
func (h *CatalogHandler) Register(mux *http.ServeMux, verifier Verifier) {
	mux.Handle("GET /v1/packages",
		optionalAuth(verifier)(http.HandlerFunc(h.list)))
	mux.Handle("GET /v1/packages/{id}",
		optionalAuth(verifier)(http.HandlerFunc(h.get)))
}

type packageResponse struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Price          money  `json:"price"`
	WholesalePrice *money `json:"wholesalePrice,omitempty"`

	// null means unlimited. API.md section 2.1: zero is not a limit, and
	// sending zero here would be rendered as "no data".
	DataLimitBytes   *int64 `json:"dataLimitBytes"`
	TimeLimitSeconds *int64 `json:"timeLimitSeconds"`
	ValiditySeconds  int64  `json:"validitySeconds"`

	UploadBps   int64 `json:"uploadBps"`
	DownloadBps int64 `json:"downloadBps"`

	IsActive bool   `json:"isActive"`
	Badge    string `json:"badge,omitempty"`
	// No omitempty. Every package has an icon, even one nobody chose for it.
	//
	// With omitempty an empty icon_type column — which is every package on
	// staging — dropped the key from the JSON entirely. The app indexed its
	// icon table with undefined, got undefined back, and drew an icon chip
	// with no glyph in it: a plain orange circle on every row of the packages
	// list, with nothing logged anywhere.
	//
	// The app now defaults too, in toPackage(). Both ends, because either one
	// alone leaves the other free to reintroduce the hole.
	IconType  string `json:"iconType"`
	SortOrder int    `json:"sortOrder"`
}

type money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// iconTypeOr fills in an icon for a package created without one.
//
// Done here rather than with a column default, because the column default
// would only help rows inserted after a migration — and the packages that
// are already live, with no icon, are exactly the ones showing a blank
// circle today. A read-time default fixes the rows that exist.
func iconTypeOr(got, fallback string) string {
	if strings.TrimSpace(got) == "" {
		return fallback
	}
	return got
}

func toPackage(p catalog.Package, locale string) packageResponse {
	out := packageResponse{
		ID:               p.ID.String(),
		Name:             p.NameFor(locale),
		Price:            money{p.Price.Amount, p.Price.Currency},
		DataLimitBytes:   p.DataLimitBytes,
		TimeLimitSeconds: p.TimeLimitSeconds,
		ValiditySeconds:  p.ValiditySeconds,
		UploadBps:        p.UploadBps,
		DownloadBps:      p.DownloadBps,
		IsActive:         p.IsActive,
		Badge:            p.Badge,
		IconType:         iconTypeOr(p.IconType, "basic"),
		SortOrder:        p.SortOrder,
	}
	if p.WholesalePrice != nil {
		out.WholesalePrice = &money{p.WholesalePrice.Amount, p.WholesalePrice.Currency}
	}
	return out
}

func (h *CatalogHandler) list(w http.ResponseWriter, r *http.Request) {
	// Wholesale prices go to suppliers only, and only when the caller has
	// actually proved they are one. A ?role=supplier query parameter is not
	// proof of anything.
	wholesale := RoleOf(r.Context()) == "supplier"

	list, err := h.svc.List(r.Context(), regionOf(r), wholesale)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	locale := localeOf(r)
	out := make([]packageResponse, 0, len(list))
	for _, p := range list {
		out = append(out, toPackage(p, locale))
	}

	OK(w, out)
}

func (h *CatalogHandler) get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, PackageUnavailable, "That package is no longer available.")
		return
	}

	p, err := h.svc.Get(r.Context(), id, RoleOf(r.Context()) == "supplier")
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			Fail(w, r, PackageUnavailable, "That package is no longer available.")
			return
		}
		FailInternal(w, r, h.log, err)
		return
	}

	OK(w, toPackage(p, localeOf(r)))
}

// ─── Cards ───────────────────────────────────────────────────────────────

// CardHandler serves the customer's code and balance. Always authenticated.
type CardHandler struct {
	svc *cards.Service
	log *slog.Logger
}

func NewCardHandler(svc *cards.Service, log *slog.Logger) *CardHandler {
	return &CardHandler{svc: svc, log: log}
}

func (h *CardHandler) Register(mux *http.ServeMux, verifier Verifier) {
	authed := Authenticated(verifier)

	// A card is a customer's. These are the app's screens, so an app token is
	// what reads them — a console token here would be a team account holding
	// internet credit, which is the shape of problem audience.go exists to
	// stop appearing by accident.
	app := func(next http.Handler) http.Handler {
		return authed(RequireAudience(auth.AudienceApp)(next))
	}

	mux.Handle("GET /v1/cards", app(http.HandlerFunc(h.list)))
	mux.Handle("GET /v1/cards/active", app(http.HandlerFunc(h.active)))
	mux.Handle("GET /v1/cards/{id}", app(http.HandlerFunc(h.get)))
	mux.Handle("GET /v1/cards/{id}/usage", app(http.HandlerFunc(h.usage)))

	// Adding a voucher somebody else bought, and replacing a leaked code.
	//
	// POST /v1/cards/claim is a literal where {id} also matches, and Go's
	// ServeMux prefers the more specific pattern — but the two are different
	// methods here anyway, so the trap that bit /v1/packages/quote cannot
	// apply.
	mux.Handle("POST /v1/cards/claim", app(http.HandlerFunc(h.claim)))
	mux.Handle("POST /v1/cards/{id}/rotate-code", app(http.HandlerFunc(h.rotate)))
}

type claimCardRequest struct {
	// LoginID is what the customer typed. It may carry the realm, spaces and
	// the wrong case; code.Normalize deals with all three.
	LoginID string `json:"loginId"`
}

// claim adds a code the customer holds but does not own.
//
// The common case is a supplier's SMS: the card belongs to the supplier who
// sold it until the buyer claims it, which is how a paper voucher behaves. The
// other is the diaspora case from PRD section 3 — somebody abroad buys for
// family in Yemen.
func (h *CardHandler) claim(w http.ResponseWriter, r *http.Request) {
	var body claimCardRequest
	if !decode(w, r, &body) {
		return
	}

	if strings.TrimSpace(body.LoginID) == "" {
		FailWith(w, r, ValidationFailed, "Enter the code from your voucher.",
			map[string]string{"loginId": "is required"})
		return
	}

	userID := UserIDOf(r.Context())

	got, err := h.svc.Claim(r.Context(), audit.Customer(userID), userID, body.LoginID, localeOf(r))
	if err != nil {
		h.failClaim(w, r, err)
		return
	}

	// A struct, not a map literal, and not a bare card.
	//
	// This was `map[string]any{"card": ...}` built by hand, and the app's
	// client declared the endpoint as returning a card. Both were valid on
	// their own side; between them the app read `.loginId` off the envelope,
	// got undefined, and handed it to AsyncStorage.setItem — which refuses
	// anything that is not a string. A claim that succeeded on the server
	// threw on the way back, and the customer saw a failure.
	//
	// Named here so the shape is one declared thing that a test can marshal.
	Created(w, claimResponse{
		Card: toCard(got.Card),

		// Always sent, including zero. The balances are deliberately NOT
		// merged — store.Cards.Claim explains that merging has to kill one of
		// two codes, and the one it kills may be written on paper somebody is
		// holding — so the customer now holds more than one code while the
		// Home screen shows one. This is how the app can say so.
		AlsoHeld: got.OthersHeld,
	})
}

type claimResponse struct {
	Card     cardResponse `json:"card"`
	AlsoHeld int          `json:"alsoHeld"`
}

// rotate replaces a code the customer believes somebody else has.
//
// One code means one session, so a stranger using a leaked code keeps the
// owner off their own card. This is the only recovery, which is why the
// session on the old code is asked to disconnect in the same transaction —
// otherwise the stranger browses on until Session-Timeout, hours away.
func (h *CardHandler) rotate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, BadRequest, "That card id is not valid.")
		return
	}

	userID := UserIDOf(r.Context())

	c, err := h.svc.Rotate(r.Context(), audit.Customer(userID), userID, id, localeOf(r))
	if err != nil {
		h.failClaim(w, r, err)
		return
	}
	OK(w, toCard(c))
}

func (h *CardHandler) failClaim(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, cards.ErrNotFound):
		// Shape failures and unknown codes answer the same, because the two are
		// indistinguishable to somebody who mistyped and the advice is
		// identical: check the code and try again.
		Fail(w, r, CodeInvalid, "We cannot find that code. Please check it and try again.")

	case errors.Is(err, store.ErrAlreadyClaimed):
		Fail(w, r, CodeTaken, "That code is already on another account.")

	case errors.Is(err, store.ErrNotClaimable):
		Fail(w, r, CardExpired, "That code can no longer be used.")

	default:
		FailInternal(w, r, h.log, err)
	}
}

type cardResponse struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Realm    string `json:"realm"`
	LoginID  string `json:"loginId"`

	ReplacesLoginID string `json:"replacesLoginId,omitempty"`

	PackageID   string `json:"packageId,omitempty"`
	PackageName string `json:"packageName,omitempty"`

	Status string `json:"status"`

	// null unless expired, and null while unused. API.md section 1.2 calls
	// these out as fields where null is meaningful rather than absent.
	ExpireReason *string `json:"expireReason"`
	ActivatedAt  *string `json:"activatedAt"`
	ExpiresAt    *string `json:"expiresAt"`

	// No omitempty, and that is the same lesson as iconType above: a false
	// that disappears from the JSON is read by the app as undefined, and the
	// list of codes would stop labelling which one is a gift with nothing
	// logged anywhere.
	ForSomeoneElse bool `json:"forSomeoneElse"`

	CreatedAt string `json:"createdAt"`
}

type usageResponse struct {
	CardID string `json:"cardId"`

	DataLimitBytes     *int64 `json:"dataLimitBytes"`
	DataUsedBytes      int64  `json:"dataUsedBytes"`
	DataRemainingBytes *int64 `json:"dataRemainingBytes"`

	TimeLimitSeconds     *int64 `json:"timeLimitSeconds"`
	TimeUsedSeconds      int64  `json:"timeUsedSeconds"`
	TimeRemainingSeconds *int64 `json:"timeRemainingSeconds"`

	ValiditySeconds          int64  `json:"validitySeconds"`
	ValidityRemainingSeconds *int64 `json:"validityRemainingSeconds"`

	SyncedAt string `json:"syncedAt"`
}

// activeResponse is API.md section 7.2. Both fields are null for a customer
// who has never bought — an empty state the app renders as an invitation,
// not an error.
type activeResponse struct {
	Card  *cardResponse  `json:"card"`
	Usage *usageResponse `json:"usage"`
}

func toCard(c cards.Card) cardResponse {
	out := cardResponse{
		ID:              c.ID.String(),
		Username:        c.Username,
		Realm:           c.Realm,
		LoginID:         c.LoginID,
		ReplacesLoginID: c.ReplacesLoginID,
		PackageName:     c.PackageName,
		Status:          string(c.Status),
		ForSomeoneElse:  c.ForSomeoneElse,
		CreatedAt:       rfc3339(c.CreatedAt),
	}

	if c.PackageID != nil {
		out.PackageID = c.PackageID.String()
	}
	if c.ExpireReason != nil {
		s := string(*c.ExpireReason)
		out.ExpireReason = &s
	}
	if c.ActivatedAt != nil {
		s := rfc3339(*c.ActivatedAt)
		out.ActivatedAt = &s
	}
	if c.ExpiresAt != nil {
		s := rfc3339(*c.ExpiresAt)
		out.ExpiresAt = &s
	}
	return out
}

func toUsage(u cards.Usage) usageResponse {
	return usageResponse{
		CardID:                   u.CardID.String(),
		DataLimitBytes:           u.DataLimitBytes,
		DataUsedBytes:            u.DataUsedBytes,
		DataRemainingBytes:       u.DataRemainingBytes,
		TimeLimitSeconds:         u.TimeLimitSeconds,
		TimeUsedSeconds:          u.TimeUsedSeconds,
		TimeRemainingSeconds:     u.TimeRemainingSeconds,
		ValiditySeconds:          u.ValiditySeconds,
		ValidityRemainingSeconds: u.ValidityRemainingSeconds,
		SyncedAt:                 rfc3339(u.SyncedAt),
	}
}

func (h *CardHandler) active(w http.ResponseWriter, r *http.Request) {
	card, usage, err := h.svc.Active(r.Context(), UserIDOf(r.Context()), localeOf(r))
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := activeResponse{}
	if card != nil {
		c := toCard(*card)
		out.Card = &c
	}
	if usage != nil {
		u := toUsage(*usage)
		out.Usage = &u
	}

	OK(w, out)
}

func (h *CardHandler) get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, CardNotFound, "That code was not found.")
		return
	}

	card, err := h.svc.Get(r.Context(), UserIDOf(r.Context()), id, localeOf(r))
	if err != nil {
		h.failCard(w, r, err)
		return
	}

	OK(w, toCard(card))
}

func (h *CardHandler) usage(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, CardNotFound, "That code was not found.")
		return
	}

	u, err := h.svc.UsageFor(r.Context(), UserIDOf(r.Context()), id)
	if err != nil {
		h.failCard(w, r, err)
		return
	}

	OK(w, toUsage(u))
}

func (h *CardHandler) list(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	list, next, err := h.svc.List(r.Context(), UserIDOf(r.Context()),
		r.URL.Query().Get("status"), limit, r.URL.Query().Get("cursor"),
		localeOf(r))
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	items := make([]cardResponse, 0, len(list))
	for _, c := range list {
		items = append(items, toCard(c))
	}

	OK(w, page[cardResponse]{Items: items, NextCursor: next})
}

// page is the list shape from API.md section 1.5. The absence of
// nextCursor means the end of the collection.
type page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

func (h *CardHandler) failCard(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, cards.ErrNotFound) {
		Fail(w, r, CardNotFound, "That code was not found.")
		return
	}
	FailInternal(w, r, h.log, err)
}

// ─── Shared ──────────────────────────────────────────────────────────────

// optionalAuth reads a token when one is present and ignores it when it is
// not.
//
// Used on the public catalogue, where an anonymous caller must still get a
// price list. Without it a supplier browsing the catalogue would see retail
// prices, because their token would never be looked at.
func optionalAuth(v Verifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := bearer(r)
			if raw == "" {
				next.ServeHTTP(w, r)
				return
			}

			userID, role, audience, deviceID, err := v.Verify(raw)
			if err != nil {
				// A bad token on a public route is not an error. The
				// customer is inside a walled garden with a stale token and
				// still needs to see prices before they can pay.
				next.ServeHTTP(w, r)
				return
			}

			// No audience check here, and that is deliberate. These routes
			// are public; the token only decides whether wholesale prices are
			// shown, and that turns on the role being "supplier", which no
			// console or operator account is. Refusing a wrong-audience token
			// outright would turn a readable page into a 403 for no gain.
			next.ServeHTTP(w, r.WithContext(
				withUser(r.Context(), userID, role, audience, deviceID)))
		})
	}
}

// localeOf picks the language for names and messages.
//
// Arabic is the default, not English. It is the primary language of the
// market, so an unrecognised or missing header falls back to Arabic.
func localeOf(r *http.Request) string {
	h := r.Header.Get("Accept-Language")
	if len(h) >= 2 && (h[:2] == "en" || h[:2] == "EN") {
		return "en"
	}
	return "ar"
}

func regionOf(r *http.Request) string {
	return r.Header.Get("X-NetLink-Region")
}
