package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The operator's own screens, and the public form that asks to become one.
//
// ─── Why this is not part of the admin API ───────────────────────────────
//
// Because /v1/admin/routers returns the generated .rsc in its response body,
// with the RADIUS shared secret and the tunnel preshared key in the clear. Any
// scheme where an operator holds a weaker version of a staff token is one
// mistake away from handing that over, along with every other operator's name,
// rate and statements.
//
// So an operator's token reaches exactly one prefix, every query under it is
// filtered by store.Scope, and the public vhost proxies only these paths.
//
// ─── The one rule ────────────────────────────────────────────────────────
//
// No handler in this file reads an operator id from the request. Not from the
// path, not from the query, not from the body. It comes from the token through
// scope() and nowhere else, which is why store.Scope has no exported
// constructor — see the note at the top of internal/store/portal.go.

type OperatorHandler struct {
	portal *store.Portal
	admin  *store.Admin
	log    *slog.Logger
}

func NewOperatorHandler(p *store.Portal, a *store.Admin, log *slog.Logger) *OperatorHandler {
	return &OperatorHandler{portal: p, admin: a, log: log}
}

// Register attaches the operator routes and the public application form.
func (h *OperatorHandler) Register(mux *http.ServeMux, verifier Verifier,
	idem IdempotencyStore, m *metrics.Registry) {

	authed := Authenticated(verifier)

	write := func(next http.Handler) http.Handler {
		if idem == nil {
			return next
		}
		return Idempotent(idem, m, h.log)(next)
	}

	// Only 'operator'. Deliberately not "operator or admin": an admin reading
	// an operator's screen would have to resolve a scope from their own user
	// id, which would fail, and the obvious fix for that failure is a query
	// parameter saying which operator — the exact thing this design exists to
	// make impossible. Staff read the same data through /v1/admin/statements.
	//
	// The audience check is the same guard the admin routes carry, for the
	// same reason: an operator token minted at some other client must not
	// reach the money screens. Today the portal is the only thing that asks
	// for this audience, which is exactly the point.
	op := func(next http.Handler) http.Handler {
		return authed(RequireAudience(auth.AudienceOperator)(
			RequireAnyRole("operator")(next)))
	}

	mux.Handle("GET /v1/operator/overview", op(http.HandlerFunc(h.overview)))
	mux.Handle("GET /v1/operator/usage", op(http.HandlerFunc(h.usage)))
	mux.Handle("GET /v1/operator/statements", op(http.HandlerFunc(h.statements)))
	mux.Handle("GET /v1/operator/statements/{id}", op(http.HandlerFunc(h.statement)))
	mux.Handle("PUT /v1/operator/statements/{id}/claim",
		op(write(http.HandlerFunc(h.claim))))
	mux.Handle("GET /v1/operator/routers", op(http.HandlerFunc(h.routers)))
	mux.Handle("GET /v1/operator/account", op(http.HandlerFunc(h.account)))

	// ─── The public form ─────────────────────────────────────────────────
	//
	// No token. Rate limiting is nginx's limit_req on this one location rather
	// than anything here: nginx sees the real client address and this process,
	// behind a proxy, does not. A limiter in Go keyed on a header the client
	// controls is a limiter that counts whatever the attacker says.
	//
	// There is no GET. Reading an application back by id would be a way to
	// fetch a stranger's phone number and the name of their business from a
	// uuid, and the applicant has no use for it — they were told on screen.
	mux.Handle("POST /v1/public/operator-applications",
		http.HandlerFunc(h.apply))
}

// scope resolves which operator this token speaks for.
//
// A valid token whose user is nobody's contact gets 403 and a sentence that
// says what to do, because this happens for real: somebody is given the
// operator role and the link to an operator is forgotten, and without this the
// screen would be an empty dashboard that looks like a broken deploy.
func (h *OperatorHandler) scope(w http.ResponseWriter, r *http.Request) (store.Scope, bool) {
	s, err := h.portal.ScopeFor(r.Context(), UserIDOf(r.Context()))
	if errors.Is(err, store.ErrNotAnOperator) {
		Fail(w, r, Forbidden,
			"This account is not linked to a network yet. Please contact NetLink.")
		return store.Scope{}, false
	}
	if err != nil {
		FailInternal(w, r, h.log, err)
		return store.Scope{}, false
	}
	return s, true
}

// ─── Shapes ──────────────────────────────────────────────────────────────

type moneyJSON struct {
	Minor    int64  `json:"minor"`
	Currency string `json:"currency"`
}

type summaryJSON struct {
	OperatorName string `json:"operatorName"`

	Unpaid           moneyJSON `json:"unpaid"`
	UnpaidStatements int       `json:"unpaidStatements"`
	AwaitingClaim    int       `json:"awaitingClaim"`

	MonthStart string `json:"monthStart"`
	MonthBytes int64  `json:"monthBytes"`

	// MonthEstimate is null when no rate covers today. A zero would read as
	// "you earned nothing this month", which is a different and alarming
	// sentence from "we have not agreed a price yet".
	MonthEstimate   *moneyJSON `json:"monthEstimate"`
	MonthMinorPerGB *int64     `json:"monthMinorPerGb"`

	YesterdayBytes int64 `json:"yesterdayBytes"`
	UnbilledBytes  int64 `json:"unbilledBytes"`

	SessionsLive int `json:"sessionsLive"`
	RoutersLive  int `json:"routersLive"`
	RoutersTotal int `json:"routersTotal"`
	Sites        int `json:"sites"`
}

func toSummary(s store.Summary) summaryJSON {
	out := summaryJSON{
		OperatorName:     s.OperatorName,
		Unpaid:           moneyJSON{s.UnpaidMinor, s.Currency},
		UnpaidStatements: s.UnpaidStatements,
		AwaitingClaim:    s.AwaitingClaim,
		MonthStart:       s.MonthStart.Format("2006-01-02"),
		MonthBytes:       s.MonthBytes,
		YesterdayBytes:   s.YesterdayBytes,
		UnbilledBytes:    s.UnbilledBytes,
		SessionsLive:     s.SessionsLive,
		RoutersLive:      s.RoutersLive,
		RoutersTotal:     s.RoutersTotal,
		Sites:            s.Sites,
	}
	if s.RateKnown {
		out.MonthEstimate = &moneyJSON{s.MonthEstimateMinor, s.Currency}
		rate := s.MonthMinorPerGB
		out.MonthMinorPerGB = &rate
	}
	return out
}

type dayJSON struct {
	Day      string `json:"day"`
	InBytes  int64  `json:"inBytes"`
	OutBytes int64  `json:"outBytes"`
	Seconds  int64  `json:"seconds"`
	Cards    int    `json:"cards"`
}

func toDays(in []store.DayUsage) []dayJSON {
	out := make([]dayJSON, 0, len(in))
	for _, d := range in {
		out = append(out, dayJSON{
			Day:      d.Day.Format("2006-01-02"),
			InBytes:  d.InBytes,
			OutBytes: d.OutBytes,
			Seconds:  d.Seconds,
			Cards:    d.Cards,
		})
	}
	return out
}

type routerUsageJSON struct {
	RouterID string `json:"routerId"`
	Name     string `json:"name"`
	Site     string `json:"site"`
	City     string `json:"city"`
	InBytes  int64  `json:"inBytes"`
	OutBytes int64  `json:"outBytes"`
	Cards    int    `json:"cards"`
}

func toRouterUsage(in []store.RouterUsage) []routerUsageJSON {
	out := make([]routerUsageJSON, 0, len(in))
	for _, r := range in {
		out = append(out, routerUsageJSON{
			RouterID: r.RouterID.String(),
			Name:     r.RouterName,
			Site:     r.SiteName,
			City:     r.City,
			InBytes:  r.InBytes,
			OutBytes: r.OutBytes,
			Cards:    r.Cards,
		})
	}
	return out
}

type hourJSON struct {
	Hour  int   `json:"hour"`
	Bytes int64 `json:"bytes"`
}

func toHours(in []store.HourBucket) []hourJSON {
	out := make([]hourJSON, 0, len(in))
	for _, h := range in {
		out = append(out, hourJSON{h.Hour, h.Bytes})
	}
	return out
}

// ─── The home screen ─────────────────────────────────────────────────────

// overview is the whole dashboard in one request.
//
// One call rather than four, because four means four spinners that finish in a
// different order and a page that moves under the reader for a second. The
// window is fixed at 30 days here; the usage screen is where a range is chosen.
func (h *OperatorHandler) overview(w http.ResponseWriter, r *http.Request) {
	s, ok := h.scope(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	now := time.Now()
	from := now.AddDate(0, 0, -30)

	sum, err := h.portal.Summary(ctx, s, now)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	days, err := h.portal.DailyUsage(ctx, s, from, now)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	byRouter, err := h.portal.UsageByRouter(ctx, s, from, now)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	hours, err := h.portal.HourlyProfile(ctx, s, from, now)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	statements, err := h.portal.Statements(ctx, s)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	if len(statements) > 6 {
		statements = statements[:6]
	}

	OK(w, map[string]any{
		"summary":    toSummary(sum),
		"days":       toDays(days),
		"routers":    toRouterUsage(byRouter),
		"hours":      toHours(hours),
		"statements": toStatementList(statements),
		"window": map[string]string{
			"from": from.Format(time.RFC3339),
			"to":   now.Format(time.RFC3339),
		},
	})
}

// usage is the same three series over a range the operator chose.
func (h *OperatorHandler) usage(w http.ResponseWriter, r *http.Request) {
	s, ok := h.scope(w, r)
	if !ok {
		return
	}

	now := time.Now()
	from, to := now.AddDate(0, 0, -30), now

	if v := r.URL.Query().Get("from"); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			Fail(w, r, ValidationFailed, "The start date must look like 2026-10-01.")
			return
		}
		from = t
	}
	if v := r.URL.Query().Get("to"); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			Fail(w, r, ValidationFailed, "The end date must look like 2026-10-31.")
			return
		}
		// The end date is inclusive on screen and exclusive in the query. An
		// operator asking for the 31st means the whole of the 31st, and a
		// half-open range ending at its midnight silently drops the last day.
		to = t.AddDate(0, 0, 1)
	}

	ctx := r.Context()
	days, err := h.portal.DailyUsage(ctx, s, from, to)
	if err != nil {
		h.failPortal(w, r, err)
		return
	}
	byRouter, err := h.portal.UsageByRouter(ctx, s, from, to)
	if err != nil {
		h.failPortal(w, r, err)
		return
	}
	hours, err := h.portal.HourlyProfile(ctx, s, from, to)
	if err != nil {
		h.failPortal(w, r, err)
		return
	}

	OK(w, map[string]any{
		"days":    toDays(days),
		"routers": toRouterUsage(byRouter),
		"hours":   toHours(hours),
		"window": map[string]string{
			"from": from.Format("2006-01-02"),
			"to":   to.AddDate(0, 0, -1).Format("2006-01-02"),
		},
	})
}

// ─── Statements ──────────────────────────────────────────────────────────

type statementJSON struct {
	ID     string `json:"id"`
	Period struct {
		Start string `json:"start"`
		End   string `json:"end"`
		Label string `json:"label"`
	} `json:"period"`

	TotalBytes int64     `json:"totalBytes"`
	Amount     moneyJSON `json:"amount"`

	// UnbilledBytes is traffic at this operator's routers in the period that
	// matched no card. It is NOT in the amount. Sent so the screen can show the
	// operator why their own counter reads higher than ours — see migration
	// 0013 and the panel copy in the portal.
	UnbilledBytes int64 `json:"unbilledBytes"`

	Status   string  `json:"status"`
	IssuedAt string  `json:"issuedAt"`
	PaidAt   *string `json:"paidAt"`
	Note     string  `json:"note,omitempty"`

	Claim *claimJSON `json:"claim"`

	Lines []lineJSON `json:"lines,omitempty"`
}

type claimJSON struct {
	Bytes      int64     `json:"bytes"`
	Amount     moneyJSON `json:"amount"`
	RecordedAt string    `json:"recordedAt"`
	Note       string    `json:"note,omitempty"`

	// The differences, computed on the server with the same functions the
	// alerting uses. Computing them again in TypeScript is how a screen and an
	// alert come to disagree about whether a month is a problem.
	ByteDrift    int64   `json:"byteDrift"`
	DriftPercent float64 `json:"driftPercent"`
	AmountDrift  int64   `json:"amountDrift"`
}

type lineJSON struct {
	Day        string `json:"day"`
	RouterID   string `json:"routerId"`
	RouterName string `json:"routerName"`
	InBytes    int64  `json:"inBytes"`
	OutBytes   int64  `json:"outBytes"`
	MinorPerGB int64  `json:"minorPerGb"`
	Amount     int64  `json:"amountMinor"`
}

func toPortalStatement(s store.Statement, withLines bool) statementJSON {
	var out statementJSON
	out.ID = s.ID.String()
	out.Period.Start = s.PeriodStart.Format("2006-01-02")
	out.Period.End = s.PeriodEnd.Format("2006-01-02")
	out.Period.Label = s.PeriodStart.Format("2006-01")
	out.TotalBytes = s.TotalBytes
	out.Amount = moneyJSON{s.AmountMinor, s.Currency}
	out.UnbilledBytes = s.UnattributedBytes
	out.Status = s.Status
	out.IssuedAt = s.IssuedAt.Format(time.RFC3339)
	out.Note = s.Note

	if s.PaidAt != nil {
		p := s.PaidAt.Format(time.RFC3339)
		out.PaidAt = &p
	}

	if s.ClaimedBytes != nil && s.ClaimedAmountMinor != nil {
		c := claimJSON{
			Bytes:  *s.ClaimedBytes,
			Amount: moneyJSON{*s.ClaimedAmountMinor, s.Currency},
			Note:   s.ClaimNote,
		}
		if s.ClaimRecordedAt != nil {
			c.RecordedAt = s.ClaimRecordedAt.Format(time.RFC3339)
		}
		c.ByteDrift, _ = s.ByteDrift()
		c.DriftPercent, _ = s.DriftPercent()
		c.AmountDrift, _ = s.AmountDrift()
		out.Claim = &c
	}

	if withLines {
		out.Lines = make([]lineJSON, 0, len(s.Lines))
		for _, l := range s.Lines {
			out.Lines = append(out.Lines, lineJSON{
				Day:        l.Day.Format("2006-01-02"),
				RouterID:   l.RouterID.String(),
				RouterName: l.RouterName,
				InBytes:    l.InBytes,
				OutBytes:   l.OutBytes,
				MinorPerGB: l.MinorPerGB,
				Amount:     l.AmountMinor,
			})
		}
	}
	return out
}

func toStatementList(in []store.Statement) []statementJSON {
	out := make([]statementJSON, 0, len(in))
	for _, s := range in {
		out = append(out, toPortalStatement(s, false))
	}
	return out
}

func (h *OperatorHandler) statements(w http.ResponseWriter, r *http.Request) {
	s, ok := h.scope(w, r)
	if !ok {
		return
	}
	list, err := h.portal.Statements(r.Context(), s)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	OK(w, map[string]any{"statements": toStatementList(list)})
}

func (h *OperatorHandler) statement(w http.ResponseWriter, r *http.Request) {
	s, ok := h.scope(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We cannot find that statement.")
		return
	}
	got, err := h.portal.Statement(r.Context(), s, id)
	if err != nil {
		h.failPortal(w, r, err)
		return
	}
	OK(w, toPortalStatement(got, true))
}

type operatorClaimRequest struct {
	// Bytes and AmountMinor are the operator's own figures. Bytes, not
	// gigabytes: the conversion is 10^9 and doing it in two places is how one
	// of them becomes 2^30.
	Bytes       int64  `json:"bytes"`
	AmountMinor int64  `json:"amountMinor"`
	Note        string `json:"note"`

	// Agree is the "this is correct" button. It submits our own numbers as the
	// claim and leaves the status alone, so agreement is recorded and dated
	// rather than inferred from silence.
	Agree bool `json:"agree"`
}

// claim records what the operator says, and whether they are disputing.
//
// There is no threshold deciding which. Migration 0016 says so in its own
// words: how far apart is too far is a judgement that will change, and a number
// compiled into this handler is one nobody can tune. The operator presses one
// of two buttons and that is the record.
func (h *OperatorHandler) claim(w http.ResponseWriter, r *http.Request) {
	s, ok := h.scope(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We cannot find that statement.")
		return
	}

	var req operatorClaimRequest
	if !jsonBody(w, r, &req) {
		return
	}

	// Read it first, both to prove it is theirs and to have our numbers to
	// agree with.
	current, err := h.portal.Statement(r.Context(), s, id)
	if err != nil {
		h.failPortal(w, r, err)
		return
	}

	bytes, amount := req.Bytes, req.AmountMinor
	if req.Agree {
		bytes, amount = current.TotalBytes, current.AmountMinor
	}

	switch {
	case bytes < 0 || amount < 0:
		Fail(w, r, ValidationFailed, "A figure cannot be negative.")
		return
	case !req.Agree && len(req.Note) == 0:
		// Required only on a disagreement. A dispute with no sentence is a
		// phone call somebody has to make to find out what it is about.
		Fail(w, r, ValidationFailed,
			"Please tell us what is different, so we can check it.")
		return
	case len(req.Note) > 2000:
		Fail(w, r, ValidationFailed, "That note is too long.")
		return
	}

	actor := audit.Operator(UserIDOf(r.Context()))
	actor.Reason = r.Header.Get("X-Reason")
	if actor.Reason == "" {
		if req.Agree {
			actor.Reason = "operator confirmed the statement"
		} else {
			actor.Reason = "operator disputed the statement"
		}
	}

	got, err := h.portal.Claim(r.Context(), s, actor, id, bytes, amount,
		req.Note, !req.Agree)
	if err != nil {
		h.failPortal(w, r, err)
		return
	}
	OK(w, toPortalStatement(got, false))
}

// ─── Equipment and account ───────────────────────────────────────────────

func (h *OperatorHandler) routers(w http.ResponseWriter, r *http.Request) {
	s, ok := h.scope(w, r)
	if !ok {
		return
	}
	list, err := h.portal.Routers(r.Context(), s, time.Now())
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := make([]map[string]any, 0, len(list))
	for _, rt := range list {
		row := map[string]any{
			"id":          rt.ID.String(),
			"name":        rt.Name,
			"site":        rt.SiteName,
			"city":        rt.City,
			"status":      rt.Status,
			"model":       rt.Model,
			"version":     rt.Version,
			"last24Bytes": rt.Last24Bytes,
			"sessionsNow": rt.SessionsNow,
		}
		if rt.LastSeenAt != nil {
			row["lastSeenAt"] = rt.LastSeenAt.Format(time.RFC3339)
		}
		out = append(out, row)
	}
	OK(w, map[string]any{"routers": out})
}

func (h *OperatorHandler) account(w http.ResponseWriter, r *http.Request) {
	s, ok := h.scope(w, r)
	if !ok {
		return
	}
	acc, err := h.portal.Account(r.Context(), s)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	rates := make([]map[string]any, 0, len(acc.Rates))
	for _, rt := range acc.Rates {
		rates = append(rates, map[string]any{
			"minorPerGb":    rt.MinorPerGB,
			"currency":      rt.Currency,
			"effectiveFrom": rt.EffectiveFrom.Format("2006-01-02"),
			"note":          rt.Note,
		})
	}

	sites := make([]map[string]any, 0, len(acc.Sites))
	for _, st := range acc.Sites {
		sites = append(sites, map[string]any{
			"id":      st.ID.String(),
			"name":    st.Name,
			"city":    st.City,
			"status":  st.Status,
			"routers": st.Routers,
		})
	}

	out := map[string]any{
		"operatorId":   acc.OperatorID.String(),
		"legalName":    acc.LegalName,
		"status":       acc.Status,
		"createdAt":    acc.CreatedAt.Format(time.RFC3339),
		"contactName":  acc.ContactName,
		"contactPhone": acc.ContactPhone,
		"rates":        rates,
		"sites":        sites,
		"bytesPerGb":   billing.BytesPerGB,
	}
	if acc.OnboardedAt != nil {
		out["onboardedAt"] = acc.OnboardedAt.Format(time.RFC3339)
	}
	OK(w, out)
}

// ─── The public application form ─────────────────────────────────────────

type applyRequest struct {
	LegalName   string `json:"legalName"`
	ContactName string `json:"contactName"`
	Phone       string `json:"phone"`
	Email       string `json:"email"`
	City        string `json:"city"`
	District    string `json:"district"`
	Shops       int    `json:"shops"`
	Routers     int    `json:"routers"`
	Upstream    string `json:"upstream"`
	Note        string `json:"note"`
	Locale      string `json:"locale"`
}

// apply takes a request to join from netlinks.dev.
//
// It creates nothing but a row in a queue. No operator, no login, no role —
// see migration 0020. The answer carries no id, because there is nothing the
// applicant can do with one and an endpoint that reads an application back
// would be a way to turn a uuid into a stranger's phone number.
func (h *OperatorHandler) apply(w http.ResponseWriter, r *http.Request) {
	var req applyRequest
	if !jsonBody(w, r, &req) {
		return
	}

	_, err := h.admin.Apply(r.Context(), store.Application{
		LegalName:   req.LegalName,
		ContactName: req.ContactName,
		Phone:       req.Phone,
		Email:       req.Email,
		City:        req.City,
		District:    req.District,
		Shops:       req.Shops,
		Routers:     req.Routers,
		Upstream:    req.Upstream,
		Note:        req.Note,
		Locale:      req.Locale,
	})

	switch {
	case errors.Is(err, store.ErrApplicationPending):
		// 200, not an error. From the applicant's side nothing is wrong: we
		// have their request. An error here is what makes somebody submit again
		// from a different number and become two rows.
		OK(w, map[string]any{
			"received": true,
			"repeat":   true,
		})
		return
	case errors.Is(err, store.ErrInvalid):
		Fail(w, r, ValidationFailed, err.Error())
		return
	case err != nil:
		FailInternal(w, r, h.log, err)
		return
	}

	h.log.Info("operator application received",
		slog.String("city", req.City),
		slog.Int("shops", req.Shops),
		slog.Int("routers", req.Routers))

	Created(w, map[string]any{"received": true})
}

// failPortal maps store errors for the operator's own screens.
//
// ErrNoStatement becomes 404 whether the statement does not exist or belongs to
// somebody else — store.Portal.Statement returns the same error for both, on
// purpose. A 403 would confirm the id is real, and an id that is real is a
// thing worth guessing at.
func (h *OperatorHandler) failPortal(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNoStatement):
		Fail(w, r, NotFound, "We cannot find that statement.")
	case errors.Is(err, store.ErrRangeTooWide):
		Fail(w, r, ValidationFailed, "Please choose a shorter period, at most 92 days.")
	case errors.Is(err, store.ErrInvalid):
		Fail(w, r, ValidationFailed, err.Error())
	case errors.Is(err, store.ErrNotAnOperator):
		Fail(w, r, Forbidden,
			"This account is not linked to a network yet. Please contact NetLink.")
	default:
		FailInternal(w, r, h.log, err)
	}
}
