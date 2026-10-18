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

	// CostPerGb is what a gigabyte of THIS package's traffic cost. Compared
	// with the package's own price per GB, it is the whole story in one row.
	CostPerGb financeMoney `json:"costPerGb"`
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
		out.Packages = append(out.Packages, financePackageResponse{
			ID:        p.PackageID.String(),
			Name:      p.Name,
			Price:     money(p.PriceMinor),
			Sold:      p.Sold,
			Revenue:   money(p.RevenueMinor),
			Cost:      money(p.CostMinor),
			Margin:    money(margin),
			MarginBps: bpsOf(margin, p.RevenueMinor),
			Bytes:     p.Bytes,
			CostPerGb: money(perGB(p.CostMinor, p.Bytes)),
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
