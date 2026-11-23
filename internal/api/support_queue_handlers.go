package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The team's side of the help button.
//
// Customers have been filing tickets since migration 0023 and nobody could
// read them: there was no route, so the only way to find one was a database
// shell. A help button whose complaints go nowhere is worse than no help
// button, because the customer believes somebody is reading.
//
// Staff, not admin. Answering support is the most ordinary work there is and
// gating it behind the role that can also set an operator's revenue share
// would mean either nobody answers tickets or everybody is an admin.

// ticketSummaryResponse is one row of the queue.
//
// The customer's phone number is on the LIST and not one click away, because
// support's first action is almost always to call them back. That is a
// deliberate exposure of personal data to staff, and the justification is that
// the person whose number it is sent us a message asking to be contacted.
type ticketSummaryResponse struct {
	ID        string `json:"id"`
	Reference string `json:"reference"`
	Subject   string `json:"subject"`
	Category  string `json:"category"`
	Status    string `json:"status"`

	UserID   string `json:"userId"`
	FullName string `json:"fullName"`
	Phone    string `json:"phone"`
	UserRole string `json:"userRole"`

	HasOrder bool `json:"hasOrder"`
	HasCard  bool `json:"hasCard"`

	// WaitingHours is how long an open ticket has been waiting, rounded down.
	//
	// Computed here rather than in the browser so every reader agrees. A
	// dashboard that works it out from createdAt gets it wrong the moment
	// somebody's laptop clock is off, and the number it gets wrong is the one
	// deciding which customer has been ignored longest.
	WaitingHours int `json:"waitingHours"`

	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

type ticketDetailResponse struct {
	ticketSummaryResponse

	Body string `json:"body"`

	OrderID     string `json:"orderId,omitempty"`
	OrderStatus string `json:"orderStatus,omitempty"`
	CardID      string `json:"cardId,omitempty"`
	CardStatus  string `json:"cardStatus,omitempty"`

	// For the next agent. The app cannot render this — ApiTicket is four
	// fields — which is what keeps it internal.
	InternalNote string `json:"internalNote,omitempty"`

	// ScreenshotURL is a data URI, so the dashboard renders it from the
	// response it already has rather than making a second authenticated
	// request for an image tag. Omitted when the customer attached nothing,
	// which is most tickets.
	ScreenshotURL string `json:"screenshotUrl,omitempty"`
}

func toTicketSummary(t store.TicketSummary, now time.Time) ticketSummaryResponse {
	out := ticketSummaryResponse{
		ID:        t.ID.String(),
		Reference: t.Reference,
		Subject:   t.Subject,
		Category:  t.Category,
		Status:    t.Status,
		UserID:    t.UserID.String(),
		FullName:  t.FullName,
		Phone:     t.Phone,
		UserRole:  t.UserRole,
		HasOrder:  t.HasOrder,
		HasCard:   t.HasCard,
		CreatedAt: t.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: t.UpdatedAt.UTC().Format(time.RFC3339),
	}

	// Only while it is waiting. A resolved ticket's age is history, and
	// showing it as a waiting time puts a large red number next to work that
	// is finished.
	if t.Status != "resolved" {
		if h := int(now.Sub(t.CreatedAt).Hours()); h > 0 {
			out.WaitingHours = h
		}
	}
	return out
}

func toTicketDetail(d store.TicketDetail, now time.Time) ticketDetailResponse {
	out := ticketDetailResponse{
		ticketSummaryResponse: toTicketSummary(d.TicketSummary, now),
		Body:                  d.Body,
		OrderStatus:           d.OrderStatus,
		CardStatus:            d.CardStatus,
		InternalNote:          d.InternalNote,
		ScreenshotURL:         screenshotDataURI(d.Screenshot),
	}
	if d.OrderID != nil {
		out.OrderID = d.OrderID.String()
	}
	if d.CardID != nil {
		out.CardID = d.CardID.String()
	}
	return out
}

func (h *AdminHandler) listTickets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	status := strings.TrimSpace(q.Get("status"))
	if status != "" && !validTicketStatus(status) {
		FailWith(w, r, ValidationFailed, "That is not a ticket status.",
			map[string]string{"status": "must be open, pending or resolved"})
		return
	}

	category := strings.TrimSpace(q.Get("category"))
	if category != "" && !validTicketCategory(category) {
		FailWith(w, r, ValidationFailed, "That is not a ticket category.",
			map[string]string{"category": "is not valid"})
		return
	}

	list, next, err := h.store.Tickets(r.Context(), status, category,
		strings.TrimSpace(q.Get("search")), q.Get("cursor"), pageSizeOf(r))
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}

	now := time.Now()
	items := make([]ticketSummaryResponse, 0, len(list))
	for _, t := range list {
		items = append(items, toTicketSummary(t, now))
	}
	OK(w, page[ticketSummaryResponse]{Items: items, NextCursor: next})
}

func (h *AdminHandler) getTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "ticket")
	if !ok {
		return
	}

	d, err := h.store.Ticket(r.Context(), id)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toTicketDetail(d, time.Now()))
}

// ticketQueue is the badge, and the number that says whether support is
// keeping up.
//
// oldestOpenHours matters more than the count. A queue of five can sit at five
// for a month with the same five tickets in it and look perfectly healthy.
func (h *AdminHandler) ticketQueue(w http.ResponseWriter, r *http.Request) {
	c, err := h.store.TicketQueueCounts(r.Context())
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}

	out := map[string]any{
		"open":     c.Open,
		"pending":  c.Pending,
		"resolved": c.Resolved,
	}
	if !c.OldestOpenAt.IsZero() {
		out["oldestOpenAt"] = c.OldestOpenAt.UTC().Format(time.RFC3339)
		out["oldestOpenHours"] = int(time.Since(c.OldestOpenAt).Hours())
	}
	OK(w, out)
}

type setTicketStatusRequest struct {
	Status string `json:"status"`

	// Note is required to resolve. See store.Admin.SetTicketStatus for why.
	Note string `json:"note"`
}

func (h *AdminHandler) setTicketStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "ticket")
	if !ok {
		return
	}

	var body setTicketStatusRequest
	if !decode(w, r, &body) {
		return
	}

	if !validTicketStatus(body.Status) {
		FailWith(w, r, ValidationFailed, "That is not a ticket status.",
			map[string]string{"status": "must be open, pending or resolved"})
		return
	}

	// Checked here as well as in the store, so the agent gets a message about
	// the field rather than a generic refusal with the reason buried.
	if body.Status == "resolved" && strings.TrimSpace(body.Note) == "" {
		FailWith(w, r, ValidationFailed,
			"Say what was done before resolving a ticket.",
			map[string]string{"note": "is required when resolving"})
		return
	}

	d, err := h.store.SetTicketStatus(r.Context(), actorOf(r), id,
		body.Status, body.Note)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toTicketDetail(d, time.Now()))
}

func validTicketStatus(s string) bool {
	switch s {
	case "open", "pending", "resolved":
		return true
	}
	return false
}

// The same five the schema's CHECK allows. Duplicated deliberately rather than
// read from the database: a filter the database would refuse should be a 422
// naming the field, not a constraint violation that reads like a bug.
func validTicketCategory(s string) bool {
	switch s {
	case "account", "buying", "connecting", "payment", "supplier":
		return true
	}
	return false
}
