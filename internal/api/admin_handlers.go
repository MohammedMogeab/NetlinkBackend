package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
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
// The line is not seniority, it is money. Setting an operator's revenue share
// decides who gets paid how much; creating a login decides who can do any of
// this at all. Enrolling a router is field work and happens every week.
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

	// staff may do operational work; admin may do everything staff may.
	// Listed, not inferred — see RequireAnyRole.
	staff := func(next http.Handler) http.Handler {
		return authed(RequireAnyRole("staff", "admin")(next))
	}
	admin := func(next http.Handler) http.Handler {
		return authed(RequireAnyRole("admin")(next))
	}

	// ─── Operators ───────────────────────────────────────────────────────
	mux.Handle("POST /v1/admin/operators",
		admin(write(http.HandlerFunc(h.createOperator))))
	mux.Handle("GET /v1/admin/operators",
		staff(http.HandlerFunc(h.listOperators)))
	mux.Handle("GET /v1/admin/operators/{id}",
		staff(http.HandlerFunc(h.getOperator)))
	mux.Handle("PATCH /v1/admin/operators/{id}",
		admin(write(http.HandlerFunc(h.updateOperator))))

	// ─── Sites ───────────────────────────────────────────────────────────
	mux.Handle("POST /v1/admin/sites",
		staff(write(http.HandlerFunc(h.createSite))))
	mux.Handle("GET /v1/admin/sites",
		staff(http.HandlerFunc(h.listSites)))

	// ─── Routers ─────────────────────────────────────────────────────────
	mux.Handle("GET /v1/admin/routers",
		staff(http.HandlerFunc(h.listRouters)))
	mux.Handle("GET /v1/admin/routers/{id}",
		staff(http.HandlerFunc(h.getRouter)))

	if h.enrol != nil {
		mux.Handle("POST /v1/admin/routers",
			staff(write(http.HandlerFunc(h.enrolRouter))))
		mux.Handle("POST /v1/admin/routers/{id}/confirm",
			staff(write(http.HandlerFunc(h.confirmRouter))))
		mux.Handle("POST /v1/admin/routers/{id}/golive",
			staff(write(http.HandlerFunc(h.goLiveRouter))))
	} else {
		h.log.Warn("router enrolment over HTTP is off: the provisioning " +
			"configuration is not set, so POST /v1/admin/routers is not registered")
	}

	// ─── Packages ────────────────────────────────────────────────────────
	mux.Handle("POST /v1/admin/packages",
		admin(write(http.HandlerFunc(h.createPackage))))
	mux.Handle("GET /v1/admin/packages",
		staff(http.HandlerFunc(h.listPackages)))
	mux.Handle("POST /v1/admin/packages/{id}/retire",
		admin(write(http.HandlerFunc(h.retirePackage))))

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

	// RevenueShareBps is basis points: 1500 is 15%. A pointer on the patch so
	// "set it to zero" and "leave it alone" are different requests.
	RevenueShareBps *int    `json:"revenueShareBps"`
	Status          *string `json:"status"`
}

type operatorResponse struct {
	ID              string `json:"id"`
	LegalName       string `json:"legalName"`
	Status          string `json:"status"`
	RevenueShareBps int    `json:"revenueShareBps"`
	Sites           int    `json:"sites"`
	Routers         int    `json:"routers"`
	OnboardedAt     string `json:"onboardedAt,omitempty"`
	CreatedAt       string `json:"createdAt"`
}

func toOperator(o store.Operator) operatorResponse {
	out := operatorResponse{
		ID:              o.ID.String(),
		LegalName:       o.LegalName,
		Status:          o.Status,
		RevenueShareBps: o.RevenueShareBPS,
		Sites:           o.Sites,
		Routers:         o.Routers,
		CreatedAt:       rfc3339(o.CreatedAt),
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
	if req.RevenueShareBps != nil {
		in.RevenueShareBPS = *req.RevenueShareBps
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

	patch := store.OperatorPatch{Status: req.Status, RevenueShareBPS: req.RevenueShareBps}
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
	const gb = 1024 * 1024 * 1024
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
