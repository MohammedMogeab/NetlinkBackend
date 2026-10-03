package api

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The team's side of operator access: creating the login, and deciding who gets
// to be an operator at all.
//
// Routes are registered in admin_handlers.go. The handlers live here because
// that file is already long and because these four things — contact, password,
// approve, reject — are one subject.

// ─── The operator's login ────────────────────────────────────────────────

type contactRequest struct {
	Phone    string `json:"phone"`
	FullName string `json:"fullName"`
	Password string `json:"password"`
}

func (h *AdminHandler) readContactRequest(w http.ResponseWriter, r *http.Request) (
	uuid.UUID, store.NewContact, []byte, bool) {

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We cannot find that operator.")
		return uuid.Nil, store.NewContact{}, nil, false
	}

	var req contactRequest
	if !jsonBody(w, r, &req) {
		return uuid.Nil, store.NewContact{}, nil, false
	}

	switch {
	case !strings.HasPrefix(req.Phone, "+"):
		Fail(w, r, ValidationFailed, "The phone number must start with + and a country code.")
		return uuid.Nil, store.NewContact{}, nil, false
	case strings.TrimSpace(req.FullName) == "":
		Fail(w, r, ValidationFailed, "A contact name is required.")
		return uuid.Nil, store.NewContact{}, nil, false
	case len(req.Password) < 8:
		Fail(w, r, ValidationFailed, "That password is too short. Use at least 8 characters.")
		return uuid.Nil, store.NewContact{}, nil, false
	}

	// The same hasher, at the same cost, as a customer's and a staff member's.
	// An operator account reads money; a cheaper hash here would make it the
	// easiest account in the system to attack.
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return uuid.Nil, store.NewContact{}, nil, false
	}

	// phone_hash exactly as registration computes it: SHA-256 of the E.164
	// number, unkeyed. Computed any other way the account is created and then
	// cannot sign in, which is the one thing it exists to do.
	sum := sha256.Sum256([]byte(req.Phone))

	return id, store.NewContact{
		Phone:        req.Phone,
		FullName:     strings.TrimSpace(req.FullName),
		PasswordHash: hash,
	}, sum[:], true
}

func (h *AdminHandler) createContact(w http.ResponseWriter, r *http.Request) {
	id, contact, phoneHash, ok := h.readContactRequest(w, r)
	if !ok {
		return
	}

	userID, err := h.store.LinkOperatorContact(r.Context(), actorOf(r), id, contact, phoneHash)
	if err != nil {
		h.failAccess(w, r, err)
		return
	}

	// The password is not echoed and not logged. Whoever created the account
	// tells the operator directly — the same rule as createStaff, and the
	// reason an SMS provider is the thing that finally makes this better.
	Created(w, map[string]string{
		"userId":   userID.String(),
		"fullName": contact.FullName,
	})
}

func (h *AdminHandler) replaceContact(w http.ResponseWriter, r *http.Request) {
	id, contact, phoneHash, ok := h.readContactRequest(w, r)
	if !ok {
		return
	}

	userID, err := h.store.ReplaceOperatorContact(r.Context(), actorOf(r), id, contact, phoneHash)
	if err != nil {
		h.failAccess(w, r, err)
		return
	}
	OK(w, map[string]string{
		"userId":   userID.String(),
		"fullName": contact.FullName,
	})
}

func (h *AdminHandler) getContact(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We cannot find that operator.")
		return
	}

	c, found, err := h.store.ContactOf(r.Context(), id)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	if !found {
		// 200 with a null, not 404. "This operator has no login" is a normal
		// answer to a normal question, and it is what the screen draws its
		// "create one" button from. A 404 here would be indistinguishable from
		// a mistyped operator id.
		OK(w, map[string]any{"contact": nil})
		return
	}

	OK(w, map[string]any{"contact": map[string]any{
		"userId":   c.UserID.String(),
		"fullName": c.FullName,
		"phone":    c.Phone,
		"status":   c.Status,
		"role":     c.Role,
	}})
}

type passwordRequest struct {
	Password string `json:"password"`
}

func (h *AdminHandler) resetContactPassword(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We cannot find that operator.")
		return
	}

	var req passwordRequest
	if !jsonBody(w, r, &req) {
		return
	}
	if len(req.Password) < 8 {
		Fail(w, r, ValidationFailed, "That password is too short. Use at least 8 characters.")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	if err := h.store.ResetOperatorContactPassword(r.Context(), actorOf(r), id, hash); err != nil {
		h.failAccess(w, r, err)
		return
	}
	OK(w, map[string]any{"reset": true})
}

// ─── Applications ────────────────────────────────────────────────────────

type applicationJSON struct {
	ID string `json:"id"`

	LegalName   string `json:"legalName"`
	ContactName string `json:"contactName"`
	Phone       string `json:"phone"`
	Email       string `json:"email,omitempty"`
	City        string `json:"city"`
	District    string `json:"district,omitempty"`

	Shops    int    `json:"shops"`
	Routers  int    `json:"routers"`
	Upstream string `json:"upstream,omitempty"`
	Note     string `json:"note,omitempty"`
	Locale   string `json:"locale"`

	Status     string  `json:"status"`
	OperatorID *string `json:"operatorId"`

	ReviewedAt *string `json:"reviewedAt"`
	ReviewNote string  `json:"reviewNote,omitempty"`

	CreatedAt string `json:"createdAt"`

	// WaitingDays is how long this applicant has been waiting for a call. On
	// the screen it is the only column that sorts the queue into the order the
	// team should actually work it.
	WaitingDays int `json:"waitingDays"`
}

func toApplication(a store.Application, now time.Time) applicationJSON {
	out := applicationJSON{
		ID:          a.ID.String(),
		LegalName:   a.LegalName,
		ContactName: a.ContactName,
		Phone:       a.Phone,
		Email:       a.Email,
		City:        a.City,
		District:    a.District,
		Shops:       a.Shops,
		Routers:     a.Routers,
		Upstream:    a.Upstream,
		Note:        a.Note,
		Locale:      a.Locale,
		Status:      a.Status,
		ReviewNote:  a.ReviewNote,
		CreatedAt:   a.CreatedAt.Format(time.RFC3339),
		WaitingDays: int(now.Sub(a.CreatedAt).Hours() / 24),
	}
	if a.OperatorID != nil {
		s := a.OperatorID.String()
		out.OperatorID = &s
	}
	if a.ReviewedAt != nil {
		s := a.ReviewedAt.Format(time.RFC3339)
		out.ReviewedAt = &s
	}
	return out
}

func (h *AdminHandler) listApplications(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	switch status {
	case "", "new", "contacted", "approved", "rejected":
	default:
		Fail(w, r, ValidationFailed,
			"status must be new, contacted, approved or rejected.")
		return
	}

	list, err := h.store.ListApplications(r.Context(), status)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}

	now := time.Now()
	out := make([]applicationJSON, 0, len(list))
	for _, a := range list {
		out = append(out, toApplication(a, now))
	}
	OK(w, map[string]any{"applications": out})
}

type contactedRequest struct {
	Note string `json:"note"`
}

func (h *AdminHandler) markContacted(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We cannot find that application.")
		return
	}
	var req contactedRequest
	if !jsonBody(w, r, &req) {
		return
	}
	if len(req.Note) > 2000 {
		Fail(w, r, ValidationFailed, "That note is too long.")
		return
	}

	if err := h.store.MarkApplicationContacted(r.Context(), actorOf(r), id, req.Note); err != nil {
		h.failAccess(w, r, err)
		return
	}
	OK(w, map[string]any{"status": "contacted"})
}

type approveRequest struct {
	// LegalName as the reviewer corrected it. Required, and deliberately not
	// defaulted to what the applicant typed: this is the name that goes on
	// every invoice we ever pay them, and reading it once on purpose is the
	// cheapest check in the whole flow.
	LegalName string `json:"legalName"`

	// RateMinorPerGB may be zero, meaning the price is not agreed yet. An
	// operator without a rate simply cannot be invoiced — compute() refuses the
	// month rather than billing it at nothing — so leaving it open is safe.
	RateMinorPerGB int64 `json:"rateMinorPerGb"`

	ContactName string `json:"contactName"`
	Phone       string `json:"phone"`
	Password    string `json:"password"`

	Note string `json:"note"`
}

// approveApplication creates the operator and their login in one transaction.
//
// Sites and routers are not created from the form. "shops: 3" is a claim typed
// by a stranger, and three sites called "shop 1", "shop 2" and "shop 3" is data
// somebody has to clean up before the first router can be enrolled.
func (h *AdminHandler) approveApplication(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We cannot find that application.")
		return
	}

	var req approveRequest
	if !jsonBody(w, r, &req) {
		return
	}

	switch {
	case strings.TrimSpace(req.LegalName) == "":
		Fail(w, r, ValidationFailed, "A legal name is required.")
		return
	case !strings.HasPrefix(req.Phone, "+"):
		Fail(w, r, ValidationFailed, "The phone number must start with + and a country code.")
		return
	case strings.TrimSpace(req.ContactName) == "":
		Fail(w, r, ValidationFailed, "A contact name is required.")
		return
	case len(req.Password) < 8:
		Fail(w, r, ValidationFailed, "That password is too short. Use at least 8 characters.")
		return
	case req.RateMinorPerGB < 0:
		Fail(w, r, ValidationFailed, "A rate cannot be negative.")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	sum := sha256.Sum256([]byte(req.Phone))

	operatorID, userID, err := h.store.ApproveApplication(r.Context(), actorOf(r),
		store.Approval{
			ApplicationID:  id,
			LegalName:      strings.TrimSpace(req.LegalName),
			RateMinorPerGB: req.RateMinorPerGB,
			Contact: store.NewContact{
				Phone:        req.Phone,
				FullName:     strings.TrimSpace(req.ContactName),
				PasswordHash: hash,
			},
			PhoneHash: sum[:],
			Note:      req.Note,
		})
	if err != nil {
		h.failAccess(w, r, err)
		return
	}

	Created(w, map[string]string{
		"operatorId": operatorID.String(),
		"userId":     userID.String(),
	})
}

type rejectRequest struct {
	Reason string `json:"reason"`
}

func (h *AdminHandler) rejectApplication(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We cannot find that application.")
		return
	}
	var req rejectRequest
	if !jsonBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		// Required, because a rejected row with no reason cannot answer the
		// phone call it causes, and the applicant is a shop owner who will ring.
		Fail(w, r, ValidationFailed, "Please say why, so we can answer if they call.")
		return
	}
	if len(req.Reason) > 2000 {
		Fail(w, r, ValidationFailed, "That reason is too long.")
		return
	}

	if err := h.store.RejectApplication(r.Context(), actorOf(r), id, req.Reason); err != nil {
		h.failAccess(w, r, err)
		return
	}
	OK(w, map[string]any{"status": "rejected"})
}

// failAccess maps the errors these routes add, then falls through to the shared
// admin mapper for everything else.
func (h *AdminHandler) failAccess(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNoApplication):
		Fail(w, r, NotFound, "We cannot find that application.")
	case errors.Is(err, store.ErrAlreadyReviewed):
		// 409. Nothing about the request was wrong — somebody else decided it
		// first, and the right next step is to open what they did.
		Fail(w, r, Conflict, "That application has already been decided.")
	case errors.Is(err, store.ErrContactAlreadySet):
		Fail(w, r, Conflict,
			"This operator already has a login. Replace it instead of creating another.")
	case errors.Is(err, store.ErrContactNotSet):
		Fail(w, r, Conflict, "This operator has no login yet. Create one first.")
	case errors.Is(err, store.ErrUserIsNotAvailable):
		Fail(w, r, Conflict, "That account is not an operator login.")
	default:
		h.failAdmin(w, r, err)
	}
}
