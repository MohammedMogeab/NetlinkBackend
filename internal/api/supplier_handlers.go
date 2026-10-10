package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Everything under /v1/supplier: the wallet, the stock, the sending, the books.
//
// ─── Why this file exists ────────────────────────────────────────────────
//
// The app has ten supplier screens and 2,223 lines of them, calling twelve
// routes that did not exist. Every one of those screens reads
// `query.data ?? []`, so the whole feature rendered as an empty shop rather
// than as an error — which is why it was never reported broken.
//
// PRD section 7 puts supplier wallet, inventory, contact sync, backend
// distribution and sales reporting in v1. It is also the revenue path: NetLink
// is paid when a reseller tops up, not once per walk-in customer.
//
// ─── The rule every handler here keeps ──────────────────────────────────
//
// The supplier id comes from the token. Not from the path, not from the body,
// not from a query parameter. The ids that do appear in paths are the id OF a
// thing — a delivery — and the query that reads one is scoped by the caller as
// well, so a supplier cannot read another supplier's customer list by guessing
// uuids.
//
// ─── Why the role check and the audience check are both here ────────────
//
// The audience says which front door the token came through; the role says
// what the account is. A customer's app token is the right audience and the
// wrong role, and wholesale prices are our margin — so both are required, and
// RequireRole is an exact match with no hierarchy.

type SupplierHandler struct {
	s   *store.Supplier
	log *slog.Logger
}

func NewSupplierHandler(s *store.Supplier, log *slog.Logger) *SupplierHandler {
	return &SupplierHandler{s: s, log: log}
}

func (h *SupplierHandler) Register(mux *http.ServeMux, verifier Verifier) {
	authed := Authenticated(verifier)

	// An app token AND the supplier role. See the note above.
	sup := func(next http.Handler) http.Handler {
		return authed(RequireAudience(auth.AudienceApp)(
			RequireRole("supplier")(next)))
	}

	mux.Handle("GET /v1/supplier/summary", sup(http.HandlerFunc(h.summary)))

	mux.Handle("GET /v1/supplier/wallet", sup(http.HandlerFunc(h.wallet)))
	mux.Handle("GET /v1/supplier/wallet/entries", sup(http.HandlerFunc(h.walletHistory)))
	mux.Handle("POST /v1/supplier/wallet/top-ups", sup(http.HandlerFunc(h.topUp)))

	mux.Handle("GET /v1/supplier/inventory", sup(http.HandlerFunc(h.inventory)))
	mux.Handle("POST /v1/supplier/inventory/purchases", sup(http.HandlerFunc(h.buyStock)))

	// The literal segment is registered before the wildcard for readability
	// only — Go's ServeMux prefers the more specific pattern regardless. The
	// trap that bit /v1/packages/quote was a wildcard swallowing a literal in
	// the SAME position; these differ in their last segment.
	mux.Handle("POST /v1/supplier/distributions", sup(http.HandlerFunc(h.distribute)))
	mux.Handle("GET /v1/supplier/distributions", sup(http.HandlerFunc(h.distributions)))
	mux.Handle("GET /v1/supplier/distributions/{id}", sup(http.HandlerFunc(h.distribution)))
	mux.Handle("POST /v1/supplier/distributions/{id}/resend", sup(http.HandlerFunc(h.resend)))

	mux.Handle("GET /v1/supplier/customers", sup(http.HandlerFunc(h.customers)))
	mux.Handle("POST /v1/supplier/contacts/match", sup(http.HandlerFunc(h.matchContacts)))

	mux.Handle("GET /v1/supplier/reports", sup(http.HandlerFunc(h.report)))
}

// ─── The dashboard ───────────────────────────────────────────────────────

type supplierSummaryResponse struct {
	WalletBalance      money    `json:"walletBalance"`
	InventoryCount     int      `json:"inventoryCount"`
	SalesToday         money    `json:"salesToday"`
	SalesThisMonth     money    `json:"salesThisMonth"`
	MarginThisMonth    money    `json:"marginThisMonth"`
	CustomerCount      int      `json:"customerCount"`
	LowStockPackageIDs []string `json:"lowStockPackageIds"`
}

func (h *SupplierHandler) summary(w http.ResponseWriter, r *http.Request) {
	s, err := h.s.Summary(r.Context(), UserIDOf(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	ids := make([]string, 0, len(s.LowStockPackageIDs))
	for _, id := range s.LowStockPackageIDs {
		ids = append(ids, id.String())
	}

	OK(w, supplierSummaryResponse{
		WalletBalance:      money{s.WalletMinor, s.Currency},
		InventoryCount:     s.InventoryCount,
		SalesToday:         money{s.SalesTodayMinor, s.Currency},
		SalesThisMonth:     money{s.SalesMonthMinor, s.Currency},
		MarginThisMonth:    money{s.MarginMonthMinor, s.Currency},
		CustomerCount:      s.CustomerCount,
		LowStockPackageIDs: ids,
	})
}

// ─── The wallet ──────────────────────────────────────────────────────────

type walletResponse struct {
	Balance money  `json:"balance"`
	Pending *money `json:"pendingTopUp,omitempty"`

	UpdatedAt string `json:"updatedAt"`
}

func (h *SupplierHandler) wallet(w http.ResponseWriter, r *http.Request) {
	wal, err := h.s.WalletFor(r.Context(), UserIDOf(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	out := walletResponse{
		Balance:   money{wal.BalanceMinor, wal.Currency},
		UpdatedAt: wal.UpdatedAt.UTC().Format(time.RFC3339),
	}

	// Omitted entirely when there is nothing pending, rather than sent as
	// zero. The app shows a "waiting for your payment" line when the field is
	// present, and a zero would show it permanently.
	if wal.PendingMinor > 0 {
		p := money{wal.PendingMinor, wal.Currency}
		out.Pending = &p
	}
	OK(w, out)
}

type walletEntryResponse struct {
	ID        string `json:"id"`
	Delta     money  `json:"delta"`
	Balance   money  `json:"balanceAfter"`
	Reason    string `json:"reason"`
	RefType   string `json:"refType,omitempty"`
	RefID     string `json:"refId,omitempty"`
	CreatedAt string `json:"createdAt"`
}

// walletHistory is the ledger.
//
// Not in the app's contract yet, and built anyway: a supplier disputing a
// balance is the most likely support call this feature will generate, and the
// answer is a list of movements. Without it the only way to answer is a
// database shell.
func (h *SupplierHandler) walletHistory(w http.ResponseWriter, r *http.Request) {
	wal, err := h.s.WalletFor(r.Context(), UserIDOf(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	entries, next, err := h.s.WalletHistory(r.Context(), UserIDOf(r.Context()),
		r.URL.Query().Get("cursor"), pageSizeOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	items := make([]walletEntryResponse, 0, len(entries))
	for _, e := range entries {
		item := walletEntryResponse{
			ID:        e.ID.String(),
			Delta:     money{e.DeltaMinor, wal.Currency},
			Balance:   money{e.AfterMinor, wal.Currency},
			Reason:    e.Reason,
			RefType:   e.RefType,
			CreatedAt: e.CreatedAt.UTC().Format(time.RFC3339),
		}
		if e.RefID != nil {
			item.RefID = e.RefID.String()
		}
		items = append(items, item)
	}
	OK(w, page[walletEntryResponse]{Items: items, NextCursor: next})
}

type topUpRequest struct {
	Amount          *money `json:"amount"`
	PaymentMethodID string `json:"paymentMethodId"`
}

// topUp asks for money to come in. It credits nothing.
//
// The wallet grows when a payment arrives, not when one is requested — see
// store.Supplier.CreditTopUp. A supplier who could spend on the request would
// be spending ours.
func (h *SupplierHandler) topUp(w http.ResponseWriter, r *http.Request) {
	var body topUpRequest
	if !decode(w, r, &body) {
		return
	}

	fields := map[string]string{}
	if body.Amount == nil {
		fields["amount"] = "is required"
	} else if body.Amount.Amount <= 0 {
		fields["amount"] = "must be more than zero"
	}
	if strings.TrimSpace(body.PaymentMethodID) == "" {
		fields["paymentMethodId"] = "is required"
	}
	if len(fields) > 0 {
		FailWith(w, r, ValidationFailed, "Please check what you entered.", fields)
		return
	}

	o, err := h.s.TopUp(r.Context(), UserIDOf(r.Context()),
		body.Amount.Amount, body.Amount.Currency,
		strings.TrimSpace(body.PaymentMethodID), time.Now())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	Created(w, toSupplierOrder(o))
}

// ─── Stock ───────────────────────────────────────────────────────────────

type inventoryGroupResponse struct {
	PackageID       string `json:"packageId"`
	PackageName     string `json:"packageName"`
	DataLimitBytes  *int64 `json:"dataLimitBytes,omitempty"`
	ValiditySeconds int64  `json:"validitySeconds"`
	Count           int    `json:"count"`
	WholesalePrice  money  `json:"wholesalePrice"`
	RetailPrice     money  `json:"retailPrice"`
	LowStock        bool   `json:"lowStock"`
}

func (h *SupplierHandler) inventory(w http.ResponseWriter, r *http.Request) {
	groups, err := h.s.Inventory(r.Context(), UserIDOf(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	locale := localeOf(r)
	out := make([]inventoryGroupResponse, 0, len(groups))
	for _, g := range groups {
		out = append(out, inventoryGroupResponse{
			PackageID:       g.PackageID.String(),
			PackageName:     nameFor(g.Name, locale),
			DataLimitBytes:  g.DataLimitBytes,
			ValiditySeconds: g.ValiditySeconds,
			Count:           g.Count,
			WholesalePrice:  money{g.WholesaleMinor, g.Currency},
			RetailPrice:     money{g.RetailMinor, g.Currency},
			LowStock:        g.LowStock,
		})
	}
	OK(w, out)
}

type buyStockRequest struct {
	PackageID string `json:"packageId"`
	Quantity  int    `json:"quantity"`
}

func (h *SupplierHandler) buyStock(w http.ResponseWriter, r *http.Request) {
	var body buyStockRequest
	if !decode(w, r, &body) {
		return
	}

	pkgID, err := uuid.Parse(strings.TrimSpace(body.PackageID))
	if err != nil {
		FailWith(w, r, ValidationFailed, "Please check what you entered.",
			map[string]string{"packageId": "is not valid"})
		return
	}
	if body.Quantity <= 0 || body.Quantity > store.MaxBatchRecipients {
		FailWith(w, r, ValidationFailed, "Please check what you entered.",
			map[string]string{"quantity": "must be between 1 and " +
				strconv.Itoa(store.MaxBatchRecipients)})
		return
	}

	userID := UserIDOf(r.Context())

	res, err := h.s.BuyStock(r.Context(), store.StockPurchase{
		SupplierID: userID,
		PackageID:  pkgID,
		Quantity:   body.Quantity,
		Actor:      audit.Supplier(userID),
		Now:        time.Now(),
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}

	Created(w, map[string]any{
		"id":          res.OrderID.String(),
		"status":      "fulfilled",
		"quantity":    len(res.CardIDs),
		"total":       money{res.SpentMinor, res.Currency},
		"walletAfter": money{res.BalanceAfter, res.Currency},
	})
}

// ─── Sending ─────────────────────────────────────────────────────────────

type distributeRequest struct {
	PackageID  string `json:"packageId"`
	Recipients []struct {
		Phone string `json:"phone"`
		Name  string `json:"name"`
	} `json:"recipients"`
	Channel string `json:"channel"`
	Note    string `json:"note"`
}

// distribute assigns one card per recipient and queues the sending.
//
// Nothing is sent in this request. Every row comes back 'queued' and a job
// does the work, because PRD section 4 is explicit that the supplier's own
// handset must never be what sends: "the send is unverifiable, uses the
// supplier's own credit, cannot be retried, produces no audit trail, and
// silently fails when they have no signal."
func (h *SupplierHandler) distribute(w http.ResponseWriter, r *http.Request) {
	var body distributeRequest
	if !decode(w, r, &body) {
		return
	}

	fields := map[string]string{}

	pkgID, err := uuid.Parse(strings.TrimSpace(body.PackageID))
	if err != nil {
		fields["packageId"] = "is not valid"
	}
	if body.Channel != "sms" && body.Channel != "whatsapp" {
		fields["channel"] = "must be sms or whatsapp"
	}
	switch {
	case len(body.Recipients) == 0:
		fields["recipients"] = "needs at least one"
	case len(body.Recipients) > store.MaxBatchRecipients:
		fields["recipients"] = "at most " + strconv.Itoa(store.MaxBatchRecipients) +
			" in one batch"
	}

	recipients := make([]store.Recipient, 0, len(body.Recipients))
	for i, rec := range body.Recipients {
		phone := strings.TrimSpace(rec.Phone)
		if !looksLikeE164(phone) {
			fields["recipients."+strconv.Itoa(i)+".phone"] =
				"must be an international number starting with +"
			continue
		}
		recipients = append(recipients, store.Recipient{
			Phone: phone,
			Name:  strings.TrimSpace(rec.Name),
		})
	}

	if len(fields) > 0 {
		FailWith(w, r, ValidationFailed, "Please check what you entered.", fields)
		return
	}

	userID := UserIDOf(r.Context())

	res, err := h.s.Distribute(r.Context(), store.DistributeRequest{
		SupplierID: userID,
		PackageID:  pkgID,
		Recipients: recipients,
		Channel:    body.Channel,
		Actor:      audit.Supplier(userID),
		Now:        time.Now(),
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}

	locale := localeOf(r)
	items := make([]distributionResponse, 0, len(res.Distributions))
	for _, d := range res.Distributions {
		items = append(items, toDistribution(d, locale))
	}

	Created(w, map[string]any{
		"batchId":     res.BatchID.String(),
		"totalCost":   money{res.TotalCostMinor, res.Currency},
		"totalRetail": money{res.TotalRetailMinor, res.Currency},

		"distributions": items,
	})
}

type distributionResponse struct {
	ID             string `json:"id"`
	RecipientName  string `json:"recipientName,omitempty"`
	RecipientPhone string `json:"recipientPhone"`
	PackageID      string `json:"packageId"`
	PackageName    string `json:"packageName"`
	Channel        string `json:"channel"`
	Cost           money  `json:"cost"`
	Retail         money  `json:"retail"`
	Margin         money  `json:"margin"`
	CardID         string `json:"cardId"`
	CardLoginID    string `json:"cardLoginId"`
	Status         string `json:"status"`
	FailureReason  string `json:"failureReason,omitempty"`
	SentAt         string `json:"sentAt"`
	RedeemedAt     string `json:"redeemedAt,omitempty"`
}

// toDistribution shapes one delivery.
//
// cardPassword is deliberately NOT here, even though the app's contract has a
// field for it and says the supplier "may need to re-read it to the customer
// over the phone". Returning a working credential on a list endpoint puts
// every code a supplier has ever sent into one response, and into whatever
// logs and caches that response passes through. If re-reading one code turns
// out to be a real need, it should be its own single-item route that says in
// the audit log who read which code and when.
func toDistribution(d store.Distribution, locale string) distributionResponse {
	out := distributionResponse{
		ID:             d.ID.String(),
		RecipientName:  d.RecipientName,
		RecipientPhone: d.RecipientPhone,
		PackageID:      d.PackageID.String(),
		PackageName:    nameFor(d.PackageName, locale),
		Channel:        d.Channel,
		Cost:           money{d.CostMinor, d.Currency},
		Retail:         money{d.RetailMinor, d.Currency},
		Margin:         money{d.RetailMinor - d.CostMinor, d.Currency},
		CardID:         d.CardID.String(),
		CardLoginID:    d.CardLoginID,
		Status:         d.Status,
		FailureReason:  d.FailureReason,
	}

	// sentAt is the app's field name and it is not optional there, so a queued
	// delivery reports when it was created rather than an empty string the app
	// would try to format.
	at := d.CreatedAt
	if d.SentAt != nil {
		at = *d.SentAt
	}
	out.SentAt = at.UTC().Format(time.RFC3339)

	if d.RedeemedAt != nil {
		out.RedeemedAt = d.RedeemedAt.UTC().Format(time.RFC3339)
	}
	return out
}

func (h *SupplierHandler) distributions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	status := strings.TrimSpace(q.Get("status"))
	if status != "" && !validDeliveryStatus(status) {
		FailWith(w, r, ValidationFailed, "That is not a delivery status.",
			map[string]string{"status": "is not valid"})
		return
	}

	list, next, err := h.s.Distributions(r.Context(), UserIDOf(r.Context()),
		status, q.Get("cursor"), pageSizeOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	locale := localeOf(r)
	items := make([]distributionResponse, 0, len(list))
	for _, d := range list {
		items = append(items, toDistribution(d, locale))
	}
	OK(w, page[distributionResponse]{Items: items, NextCursor: next})
}

func (h *SupplierHandler) distribution(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, BadRequest, "That delivery id is not valid.")
		return
	}

	d, err := h.s.DistributionFor(r.Context(), UserIDOf(r.Context()), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, toDistribution(d, localeOf(r)))
}

// resend puts a failed delivery back in the queue, free.
//
// The card was bought and still exists; what failed was a message. Charging
// again would make a gateway outage cost the supplier money, and they would
// stop retrying — so customers who paid would never get their code.
func (h *SupplierHandler) resend(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, BadRequest, "That delivery id is not valid.")
		return
	}

	d, err := h.s.ResendDistribution(r.Context(), UserIDOf(r.Context()), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	OK(w, toDistribution(d, localeOf(r)))
}

// ─── Customers ───────────────────────────────────────────────────────────

type supplierCustomerResponse struct {
	ID             string `json:"id"`
	Name           string `json:"name,omitempty"`
	Phone          string `json:"phone"`
	PurchaseCount  int    `json:"purchaseCount"`
	TotalSpent     money  `json:"totalSpent"`
	LastPurchaseAt string `json:"lastPurchaseAt"`
	IsNetLinkUser  bool   `json:"isNetLinkUser"`
}

func (h *SupplierHandler) customers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	list, next, err := h.s.Customers(r.Context(), UserIDOf(r.Context()),
		strings.TrimSpace(q.Get("search")), q.Get("cursor"), pageSizeOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	items := make([]supplierCustomerResponse, 0, len(list))
	for _, c := range list {
		items = append(items, supplierCustomerResponse{
			ID:             c.ID,
			Name:           c.Name,
			Phone:          c.Phone,
			PurchaseCount:  c.PurchaseCount,
			TotalSpent:     money{c.TotalSpentMinor, c.Currency},
			LastPurchaseAt: c.LastPurchaseAt.UTC().Format(time.RFC3339),
			IsNetLinkUser:  c.IsNetLinkUser,
		})
	}
	OK(w, page[supplierCustomerResponse]{Items: items, NextCursor: next})
}

type contactMatchRequest struct {
	PhoneHashes []string `json:"phoneHashes"`
}

// matchContacts answers which of these numbers are NetLink users.
//
// Hashes only. users.phone_hash has carried a comment naming this exact use
// since migration 0002: "Suppliers match their contacts against this, so a raw
// address book never reaches the server."
//
// That is not only privacy hygiene. The PRD risk register lists contact-sync
// store review as able to block the WHOLE release, not just this feature, so
// an endpoint that accepted raw numbers would be a reason for a reviewer to
// reject the app.
//
// The batch is bounded because an unbounded list is an unbounded query, and
// the obvious way to abuse this is to upload a dictionary of every Yemeni
// mobile number and learn which are registered.
func (h *SupplierHandler) matchContacts(w http.ResponseWriter, r *http.Request) {
	var body contactMatchRequest
	if !decode(w, r, &body) {
		return
	}

	switch {
	case len(body.PhoneHashes) == 0:
		FailWith(w, r, ValidationFailed, "Nothing to match.",
			map[string]string{"phoneHashes": "needs at least one"})
		return
	case len(body.PhoneHashes) > maxContactHashes:
		FailWith(w, r, ValidationFailed, "Too many contacts at once.",
			map[string]string{"phoneHashes": "at most " +
				strconv.Itoa(maxContactHashes) + " at a time"})
		return
	}

	matches, err := h.s.MatchContacts(r.Context(), body.PhoneHashes)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	out := make([]map[string]any, 0, len(matches))
	for _, m := range matches {
		item := map[string]any{
			"phoneHash":     m.PhoneHash,
			"isNetLinkUser": m.IsUser,
		}
		if m.DisplayName != "" {
			item["displayName"] = m.DisplayName
		}
		out = append(out, item)
	}
	OK(w, map[string]any{"matches": out})
}

// maxContactHashes bounds one match request.
//
// An address book on a phone is rarely over a couple of thousand entries, and
// the app can page. The limit is what stops this being a bulk lookup service.
const maxContactHashes = 500

// ─── Reporting ───────────────────────────────────────────────────────────

func (h *SupplierHandler) report(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	granularity := q.Get("granularity")
	if granularity == "" {
		granularity = "day"
	}

	from, to, ok := reportRange(q.Get("from"), q.Get("to"))
	if !ok {
		FailWith(w, r, ValidationFailed, "Please check the dates.",
			map[string]string{"from": "must be a date before to"})
		return
	}

	rep, err := h.s.Report(r.Context(), UserIDOf(r.Context()), from, to, granularity)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	locale := localeOf(r)

	series := make([]map[string]any, 0, len(rep.Series))
	for _, p := range rep.Series {
		series = append(series, map[string]any{
			"at":        p.At.UTC().Format(time.RFC3339),
			"sales":     money{p.SalesMinor, rep.Currency},
			"margin":    money{p.MarginMinor, rep.Currency},
			"cardsSold": p.CardsSold,
		})
	}

	top := make([]map[string]any, 0, len(rep.TopPackages))
	for _, t := range rep.TopPackages {
		top = append(top, map[string]any{
			"packageId":   t.PackageID.String(),
			"packageName": nameFor(t.Name, locale),
			"cardsSold":   t.CardsSold,
			"sales":       money{t.SalesMinor, rep.Currency},
		})
	}

	OK(w, map[string]any{
		"from":        rep.From.UTC().Format(time.RFC3339),
		"to":          rep.To.UTC().Format(time.RFC3339),
		"granularity": rep.Granularity,
		"totals": map[string]any{
			"sales":         money{rep.SalesMinor, rep.Currency},
			"cost":          money{rep.CostMinor, rep.Currency},
			"margin":        money{rep.MarginMinor, rep.Currency},
			"cardsSold":     rep.CardsSold,
			"cardsRedeemed": rep.CardsRedeemed,
		},
		"series":      series,
		"topPackages": top,
	})
}

// reportRange parses the window, defaulting to the last thirty days.
//
// Bounded at one year. The report groups in the database and an unbounded
// range is an unbounded scan, which on a shared server is one supplier's
// curiosity becoming everybody's outage.
func reportRange(fromStr, toStr string) (from, to time.Time, ok bool) {
	now := time.Now().UTC()

	to = now
	if toStr != "" {
		t, err := parseReportDate(toStr)
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		to = t
	}

	from = to.AddDate(0, 0, -30)
	if fromStr != "" {
		t, err := parseReportDate(fromStr)
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		from = t
	}

	if !from.Before(to) {
		return time.Time{}, time.Time{}, false
	}
	if to.Sub(from) > 366*24*time.Hour {
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

// parseReportDate accepts a plain date or a full timestamp.
//
// The app sends "2026-10-01" from a date picker. Accepting RFC3339 too means a
// caller that sends a timestamp is not told its own date is invalid.
func parseReportDate(s string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UTC(), nil
	}
	return time.Parse(time.RFC3339, s)
}

// ─── Shared ──────────────────────────────────────────────────────────────

func toSupplierOrder(o orders.Order) map[string]any {
	return map[string]any{
		"id":            o.ID.String(),
		"status":        o.Status,
		"quantity":      o.Quantity,
		"total":         money{o.TotalMinor, o.Currency},
		"paymentMethod": o.PaymentMethod,
		"createdAt":     o.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// nameFor picks a localised package name out of the jsonb column.
//
// Arabic is the fallback, not English, because Arabic is the language of the
// market and every package is required to have one — admin package creation
// refuses a package with no Arabic name.
func nameFor(name map[string]string, locale string) string {
	if name == nil {
		return ""
	}
	if v, ok := name[locale]; ok && v != "" {
		return v
	}
	if v, ok := name["ar"]; ok && v != "" {
		return v
	}
	return name["en"]
}

func validDeliveryStatus(s string) bool {
	switch s {
	case "queued", "sent", "delivered", "failed", "redeemed":
		return true
	}
	return false
}

// looksLikeE164 is the same shape users_phone_e164 enforces in the database.
//
// Checked here as well so a batch of fifty recipients with one typo comes back
// naming which one, rather than as a constraint violation naming none of them.
// The bounds come straight off the constraint: '+' then [1-9] then 7 to 14
// more digits, so 9 to 16 characters. The first version of this allowed 8,
// which accepted a number the database would then refuse — and the refusal
// would have arrived as a constraint violation naming no recipient, on a batch
// of fifty, after the wallet had already been debited for the shortfall.
func looksLikeE164(s string) bool {
	if len(s) < 9 || len(s) > 16 || s[0] != '+' {
		return false
	}
	if s[1] < '1' || s[1] > '9' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func pageSizeOf(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	return n // clamped in the store, which owns the default and the maximum
}

func (h *SupplierHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNoSuchRow):
		Fail(w, r, NotFound, "That is not here.")

	case errors.Is(err, store.ErrInsufficientWallet):
		// Its own code, because the app has a screen for exactly this and
		// should offer a top-up rather than a generic error.
		Fail(w, r, InsufficientWalletBalance,
			"There is not enough in your wallet. Top it up and try again.")

	case errors.Is(err, store.ErrCurrencyMismatch):
		Fail(w, r, ValidationFailed,
			"That amount is in a different currency from your wallet.")

	case errors.Is(err, store.ErrNotForResale):
		Fail(w, r, PackageUnavailable, "That package is not available to resell.")

	case errors.Is(err, orders.ErrNoPackage):
		Fail(w, r, PackageUnavailable, "We cannot find that package.")

	case errors.Is(err, orders.ErrPackageRetired):
		Fail(w, r, PackageUnavailable, "That package is no longer on sale.")

	case errors.Is(err, store.ErrNoRecipients),
		errors.Is(err, store.ErrTooManyRecipients),
		errors.Is(err, store.ErrInvalid):
		Fail(w, r, ValidationFailed, "Please check what you entered.")

	case strings.Contains(err.Error(), "cursor is not valid"):
		FailWith(w, r, ValidationFailed, "Start the list again.",
			map[string]string{"cursor": "is not valid"})

	default:
		FailInternal(w, r, h.log, err)
	}
}
