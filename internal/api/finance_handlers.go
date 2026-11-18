package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// What the company earned, what it paid, and the difference.
//
// ─── Why one endpoint and not four ───────────────────────────────────────
//
// The screen is one question — "how did this month go" — and the four tables
// on it are four ways of adding up the same rows. Four endpoints would scan
// usage_events four times for one page load, on the fastest-growing table in
// the system, and would let the totals disagree with each other by being
// fetched moments apart.
//
// ─── Why it is a month and not an arbitrary range ────────────────────────
//
// Because every number it sits beside is monthly: operator statements are
// issued per civil month, rates change on day boundaries, and the question
// anybody actually asks is "did we make money in October". A free date range
// would produce figures that look comparable to a statement and are not.

type financeMoney struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type financeSummaryResponse struct {
	Month string `json:"month"`

	Revenue financeMoney `json:"revenue"`
	Cost    financeMoney `json:"cost"`
	Margin  financeMoney `json:"margin"`

	// MarginBps is the margin as a share of revenue, in basis points.
	//
	// Basis points rather than a float for the same reason every amount here
	// is minor units: a percentage that renders as 30.700000000000003 in one
	// browser and 30.7 in another is a number somebody will eventually ask
	// about. Null when there was no revenue — a margin of "minus infinity
	// percent" is not a fact about the business.
	MarginBps *int64 `json:"marginBps"`

	// BlendedCostPerGb is what a gigabyte actually cost across every
	// operator. The number a package price has to beat, and the one no
	// individual rate tells you.
	BlendedCostPerGb financeMoney `json:"blendedCostPerGb"`

	Bytes       int64 `json:"bytes"`
	Orders      int   `json:"orders"`
	Buyers      int   `json:"buyers"`
	ActiveCards int   `json:"activeCards"`

	// UnbilledBytes is traffic that matched no card. Migration 0013 says its
	// table "should be empty"; a number here is money served and never
	// charged, and it belongs on the screen that is about money.
	UnbilledBytes int64 `json:"unbilledBytes"`

	// RatelessOperators served traffic with no agreed rate covering it. Their
	// cost is NOT in the total above, because there is no honest number to put
	// there — so the screen must say the total is short rather than imply it
	// is complete.
	RatelessOperators int `json:"ratelessOperators"`
}

type financeDayResponse struct {
	Day     string       `json:"day"`
	Revenue financeMoney `json:"revenue"`
	Cost    financeMoney `json:"cost"`
	Bytes   int64        `json:"bytes"`
}

type financeOperatorResponse struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`

	Cost financeMoney `json:"cost"`

	// ShareBps is this operator's share of the month's total cost. What it is
	// for: seeing that one expensive operator is 60% of the bill.
	ShareBps int64 `json:"shareBps"`

	Customers int `json:"customers"`

	// RatePerGb is the rate in force on the last day of the period, not today.
	// Null when none was ever agreed.
	RatePerGb *financeMoney `json:"ratePerGb"`

	// Rateless means some of this operator's traffic could not be priced, so
	// Cost is short and the month cannot be invoiced until a rate covers it.
	Rateless bool `json:"rateless"`
}

type financePackageResponse struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Price financeMoney `json:"price"`

	Sold    int          `json:"sold"`
	Revenue financeMoney `json:"revenue"`
	Cost    financeMoney `json:"cost"`
	Margin  financeMoney `json:"margin"`

	MarginBps *int64 `json:"marginBps"`
	Bytes     int64  `json:"bytes"`

	// CostPerGb is what a gigabyte of THIS package's traffic cost, and
	// PricePerGb is what it sells one for. Compared, they are the whole story
	// in one row.
	CostPerGb  financeMoney `json:"costPerGb"`
	PricePerGb financeMoney `json:"pricePerGb"`

	// BelowCost is true when a served gigabyte costs more than the package
	// charges for one.
	//
	// It is NOT the same as a negative margin, and that difference is the
	// reason it exists. A package can show a healthy margin purely because
	// the cards sold have not been used yet — seventeen sold, barely any data
	// spent — while every gigabyte that eventually IS spent loses money. The
	// margin says the month went well; this says the next one will not.
	BelowCost bool `json:"belowCost"`
}

type financeResponse struct {
	Summary   financeSummaryResponse    `json:"summary"`
	Days      []financeDayResponse      `json:"days"`
	Operators []financeOperatorResponse `json:"operators"`
	Packages  []financePackageResponse  `json:"packages"`
}

// finance answers GET /v1/admin/finance?month=YYYY-MM.
func (h *AdminHandler) finance(w http.ResponseWriter, r *http.Request) {
	period, label, ok := monthParam(w, r)
	if !ok {
		return
	}

	data, err := h.store.Finance().Overview(r.Context(), period, localeOf(r))
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	cur := data.Summary.Currency
	money := func(v int64) financeMoney { return financeMoney{v, cur} }

	out := financeResponse{
		Summary: financeSummaryResponse{
			Month:             label,
			Revenue:           money(data.Summary.RevenueMinor),
			Cost:              money(data.Summary.CostMinor),
			Margin:            money(data.Summary.MarginMinor()),
			MarginBps:         bpsOf(data.Summary.MarginMinor(), data.Summary.RevenueMinor),
			BlendedCostPerGb:  money(data.Summary.BlendedMinorPerGB()),
			Bytes:             data.Summary.Bytes,
			Orders:            data.Summary.Orders,
			Buyers:            data.Summary.Buyers,
			ActiveCards:       data.Summary.ActiveCards,
			UnbilledBytes:     data.Summary.UnbilledBytes,
			RatelessOperators: data.Summary.RatelessOperators,
		},
		Days:      make([]financeDayResponse, 0, len(data.Days)),
		Operators: make([]financeOperatorResponse, 0, len(data.Operators)),
		Packages:  make([]financePackageResponse, 0, len(data.Packages)),
	}

	for _, d := range data.Days {
		out.Days = append(out.Days, financeDayResponse{
			Day:     d.Day.Format("2006-01-02"),
			Revenue: money(d.RevenueMinor),
			Cost:    money(d.CostMinor),
			Bytes:   d.Bytes,
		})
	}

	for _, o := range data.Operators {
		row := financeOperatorResponse{
			ID:        o.OperatorID.String(),
			Name:      o.Name,
			Bytes:     o.Bytes,
			Cost:      money(o.CostMinor),
			ShareBps:  shareOf(o.CostMinor, data.Summary.CostMinor),
			Customers: o.Customers,
			Rateless:  o.Rateless,
		}
		if o.RateMinorPerGB != nil {
			rate := money(*o.RateMinorPerGB)
			row.RatePerGb = &rate
		}
		out.Operators = append(out.Operators, row)
	}

	for _, p := range data.Packages {
		margin := p.RevenueMinor - p.CostMinor
		costPerGb := perGB(p.CostMinor, p.Bytes)
		out.Packages = append(out.Packages, financePackageResponse{
			ID:         p.PackageID.String(),
			Name:       p.Name,
			Price:      money(p.PriceMinor),
			Sold:       p.Sold,
			Revenue:    money(p.RevenueMinor),
			Cost:       money(p.CostMinor),
			Margin:     money(margin),
			MarginBps:  bpsOf(margin, p.RevenueMinor),
			Bytes:      p.Bytes,
			CostPerGb:  money(costPerGb),
			PricePerGb: money(p.PricePerGBMinor),

			// Only when there is traffic to judge it by. A package sold and
			// never used has a cost per gigabyte of zero, which would read as
			// wonderfully cheap rather than as unknown.
			BelowCost: p.Bytes > 0 && p.PricePerGBMinor > 0 &&
				costPerGb > p.PricePerGBMinor,
		})
	}

	OK(w, out)
}

// bpsOf is part/whole in basis points, or nil when whole is zero.
//
// Nil rather than zero, because "no revenue" and "zero margin" are different
// facts and a screen showing 0% for a month with no sales is a lie it will be
// believed about.
func bpsOf(part, whole int64) *int64 {
	if whole <= 0 {
		return nil
	}
	v := part * 10000 / whole
	return &v
}

// shareOf is part/whole in basis points, zero when whole is zero.
//
// Unlike bpsOf this returns a plain number: a share of nothing is nothing,
// and a bar chart needs a value to draw.
func shareOf(part, whole int64) int64 {
	if whole <= 0 {
		return 0
	}
	return part * 10000 / whole
}

// perGB converts a total cost and a byte count into cost per gigabyte.
func perGB(costMinor, bytes int64) int64 {
	if bytes <= 0 {
		return 0
	}
	return costMinor * billing.BytesPerGB / bytes
}

// monthParam reads ?month=YYYY-MM, defaulting to the current billing month.
//
// Parsed in Asia/Aden like every other date in this system. "2026-10" in UTC
// starts three hours late, which moves the first three hours of the month into
// September on a screen sitting next to invoices that do not agree.
func monthParam(w http.ResponseWriter, r *http.Request) (store.Period, string, bool) {
	loc := billing.MustLocation()
	raw := strings.TrimSpace(r.URL.Query().Get("month"))

	if raw == "" {
		now := time.Now().In(loc)
		return store.MonthPeriod(now.Year(), now.Month()), now.Format("2006-01"), true
	}

	parts := strings.Split(raw, "-")
	if len(parts) != 2 {
		Fail(w, r, ValidationFailed, "month must look like 2026-10.")
		return store.Period{}, "", false
	}

	year, err1 := strconv.Atoi(parts[0])
	month, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || month < 1 || month > 12 || year < 2020 || year > 2100 {
		Fail(w, r, ValidationFailed, "month must look like 2026-10.")
		return store.Period{}, "", false
	}

	return store.MonthPeriod(year, time.Month(month)), raw, true
}

// ─── One operator, in depth ──────────────────────────────────────────────

type operatorUsageResponse struct {
	OperatorID string `json:"operatorId"`
	Month      string `json:"month"`

	Bytes int64        `json:"bytes"`
	Cost  financeMoney `json:"cost"`

	Days    []dayUsageResponse    `json:"days"`
	Hours   []hourUsageResponse   `json:"hours"`
	Routers []routerUsageResponse `json:"routers"`
}

type dayUsageResponse struct {
	Day   string `json:"day"`
	Bytes int64  `json:"bytes"`
	Cards int    `json:"cards"`
}

type hourUsageResponse struct {
	Hour  int   `json:"hour"`
	Bytes int64 `json:"bytes"`
}

type routerUsageResponse struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Site  string `json:"site"`
	City  string `json:"city"`
	Bytes int64  `json:"bytes"`
	Cards int    `json:"cards"`
}

// operatorUsage answers GET /v1/admin/operators/{id}/usage?month=YYYY-MM.
//
// ─── Why it reuses the operator portal's queries ─────────────────────────
//
// Because they are the same four questions, and an admin looking at an
// operator wants exactly what that operator sees about themselves. Writing a
// second set would be four queries that must stay in step with four others
// and will not — the first time somebody fixed a timezone bug in one of them,
// the two screens would start disagreeing about the same month.
//
// A Scope is not a permission. It names whose rows to read; whether the caller
// may read them was decided by the route, above.
func (h *AdminHandler) operatorUsage(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "operator")
	if !ok {
		return
	}
	period, label, ok := monthParam(w, r)
	if !ok {
		return
	}

	ctx := r.Context()
	portal := h.store.Portal()

	scope, err := portal.ScopeOf(ctx, id)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}

	days, err := portal.DailyUsage(ctx, scope, period.Start, period.End)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	hours, err := portal.HourlyProfile(ctx, scope, period.Start, period.End)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	routers, err := portal.UsageByRouter(ctx, scope, period.Start, period.End)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	// The cost comes from Finance rather than being recomputed here, so this
	// screen and the finance screen cannot disagree about the same operator in
	// the same month.
	costs, err := h.store.Finance().ByOperator(ctx, period)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := operatorUsageResponse{
		OperatorID: id.String(),
		Month:      label,
		Cost:       financeMoney{0, "YER"},
		Days:       make([]dayUsageResponse, 0, len(days)),
		Hours:      make([]hourUsageResponse, 0, 24),
		Routers:    make([]routerUsageResponse, 0, len(routers)),
	}

	for _, c := range costs {
		if c.OperatorID == id {
			out.Bytes = c.Bytes
			out.Cost = financeMoney{c.CostMinor, "YER"}
		}
	}

	for _, d := range days {
		out.Days = append(out.Days, dayUsageResponse{
			Day:   d.Day.Format("2006-01-02"),
			Bytes: d.InBytes + d.OutBytes,
			Cards: d.Cards,
		})
	}

	// All twenty-four, including the quiet ones. A profile that omitted the
	// hours a shop is shut would read as a shop that never closes.
	byHour := map[int]int64{}
	for _, b := range hours {
		byHour[b.Hour] = b.Bytes
	}
	for hour := 0; hour < 24; hour++ {
		out.Hours = append(out.Hours, hourUsageResponse{Hour: hour, Bytes: byHour[hour]})
	}

	for _, rt := range routers {
		out.Routers = append(out.Routers, routerUsageResponse{
			ID:    rt.RouterID.String(),
			Name:  rt.RouterName,
			Site:  rt.SiteName,
			City:  rt.City,
			Bytes: rt.InBytes + rt.OutBytes,
			Cards: rt.Cards,
		})
	}

	OK(w, out)
}

type customerAtOperatorResponse struct {
	UserID   string       `json:"userId"`
	FullName string       `json:"fullName"`
	Phone    string       `json:"phone"`
	Cards    int          `json:"cards"`
	Bytes    int64        `json:"bytes"`
	Cost     financeMoney `json:"cost"`
}

// operatorCustomers answers GET /v1/admin/operators/{id}/customers?month=.
//
// Who is driving this operator's bill. Exact, not apportioned: every usage row
// carries both the card and the operator, so this is one join read in one
// direction.
func (h *AdminHandler) operatorCustomers(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "operator")
	if !ok {
		return
	}
	period, _, ok := monthParam(w, r)
	if !ok {
		return
	}

	list, err := h.store.Finance().CustomersAt(r.Context(), id, period)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := make([]customerAtOperatorResponse, 0, len(list))
	for _, c := range list {
		out = append(out, customerAtOperatorResponse{
			UserID:   c.UserID.String(),
			FullName: c.FullName,
			Phone:    c.Phone,
			Cards:    c.Cards,
			Bytes:    c.Bytes,
			Cost:     financeMoney{c.CostMinor, "YER"},
		})
	}
	OK(w, out)
}

// ─── One customer, in depth ──────────────────────────────────────────────

type customerUsageResponse struct {
	Month string `json:"month"`

	Paid  financeMoney `json:"paid"`
	Cost  financeMoney `json:"cost"`
	Bytes int64        `json:"bytes"`

	// Margin is what this one customer was worth. Negative means they cost
	// more to serve than they paid — which is the whole reason this endpoint
	// exists, and was invisible before it.
	Margin financeMoney `json:"margin"`

	Operators []operatorUsedResponse `json:"operators"`
}

type operatorUsedResponse struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Bytes    int64        `json:"bytes"`
	Cost     financeMoney `json:"cost"`
	Rateless bool         `json:"rateless"`
}

// customerUsage answers GET /v1/admin/users/{id}/usage?month=YYYY-MM.
func (h *AdminHandler) customerUsage(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "user")
	if !ok {
		return
	}
	period, label, ok := monthParam(w, r)
	if !ok {
		return
	}

	list, paid, err := h.store.Finance().CustomerUsage(r.Context(), id, period)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := customerUsageResponse{
		Month:     label,
		Paid:      financeMoney{paid, "YER"},
		Operators: make([]operatorUsedResponse, 0, len(list)),
	}

	var cost, bytes int64
	for _, o := range list {
		cost += o.CostMinor
		bytes += o.Bytes
		out.Operators = append(out.Operators, operatorUsedResponse{
			ID:       o.OperatorID.String(),
			Name:     o.Name,
			Bytes:    o.Bytes,
			Cost:     financeMoney{o.CostMinor, "YER"},
			Rateless: o.Rateless,
		})
	}

	out.Cost = financeMoney{cost, "YER"}
	out.Bytes = bytes
	out.Margin = financeMoney{paid - cost, "YER"}

	OK(w, out)
}

// ─── What a gigabyte of balance is worth ─────────────────────────────────

type billingPolicyResponse struct {
	// StandardPerGb is null when weighting is off, which is the state every
	// deployment starts in.
	StandardPerGb *financeMoney `json:"standardPerGb"`

	Enabled   bool                     `json:"enabled"`
	UpdatedAt string                   `json:"updatedAt"`
	Operators []operatorWeightResponse `json:"operators"`
}

type operatorWeightResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`

	// WeightBps is how much balance one byte here spends. 10000 is 1.0.
	WeightBps int `json:"weightBps"`

	RatePerGb *financeMoney `json:"ratePerGb"`

	// DataForOneGb is how much real data a customer holding one standard
	// gigabyte can use here, in bytes.
	//
	// The number that makes the whole idea legible: at a weight of 2.27 it is
	// 441 MB, and "441 MB" is a thing anybody can check against a phone.
	DataForOneGb int64 `json:"dataForOneGb"`
}

func (h *AdminHandler) billingPolicy(w http.ResponseWriter, r *http.Request) {
	policy, weights, err := h.readPolicy(r)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	OK(w, renderPolicy(policy, weights))
}

type setPolicyRequest struct {
	// StandardPerGb is minor units per 10^9 bytes. Null or absent turns
	// weighting off and returns every operator to 1.0 — the undo, which has
	// to work, because this is the setting that decides what every customer
	// in the country receives for their money.
	StandardPerGb *int64 `json:"standardPerGb"`
}

func (h *AdminHandler) setBillingPolicy(w http.ResponseWriter, r *http.Request) {
	var body setPolicyRequest
	if !decode(w, r, &body) {
		return
	}

	if _, err := h.store.SetPolicy(r.Context(), actorOf(r), body.StandardPerGb); err != nil {
		h.failAdmin(w, r, err)
		return
	}

	policy, weights, err := h.readPolicy(r)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	OK(w, renderPolicy(policy, weights))
}

func (h *AdminHandler) readPolicy(r *http.Request) (store.BillingPolicy,
	[]store.OperatorWeight, error) {

	ctx := r.Context()
	policy, err := h.store.Policy(ctx)
	if err != nil {
		return store.BillingPolicy{}, nil, err
	}
	weights, err := h.store.Weights(ctx)
	if err != nil {
		return store.BillingPolicy{}, nil, err
	}
	return policy, weights, nil
}

func renderPolicy(p store.BillingPolicy,
	weights []store.OperatorWeight) billingPolicyResponse {

	out := billingPolicyResponse{
		Enabled:   p.Enabled(),
		UpdatedAt: rfc3339(p.UpdatedAt),
		Operators: make([]operatorWeightResponse, 0, len(weights)),
	}
	if p.StandardMinorPerGB != nil {
		out.StandardPerGb = &financeMoney{*p.StandardMinorPerGB, p.Currency}
	}

	for _, w := range weights {
		row := operatorWeightResponse{
			ID:        w.OperatorID.String(),
			Name:      w.Name,
			WeightBps: w.WeightBps,
			// Rounded down, the same direction the login path rounds, so the
			// figure on the screen is the figure the router is handed.
			DataForOneGb: billing.BytesPerGB * int64(store.WeightUnit) /
				int64(max(w.WeightBps, 1)),
		}
		if w.RateMinorPerGB != nil {
			rate := financeMoney{*w.RateMinorPerGB, p.Currency}
			row.RatePerGb = &rate
		}
		out.Operators = append(out.Operators, row)
	}
	return out
}

// ─── What a custom package sells for ─────────────────────────────────────

type customPricingResponse struct {
	// PricePerGb is null when custom packages are not on sale, which is the
	// honest state until somebody decides a price — and what the quote
	// endpoint refuses on.
	PricePerGb *financeMoney `json:"pricePerGb"`
	OnSale     bool          `json:"onSale"`

	// CostPerGb is what a gigabyte costs to serve, shown beside the price so
	// the margin is one subtraction away on the screen that sets it.
	CostPerGb *financeMoney `json:"costPerGb"`

	Validity []validityFactorResponse `json:"validity"`

	// Examples are real quotes at the current price, so whoever is typing a
	// number sees what a customer would pay before they save it.
	Examples []customExampleResponse `json:"examples"`
}

type validityFactorResponse struct {
	Days      int `json:"days"`
	FactorBps int `json:"factorBps"`
}

type customExampleResponse struct {
	Gb    int          `json:"gb"`
	Days  int          `json:"days"`
	Price financeMoney `json:"price"`
	Cost  financeMoney `json:"cost"`
	Keep  financeMoney `json:"keep"`
}

func (h *AdminHandler) customPricing(w http.ResponseWriter, r *http.Request) {
	out, err := h.renderCustomPricing(r)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	OK(w, out)
}

type setCustomPricingRequest struct {
	// PricePerGb is minor units per 10^9 bytes. Null takes custom packages
	// off sale, which is the undo and has to work.
	PricePerGb *int64 `json:"pricePerGb"`

	Validity []validityFactorResponse `json:"validity"`
}

func (h *AdminHandler) setCustomPricing(w http.ResponseWriter, r *http.Request) {
	var body setCustomPricingRequest
	if !decode(w, r, &body) {
		return
	}

	factors := make([]store.ValidityFactor, 0, len(body.Validity))
	for _, v := range body.Validity {
		factors = append(factors, store.ValidityFactor{
			Days: v.Days, FactorBps: v.FactorBps,
		})
	}

	if _, err := h.store.SetCustomPricing(r.Context(), actorOf(r),
		body.PricePerGb, factors); err != nil {
		h.failAdmin(w, r, err)
		return
	}

	out, err := h.renderCustomPricing(r)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	OK(w, out)
}

// exampleSizes are the quotes shown beside the price field.
//
// Chosen to span the slider rather than to flatter the number: the smallest
// thing anybody can buy, a typical one, and something large enough that a
// mistake in the rate is obvious at a glance.
var exampleSizes = []struct{ gb, days int }{
	{1, 1}, {5, 7}, {10, 30}, {50, 90},
}

func (h *AdminHandler) renderCustomPricing(r *http.Request) (customPricingResponse, error) {
	ctx := r.Context()

	pricing, err := h.store.CustomPricing(ctx)
	if err != nil {
		return customPricingResponse{}, err
	}
	policy, err := h.store.Policy(ctx)
	if err != nil {
		return customPricingResponse{}, err
	}

	out := customPricingResponse{
		OnSale:   pricing.OnSale(),
		Validity: make([]validityFactorResponse, 0, len(pricing.Validity)),
		Examples: make([]customExampleResponse, 0, len(exampleSizes)),
	}
	if pricing.MinorPerGB != nil {
		p := financeMoney{*pricing.MinorPerGB, pricing.Currency}
		out.PricePerGb = &p
	}
	if policy.StandardMinorPerGB != nil {
		c := financeMoney{*policy.StandardMinorPerGB, policy.Currency}
		out.CostPerGb = &c
	}
	for _, v := range pricing.Validity {
		out.Validity = append(out.Validity, validityFactorResponse{
			Days: v.Days, FactorBps: v.FactorBps,
		})
	}

	// Priced through the same function the quote endpoint will use, so what
	// this screen promises and what a customer is charged cannot drift.
	for _, e := range exampleSizes {
		bytes := int64(e.gb) * billing.BytesPerGB
		price, err := pricing.Quote(bytes, e.days)
		if err != nil {
			// Not on sale, or no factor for that duration. Nothing to show
			// rather than a zero that reads as free.
			continue
		}

		var cost int64
		if policy.StandardMinorPerGB != nil {
			cost = billing.Amount(bytes, *policy.StandardMinorPerGB)
		}

		out.Examples = append(out.Examples, customExampleResponse{
			Gb:    e.gb,
			Days:  e.days,
			Price: financeMoney{price, pricing.Currency},
			Cost:  financeMoney{cost, pricing.Currency},
			Keep:  financeMoney{price - cost, pricing.Currency},
		})
	}

	return out, nil
}

// ─── Correcting a package price ──────────────────────────────────────────

type setPackagePriceRequest struct {
	PriceMinor int64 `json:"priceMinor"`

	// AcknowledgeBelowCost agrees to a price at or under what a gigabyte
	// costs to serve. Without it such a price is refused, naming both
	// numbers.
	AcknowledgeBelowCost bool `json:"acknowledgeBelowCost"`
}

func (h *AdminHandler) setPackagePrice(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "package")
	if !ok {
		return
	}

	var body setPackagePriceRequest
	if !decode(w, r, &body) {
		return
	}

	if err := h.store.SetPackagePrice(r.Context(), actorOf(r), id,
		body.PriceMinor, body.AcknowledgeBelowCost); err != nil {
		h.failAdmin(w, r, err)
		return
	}
	NoContent(w)
}
