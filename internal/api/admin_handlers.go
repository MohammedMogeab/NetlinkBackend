package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The team's side of the system, over HTTP.
//
// ─── What this replaces ──────────────────────────────────────────────────
//
// An SSH login on the server, for everybody who needed to add an operator or
// enrol a router. That server holds every RADIUS secret and every access-code
// key in the country, so "can add a shop" and "can read every secret we have"
// were the same permission. It is not a permission that can be taken back
// later, either: once three people have root, the fourth is an argument.
//
// So: a token, a role, and a row in audit_log for every write. The same rules as
// the command-line tools, because both call store.Admin and internal/provision
// rather than holding their own SQL.
//
// ─── Who can do what ─────────────────────────────────────────────────────
//
//	staff   sites, routers, and reading everything
//	admin   operators, packages, logins, and the audit log
//
// The line is not seniority, it is money. Setting an operator's cost per GB
// decides how much we pay them every month, and issuing a statement decides
// what we actually owe; creating a login decides who can do any of this at
// all. Enrolling a router is field work and happens every week.
//
// Reading the audit log is admin because it carries every action anybody took,
// which is the record staff would have a reason to want edited.

// AdminEnroller is the part of provision.Enroller these routes use.
//
// An interface so this package does not have to build one — an Enroller needs
// IPAM, a vault and the server's own tunnel details, and assembling those is
// main's job, not a handler's.
type AdminEnroller interface {
	Enrol(ctx context.Context, actor audit.Actor, req provision.Request) (provision.Enrolment, error)
	Confirm(ctx context.Context, actor audit.Actor, routerID uuid.UUID, publicKey string) error
	GoLive(ctx context.Context, actor audit.Actor, routerID uuid.UUID) error
}

type AdminHandler struct {
	store *store.Admin

	// enrol is nil when the server was started without the provisioning
	// configuration. The router routes are then not registered at all, rather
	// than registered and failing — a route that exists and always returns 500
	// is a route somebody debugs for an hour.
	enrol AdminEnroller

	log *slog.Logger
}

func NewAdminHandler(s *store.Admin, enrol AdminEnroller, log *slog.Logger) *AdminHandler {
	return &AdminHandler{store: s, enrol: enrol, log: log}
}

// Register attaches the admin routes.
//
// idem may be nil, in which case Idempotency-Key is not honoured. It is passed
// in rather than reached for, so that a deployment without it is a visible
// decision in main and not a silent difference in behaviour.
func (h *AdminHandler) Register(mux *http.ServeMux, verifier Verifier,
	idem IdempotencyStore, m *metrics.Registry) {

	authed := Authenticated(verifier)

	// Idempotency sits inside Authenticated, because keys are scoped per user
	// and there is no user before the token is read.
	write := func(next http.Handler) http.Handler {
		if idem == nil {
			return next
		}
		return Idempotent(idem, m, h.log)(next)
	}

	// Two independent questions, and both must be answered here.
	//
	// RequireAnyRole asks who the caller is: staff may do operational work,
	// admin may do everything staff may. Listed, not inferred.
	//
	// RequireAudience asks where their token came from. A staff member who
	// signs into the phone app is still staff, so the role check alone would
	// let that phone reach POST /v1/admin/routers — which answers with the
	// RADIUS shared secret and the tunnel preshared key in the clear. The
	// console audience is the one that may be here.
	console := func(next http.Handler) http.Handler {
		return RequireAudience(auth.AudienceConsole)(next)
	}
	staff := func(next http.Handler) http.Handler {
		return authed(console(RequireAnyRole("staff", "admin")(next)))
	}
	admin := func(next http.Handler) http.Handler {
		return authed(console(RequireAnyRole("admin")(next)))
	}

	// perm narrows a staff route to the staff who have been granted it.
	//
	// Always wrapped INSIDE staff(), never instead of it. The role check is
	// what keeps a customer or an app token out; this only decides which
	// staff member. If somebody later deletes a perm() by accident the worst
	// case is a staff member keeping access they already had — whereas
	// deleting the staff() would open the route to anybody signed in.
	perm := func(p Permission) func(http.Handler) http.Handler {
		notePermissionInUse(p)
		return RequirePermission(h.store, h.log, p)
	}

	// ─── Operators ───────────────────────────────────────────────────────
	mux.Handle("POST /v1/admin/operators",
		staff(perm(PermOperatorsWrite)(write(http.HandlerFunc(h.createOperator)))))
	mux.Handle("GET /v1/admin/operators",
		staff(perm(PermOperatorsRead)(http.HandlerFunc(h.listOperators))))
	mux.Handle("GET /v1/admin/operators/{id}",
		staff(perm(PermOperatorsRead)(http.HandlerFunc(h.getOperator))))
	mux.Handle("PATCH /v1/admin/operators/{id}",
		staff(perm(PermOperatorsWrite)(write(http.HandlerFunc(h.updateOperator)))))

	// What we pay per GB. Admin to set, because it decides every invoice we
	// ever pay — the same line revenue share was on. Staff may read it, since
	// the list and detail screens they already use show it.
	mux.Handle("POST /v1/admin/operators/{id}/rates",
		staff(perm(PermOperatorsWrite)(write(http.HandlerFunc(h.setOperatorRate)))))
	mux.Handle("GET /v1/admin/operators/{id}/rates",
		staff(perm(PermOperatorsRead)(http.HandlerFunc(h.listOperatorRates))))

	// ─── The operator's own login ────────────────────────────────────────
	//
	// admin, not staff. This is the only way the 'operator' role can be
	// granted — registration clamps to customer and SetUserRole cannot reach it
	// — and what it grants is the right to read what we owe somebody. Reading
	// who the contact is stays staff, because support answers "can he log in?"
	// twice a week.
	mux.Handle("GET /v1/admin/operators/{id}/contact",
		staff(perm(PermOperatorsRead)(http.HandlerFunc(h.getContact))))
	mux.Handle("POST /v1/admin/operators/{id}/contact",
		staff(perm(PermOperatorsWrite)(write(http.HandlerFunc(h.createContact)))))
	mux.Handle("PUT /v1/admin/operators/{id}/contact",
		staff(perm(PermOperatorsWrite)(write(http.HandlerFunc(h.replaceContact)))))
	mux.Handle("POST /v1/admin/operators/{id}/contact/password",
		staff(perm(PermOperatorsCredential)(write(http.HandlerFunc(h.resetContactPassword)))))

	// ─── Requests to join, from the public form ──────────────────────────
	//
	// Reading and ringing them is staff: it is the daily work. Deciding is
	// admin, because approving creates an operator, a price and a login in one
	// action.
	mux.Handle("GET /v1/admin/applications",
		staff(perm(PermApplicationsRead)(http.HandlerFunc(h.listApplications))))
	mux.Handle("POST /v1/admin/applications/{id}/contacted",
		staff(perm(PermApplicationsWrite)(write(http.HandlerFunc(h.markContacted)))))
	mux.Handle("POST /v1/admin/applications/{id}/approve",
		staff(perm(PermApplicationsDecide)(write(http.HandlerFunc(h.approveApplication)))))
	mux.Handle("POST /v1/admin/applications/{id}/reject",
		staff(perm(PermApplicationsDecide)(write(http.HandlerFunc(h.rejectApplication)))))

	// ─── Statements — what we owe ────────────────────────────────────────
	//
	// Issuing is admin: it freezes a number the company will pay, and it cannot
	// be undone. Previewing and reading are staff, because checking a month
	// before it is issued is ordinary work and seeing an issued one is how
	// support answers an operator's question.
	mux.Handle("GET /v1/admin/operators/{id}/statements/preview",
		staff(perm(PermStatementsRead)(http.HandlerFunc(h.previewStatement))))
	mux.Handle("POST /v1/admin/operators/{id}/statements",
		staff(perm(PermStatementsWrite)(write(http.HandlerFunc(h.issueStatement)))))
	// ─── The support queue ───────────────────────────────────────────────
	//
	// Staff, not admin. Answering support is the most ordinary work there is,
	// and gating it behind the role that can also set an operator's revenue
	// share means either nobody answers tickets or everybody is an admin.
	//
	// Writes go through `write`, like every other admin write, so a dashboard
	// that retries a failed status change cannot resolve a ticket twice.
	mux.Handle("GET /v1/admin/support/queue",
		staff(perm(PermSupportRead)(http.HandlerFunc(h.ticketQueue))))
	mux.Handle("GET /v1/admin/support/tickets",
		staff(perm(PermSupportRead)(http.HandlerFunc(h.listTickets))))
	mux.Handle("GET /v1/admin/support/tickets/{id}",
		staff(perm(PermSupportRead)(http.HandlerFunc(h.getTicket))))
	mux.Handle("PATCH /v1/admin/support/tickets/{id}",
		staff(perm(PermSupportWrite)(write(http.HandlerFunc(h.setTicketStatus)))))

	mux.Handle("GET /v1/admin/statements",
		staff(perm(PermStatementsRead)(http.HandlerFunc(h.listStatements))))
	mux.Handle("GET /v1/admin/statements/{id}",
		staff(perm(PermStatementsRead)(http.HandlerFunc(h.getStatement))))
	mux.Handle("PATCH /v1/admin/statements/{id}",
		staff(perm(PermStatementsWrite)(write(http.HandlerFunc(h.patchStatement)))))

	// Recording what the operator invoiced. admin, because the number it is
	// compared against decides what we pay, and because a claim entered wrong
	// makes a real disagreement look like agreement.
	mux.Handle("PUT /v1/admin/statements/{id}/claim",
		staff(perm(PermStatementsWrite)(write(http.HandlerFunc(h.recordClaim)))))

	// ─── Sites ───────────────────────────────────────────────────────────
	mux.Handle("POST /v1/admin/sites",
		staff(perm(PermSitesWrite)(write(http.HandlerFunc(h.createSite)))))
	mux.Handle("GET /v1/admin/sites",
		staff(perm(PermSitesRead)(http.HandlerFunc(h.listSites))))

	// ─── Routers ─────────────────────────────────────────────────────────
	mux.Handle("GET /v1/admin/routers",
		staff(perm(PermRoutersRead)(http.HandlerFunc(h.listRouters))))
	mux.Handle("GET /v1/admin/routers/{id}",
		staff(perm(PermRoutersRead)(http.HandlerFunc(h.getRouter))))

	if h.enrol != nil {
		mux.Handle("POST /v1/admin/routers",
			staff(perm(PermRoutersWrite)(write(http.HandlerFunc(h.enrolRouter)))))
		mux.Handle("POST /v1/admin/routers/{id}/confirm",
			staff(perm(PermRoutersWrite)(write(http.HandlerFunc(h.confirmRouter)))))
		mux.Handle("POST /v1/admin/routers/{id}/golive",
			staff(perm(PermRoutersWrite)(write(http.HandlerFunc(h.goLiveRouter)))))
	} else {
		h.log.Warn("router enrolment over HTTP is off: the provisioning " +
			"configuration is not set, so POST /v1/admin/routers is not registered")
	}

	// ─── Packages ────────────────────────────────────────────────────────
	mux.Handle("POST /v1/admin/packages",
		staff(perm(PermPackagesWrite)(write(http.HandlerFunc(h.createPackage)))))
	mux.Handle("GET /v1/admin/packages",
		staff(perm(PermPackagesRead)(http.HandlerFunc(h.listPackages))))
	mux.Handle("POST /v1/admin/packages/{id}/retire",
		staff(perm(PermPackagesRetire)(write(http.HandlerFunc(h.retirePackage)))))

	// ─── Customers ───────────────────────────────────────────────────────
	//
	// staff, not admin. Support cannot answer "where did my gigabytes go"
	// without seeing the cards, and the queue already hands staff the
	// customer's name, phone and card id — this stays on that line and goes
	// no further. Notably it does NOT return the code: there is no password
	// in this system, so the code is the whole credential, and a staff member
	// who could read one could use that customer's internet indistinguishably
	// from the customer.
	mux.Handle("GET /v1/admin/users",
		staff(perm(PermUsersRead)(http.HandlerFunc(h.listCustomers))))
	mux.Handle("GET /v1/admin/users/{id}",
		staff(perm(PermUsersRead)(http.HandlerFunc(h.getCustomer))))

	// ─── Broadcasts ──────────────────────────────────────────────────────
	//
	// staff with notifications.send, not admin. The decision about who may
	// send is exactly what the permission is for, and making it admin-only
	// would mean every marketing message needs an administrator — which ends
	// with somebody being made an admin so they can do their job.
	//
	// The preview carries the same permission as the send. Knowing how many
	// customers would receive a given message is a business figure, and
	// there is no reason to let somebody read it who cannot act on it.
	mux.Handle("POST /v1/admin/notifications/preview",
		staff(perm(PermNotificationsSend)(http.HandlerFunc(h.previewBroadcast))))
	mux.Handle("POST /v1/admin/notifications",
		staff(perm(PermNotificationsSend)(write(http.HandlerFunc(h.sendBroadcast)))))

	// ─── Permissions ─────────────────────────────────────────────────────
	//
	// admin for all three, and not negotiable: whoever can grant permissions
	// can grant themselves anything. Reading the catalogue is admin too — a
	// staff member cannot usefully act on a list of things they are not
	// allowed to ask for, and the descriptions name what each one exposes.
	// One operator in depth: usage by day, by hour, by router, and who drove
	// the bill. operators.read opens the screen; finance.read is what adds the
	// cost column to it, and is checked on the finance endpoint that supplies
	// it rather than here.
	mux.Handle("GET /v1/admin/operators/{id}/usage",
		staff(perm(PermOperatorsRead)(http.HandlerFunc(h.operatorUsage))))
	mux.Handle("GET /v1/admin/operators/{id}/customers",
		staff(perm(PermUsersRead)(http.HandlerFunc(h.operatorCustomers))))

	// Where one customer's data went, and what it cost us against what they
	// paid. finance.read, not users.read: this is the margin on a person.
	mux.Handle("GET /v1/admin/users/{id}/usage",
		staff(perm(PermFinanceRead)(http.HandlerFunc(h.customerUsage))))

	// What a gigabyte of card balance is worth.
	//
	// Reading it is finance.read; changing it is admin, and not negotiable.
	// This one number decides what every customer in the country receives for
	// their money, and the undo is the same endpoint — so it sits with the
	// other things only an admin may do.
	// What a custom package sells for. Reading it is finance.read — it shows
	// the cost beside the price — and changing it is packages.write, because
	// it is a price and whoever sets package prices sets this one.
	mux.Handle("GET /v1/admin/custom-pricing",
		staff(perm(PermFinanceRead)(http.HandlerFunc(h.customPricing))))
	mux.Handle("PUT /v1/admin/custom-pricing",
		staff(perm(PermPackagesWrite)(write(http.HandlerFunc(h.setCustomPricing)))))

	// Correcting a package price, which nothing could do until now: packages
	// had create and retire and nothing between, so a mistyped price could
	// only be retired and replaced.
	mux.Handle("PATCH /v1/admin/packages/{id}/price",
		staff(perm(PermPackagesWrite)(write(http.HandlerFunc(h.setPackagePrice)))))

	// Everything about a package except its price and whether it is on sale.
	//
	// Until this existed a package could only be created and retired, so a
	// wrong number typed at creation was permanent. That is not a theory:
	// one package carried a ten-minute re-login interval for six weeks
	// because there was no way to change it, and the eventual fix was an
	// UPDATE run by hand against production.
	mux.Handle("PATCH /v1/admin/packages/{id}",
		staff(perm(PermPackagesWrite)(write(http.HandlerFunc(h.updatePackage)))))

	mux.Handle("GET /v1/admin/billing-policy",
		staff(perm(PermFinanceRead)(http.HandlerFunc(h.billingPolicy))))
	mux.Handle("PUT /v1/admin/billing-policy",
		admin(write(http.HandlerFunc(h.setBillingPolicy))))

	// ─── The money ───────────────────────────────────────────────────────
	//
	// Its own permission, separate from statements.read, because this is the
	// one screen that shows what the company makes. A bookkeeper can be given
	// the ability to issue and chase invoices without being shown the margin
	// on every package and what every operator is paid.
	mux.Handle("GET /v1/admin/finance",
		staff(perm(PermFinanceRead)(http.HandlerFunc(h.finance))))

	// Any console account may ask what it is allowed to do. Guarding this
	// with a permission would be the loop that leaves a new staff member
	// with a blank dashboard and no way to find out why.
	mux.Handle("GET /v1/admin/me",
		staff(http.HandlerFunc(h.whoAmI)))

	mux.Handle("GET /v1/admin/permissions",
		admin(http.HandlerFunc(h.listPermissions)))
	mux.Handle("GET /v1/admin/users/{id}/permissions",
		admin(http.HandlerFunc(h.getPermissions)))
	mux.Handle("PUT /v1/admin/users/{id}/permissions",
		admin(write(http.HandlerFunc(h.setPermissions))))

	// ─── Logins ──────────────────────────────────────────────────────────
	mux.Handle("POST /v1/admin/staff",
		admin(write(http.HandlerFunc(h.createStaff))))

	// admin, not staff, and for the same reason as packages: this is money.
	// A supplier sees wholesale prices, which is our margin.
	mux.Handle("POST /v1/admin/users/{id}/role",
		admin(write(http.HandlerFunc(h.setUserRole))))

	// ─── The audit log ───────────────────────────────────────────────────
	mux.Handle("GET /v1/admin/audit",
		admin(http.HandlerFunc(h.listAudit)))
	mux.Handle("GET /v1/admin/audit/verify",
		admin(http.HandlerFunc(h.verifyAudit)))
}

// actorOf builds the audit actor from the token that reached this handler.
//
// The role from the token, not a guess: a staff token and an admin token are
// different actors doing the same action, and a report that cannot tell them
// apart cannot answer "who was allowed to do this".
// Not a method: the order handler needs the same actor, and a copy of this in
// two files is how the two drift apart.
func actorOf(r *http.Request) audit.Actor {
	id := UserIDOf(r.Context())
	a := audit.Actor{ID: &id, Type: audit.ActorStaff}

	// Both staff and admin are recorded as staff actors: audit.ActorStaff means
	// "a person on our team", and the role at the time is a separate question
	// the users table answers. Inventing an "admin" actor type would make every
	// report that filters for staff quietly miss the admins.
	a.Reason = reasonOf(r)
	return a
}

// reasonOf reads an optional X-Reason header.
//
// Free text, for the actions a human chose to take. "Operator asked for the
// router to be moved" is worth more in six months than knowing only that it was
// moved. A header rather than a body field so it works on every route including
// the ones with no body.
func reasonOf(r *http.Request) string {
	v := strings.TrimSpace(r.Header.Get("X-Reason"))
	if len(v) > 500 {
		v = v[:500]
	}
	if !printable(v) {
		return ""
	}
	return v
}

// ─── Operators ───────────────────────────────────────────────────────────

type operatorRequest struct {
	LegalName string `json:"legalName"`

	// RateMinorPerGb is what we pay this operator per GB, in minor units per
	// 10^9 bytes. 15000 is 150.00 YER per GB. Only honoured on create, as the
	// starting rate; afterwards a rate is a dated row of its own, so changing
	// one goes through POST /operators/{id}/rates rather than a PATCH.
	//
	// It replaced revenueShareBps, which could not express this business at all:
	// we buy bandwidth per GB rather than share revenue, and a percentage cannot
	// hold "150 YER per GB".
	RateMinorPerGb *int64  `json:"rateMinorPerGb"`
	RateFrom       string  `json:"rateFrom"`
	Status         *string `json:"status"`
}

type operatorResponse struct {
	ID        string `json:"id"`
	LegalName string `json:"legalName"`
	Status    string `json:"status"`

	// RateMinorPerGb is the rate in force today, omitted when none has been
	// agreed. Omitted rather than zero on purpose: an operator with no rate
	// cannot be invoiced, and a zero would render as a real price of nothing.
	RateMinorPerGb *int64 `json:"rateMinorPerGb,omitempty"`

	Sites       int    `json:"sites"`
	Routers     int    `json:"routers"`
	OnboardedAt string `json:"onboardedAt,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

func toOperator(o store.Operator) operatorResponse {
	out := operatorResponse{
		ID:             o.ID.String(),
		LegalName:      o.LegalName,
		Status:         o.Status,
		RateMinorPerGb: o.RateMinorPerGB,
		Sites:          o.Sites,
		Routers:        o.Routers,
		CreatedAt:      rfc3339(o.CreatedAt),
	}
	if o.OnboardedAt != nil {
		out.OnboardedAt = rfc3339(*o.OnboardedAt)
	}
	return out
}

func (h *AdminHandler) createOperator(w http.ResponseWriter, r *http.Request) {
	var req operatorRequest
	if !jsonBody(w, r, &req) {
		return
	}

	in := store.NewOperator{LegalName: req.LegalName}
	if req.RateMinorPerGb != nil {
		in.RateMinorPerGB = *req.RateMinorPerGb
	}
	if req.RateFrom != "" {
		from, err := parseBillingDate(req.RateFrom)
		if err != nil {
			Fail(w, r, ValidationFailed, err.Error())
			return
		}
		in.RateFrom = from
	}

	op, err := h.store.CreateOperator(r.Context(), actorOf(r), in)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	Created(w, toOperator(op))
}

func (h *AdminHandler) updateOperator(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "operator")
	if !ok {
		return
	}

	var req operatorRequest
	if !jsonBody(w, r, &req) {
		return
	}

	// A rate is not patchable. Silently ignoring one sent here would look like
	// it worked and change nothing, which on a number that decides every invoice
	// is the worst of the three options.
	if req.RateMinorPerGb != nil {
		Fail(w, r, ValidationFailed,
			"a rate applies from a date, so it cannot be changed here; "+
				"POST /v1/admin/operators/{id}/rates instead")
		return
	}

	patch := store.OperatorPatch{Status: req.Status}
	if req.LegalName != "" {
		patch.LegalName = &req.LegalName
	}

	op, err := h.store.UpdateOperator(r.Context(), actorOf(r), id, patch)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toOperator(op))
}

// ─── What we pay per GB ──────────────────────────────────────────────────

type rateRequest struct {
	// MinorPerGb is minor units per 10^9 bytes. 15000 is 150.00 YER per GB.
	MinorPerGb int64 `json:"minorPerGb"`

	// AcknowledgeAboveRetail agrees to a rate that costs more per gigabyte
	// than the cheapest package sells one for.
	//
	// Without it such a rate is refused, naming both numbers. With it the rate
	// is agreed and the audit row records that somebody knowingly signed a
	// loss-making price — which is a real thing to want (expensive backhaul in
	// a new area, an agreement signed before a price change) and should cost a
	// deliberate click rather than being possible by accident.
	AcknowledgeAboveRetail bool `json:"acknowledgeAboveRetail"`

	// EffectiveFrom is a date, YYYY-MM-DD, in Asia/Aden. Empty means today.
	//
	// A date and not a timestamp because a price changes on a day boundary, not
	// at a moment, and because billing months are Asia/Aden months — a boundary
	// taken in UTC puts three hours of usage in the wrong month.
	EffectiveFrom string `json:"effectiveFrom"`

	Note string `json:"note"`
}

type rateResponse struct {
	ID            string `json:"id"`
	OperatorID    string `json:"operatorId"`
	MinorPerGb    int64  `json:"minorPerGb"`
	Currency      string `json:"currency"`
	EffectiveFrom string `json:"effectiveFrom"`
	Note          string `json:"note,omitempty"`
	CreatedAt     string `json:"createdAt"`
}

func toRate(r store.Rate) rateResponse {
	return rateResponse{
		ID:            r.ID.String(),
		OperatorID:    r.OperatorID.String(),
		MinorPerGb:    r.MinorPerGB,
		Currency:      r.Currency,
		EffectiveFrom: r.EffectiveFrom.Format("2006-01-02"),
		Note:          r.Note,
		CreatedAt:     rfc3339(r.CreatedAt),
	}
}

// parseBillingDate reads a YYYY-MM-DD date as a civil date in Asia/Aden.
//
// Parsed in the billing location, not UTC. "2026-10-01" parsed as UTC is
// 03:00 on the 1st in Aden, which puts a rate change three hours late and, on
// the first of a month, in the wrong billing period entirely.
func parseBillingDate(s string) (time.Time, error) {
	loc, err := billing.Location()
	if err != nil {
		return time.Time{}, err
	}
	d, err := time.ParseInLocation("2006-01-02", s, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf(
			"%q is not a date; use YYYY-MM-DD", s)
	}
	return d, nil
}

func (h *AdminHandler) setOperatorRate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "operator")
	if !ok {
		return
	}

	var req rateRequest
	if !jsonBody(w, r, &req) {
		return
	}

	from := store.Today()
	if req.EffectiveFrom != "" {
		parsed, err := parseBillingDate(req.EffectiveFrom)
		if err != nil {
			Fail(w, r, ValidationFailed, err.Error())
			return
		}
		from = parsed
	}

	rate, err := h.store.SetOperatorRate(r.Context(), actorOf(r), id,
		req.MinorPerGb, from, req.Note, req.AcknowledgeAboveRetail)
	if err != nil {
		// Both numbers, not just a refusal. "Too high" sends somebody to read
		// the code; "340 against a ceiling of 150 set by '1 giga' at 200 YER"
		// tells them which of the two to change.
		if ceiling, ok := store.AboveRetail(err); ok {
			FailWith(w, r, ValidationFailed, err.Error(), map[string]string{
				"rateMinorPerGb":    strconv.FormatInt(ceiling.RateMinorPerGB, 10),
				"ceilingMinorPerGb": strconv.FormatInt(ceiling.CeilingMinorPerGB, 10),
				"packageName":       ceiling.PackageName,
				"packagePriceMinor": strconv.FormatInt(ceiling.PackagePriceMinor, 10),
			})
			return
		}
		h.failAdmin(w, r, err)
		return
	}
	Created(w, toRate(rate))
}

func (h *AdminHandler) listOperatorRates(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "operator")
	if !ok {
		return
	}

	list, err := h.store.OperatorRates(r.Context(), id)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}

	out := make([]rateResponse, 0, len(list))
	for _, rt := range list {
		out = append(out, toRate(rt))
	}
	OK(w, map[string]any{"rates": out})
}

// ─── Statements ──────────────────────────────────────────────────────────

type statementResponse struct {
	ID           string `json:"id,omitempty"`
	OperatorID   string `json:"operatorId"`
	OperatorName string `json:"operatorName"`

	// Period is the billing month as YYYY-MM. PeriodStart and PeriodEnd are the
	// half-open day range it covers, in Asia/Aden, so a reader never has to
	// guess whether the last day is included.
	Period      string `json:"period"`
	PeriodStart string `json:"periodStart"`
	PeriodEnd   string `json:"periodEnd"`

	TotalBytes  int64  `json:"totalBytes"`
	AmountMinor int64  `json:"amountMinor"`
	Currency    string `json:"currency"`

	// UnattributedBytes is traffic we could not charge to any card. Not part of
	// the amount; we owe it either way.
	UnattributedBytes int64 `json:"unattributedBytes"`

	// Issued is false for a preview, which is computed live and stored nowhere.
	// Without it a preview and an invoice look identical in a response body.
	Issued bool `json:"issued"`

	// ─── What the operator says ──────────────────────────────────────────
	//
	// Absent means they have not invoiced yet, which is not the same as claiming
	// zero: one is waiting, the other is a disagreement. The drift fields are
	// absent for the same reason — there is nothing to compare against.
	ClaimedBytes       *int64   `json:"claimedBytes,omitempty"`
	ClaimedAmountMinor *int64   `json:"claimedAmountMinor,omitempty"`
	ClaimRecordedAt    string   `json:"claimRecordedAt,omitempty"`
	ClaimNote          string   `json:"claimNote,omitempty"`
	DriftBytes         *int64   `json:"driftBytes,omitempty"`
	DriftPercent       *float64 `json:"driftPercent,omitempty"`
	DriftAmountMinor   *int64   `json:"driftAmountMinor,omitempty"`

	Status   string `json:"status,omitempty"`
	IssuedAt string `json:"issuedAt,omitempty"`
	PaidAt   string `json:"paidAt,omitempty"`
	Note     string `json:"note,omitempty"`

	Lines []statementLineResponse `json:"lines,omitempty"`
}

type statementLineResponse struct {
	Day         string `json:"day"`
	RouterID    string `json:"routerId"`
	RouterName  string `json:"routerName"`
	InBytes     int64  `json:"inBytes"`
	OutBytes    int64  `json:"outBytes"`
	MinorPerGb  int64  `json:"minorPerGb"`
	AmountMinor int64  `json:"amountMinor"`
}

func toStatement(s store.Statement) statementResponse {
	out := statementResponse{
		OperatorID:        s.OperatorID.String(),
		OperatorName:      s.OperatorName,
		Period:            s.PeriodStart.Format("2006-01"),
		PeriodStart:       s.PeriodStart.Format("2006-01-02"),
		PeriodEnd:         s.PeriodEnd.Format("2006-01-02"),
		TotalBytes:        s.TotalBytes,
		AmountMinor:       s.AmountMinor,
		Currency:          s.Currency,
		UnattributedBytes: s.UnattributedBytes,
		Status:            s.Status,
		Note:              s.Note,
	}
	if s.ID != uuid.Nil {
		out.ID = s.ID.String()
		out.Issued = true
		out.IssuedAt = rfc3339(s.IssuedAt)
	}
	if s.PaidAt != nil {
		out.PaidAt = rfc3339(*s.PaidAt)
	}

	// Computed here rather than left to every caller. Three clients subtracting
	// the same two numbers is three chances to get the sign the wrong way round,
	// and the sign is the whole meaning: positive is the operator claiming more
	// than we recorded.
	if s.ClaimedBytes != nil {
		out.ClaimedBytes = s.ClaimedBytes
		out.ClaimedAmountMinor = s.ClaimedAmountMinor
		out.ClaimNote = s.ClaimNote
		if s.ClaimRecordedAt != nil {
			out.ClaimRecordedAt = rfc3339(*s.ClaimRecordedAt)
		}
		if drift, ok := s.ByteDrift(); ok {
			out.DriftBytes = &drift
		}
		if pct, ok := s.DriftPercent(); ok {
			out.DriftPercent = &pct
		}
		if amount, ok := s.AmountDrift(); ok {
			out.DriftAmountMinor = &amount
		}
	}
	for _, l := range s.Lines {
		out.Lines = append(out.Lines, statementLineResponse{
			Day:         l.Day.Format("2006-01-02"),
			RouterID:    l.RouterID.String(),
			RouterName:  l.RouterName,
			InBytes:     l.InBytes,
			OutBytes:    l.OutBytes,
			MinorPerGb:  l.MinorPerGB,
			AmountMinor: l.AmountMinor,
		})
	}
	return out
}

// periodOf reads ?period=YYYY-MM, defaulting to the month just finished.
//
// The default is deliberate: last month is the one worth a statement, because it
// is over and late packets have landed.
func periodOf(r *http.Request) (store.StatementPeriod, error) {
	raw := r.URL.Query().Get("period")
	if raw == "" {
		return store.LastMonth(), nil
	}

	loc, err := billing.Location()
	if err != nil {
		return store.StatementPeriod{}, err
	}
	// Parsed in Aden, not UTC. "2026-10" as UTC is 03:00 on the 1st locally,
	// which is inside the month either way — but the same mistake on a day
	// boundary elsewhere is how three hours end up in the wrong month.
	t, err := time.ParseInLocation("2006-01", raw, loc)
	if err != nil {
		return store.StatementPeriod{}, fmt.Errorf(
			"%q is not a month; use YYYY-MM", raw)
	}
	return store.MonthOf(t), nil
}

func (h *AdminHandler) previewStatement(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "operator")
	if !ok {
		return
	}
	p, err := periodOf(r)
	if err != nil {
		Fail(w, r, ValidationFailed, err.Error())
		return
	}

	got, err := h.store.Preview(r.Context(), id, p)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toStatement(got))
}

type issueStatementRequest struct {
	// Period is YYYY-MM. Empty means the month just finished.
	Period string `json:"period"`
	Note   string `json:"note"`
}

func (h *AdminHandler) issueStatement(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "operator")
	if !ok {
		return
	}

	var req issueStatementRequest
	if !jsonBody(w, r, &req) {
		return
	}

	// The body's period wins if given, so issuing is explicit about which month
	// is being frozen rather than depending on the day somebody clicked.
	p := store.LastMonth()
	if req.Period != "" {
		loc, err := billing.Location()
		if err != nil {
			FailInternal(w, r, h.log, err)
			return
		}
		t, err := time.ParseInLocation("2006-01", req.Period, loc)
		if err != nil {
			Fail(w, r, ValidationFailed,
				fmt.Sprintf("%q is not a month; use YYYY-MM", req.Period))
			return
		}
		p = store.MonthOf(t)
	}

	got, err := h.store.Issue(r.Context(), actorOf(r), id, p, req.Note)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	Created(w, toStatement(got))
}

func (h *AdminHandler) listStatements(w http.ResponseWriter, r *http.Request) {
	var operator *uuid.UUID
	if raw := r.URL.Query().Get("operatorId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			Fail(w, r, ValidationFailed, "operatorId is not an id")
			return
		}
		operator = &id
	}

	list, err := h.store.ListStatements(r.Context(), operator)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}

	out := make([]statementResponse, 0, len(list))
	for _, s := range list {
		out = append(out, toStatement(s))
	}
	OK(w, map[string]any{"statements": out})
}

func (h *AdminHandler) getStatement(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "statement")
	if !ok {
		return
	}

	got, err := h.store.StatementByID(r.Context(), id)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toStatement(got))
}

type statementPatchRequest struct {
	// Status is issued, disputed or paid. The amount is never patchable: a
	// disagreement is recorded beside an invoice, not by editing it.
	Status string `json:"status"`
}

func (h *AdminHandler) patchStatement(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "statement")
	if !ok {
		return
	}

	var req statementPatchRequest
	if !jsonBody(w, r, &req) {
		return
	}
	if req.Status == "" {
		Fail(w, r, ValidationFailed, "status is required")
		return
	}

	got, err := h.store.SetStatementStatus(r.Context(), actorOf(r), id, req.Status)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toStatement(got))
}

type claimRequest struct {
	// ClaimedBytes and ClaimedAmountMinor are what the operator's invoice says.
	//
	// Both required, and recorded as sent rather than recomputed: if they have
	// applied the agreed rate differently to their own byte count, that is the
	// thing worth seeing, and recomputing the amount from their bytes would hide
	// it.
	ClaimedBytes       int64  `json:"claimedBytes"`
	ClaimedAmountMinor int64  `json:"claimedAmountMinor"`
	Note               string `json:"note"`
}

func (h *AdminHandler) recordClaim(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "statement")
	if !ok {
		return
	}

	var req claimRequest
	if !jsonBody(w, r, &req) {
		return
	}

	got, err := h.store.RecordOperatorClaim(r.Context(), actorOf(r), id,
		req.ClaimedBytes, req.ClaimedAmountMinor, req.Note)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toStatement(got))
}

func (h *AdminHandler) listOperators(w http.ResponseWriter, r *http.Request) {
	list, err := h.store.ListOperators(r.Context())
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := make([]operatorResponse, 0, len(list))
	for _, o := range list {
		out = append(out, toOperator(o))
	}
	OK(w, map[string]any{"operators": out})
}

func (h *AdminHandler) getOperator(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "operator")
	if !ok {
		return
	}

	op, err := h.store.GetOperator(r.Context(), id)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toOperator(op))
}

// ─── Sites ───────────────────────────────────────────────────────────────

type siteRequest struct {
	OperatorID string `json:"operatorId"`
	Name       string `json:"name"`
	City       string `json:"city"`
	District   string `json:"district"`
}

type siteResponse struct {
	ID           string `json:"id"`
	OperatorID   string `json:"operatorId"`
	OperatorName string `json:"operatorName"`
	Name         string `json:"name"`
	City         string `json:"city"`
	District     string `json:"district,omitempty"`
	Status       string `json:"status"`
	Routers      int    `json:"routers"`
	CreatedAt    string `json:"createdAt"`
}

func toSite(s store.Site) siteResponse {
	out := siteResponse{
		ID:           s.ID.String(),
		OperatorID:   s.OperatorID.String(),
		OperatorName: s.OperatorName,
		Name:         s.Name,
		City:         s.City,
		Status:       s.Status,
		Routers:      s.Routers,
		CreatedAt:    rfc3339(s.CreatedAt),
	}
	if s.District != nil {
		out.District = *s.District
	}
	return out
}

func (h *AdminHandler) createSite(w http.ResponseWriter, r *http.Request) {
	var req siteRequest
	if !jsonBody(w, r, &req) {
		return
	}

	opID, err := uuid.Parse(req.OperatorID)
	if err != nil {
		Fail(w, r, BadRequest, "That operator id is not valid.")
		return
	}

	s, err := h.store.CreateSite(r.Context(), actorOf(r), store.NewSite{
		OperatorID: opID,
		Name:       req.Name,
		City:       req.City,
		District:   req.District,
	})
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	Created(w, toSite(s))
}

func (h *AdminHandler) listSites(w http.ResponseWriter, r *http.Request) {
	var operatorID *uuid.UUID
	if v := r.URL.Query().Get("operatorId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			Fail(w, r, BadRequest, "That operator id is not valid.")
			return
		}
		operatorID = &id
	}

	list, err := h.store.ListSites(r.Context(), operatorID)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := make([]siteResponse, 0, len(list))
	for _, s := range list {
		out = append(out, toSite(s))
	}
	OK(w, map[string]any{"sites": out})
}

// ─── Routers ─────────────────────────────────────────────────────────────

type enrolRequest struct {
	SiteID          string `json:"siteId"`
	Name            string `json:"name"`
	NASIdentifier   string `json:"nasIdentifier"`
	RouterOSVersion string `json:"routerosVersion"`
	BoardModel      string `json:"boardModel"`
	ListenPort      int    `json:"listenPort"`
	HotspotProfile  string `json:"hotspotProfile"`
}

type routerResponse struct {
	ID           string `json:"id"`
	SiteID       string `json:"siteId"`
	SiteName     string `json:"siteName"`
	OperatorID   string `json:"operatorId"`
	OperatorName string `json:"operatorName"`
	Name         string `json:"name"`
	NASID        string `json:"nasIdentifier"`
	Status       string `json:"status"`
	Version      string `json:"routerosVersion,omitempty"`
	Board        string `json:"boardModel,omitempty"`
	TunnelIP     string `json:"tunnelIp,omitempty"`
	HasPublicKey bool   `json:"hasPublicKey"`
	Revision     int    `json:"revision"`
	LastSeenAt   string `json:"lastSeenAt,omitempty"`
	CreatedAt    string `json:"createdAt"`
}

func toRouter(r store.Router) routerResponse {
	out := routerResponse{
		ID:           r.ID.String(),
		SiteID:       r.SiteID.String(),
		SiteName:     r.SiteName,
		OperatorID:   r.OperatorID.String(),
		OperatorName: r.OperatorName,
		Name:         r.Name,
		NASID:        r.NAS,
		Status:       r.Status,
		TunnelIP:     r.TunnelIP,
		HasPublicKey: r.HasKey,
		Revision:     r.Revision,
		CreatedAt:    rfc3339(r.CreatedAt),
	}
	if r.Version != nil {
		out.Version = *r.Version
	}
	if r.Board != nil {
		out.Board = *r.Board
	}
	if r.LastSeenAt != nil {
		out.LastSeenAt = rfc3339(*r.LastSeenAt)
	}
	return out
}

// enrolRouter reserves everything a router needs and returns its config.
//
// The response carries the RouterOS script, which contains the RADIUS shared
// secret and the WireGuard preshared key in the clear — the router needs both.
// So this response must never be logged, and nothing here puts it anywhere
// except the body. store.Redact exists for everything else.
func (h *AdminHandler) enrolRouter(w http.ResponseWriter, r *http.Request) {
	var req enrolRequest
	if !jsonBody(w, r, &req) {
		return
	}

	siteID, err := uuid.Parse(req.SiteID)
	if err != nil {
		Fail(w, r, BadRequest, "That site id is not valid.")
		return
	}
	if req.ListenPort == 0 {
		// The default the CLI uses. A caller who does not care should not have
		// to know the number.
		req.ListenPort = 13231
	}

	// The operator comes from the site, never from the request. Accepting both
	// is accepting that they can disagree, and a router filed under the wrong
	// operator credits its sessions — and its money — to the wrong person.
	operatorID, err := h.store.OperatorOfSite(r.Context(), siteID)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}

	got, err := h.enrol.Enrol(r.Context(), actorOf(r), provision.Request{
		OperatorID:      operatorID,
		SiteID:          siteID,
		Name:            req.Name,
		NASIdentifier:   req.NASIdentifier,
		RouterOSVersion: req.RouterOSVersion,
		BoardModel:      req.BoardModel,
		ListenPort:      req.ListenPort,
		HotspotProfile:  req.HotspotProfile,
	})
	if err != nil {
		h.failEnrol(w, r, err)
		return
	}

	Created(w, map[string]any{
		"routerId": got.RouterID.String(),
		"tunnelIp": got.TunnelIP.String(),
		"revision": got.Revision,
		"config":   got.Config,
	})
}

type confirmRequest struct {
	PublicKey string `json:"publicKey"`
}

func (h *AdminHandler) confirmRouter(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "router")
	if !ok {
		return
	}

	var req confirmRequest
	if !jsonBody(w, r, &req) {
		return
	}

	if err := h.enrol.Confirm(r.Context(), actorOf(r), id,
		strings.TrimSpace(req.PublicKey)); err != nil {
		h.failEnrol(w, r, err)
		return
	}

	// Nothing is live yet, and saying so is the point: the server side still has
	// to be written before this router can enter the tunnel.
	OK(w, map[string]string{
		"status": "confirmed",
		"next":   "the server side is rewritten within a minute, then call golive",
	})
}

func (h *AdminHandler) goLiveRouter(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "router")
	if !ok {
		return
	}

	if err := h.enrol.GoLive(r.Context(), actorOf(r), id); err != nil {
		h.failEnrol(w, r, err)
		return
	}
	OK(w, map[string]string{"status": "live"})
}

func (h *AdminHandler) listRouters(w http.ResponseWriter, r *http.Request) {
	var f store.RouterFilter
	q := r.URL.Query()

	if v := q.Get("operatorId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			Fail(w, r, BadRequest, "That operator id is not valid.")
			return
		}
		f.OperatorID = &id
	}
	if v := q.Get("siteId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			Fail(w, r, BadRequest, "That site id is not valid.")
			return
		}
		f.SiteID = &id
	}
	f.Status = q.Get("status")

	list, err := h.store.ListRouters(r.Context(), f)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := make([]routerResponse, 0, len(list))
	for _, x := range list {
		out = append(out, toRouter(x))
	}
	OK(w, map[string]any{"routers": out})
}

func (h *AdminHandler) getRouter(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "router")
	if !ok {
		return
	}

	got, err := h.store.GetRouter(r.Context(), id)
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toRouter(got))
}

// ─── Packages ────────────────────────────────────────────────────────────

type adminPackageRequest struct {
	NameAR string `json:"nameAr"`
	NameEN string `json:"nameEn"`
	Price  int64  `json:"priceMinor"`
	Region string `json:"region"`

	// Null means unlimited. Zero is not unlimited and is refused, because a
	// package sold with a zero data limit lets nobody online.
	DataBytes   *int64 `json:"dataLimitBytes"`
	TimeSeconds *int64 `json:"timeLimitSeconds"`

	ValidityDays int64 `json:"validityDays"`
	UploadBps    int64 `json:"uploadBps"`
	DownloadBps  int64 `json:"downloadBps"`

	SessionTimeoutSeconds *int64 `json:"sessionTimeoutSeconds"`
	IdleTimeoutSeconds    *int64 `json:"idleTimeoutSeconds"`
}

type adminPackageResponse struct {
	ID           string `json:"id"`
	NameAR       string `json:"nameAr"`
	NameEN       string `json:"nameEn,omitempty"`
	Price        int64  `json:"priceMinor"`
	Currency     string `json:"currency"`
	Region       string `json:"region,omitempty"`
	DataBytes    *int64 `json:"dataLimitBytes"`
	TimeSeconds  *int64 `json:"timeLimitSeconds"`
	ValidityDays int64  `json:"validityDays"`
	UploadBps    int64  `json:"uploadBps"`
	DownloadBps  int64  `json:"downloadBps"`
	Limit        string `json:"limit"`
	Active       bool   `json:"isActive"`
	CreatedAt    string `json:"createdAt"`
}

func toAdminPackage(p store.Package) adminPackageResponse {
	out := adminPackageResponse{
		ID:           p.ID.String(),
		NameAR:       p.NameAR,
		NameEN:       p.NameEN,
		Price:        p.Price,
		Currency:     p.Currency,
		DataBytes:    p.DataBytes,
		TimeSeconds:  p.TimeSeconds,
		ValidityDays: p.ValiditySeconds / 86400,
		UploadBps:    p.UploadBPS,
		DownloadBps:  p.DownloadBPS,
		// In words as well as numbers. "unlimited" is the fact somebody is
		// checking for, and a null in a JSON field reads as missing rather than
		// as a decision.
		Limit:     describeAdminLimit(p.DataBytes, p.TimeSeconds),
		Active:    p.Active,
		CreatedAt: rfc3339(p.CreatedAt),
	}
	if p.Region != nil {
		out.Region = *p.Region
	}
	return out
}

func describeAdminLimit(dataBytes, timeSeconds *int64) string {
	const gb = billing.BytesPerGB
	switch {
	case dataBytes == nil && timeSeconds == nil:
		return "unlimited"
	case dataBytes == nil:
		return strconv.FormatInt(*timeSeconds/3600, 10) + " hours, unlimited data"
	case timeSeconds == nil:
		return strconv.FormatFloat(float64(*dataBytes)/gb, 'f', 2, 64) + " GB"
	default:
		return strconv.FormatFloat(float64(*dataBytes)/gb, 'f', 2, 64) + " GB or " +
			strconv.FormatInt(*timeSeconds/3600, 10) + " hours"
	}
}

func (h *AdminHandler) createPackage(w http.ResponseWriter, r *http.Request) {
	var req adminPackageRequest
	if !jsonBody(w, r, &req) {
		return
	}

	if req.ValidityDays <= 0 {
		Fail(w, r, ValidationFailed, "A package must say how many days a card lives.")
		return
	}

	p, err := h.store.CreatePackage(r.Context(), actorOf(r), store.NewPackage{
		NameAR:                req.NameAR,
		NameEN:                req.NameEN,
		Price:                 req.Price,
		Region:                req.Region,
		DataBytes:             req.DataBytes,
		TimeSeconds:           req.TimeSeconds,
		ValiditySeconds:       req.ValidityDays * 86400,
		UploadBPS:             req.UploadBps,
		DownloadBPS:           req.DownloadBps,
		SessionTimeoutSeconds: req.SessionTimeoutSeconds,
		IdleTimeoutSeconds:    req.IdleTimeoutSeconds,
	})
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	Created(w, toAdminPackage(p))
}

// updatePackageRequest carries only what was sent.
//
// Every field is a pointer or an OptionalInt64, and anything absent is left
// as it is. A PATCH that mentions one field must not quietly reset the other
// eleven to their zero values, which is what a plain struct of values would
// do the first time somebody sent {"nameAr": "..."} on its own.
type updatePackageRequest struct {
	NameAR *string `json:"nameAr"`
	NameEN *string `json:"nameEn"`
	Region *string `json:"region"`

	ValidityDays *int64 `json:"validityDays"`
	UploadBps    *int64 `json:"uploadBps"`
	DownloadBps  *int64 `json:"downloadBps"`

	// null means unlimited, absent means leave alone. See store.OptionalInt64
	// for why these cannot be plain pointers.
	DataBytes             store.OptionalInt64 `json:"dataLimitBytes"`
	TimeSeconds           store.OptionalInt64 `json:"timeLimitSeconds"`
	SessionTimeoutSeconds store.OptionalInt64 `json:"sessionTimeoutSeconds"`
	IdleTimeoutSeconds    store.OptionalInt64 `json:"idleTimeoutSeconds"`
}

// updatePackage edits a package. Cards already sold keep what they were sold.
func (h *AdminHandler) updatePackage(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "package")
	if !ok {
		return
	}

	var req updatePackageRequest
	if !jsonBody(w, r, &req) {
		return
	}

	// Days at the edge, seconds inside, the same way creating one works.
	// The person types days; the database has never known about days.
	var validity *int64
	if req.ValidityDays != nil {
		v := *req.ValidityDays * 86400
		validity = &v
	}

	p, err := h.store.UpdatePackage(r.Context(), actorOf(r), id, store.PackageEdit{
		NameAR:                req.NameAR,
		NameEN:                req.NameEN,
		Region:                req.Region,
		ValiditySeconds:       validity,
		UploadBPS:             req.UploadBps,
		DownloadBPS:           req.DownloadBps,
		DataBytes:             req.DataBytes,
		TimeSeconds:           req.TimeSeconds,
		SessionTimeoutSeconds: req.SessionTimeoutSeconds,
		IdleTimeoutSeconds:    req.IdleTimeoutSeconds,
	})
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, toAdminPackage(p))
}

func (h *AdminHandler) listPackages(w http.ResponseWriter, r *http.Request) {
	includeRetired := r.URL.Query().Get("all") == "true"

	list, err := h.store.ListPackages(r.Context(), includeRetired)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := make([]adminPackageResponse, 0, len(list))
	for _, p := range list {
		out = append(out, toAdminPackage(p))
	}
	OK(w, map[string]any{"packages": out})
}

func (h *AdminHandler) retirePackage(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "package")
	if !ok {
		return
	}

	if err := h.store.RetirePackage(r.Context(), actorOf(r), id); err != nil {
		h.failAdmin(w, r, err)
		return
	}
	OK(w, map[string]string{
		"status": "retired",
		"note":   "cards already sold are unaffected",
	})
}

// ─── Logins ──────────────────────────────────────────────────────────────

type staffRequest struct {
	Phone    string `json:"phone"`
	FullName string `json:"fullName"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func (h *AdminHandler) createStaff(w http.ResponseWriter, r *http.Request) {
	var req staffRequest
	if !jsonBody(w, r, &req) {
		return
	}

	switch {
	case !strings.HasPrefix(req.Phone, "+"):
		Fail(w, r, ValidationFailed, "The phone number must start with + and a country code.")
		return
	case len(req.Password) < 8:
		Fail(w, r, ValidationFailed, "That password is too short. Use at least 8 characters.")
		return
	}

	// The same hasher as a customer's, at the same cost. A staff account with a
	// weaker hash than a customer's would be the easiest way in.
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	// phone_hash exactly as registration computes it: SHA-256 of the E.164
	// number, unkeyed. Computed differently, the account is created and then
	// cannot sign in — which is the one thing it exists to do.
	sum := sha256.Sum256([]byte(req.Phone))

	id, err := h.store.CreateStaff(r.Context(), actorOf(r), store.NewStaff{
		Phone:        req.Phone,
		FullName:     req.FullName,
		PasswordHash: hash,
		Role:         req.Role,
	}, sum[:])
	if err != nil {
		h.failAdmin(w, r, err)
		return
	}

	// The password is not echoed, not logged, and not stored anywhere but the
	// hash. Whoever created the account tells the person directly.
	Created(w, map[string]string{"id": id.String(), "role": req.Role})
}

// ─── The audit log ───────────────────────────────────────────────────────

type auditResponse struct {
	ID         string `json:"id"`
	At         string `json:"at"`
	ActorID    string `json:"actorId,omitempty"`
	ActorType  string `json:"actorType"`
	ActorName  string `json:"actorName,omitempty"`
	Action     string `json:"action"`
	TargetType string `json:"targetType,omitempty"`
	TargetID   string `json:"targetId,omitempty"`
	Before     any    `json:"before,omitempty"`
	After      any    `json:"after,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func (h *AdminHandler) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	var f store.AuditFilter
	f.Action = q.Get("action")

	for _, spec := range []struct {
		name string
		into **uuid.UUID
	}{
		{"actorId", &f.ActorID},
		{"targetId", &f.TargetID},
	} {
		if v := q.Get(spec.name); v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				Fail(w, r, BadRequest, "That "+spec.name+" is not valid.")
				return
			}
			*spec.into = &id
		}
	}

	for _, spec := range []struct {
		name string
		into **time.Time
	}{
		{"since", &f.Since},
		{"until", &f.Until},
		{"before", &f.BeforeTime},
	} {
		if v := q.Get(spec.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				Fail(w, r, BadRequest, "That "+spec.name+" is not an RFC3339 time.")
				return
			}
			*spec.into = &t
		}
	}

	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			Fail(w, r, BadRequest, "That limit is not a positive number.")
			return
		}
		f.Limit = n
	}

	rows, err := h.store.ListAudit(r.Context(), f)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	out := make([]auditResponse, 0, len(rows))
	for _, row := range rows {
		item := auditResponse{
			ID:        row.ID.String(),
			At:        rfc3339(row.At),
			ActorType: row.ActorType,
			ActorName: row.ActorName,
			Action:    row.Action,
		}
		if row.ActorID != nil {
			item.ActorID = row.ActorID.String()
		}
		if row.TargetType != nil {
			item.TargetType = *row.TargetType
		}
		if row.TargetID != nil {
			item.TargetID = row.TargetID.String()
		}
		if row.Reason != nil {
			item.Reason = *row.Reason
		}
		// Passed through as raw JSON rather than re-encoded. These came out of
		// jsonb and re-marshalling them through map[string]any would reorder
		// keys and turn integers into floats.
		if len(row.Before) > 0 {
			item.Before = row.Before
		}
		if len(row.After) > 0 {
			item.After = row.After
		}
		out = append(out, item)
	}

	// nextBefore so a caller can page without OFFSET. See store.ListAudit for
	// why: this table only grows and an OFFSET deep into it gets slower the
	// further back somebody looks, which is backwards for a table whose oldest
	// rows are the ones a dispute is about.
	resp := map[string]any{"entries": out}
	if len(rows) > 0 {
		resp["nextBefore"] = rfc3339(rows[len(rows)-1].At)
	}
	OK(w, resp)
}

// verifyAudit walks the hash chain and reports the first row that does not
// follow from the one before it.
//
// A nightly job should also call this — an audit log nobody verifies is a log
// that only looks like evidence. Until that job exists, this is how anybody
// finds out, which is why it is a route and not only a function.
func (h *AdminHandler) verifyAudit(w http.ResponseWriter, r *http.Request) {
	broken, err := h.store.VerifyAudit(r.Context())
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	if broken == nil {
		OK(w, map[string]any{"intact": true})
		return
	}

	// 200, not an error status. The request succeeded; the answer is bad news.
	// A 500 here would be indistinguishable from the check itself failing,
	// which is the one thing that must not be ambiguous.
	OK(w, map[string]any{
		"intact":   false,
		"id":       broken.ID.String(),
		"action":   broken.Action,
		"position": broken.Position,
		"reason":   broken.Reason,
	})
}

// ─── Changing what an account is ─────────────────────────────────────────

type roleRequest struct {
	Role string `json:"role"`

	// Reason may be sent in the body as well as in X-Reason, because this is the
	// one write where it is required rather than useful, and a required value
	// hidden in a header is a value people forget.
	Reason string `json:"reason,omitempty"`
}

// setUserRole promotes a customer to supplier, or takes it back.
//
// This route exists because registration used to let the caller pick its own
// role, and picked "supplier" whenever asked. See store.Admin.SetUserRole.
func (h *AdminHandler) setUserRole(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "user")
	if !ok {
		return
	}

	var req roleRequest
	if !jsonBody(w, r, &req) {
		return
	}

	// Either place. X-Reason is what every other admin write uses, so a script
	// already sending it keeps working.
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = reasonOf(r)
	}

	if err := h.store.SetUserRole(r.Context(), actorOf(r), id,
		strings.TrimSpace(req.Role), reason); err != nil {
		h.failAdmin(w, r, err)
		return
	}

	// The role is echoed rather than the whole user. Returning the account would
	// put a phone number in a response that a dashboard may cache, for no reason
	// — the caller already knows which id they asked about.
	writeJSON(w, http.StatusOK, map[string]any{
		"userId": id.String(),
		"role":   strings.TrimSpace(req.Role),
	})
}

// ─── Shared plumbing ─────────────────────────────────────────────────────

func (h *AdminHandler) pathID(w http.ResponseWriter, r *http.Request, what string) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, BadRequest, "That "+what+" id is not valid.")
		return uuid.Nil, false
	}
	return id, true
}

// failAdmin turns each refusal into something the caller can act on.
//
// The validation errors from store.Admin are sentences written for a person —
// "revenue share 12000 is not between 0 and 10000 basis points" — so they are
// passed through. That is safe here and would not be on a customer route: these
// callers are our own team, and a message that says what is wrong saves a
// support conversation.
func (h *AdminHandler) failAdmin(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNoOperator):
		Fail(w, r, NotFound, "We cannot find that operator.")
	case errors.Is(err, store.ErrNoSite):
		Fail(w, r, NotFound, "We cannot find that site.")
	case errors.Is(err, store.ErrNoPackage):
		Fail(w, r, NotFound, "We cannot find that package.")
	case errors.Is(err, store.ErrNoUser):
		// Without this it fell to the default and became a 500 — so an admin
		// mistyping one character of a uuid would be told the server broke.
		Fail(w, r, NotFound, "We cannot find that account.")
	case errors.Is(err, store.ErrNoRouterRow):
		Fail(w, r, NotFound, "We cannot find that router.")
	case errors.Is(err, store.ErrNoStatement):
		Fail(w, r, NotFound, "We cannot find that statement.")
	case errors.Is(err, store.ErrAlreadyIssued):
		// 409, not 400. Nothing about the request was wrong — the month has
		// already been invoiced, and the right next step is to open the one that
		// exists rather than to correct anything.
		Fail(w, r, Conflict,
			"That month has already been invoiced for this operator.")
	case errors.Is(err, store.ErrPhoneTaken):
		Fail(w, r, PhoneAlreadyRegistered, "An account with that phone number already exists.")
	case errors.Is(err, store.ErrNothingToSet):
		Fail(w, r, BadRequest, "That request does not change anything.")
	case errors.Is(err, store.ErrBadActor):
		// A wiring fault, not the caller's. The token was read but no actor was
		// built from it, which means a handler skipped actorOf.
		FailInternal(w, r, h.log, err)
	case errors.Is(err, store.ErrInvalid):
		// The message is passed through. These are sentences written for a
		// person — "revenue share 12000 is not between 0 and 10000 basis points"
		// — and the caller is our own team, so saying what is wrong saves a
		// support conversation. On a customer route this would not be safe.
		Fail(w, r, ValidationFailed, err.Error())
	default:
		FailInternal(w, r, h.log, err)
	}
}

func (h *AdminHandler) failEnrol(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, provision.ErrNoOperator):
		Fail(w, r, NotFound, "We cannot find that operator.")
	case errors.Is(err, provision.ErrNoSite):
		Fail(w, r, NotFound, "We cannot find that site.")
	case errors.Is(err, provision.ErrNoRouter):
		Fail(w, r, NotFound, "We cannot find that router.")
	case errors.Is(err, provision.ErrNASTaken):
		// Not a generic conflict. This one means somebody else's router already
		// answers to that name, and a session credited by NAS-Identifier would
		// pay the wrong operator — so the message has to say whose it is, which
		// the error already does.
		Fail(w, r, Conflict, err.Error())
	case errors.Is(err, provision.ErrBadPublicKey):
		Fail(w, r, ValidationFailed,
			"That is not a WireGuard public key. It is 44 characters, from /interface/wireguard print.")
	case errors.Is(err, provision.ErrAlreadyLive):
		Fail(w, r, Conflict, "That router is already live.")
	case errors.Is(err, provision.ErrNotEnrolled):
		Fail(w, r, Conflict, err.Error())
	case errors.Is(err, provision.ErrNeedsV7):
		// UPGRADE_REQUIRED says the next step, which is the point: RouterOS 6
		// has no WireGuard at all, so there is nothing to retry.
		Fail(w, r, UpgradeRequired, err.Error())
	case errors.Is(err, provision.ErrServerIncomplete):
		// Our configuration, not theirs.
		FailInternal(w, r, h.log, err)
	case errors.Is(err, provision.ErrBadActor):
		FailInternal(w, r, h.log, err)
	case errors.Is(err, provision.ErrInvalid):
		Fail(w, r, ValidationFailed, err.Error())
	default:
		FailInternal(w, r, h.log, err)
	}
}

// ─── Customers ───────────────────────────────────────────────────────────

type customerRow struct {
	ID        string `json:"id"`
	FullName  string `json:"fullName"`
	Phone     string `json:"phone"`
	Email     string `json:"email,omitempty"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`

	LiveCards int `json:"liveCards"`

	// null means at least one card is unlimited, NOT zero. Summing a limit
	// with "no limit" produces a number smaller than the truth, and a support
	// agent reading it would tell the customer something false.
	DataRemainingBytes *int64 `json:"dataRemainingBytes"`

	Spent money `json:"spent"`

	// How many permissions this person has been granted. Always 0 for an
	// admin, who holds no rows and passes every check by role — the team
	// screen says "everything" for them rather than printing a count.
	Permissions int `json:"permissions"`
}

type customerCard struct {
	ID          string `json:"id"`
	PackageName string `json:"packageName"`
	Status      string `json:"status"`

	DataEntitledBytes  *int64 `json:"dataEntitledBytes"`
	DataUsedBytes      int64  `json:"dataUsedBytes"`
	DataRemainingBytes *int64 `json:"dataRemainingBytes"`

	ActivatedAt *string `json:"activatedAt"`
	ExpiresAt   *string `json:"expiresAt"`
	CreatedAt   string  `json:"createdAt"`

	ForSomeoneElse bool `json:"forSomeoneElse"`
}

type customerDetail struct {
	customerRow
	Cards []customerCard `json:"cards"`

	OrdersFulfilled int `json:"ordersFulfilled"`
	OrdersPending   int `json:"ordersPending"`
	Devices         int `json:"devices"`
	OpenTickets     int `json:"openTickets"`
}

func toCustomerRow(c store.CustomerRow) customerRow {
	out := customerRow{
		ID:                 c.ID.String(),
		FullName:           c.FullName,
		Phone:              c.Phone,
		Role:               c.Role,
		Status:             c.Status,
		CreatedAt:          rfc3339(c.CreatedAt),
		LiveCards:          c.LiveCards,
		DataRemainingBytes: c.DataRemaining,
		Spent:              money{c.SpentMinor, "YER"},
		Permissions:        c.Permissions,
	}
	if c.Email != nil {
		out.Email = *c.Email
	}
	return out
}

// listCustomers answers GET /v1/admin/users.
//
// The route that did not exist. POST /v1/admin/users/{id}/role did, so a
// role could be changed only by somebody who already knew a UUID — and
// nothing in the system would tell them one.
func (h *AdminHandler) listCustomers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}

	list, total, err := h.store.ListCustomers(r.Context(),
		strings.TrimSpace(q.Get("q")), q.Get("role"), limit, offset)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	items := make([]customerRow, 0, len(list))
	for _, c := range list {
		items = append(items, toCustomerRow(c))
	}

	// total alongside the page, because the screen needs to say "showing 50
	// of 812" and a client cannot work that out from a page it was handed.
	OK(w, map[string]any{"items": items, "total": total})
}

func (h *AdminHandler) getCustomer(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We could not find that customer.")
		return
	}

	d, err := h.store.CustomerByID(r.Context(), id, localeOf(r))
	if err != nil {
		if errors.Is(err, store.ErrNoUser) {
			Fail(w, r, NotFound, "We could not find that customer.")
			return
		}
		FailInternal(w, r, h.log, err)
		return
	}

	cards := make([]customerCard, 0, len(d.Cards))
	for _, c := range d.Cards {
		row := customerCard{
			ID:                 c.ID.String(),
			PackageName:        c.PackageName,
			Status:             c.Status,
			DataEntitledBytes:  c.DataEntitled,
			DataUsedBytes:      c.DataUsed,
			DataRemainingBytes: c.DataRemaining,
			CreatedAt:          rfc3339(c.CreatedAt),
			ForSomeoneElse:     c.ForSomeoneElse,
		}
		if c.ActivatedAt != nil {
			s := rfc3339(*c.ActivatedAt)
			row.ActivatedAt = &s
		}
		if c.ExpiresAt != nil {
			s := rfc3339(*c.ExpiresAt)
			row.ExpiresAt = &s
		}
		cards = append(cards, row)
	}

	OK(w, customerDetail{
		customerRow:     toCustomerRow(d.CustomerRow),
		Cards:           cards,
		OrdersFulfilled: d.OrdersFulfilled,
		OrdersPending:   d.OrdersPending,
		Devices:         d.Devices,
		OpenTickets:     d.OpenTickets,
	})
}

// ─── Permissions ─────────────────────────────────────────────────────────

type permissionInfo struct {
	Key string `json:"key"`

	// Area is the screen the key governs, and Tier is its column in the
	// grid. Both come from the server so that the dashboard renders whatever
	// the server enforces, rather than a grid shaped by a build that may be
	// older than the routes.
	Area        string `json:"area"`
	Tier        string `json:"tier"`
	Description string `json:"description"`
}

// listPermissions is the catalogue the admin screen renders as checkboxes.
//
// It comes from the server rather than being hardcoded in the dashboard,
// because a dashboard built before a permission existed would simply not show
// it — and a permission nobody can tick is one nobody knows they are missing.
func (h *AdminHandler) listPermissions(w http.ResponseWriter, r *http.Request) {
	out := make([]permissionInfo, 0, len(permissionCatalogue))
	for _, p := range permissionCatalogue {
		out = append(out, permissionInfo{
			Key:         string(p.Key),
			Area:        p.Area,
			Tier:        p.Tier,
			Description: p.Description,
		})
	}
	OK(w, out)
}

func (h *AdminHandler) getPermissions(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We could not find that user.")
		return
	}

	list, err := h.store.PermissionsFor(r.Context(), id)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	OK(w, map[string]any{"permissions": list})
}

type setPermissionsRequest struct {
	// The whole set, not a change to it. See store.SetPermissions for why:
	// two admins with the screen open must not resurrect each other's
	// removals.
	Permissions []string `json:"permissions"`
}

func (h *AdminHandler) setPermissions(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		Fail(w, r, NotFound, "We could not find that user.")
		return
	}

	var body setPermissionsRequest
	if !decode(w, r, &body) {
		return
	}

	// Unknown keys are refused rather than stored. A key the server does not
	// enforce would sit in the table looking granted, show as ticked on the
	// screen, and do nothing — which is worse than an error, because it reads
	// as a decision somebody made.
	for _, p := range body.Permissions {
		if !KnownPermission(p) {
			FailWith(w, r, ValidationFailed,
				"That is not a permission this server knows about.",
				map[string]string{"permission": p})
			return
		}
	}

	if err := h.store.SetPermissions(r.Context(), actorOf(r), id, body.Permissions); err != nil {
		switch {
		case errors.Is(err, store.ErrNoUser):
			Fail(w, r, NotFound, "We could not find that user.")
		case errors.Is(err, store.ErrNothingToSet):
			// Raised when the target is not staff. An admin needs no rows and
			// a customer can never reach a route that reads them, so storing
			// either would be a lie the screen would then display.
			Fail(w, r, ValidationFailed, err.Error())
		default:
			FailInternal(w, r, h.log, err)
		}
		return
	}

	list, err := h.store.PermissionsFor(r.Context(), id)
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	OK(w, map[string]any{"permissions": list})
}

// whoAmI answers "what am I allowed to do" for the caller.
//
// ─── Why this exists at all ──────────────────────────────────────────────
//
// Without it the permissions were enforced and invisible. A staff member
// without statements.read still saw the statements entry in the sidebar,
// clicked it, and got an error — and had no way to find out what they *could*
// do, because GET /v1/admin/users/{id}/permissions is admin-only and reading
// your own was no exception.
//
// So the dashboard asks this once at sign-in and hides what it must. That
// hiding is a courtesy, not a gate: every route still checks for itself, and
// a person who types the address by hand is refused by the server exactly as
// before.
//
// ─── Why no permission guards it ─────────────────────────────────────────
//
// Because it is about the caller and returns nothing about anybody else.
// Requiring a permission to read your own permissions is the loop that leaves
// a new staff member with a blank dashboard and no way to discover why.
//
// ─── Why an admin gets the whole catalogue ───────────────────────────────
//
// An admin holds no rows — they pass every check by role (see the comment on
// RequirePermission). Returning their empty row set would hide every screen
// from the one person allowed all of them, so the bypass is spelled out here
// in the same shape the middleware uses.
func (h *AdminHandler) whoAmI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	role := RoleOf(ctx)

	if role == "admin" {
		OK(w, map[string]any{
			"id":          UserIDOf(ctx),
			"role":        role,
			"permissions": AllPermissions(),
		})
		return
	}

	list, err := h.store.PermissionsFor(ctx, UserIDOf(ctx))
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}
	OK(w, map[string]any{
		"id":          UserIDOf(ctx),
		"role":        role,
		"permissions": list,
	})
}

// ─── Broadcasts ──────────────────────────────────────────────────────────

type broadcastRequest struct {
	// "promo" or "system". promo respects the customer's opt-out; system
	// does not, because a service announcement is not something anybody
	// opted into receiving.
	Type string `json:"type"`

	// "all", "active" or "inactive".
	Audience string `json:"audience"`

	TitleAr string `json:"titleAr"`
	TitleEn string `json:"titleEn"`
	BodyAr  string `json:"bodyAr"`
	BodyEn  string `json:"bodyEn"`

	// Optional, e.g. netlink://packages. Where tapping the notification goes.
	DeepLink string `json:"deepLink"`
}

var broadcastTypes = map[string]bool{"promo": true, "system": true}
var broadcastAudiences = map[string]bool{"all": true, "active": true, "inactive": true}

// validate checks the shape before anything is counted or written.
//
// Both languages are required rather than optional. A notification row
// carries title_ar and title_en and the bell picks one by the phone's
// locale — so a message sent with only Arabic renders as an empty line to
// every customer reading the app in English, with nothing logged.
func (b broadcastRequest) validate() map[string]string {
	bad := map[string]string{}

	if !broadcastTypes[b.Type] {
		bad["type"] = "must be promo or system"
	}
	if !broadcastAudiences[b.Audience] {
		bad["audience"] = "must be all, active or inactive"
	}
	for field, v := range map[string]string{
		"titleAr": b.TitleAr, "titleEn": b.TitleEn,
		"bodyAr": b.BodyAr, "bodyEn": b.BodyEn,
	} {
		if strings.TrimSpace(v) == "" {
			bad[field] = "is required"
		}
	}
	return bad
}

func (b broadcastRequest) toStore() store.Broadcast {
	return store.Broadcast{
		Type:     b.Type,
		Audience: b.Audience,
		TitleAr:  strings.TrimSpace(b.TitleAr),
		TitleEn:  strings.TrimSpace(b.TitleEn),
		BodyAr:   strings.TrimSpace(b.BodyAr),
		BodyEn:   strings.TrimSpace(b.BodyEn),
		DeepLink: strings.TrimSpace(b.DeepLink),
	}
}

// previewBroadcast answers "how many people would get this".
//
// Its own endpoint, and the screen must call it before the send button does
// anything. There is no undo on a broadcast: once ten thousand phones have
// buzzed, the only remedy is a second message apologising for the first.
func (h *AdminHandler) previewBroadcast(w http.ResponseWriter, r *http.Request) {
	var body broadcastRequest
	if !decode(w, r, &body) {
		return
	}
	if bad := body.validate(); len(bad) > 0 {
		FailWith(w, r, ValidationFailed, "Please check the message.", bad)
		return
	}

	n, err := h.store.CountBroadcastAudience(r.Context(), body.toStore())
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	OK(w, map[string]any{"recipients": n})
}

func (h *AdminHandler) sendBroadcast(w http.ResponseWriter, r *http.Request) {
	var body broadcastRequest
	if !decode(w, r, &body) {
		return
	}
	if bad := body.validate(); len(bad) > 0 {
		FailWith(w, r, ValidationFailed, "Please check the message.", bad)
		return
	}

	sent, err := h.store.SendBroadcast(r.Context(), actorOf(r), body.toStore())
	if err != nil {
		FailInternal(w, r, h.log, err)
		return
	}

	// Logged at the server too, not only in the audit table. A broadcast is
	// the one action where somebody reading production logs after the fact
	// should not have to open a database to find out what happened.
	h.log.Info("broadcast sent",
		slog.String("type", body.Type),
		slog.String("audience", body.Audience),
		slog.Int("recipients", sent))

	// `recipients` is how many will see it in the bell. It is NOT how many
	// phones will buzz — that depends on who has installed the app and
	// allowed notifications, and the push worker reports on that separately.
	// Naming it precisely here keeps the screen honest.
	OK(w, map[string]any{"recipients": sent})
}
