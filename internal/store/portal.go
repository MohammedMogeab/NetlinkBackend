package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
)

// The operator's own view of the system.
//
// Everything an operator may read about themselves, and the one thing they may
// write: what they say we owe them.
//
// ─── Why a Scope instead of an operatorID argument ───────────────────────
//
// Every method here takes a Scope, and Scope's only field is unexported. That
// means a Scope cannot be built from a uuid inside this package or outside it —
// the one way to get one is ScopeFor, which resolves it from the signed-in
// user through operators.contact_user_id.
//
// So "read this operator's money" is not a function anybody can call with an id
// off the wire. It is impossible to write the bug where a handler takes
// ?operatorId= from the query string and trusts it, because there is no
// function to pass it to. That bug is the one that matters: it is silent, it
// looks like working code in review, and it shows one operator another's
// revenue.
//
// ─── Why this reads usage_events and not usage_hourly_by_router ──────────
//
// The aggregate's own comment says it is for exactly this screen. It is not
// used, for two reasons.
//
// Its refresh policy has end_offset => 1 hour, so the most recent hour is never
// materialised. On a monthly invoice that is a silent shortfall; on a live
// dashboard it is worse, because the hour an operator most wants to see at
// 9pm is the hour from 8pm, and it would simply be missing with nothing saying
// so.
//
// And the saving is not needed here. The aggregate exists so a report does not
// scan millions of rows — but usage_events_operator_idx is (operator_id, time
// DESC), and one operator's slice of a month is thousands of rows, not
// millions. The aggregate earns its keep on a question about everybody.
//
// Reading the same table the statement is computed from also means the live
// screen and the invoice can never disagree about what a day contained, which
// is the single thing an operator checks first.

type Portal struct {
	p *Postgres
	a *Admin
}

func (p *Postgres) Portal() *Portal { return &Portal{p: p, a: p.Admin()} }

// ErrNotAnOperator is a signed-in user who is nobody's contact.
//
// Distinct from "no such operator": this is a valid token for an account that
// simply is not linked to an operator, which happens the moment somebody gives
// the operator role to a user and forgets LinkOperatorContact.
var ErrNotAnOperator = errors.New("this account is not the contact for any operator")

// Scope is one operator, resolved from a token. See the note above.
type Scope struct {
	operatorID uuid.UUID
	name       string
}

// OperatorID is for logging and for audit entries, which need the target.
func (s Scope) OperatorID() uuid.UUID { return s.operatorID }
func (s Scope) Name() string          { return s.name }

// ScopeFor finds the operator this login speaks for.
//
// The unique index operators_contact_user_unique guarantees at most one row, so
// this cannot quietly pick one of two.
// Portal reached from the admin store, for the admin screens about one
// operator. Same reasoning as Admin.Finance: these are admin screens guarded
// by admin permissions, and threading a second store through the handler
// would make every test that builds one know about the operator portal.
func (a *Admin) Portal() *Portal { return &Portal{p: a.p, a: a} }

// ScopeOf is ScopeFor by operator rather than by the person signed in.
//
// ─── Why this exists, and why it is not a hole ───────────────────────────
//
// The four usage queries below — daily, hourly, per router, the summary — are
// exactly what an admin wants to see about ONE operator, and writing a second
// set of them for the admin screens would be four queries that have to stay in
// step with four others and will not.
//
// A Scope is not a permission. It names which operator's rows to read; whether
// the caller may read them is decided before this is called, by the route. The
// operator portal reaches it through ScopeFor, which is scoped to the person
// signed in and is the only path an operator has. An admin route reaches it
// here, having already passed operators.read.
//
// Unlike ScopeFor this does not require the operator to be active: an admin
// looking into last month for an operator who has since been suspended is a
// reasonable thing to do, and refusing would hide a month that was really
// served and really has to be paid for.
func (pt *Portal) ScopeOf(ctx context.Context, operatorID uuid.UUID) (Scope, error) {
	if operatorID == uuid.Nil {
		return Scope{}, ErrNoOperator
	}

	const q = `SELECT o.id, o.legal_name FROM operators o WHERE o.id = $1`

	var s Scope
	err := pt.p.db.QueryRow(ctx, q, operatorID).Scan(&s.operatorID, &s.name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Scope{}, fmt.Errorf("%w: %s", ErrNoOperator, operatorID)
	}
	if err != nil {
		return Scope{}, err
	}
	return s, nil
}

func (pt *Portal) ScopeFor(ctx context.Context, userID uuid.UUID) (Scope, error) {
	if userID == uuid.Nil {
		return Scope{}, ErrNotAnOperator
	}

	const q = `
		SELECT o.id, o.legal_name
		FROM operators o
		WHERE o.contact_user_id = $1 AND o.status = 'active'`

	var s Scope
	err := pt.p.db.QueryRow(ctx, q, userID).Scan(&s.operatorID, &s.name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Scope{}, ErrNotAnOperator
	}
	if err != nil {
		return Scope{}, err
	}
	return s, nil
}

// ─── The overview screen ─────────────────────────────────────────────────

// Summary is every number on the operator's home screen.
type Summary struct {
	OperatorName string
	Currency     string

	// UnpaidMinor is what we owe and have not paid: every issued statement
	// that is not marked paid, including disputed ones. A disputed month is
	// still money we owe — the disagreement is about how much.
	UnpaidMinor      int64
	UnpaidStatements int

	// AwaitingClaim is statements we have issued that the operator has not
	// confirmed or disputed. It is the operator's to-do list, and the reason
	// the home screen can be useful on a month with nothing else happening.
	AwaitingClaim int

	// This calendar month so far, in Asia/Aden.
	MonthBytes int64
	MonthStart time.Time

	// MonthEstimateMinor is MonthBytes priced at the rate in force today. An
	// estimate and labelled as one: the month is not over, late packets are
	// still arriving, and a rate change before month end would reprice the
	// days after it. The real number is the statement.
	//
	// RateKnown is false when no rate covers today, in which case the estimate
	// is zero and the screen says so rather than showing a confident 0 YER.
	MonthEstimateMinor int64
	MonthMinorPerGB    int64
	RateKnown          bool

	// Yesterday, for the "is today normal" comparison that needs no chart.
	YesterdayBytes int64

	// Right now.
	SessionsLive int
	RoutersLive  int
	RoutersTotal int
	Sites        int

	// UnbilledBytes is usage at this operator's routers in the current month
	// that matched no card. Normally zero. See migration 0013.
	UnbilledBytes int64
}

// Summary reads the home screen in one round trip per block.
//
// Deliberately several small queries rather than one clever one. They hit
// different tables with different indexes, and a single query joining sessions,
// statements, routers and a month of usage would be a plan nobody can read and
// a lock on four tables to draw a page.
func (pt *Portal) Summary(ctx context.Context, s Scope, now time.Time) (Summary, error) {
	out := Summary{OperatorName: s.name, Currency: "YER"}

	month := MonthOf(now)
	out.MonthStart = month.Start

	// What we owe.
	const money = `
		SELECT COALESCE(sum(amount_minor), 0)::bigint,
		       count(*)::int,
		       count(*) FILTER (WHERE status = 'issued' AND claimed_bytes IS NULL)::int
		FROM operator_statements
		WHERE operator_id = $1 AND status <> 'paid'`
	if err := pt.p.db.QueryRow(ctx, money, s.operatorID).Scan(
		&out.UnpaidMinor, &out.UnpaidStatements, &out.AwaitingClaim); err != nil {
		return Summary{}, fmt.Errorf("unpaid: %w", err)
	}

	// This month, and yesterday, from the same scan.
	dayStart := startOfDay(now)
	const usage = `
		SELECT COALESCE(sum(delta_in_bytes + delta_out_bytes), 0)::bigint,
		       COALESCE(sum(delta_in_bytes + delta_out_bytes)
		                FILTER (WHERE time >= $3 AND time < $4), 0)::bigint
		FROM usage_events
		WHERE operator_id = $1 AND time >= $2`
	if err := pt.p.db.QueryRow(ctx, usage, s.operatorID, month.Start,
		dayStart.AddDate(0, 0, -1), dayStart).Scan(
		&out.MonthBytes, &out.YesterdayBytes); err != nil {
		return Summary{}, fmt.Errorf("month usage: %w", err)
	}

	// The rate in force today, for the estimate.
	const rate = `
		SELECT minor_per_gb FROM operator_rates
		WHERE operator_id = $1 AND effective_from <= $2::date
		ORDER BY effective_from DESC LIMIT 1`
	// dateIn(now), not now. dateArg formats whatever zone the value carries,
	// and `now` is a real instant — on a UTC server that is the UTC date, while
	// a rate is stored on its Aden date. Between midnight and 03:00 in Aden the
	// two differ, so a rate agreed to start today was read as starting
	// tomorrow: RateKnown false and a zero estimate on the operator's dashboard
	// for the first three hours of the day it came into force.
	//
	// Every other date in this function already does this — startOfDay and
	// MonthOf both convert to billingLoc first. This one line did not.
	err := pt.p.db.QueryRow(ctx, rate, s.operatorID, dateArg(dateIn(now))).Scan(&out.MonthMinorPerGB)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		out.RateKnown = false
	case err != nil:
		return Summary{}, fmt.Errorf("rate: %w", err)
	default:
		out.RateKnown = true
		out.MonthEstimateMinor = billing.Amount(out.MonthBytes, out.MonthMinorPerGB)
	}

	// Who is online, and what is up. Counted from sessions rather than from a
	// router's own report, because nothing reads the router — a session with
	// no ended_at and a recent last_seen_at is the only evidence we have that
	// anybody is actually using the shop right now.
	const live = `
		SELECT count(*) FILTER (WHERE s.ended_at IS NULL AND s.last_seen_at > $2)::int
		FROM sessions s WHERE s.operator_id = $1 AND s.started_at > $3`
	if err := pt.p.db.QueryRow(ctx, live, s.operatorID,
		now.Add(-15*time.Minute), now.AddDate(0, 0, -2)).Scan(&out.SessionsLive); err != nil {
		return Summary{}, fmt.Errorf("live sessions: %w", err)
	}

	const kit = `
		SELECT count(*) FILTER (WHERE status = 'live')::int,
		       count(*) FILTER (WHERE status <> 'removed')::int
		FROM routers WHERE operator_id = $1`
	if err := pt.p.db.QueryRow(ctx, kit, s.operatorID).Scan(
		&out.RoutersLive, &out.RoutersTotal); err != nil {
		return Summary{}, fmt.Errorf("routers: %w", err)
	}

	const sites = `SELECT count(*)::int FROM sites
	               WHERE operator_id = $1 AND status = 'active'`
	if err := pt.p.db.QueryRow(ctx, sites, s.operatorID).Scan(&out.Sites); err != nil {
		return Summary{}, fmt.Errorf("sites: %w", err)
	}

	const unbilled = `
		SELECT COALESCE(sum(input_bytes + output_bytes), 0)::bigint
		FROM unattributed_usage
		WHERE operator_id = $1 AND last_seen_at >= $2`
	if err := pt.p.db.QueryRow(ctx, unbilled, s.operatorID, month.Start).
		Scan(&out.UnbilledBytes); err != nil {
		return Summary{}, fmt.Errorf("unbilled: %w", err)
	}

	return out, nil
}

// ─── Charts ──────────────────────────────────────────────────────────────

// maxRange bounds every windowed query below.
//
// Not for our sake — for the operator's. A date picker with no limit is a
// request for four years of rows that times out and looks like the page is
// broken. Ninety-two days is a quarter, which is the longest window anybody
// asks for without meaning "a year", and a year is what the statement list is.
const maxRange = 92 * 24 * time.Hour

// ErrRangeTooWide is a from/to further apart than maxRange.
var ErrRangeTooWide = errors.New("that date range is too wide")

func checkRange(from, to time.Time) error {
	if !to.After(from) {
		return invalid("the end of the range must be after its start")
	}
	if to.Sub(from) > maxRange {
		return fmt.Errorf("%w: at most %d days", ErrRangeTooWide, int(maxRange.Hours()/24))
	}
	return nil
}

// DayUsage is one civil day in Asia/Aden.
type DayUsage struct {
	Day      time.Time
	InBytes  int64
	OutBytes int64
	Seconds  int64
	Cards    int
}

func (d DayUsage) Bytes() int64 { return d.InBytes + d.OutBytes }

// DailyUsage is the main chart: one point per day.
//
// Days with no traffic are returned as zero rows rather than omitted. A chart
// that skips empty days draws a straight line across an outage and makes the
// worst week of the month look like the quietest.
func (pt *Portal) DailyUsage(ctx context.Context, s Scope, from, to time.Time) ([]DayUsage, error) {
	if err := checkRange(from, to); err != nil {
		return nil, err
	}

	const q = `
		SELECT (time AT TIME ZONE $4)::date AS day,
		       sum(delta_in_bytes)::bigint,
		       sum(delta_out_bytes)::bigint,
		       sum(delta_seconds)::bigint,
		       count(DISTINCT card_id)::int
		FROM usage_events
		WHERE operator_id = $1 AND time >= $2 AND time < $3
		GROUP BY 1 ORDER BY 1`

	rows, err := pt.p.db.Query(ctx, q, s.operatorID, from, to, billing.Zone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := map[string]DayUsage{}
	for rows.Next() {
		var d DayUsage
		if err := rows.Scan(&d.Day, &d.InBytes, &d.OutBytes, &d.Seconds, &d.Cards); err != nil {
			return nil, err
		}
		d.Day = dateFromDB(d.Day)
		seen[dateArg(d.Day)] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := []DayUsage{}
	for day := startOfDay(from); day.Before(to); day = day.AddDate(0, 0, 1) {
		if d, ok := seen[dateArg(day)]; ok {
			out = append(out, d)
			continue
		}
		out = append(out, DayUsage{Day: day})
	}
	return out, nil
}

// RouterUsage is one router's share of a window.
type RouterUsage struct {
	RouterID   uuid.UUID
	RouterName string
	SiteName   string
	City       string
	InBytes    int64
	OutBytes   int64
	Cards      int
}

func (r RouterUsage) Bytes() int64 { return r.InBytes + r.OutBytes }

// UsageByRouter answers "which of my shops is actually earning".
//
// Routers with no traffic in the window are included with zeros, because a shop
// that served nothing all month is the most important row on the page and
// leaving it out is how it stays unnoticed.
func (pt *Portal) UsageByRouter(ctx context.Context, s Scope, from, to time.Time) ([]RouterUsage, error) {
	if err := checkRange(from, to); err != nil {
		return nil, err
	}

	const q = `
		SELECT r.id, r.name, si.name, si.city,
		       COALESCE(u.in_bytes, 0)::bigint,
		       COALESCE(u.out_bytes, 0)::bigint,
		       COALESCE(u.cards, 0)::int
		FROM routers r
		JOIN sites si ON si.id = r.site_id
		LEFT JOIN (
			SELECT router_id,
			       sum(delta_in_bytes)  AS in_bytes,
			       sum(delta_out_bytes) AS out_bytes,
			       count(DISTINCT card_id) AS cards
			FROM usage_events
			WHERE operator_id = $1 AND time >= $2 AND time < $3
			GROUP BY router_id
		) u ON u.router_id = r.id
		WHERE r.operator_id = $1 AND r.status <> 'removed'
		ORDER BY COALESCE(u.in_bytes + u.out_bytes, 0) DESC, r.name`

	rows, err := pt.p.db.Query(ctx, q, s.operatorID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []RouterUsage{}
	for rows.Next() {
		var r RouterUsage
		if err := rows.Scan(&r.RouterID, &r.RouterName, &r.SiteName, &r.City,
			&r.InBytes, &r.OutBytes, &r.Cards); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// HourBucket is one hour of the day, averaged over the window.
type HourBucket struct {
	Hour  int // 0-23, Asia/Aden
	Bytes int64
}

// HourlyProfile is when this operator's shops are actually busy.
//
// Twenty-four buckets, always, in order. This is the one number on the whole
// dashboard an operator can act on the same week: it says which hours justify a
// bigger upstream link and which hours the shop could close.
func (pt *Portal) HourlyProfile(ctx context.Context, s Scope, from, to time.Time) ([]HourBucket, error) {
	if err := checkRange(from, to); err != nil {
		return nil, err
	}

	const q = `
		SELECT EXTRACT(HOUR FROM (time AT TIME ZONE $4))::int AS h,
		       sum(delta_in_bytes + delta_out_bytes)::bigint
		FROM usage_events
		WHERE operator_id = $1 AND time >= $2 AND time < $3
		GROUP BY 1`

	rows, err := pt.p.db.Query(ctx, q, s.operatorID, from, to, billing.Zone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]HourBucket, 24)
	for h := range out {
		out[h].Hour = h
	}
	for rows.Next() {
		var h int
		var b int64
		if err := rows.Scan(&h, &b); err != nil {
			return nil, err
		}
		if h >= 0 && h < 24 {
			out[h].Bytes = b
		}
	}
	return out, rows.Err()
}

// ─── Statements ──────────────────────────────────────────────────────────

// Statements is this operator's invoices, newest first, without lines.
func (pt *Portal) Statements(ctx context.Context, s Scope) ([]Statement, error) {
	id := s.operatorID
	return pt.a.ListStatements(ctx, &id)
}

// Statement is one invoice with its full breakdown.
//
// A statement belonging to somebody else returns ErrNoStatement, which the
// handler turns into 404 — not 403. A 403 confirms the id exists, and an id
// that exists is a thing to go looking for.
func (pt *Portal) Statement(ctx context.Context, s Scope, id uuid.UUID) (Statement, error) {
	got, err := pt.a.StatementByID(ctx, id)
	if err != nil {
		return Statement{}, err
	}
	if got.OperatorID != s.operatorID {
		return Statement{}, fmt.Errorf("%w: %s", ErrNoStatement, id)
	}
	return got, nil
}

// Claim records what the operator says we owe, or their agreement with us.
//
// ─── Confirming and disputing are the same write ─────────────────────────
//
// A claim equal to our numbers is agreement; a claim different from them is a
// disagreement. There is no threshold in here deciding which — migration 0016
// says so in its own words, and for the right reason: how far apart is too far
// is a judgement that changes as we learn what normal looks like, and a number
// baked into this function is one nobody can tune.
//
// What the caller does decide is the status. disputed is passed in by the
// handler from which button was pressed, so the operator's intent is recorded
// rather than inferred from arithmetic.
func (pt *Portal) Claim(ctx context.Context, s Scope, actor audit.Actor,
	id uuid.UUID, claimedBytes, claimedAmountMinor int64, note string,
	disputed bool) (Statement, error) {

	// Ownership first, and outside the write. Checking it afterwards would mean
	// a stranger's claim was written and then rolled back, and the audit entry
	// RecordOperatorClaim writes would already name the wrong operator.
	if _, err := pt.Statement(ctx, s, id); err != nil {
		return Statement{}, err
	}

	got, err := pt.a.RecordOperatorClaim(ctx, actor, id, claimedBytes,
		claimedAmountMinor, note)
	if err != nil {
		return Statement{}, err
	}

	// Only ever issued -> disputed. A paid statement is settled and an operator
	// cannot reopen it by pressing a button; that is a conversation with a
	// person, and SetStatementStatus is how it ends.
	if disputed && got.Status == "issued" {
		if _, err := pt.a.SetStatementStatus(ctx, actor, id, "disputed"); err != nil {
			return Statement{}, err
		}
		return pt.Statement(ctx, s, id)
	}
	return got, nil
}

// ─── Equipment ───────────────────────────────────────────────────────────

// PortalRouter is one of the operator's routers as they may see it.
//
// Deliberately NOT the admin's view. No nas_identifier, no tunnel address, no
// config revision, nothing from radius_clients or wg_peers. An operator needs
// to know whether their box is working, not how it authenticates — and
// nas_identifier in particular is the string that decides whose money a session
// becomes.
type PortalRouter struct {
	ID         uuid.UUID
	Name       string
	SiteName   string
	City       string
	Status     string
	LastSeenAt *time.Time
	Model      string
	Version    string

	// Last24Bytes separates "connected" from "working". A router can be live
	// and have served nothing since yesterday, which is the failure an operator
	// actually wants to catch.
	Last24Bytes int64
	SessionsNow int
}

func (pt *Portal) Routers(ctx context.Context, s Scope, now time.Time) ([]PortalRouter, error) {
	const q = `
		SELECT r.id, r.name, si.name, si.city, r.status, r.last_seen_at,
		       COALESCE(r.board_model, ''), COALESCE(r.routeros_version, ''),
		       COALESCE(u.bytes, 0)::bigint,
		       COALESCE(s.live, 0)::int
		FROM routers r
		JOIN sites si ON si.id = r.site_id
		LEFT JOIN (
			SELECT router_id, sum(delta_in_bytes + delta_out_bytes) AS bytes
			FROM usage_events
			WHERE operator_id = $1 AND time >= $2
			GROUP BY router_id
		) u ON u.router_id = r.id
		LEFT JOIN (
			SELECT router_id, count(*) AS live
			FROM sessions
			WHERE operator_id = $1 AND ended_at IS NULL AND last_seen_at > $3
			GROUP BY router_id
		) s ON s.router_id = r.id
		WHERE r.operator_id = $1 AND r.status <> 'removed'
		ORDER BY si.city, si.name, r.name`

	rows, err := pt.p.db.Query(ctx, q, s.operatorID,
		now.AddDate(0, 0, -1), now.Add(-15*time.Minute))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PortalRouter{}
	for rows.Next() {
		var r PortalRouter
		if err := rows.Scan(&r.ID, &r.Name, &r.SiteName, &r.City, &r.Status,
			&r.LastSeenAt, &r.Model, &r.Version, &r.Last24Bytes,
			&r.SessionsNow); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ─── The account ─────────────────────────────────────────────────────────

// Account is who the operator is to us, and on what terms.
type Account struct {
	OperatorID uuid.UUID
	LegalName  string
	Status     string
	CreatedAt  time.Time

	// OnboardedAt is when this operator went live with us, or nil if they have
	// not yet. Shown because it is the answer to "how long have I been with
	// NetLink", which is the first thing anybody checks on their own account
	// page.
	OnboardedAt *time.Time

	ContactName  string
	ContactPhone string

	// Rates are every agreed price, newest first, with their effective dates.
	// The whole history, not just today's: an operator checking an old
	// statement needs to see the rate that applied then, and a single "current
	// rate" makes a correctly-priced old month look wrong.
	Rates []Rate

	Sites []AccountSite
}

type AccountSite struct {
	ID      uuid.UUID
	Name    string
	City    string
	Status  string
	Routers int
}

func (pt *Portal) Account(ctx context.Context, s Scope) (Account, error) {
	out := Account{OperatorID: s.operatorID}

	const head = `
		SELECT o.legal_name, o.status, o.created_at, o.onboarded_at,
		       COALESCE(u.full_name, ''), COALESCE(u.phone_e164, '')
		FROM operators o
		LEFT JOIN users u ON u.id = o.contact_user_id
		WHERE o.id = $1`
	if err := pt.p.db.QueryRow(ctx, head, s.operatorID).Scan(&out.LegalName,
		&out.Status, &out.CreatedAt, &out.OnboardedAt,
		&out.ContactName, &out.ContactPhone); err != nil {
		return Account{}, err
	}

	rates, err := pt.a.OperatorRates(ctx, s.operatorID)
	if err != nil {
		return Account{}, err
	}
	out.Rates = rates

	const sites = `
		SELECT si.id, si.name, si.city, si.status,
		       count(r.id) FILTER (WHERE r.status <> 'removed')::int
		FROM sites si
		LEFT JOIN routers r ON r.site_id = si.id
		WHERE si.operator_id = $1
		GROUP BY si.id, si.name, si.city, si.status
		ORDER BY si.city, si.name`

	rows, err := pt.p.db.Query(ctx, sites, s.operatorID)
	if err != nil {
		return Account{}, err
	}
	defer rows.Close()

	out.Sites = []AccountSite{}
	for rows.Next() {
		var a AccountSite
		if err := rows.Scan(&a.ID, &a.Name, &a.City, &a.Status, &a.Routers); err != nil {
			return Account{}, err
		}
		out.Sites = append(out.Sites, a)
	}
	return out, rows.Err()
}

// startOfDay is midnight in Asia/Aden, which is where every civil date in this
// system is anchored.
func startOfDay(t time.Time) time.Time {
	local := t.In(billingLoc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, billingLoc)
}
