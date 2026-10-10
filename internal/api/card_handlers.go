package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/cards"
	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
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

	IsActive  bool   `json:"isActive"`
	Badge     string `json:"badge,omitempty"`
	IconType  string `json:"iconType,omitempty"`
	SortOrder int    `json:"sortOrder"`
}

type money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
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
		IconType:         p.IconType,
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
	card, usage, err := h.svc.Active(r.Context(), UserIDOf(r.Context()))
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

	card, err := h.svc.Get(r.Context(), UserIDOf(r.Context()), id)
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
		r.URL.Query().Get("status"), limit, r.URL.Query().Get("cursor"))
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
