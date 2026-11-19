package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Pricing a package the customer built himself, and checking the code he
// wants to call it.
//
// ─── Why these two routes took so long to exist ──────────────────────────
//
// CustomPackageScreen.tsx has been finished in the app since before the
// server could answer it. The slider runs 1 to 100 GB, the durations are
// there, the code field is there — and every drag of that slider has ended
// in "something happened, try again", because POST /v1/packages/quote has
// never been a route. contract_test.go carries the gap as a declared one,
// with the honest reason: inventing what the business charges per gigabyte
// is not a decision code should make. Somebody has now made it, on the
// pricing card in the dashboard, so these can exist.

// QuoteHandler prices custom packages.
type QuoteHandler struct {
	store *store.Postgres
	log   *slog.Logger
}

func NewQuoteHandler(s *store.Postgres, log *slog.Logger) *QuoteHandler {
	return &QuoteHandler{store: s, log: log}
}

// Register wires the quoting routes.
//
// Both sit under /v1/packages, where GET /v1/packages/{id} is already
// registered — and that wildcard is exactly the trap three other handlers in
// this package carry a comment about. Go's ServeMux prefers the more
// specific pattern, so the literal "quote" wins over "{id}" for the same
// method; these two differ in method anyway. The comments elsewhere stay
// accurate: this is the route they were written about.
func (h *QuoteHandler) Register(mux *http.ServeMux, verifier Verifier) {
	// Same pairing every customer route uses: a valid token, and a token
	// issued for the app rather than the console. A console token quoting a
	// package would be a team account buying internet credit, which is the
	// shape audience.go exists to stop appearing by accident.
	app := func(next http.Handler) http.Handler {
		return Authenticated(verifier)(RequireAudience(auth.AudienceApp)(next))
	}

	mux.Handle("POST /v1/packages/quote", app(http.HandlerFunc(h.create)))
	mux.Handle("GET /v1/packages/code-availability",
		app(http.HandlerFunc(h.codeAvailability)))
}

type quoteRequest struct {
	// DataMb is binary megabytes, because that is what the slider sends:
	// CustomPackageScreen builds its choices as (i+1) * 1024. See the
	// conversion below for why it is not multiplied by 1024*1024.
	DataMb int64 `json:"dataMb"`

	ValidityDays int `json:"validityDays"`

	// DesiredCode arrives with the NL prefix the app shows in its own field.
	DesiredCode string `json:"desiredCode"`

	Quantity int `json:"quantity"`

	/*
	   Preview prices without promising.

	   The sliders re-price as they move, and a stored row per frame would
	   fill package_quotes with thousands of promises nobody asked for and
	   nobody will ever spend — then make the real ones impossible to find
	   among them when somebody asks what a customer was quoted.

	   A preview returns no quoteId, so it cannot be carried into an order by
	   a client that forgot which kind of call it made.
	*/
	Preview bool `json:"preview"`
}

type quoteResponse struct {
	QuoteID string `json:"quoteId"`

	DataLimitBytes   int64 `json:"dataLimitBytes"`
	TimeLimitSeconds int64 `json:"timeLimitSeconds"`
	ValiditySeconds  int64 `json:"validitySeconds"`

	UploadBps   int64 `json:"uploadBps"`
	DownloadBps int64 `json:"downloadBps"`

	Quantity  int   `json:"quantity"`
	UnitPrice money `json:"unitPrice"`
	Total     money `json:"total"`

	// PricePerGb is the "x YER per GB" line under the slider. Derived from
	// the quote rather than sent separately, so the line and the price cannot
	// come from different numbers.
	PricePerGb money `json:"pricePerGb"`

	DesiredCode string `json:"desiredCode,omitempty"`
	ExpiresAt   string `json:"expiresAt"`
}

// bytesForSliderMb converts what the app calls megabytes into bytes.
//
// ─── The 7.4% that would otherwise go missing ────────────────────────────
//
// The slider sends 1024 for "1 GB", 5120 for "5 GB": binary megabytes. Taken
// literally that is 1,073,741,824 bytes, and every amount of money in this
// system is reckoned against 10^9 because that is what the operator
// agreements say. So the app's "1 GB" is 1.074 of the gigabytes we are
// charged for, and a customer dragging to 1 GB would be quoted 241.58
// against a price the dashboard states as 225.
//
// Two numbers that should be the same, differing by 7.4%, with nothing on
// either screen to explain it. So the slider's "1 GB" is taken to mean one
// billing gigabyte exactly — the same thing the "1 giga" package in the
// catalogue already means, whose data_limit_bytes is 1,000,000,000.
//
// The customer gets marginally less data than a binary reading would give
// him, and gets the price he was shown. The alternative was the price being
// a number nobody could account for.
func bytesForSliderMb(mb int64) int64 {
	const sliderMbPerGB = 1024
	return mb * (1_000_000_000 / sliderMbPerGB)
}

func (h *QuoteHandler) create(w http.ResponseWriter, r *http.Request) {
	var req quoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		Fail(w, r, BadRequest, "We could not read that request.")
		return
	}

	if req.DataMb <= 0 {
		Fail(w, r, ValidationFailed, "Choose how much data you need.")
		return
	}
	if req.ValidityDays <= 0 {
		Fail(w, r, ValidationFailed, "Choose how long the card should last.")
		return
	}

	// The vanity part only. The app's field shows NL in its own box and sends
	// it back joined on; passed through unstripped it would reach
	// code.Generate as the vanity and produce NLNLHHHH — a code with the
	// prefix twice, which nothing downstream would have questioned.
	vanity := vanityOf(req.DesiredCode)
	if vanity != "" {
		if _, reason := checkVanity(vanity); reason != "" {
			Fail(w, r, ValidationFailed, reasonText(reason))
			return
		}
	}

	// A price, with nothing written down.
	if req.Preview {
		h.preview(w, r, req, vanity)
		return
	}

	q, err := h.store.CreateQuote(r.Context(), store.QuoteRequest{
		UserID:          UserIDOf(r.Context()),
		DataBytes:       bytesForSliderMb(req.DataMb),
		ValiditySeconds: int64(req.ValidityDays) * 86400,
		Quantity:        req.Quantity,
		DesiredCode:     vanity,
	})
	if err != nil {
		// A price nobody has set is the ordinary state until somebody sets
		// one, and it is the customer-visible reason the slider does not
		// work. Said plainly rather than as a 500.
		if errors.Is(err, store.ErrInvalid) {
			Fail(w, r, ValidationFailed, err.Error())
			return
		}
		FailInternal(w, r, h.log, err)
		return
	}

	OK(w, quoteResponse{
		QuoteID:         q.ID.String(),
		DataLimitBytes:  q.DataBytes,
		ValiditySeconds: q.ValiditySeconds,
		UploadBps:       q.UploadBps,
		DownloadBps:     q.DownloadBps,
		Quantity:        q.Quantity,
		UnitPrice:       money{Amount: q.UnitPriceMinor, Currency: q.Currency},
		Total:           money{Amount: q.TotalMinor, Currency: q.Currency},
		PricePerGb: money{
			Amount:   perGBOf(q.UnitPriceMinor, q.DataBytes),
			Currency: q.Currency,
		},
		DesiredCode: q.DesiredCode,
		ExpiresAt:   q.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// preview answers what something would cost, and promises nothing.
func (h *QuoteHandler) preview(w http.ResponseWriter, r *http.Request,
	req quoteRequest, vanity string) {

	pricing, err := h.store.Admin().CustomPricing(r.Context())
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	bytes := bytesForSliderMb(req.DataMb)

	// The same function a real quote uses, and the same one the dashboard
	// prices its example table with. Three callers, one rule.
	unit, err := pricing.Quote(bytes, req.ValidityDays)
	if err != nil {
		Fail(w, r, ValidationFailed, err.Error())
		return
	}

	quantity := req.Quantity
	if quantity < 1 {
		quantity = 1
	}

	OK(w, quoteResponse{
		// No id. There is nothing to spend.
		DataLimitBytes:  bytes,
		ValiditySeconds: int64(req.ValidityDays) * 86400,
		Quantity:        quantity,
		UnitPrice:       money{Amount: unit, Currency: pricing.Currency},
		Total:           money{Amount: unit * int64(quantity), Currency: pricing.Currency},
		PricePerGb: money{
			Amount:   perGBOf(unit, bytes),
			Currency: pricing.Currency,
		},
		DesiredCode: vanity,
	})
}

// perGBOf is the quoted price expressed per gigabyte.
func perGBOf(minor, bytes int64) int64 {
	if bytes <= 0 {
		return 0
	}
	return minor * 1_000_000_000 / bytes
}

// ─── The code a customer wants ───────────────────────────────────────────

type codeAvailabilityResponse struct {
	Code      string `json:"code"`
	Available bool   `json:"available"`

	// Reason is one of taken, reserved, invalidFormat, profanity — the four
	// the app's CodeAvailability type names, and no others, because the app
	// switches on this string.
	Reason      string   `json:"reason,omitempty"`
	Suggestions []string `json:"suggestions"`
}

// reserved are vanity parts nobody may have.
//
// Not profanity — these are words that would let a card impersonate us.
// A code reading NLADMIN or NLSUPPORT handed to somebody in a support call
// is the kind of thing that works once and is expensive.
var reserved = map[string]bool{
	"ADMIN": true, "SUPPORT": true, "NETLINK": true, "STAFF": true,
	"TEST": true, "FREE": true, "REFUND": true, "HELP": true,
}

// vanityOf takes the NL off the front, if the caller left it on.
func vanityOf(typed string) string {
	v := strings.ToUpper(strings.TrimSpace(typed))
	v = strings.TrimPrefix(v, code.Prefix)
	return v
}

// checkVanity says whether a chosen vanity part can be used, and why not.
//
// ─── Six characters, not ten ─────────────────────────────────────────────
//
// The app's field says "4 to 10 characters" and its own validator allows
// ten. code.MaxVanity is six, and always has been. A customer typing seven
// is told by the app that his code is fine, and finds out otherwise at
// fulfilment — after paying, which is the one moment a refusal costs him
// rather than inconveniencing him.
//
// The server is right and the app is being corrected to match. Six is not
// arbitrary: a code is the whole credential here, there is no password
// beside it, and the eight random characters after the vanity part are the
// entire reason a code cannot be guessed. Letting a customer choose more of
// his own code is letting him choose a weaker one.
func checkVanity(vanity string) (bool, string) {
	if vanity == "" {
		return true, ""
	}
	if len(vanity) > code.MaxVanity {
		return false, "invalidFormat"
	}
	for _, r := range vanity {
		// The alphabet has no O or 0 and no I or 1, because somebody reads
		// these down a telephone.
		if !strings.ContainsRune(code.Alphabet, r) {
			return false, "invalidFormat"
		}
	}
	if reserved[vanity] {
		return false, "reserved"
	}
	return true, ""
}

func reasonText(reason string) string {
	switch reason {
	case "reserved":
		return "That code is kept for our own use. Please choose another."
	default:
		return "A code can be up to 6 letters or numbers, and cannot use " +
			"O, 0, I or 1."
	}
}

// suggest offers codes near what was asked for.
//
// Built from the requested letters rather than at random, because a
// suggestion a customer does not recognise is one he will not take.
func suggest(vanity string) []string {
	base := vanity
	for len(base) > 0 && !strings.ContainsRune(code.Alphabet, rune(base[0])) {
		base = base[1:]
	}

	// Keep only characters that are in the alphabet at all, then trim to a
	// length that leaves room to add to.
	var kept []rune
	for _, r := range strings.ToUpper(vanity) {
		switch r {
		case 'O', '0':
			kept = append(kept, 'Q') // the nearest shape that is allowed
		case 'I', '1':
			kept = append(kept, 'J')
		default:
			if strings.ContainsRune(code.Alphabet, r) {
				kept = append(kept, r)
			}
		}
	}
	if len(kept) > code.MaxVanity {
		kept = kept[:code.MaxVanity]
	}
	if len(kept) == 0 {
		return []string{"NL", "NL", "NL"}[:0]
	}

	stem := string(kept)
	out := []string{code.Prefix + stem}

	// Two variations, shorter and with a digit, both still inside the limit.
	if len(stem) > 3 {
		out = append(out, code.Prefix+stem[:len(stem)-1])
	}
	if len(stem) < code.MaxVanity {
		out = append(out, code.Prefix+stem+"7")
	}
	return out
}

func (h *QuoteHandler) codeAvailability(w http.ResponseWriter, r *http.Request) {
	typed := r.URL.Query().Get("code")
	vanity := vanityOf(typed)

	resp := codeAvailabilityResponse{
		Code:        code.Prefix + vanity,
		Suggestions: []string{},
	}

	if ok, reason := checkVanity(vanity); !ok {
		resp.Available = false
		resp.Reason = reason
		resp.Suggestions = suggest(vanity)
		OK(w, resp)
		return
	}

	// ─── Why nothing here asks whether the code is taken ─────────────────
	//
	// Because it cannot be. The vanity part is a PREFIX: code.Generate
	// returns NL + vanity + eight random characters, so two customers
	// choosing HASSAN get two different codes and neither collides.
	//
	// The app presently tells the customer "your code will be NLHASSAN",
	// which is not true — it will begin with it. The app is being corrected
	// to say so. This route stays because the app calls it and because
	// format and reserved words are real answers worth giving as he types.
	resp.Available = true
	OK(w, resp)
}
