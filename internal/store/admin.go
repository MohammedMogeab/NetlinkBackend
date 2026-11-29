package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
)

// Admin is the write side of everything the team does.
//
// Until now these rows were created by two command-line tools that each held
// their own SQL, which meant every person doing this work needed a login on the
// server that holds every RADIUS secret in the country — and nothing recorded
// who did what. Both tools now call this, and so does the HTTP API, so there is
// one implementation and one audit trail rather than two of each.
//
// ─── Why every method takes an audit.Actor ───────────────────────────────
//
// Not a context value. An actor read from the context is an actor that can be
// absent, and the compiler cannot tell you which of thirty call sites forgot
// it. As a parameter it cannot be left out, and Valid() refuses the zero value
// before any work is done rather than after.
//
// ─── Why every write is a transaction ────────────────────────────────────
//
// The audit row commits with the change it records. Written separately, a crash
// between the two leaves either a change nobody can account for or a record of
// something that did not happen — and afterwards there is no way to tell which
// of the two you are looking at.
type Admin struct{ p *Postgres }

func (p *Postgres) Admin() *Admin { return &Admin{p: p} }

var (
	ErrNoOperator   = errors.New("operator does not exist")
	ErrNoSite       = errors.New("site does not exist")
	ErrNoPackage    = errors.New("package does not exist")
	ErrNoUser       = errors.New("user does not exist")
	ErrPhoneTaken   = errors.New("an account with that phone number already exists")
	ErrBadActor     = errors.New("who is doing this was not recorded")
	ErrNothingToSet = errors.New("nothing to change")

	// ErrInvalid marks a refusal caused by what the caller sent, as opposed to
	// a fault on our side.
	//
	// It exists so the HTTP layer can answer VALIDATION_FAILED with the reason
	// instead of INTERNAL with nothing. Every one of these is a different
	// sentence — "an Arabic name is required", "a rate of 0 is not a price" —
	// and a sentinel per sentence would be thirty variables nobody ever matches
	// on. One sentinel and the sentence as the message says both things.
	//
	// The alternative, which this replaced, was the HTTP layer looking for
	// substrings like "is required" in the error text. That works until somebody
	// rewords a message, and then a validation error silently becomes a 500.
	ErrInvalid = errors.New("invalid")
)

// invalidErr carries its own message and still matches ErrInvalid.
//
// Wrapping with %w would put "invalid: " in front of every message; this keeps
// the sentence clean and errors.Is working.
type invalidErr struct{ msg string }

func (e invalidErr) Error() string        { return e.msg }
func (e invalidErr) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, a ...any) error {
	return invalidErr{msg: fmt.Sprintf(format, a...)}
}

// inTx runs fn in a transaction and commits only if it returns nil.
//
// The deferred Rollback is not belt and braces: fn can return an error at any
// of several points, and without it each of those paths has to remember. A
// rollback after a successful commit is a no-op, which is why this is safe.
func (a *Admin) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := a.p.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ─── Operators ───────────────────────────────────────────────────────────

// Operator is a business that owns routers, whose bandwidth we buy per GB.
type Operator struct {
	ID        uuid.UUID
	LegalName string
	Status    string

	// RateMinorPerGB is what we pay this operator per GB today, or nil if no
	// rate has ever been agreed.
	//
	// A pointer because "no rate" is a real and important state, and it is not
	// the same as zero: an operator without a rate cannot be invoiced at all,
	// whereas zero would produce a settled-looking month worth nothing. The
	// history lives in operator_rates; this is only the current number, for
	// display.
	RateMinorPerGB *int64

	OnboardedAt *time.Time
	CreatedAt   time.Time

	// Sites and Routers are counts, not lists. The one question anybody asks
	// of a list of operators is whether each has anything running yet.
	Sites   int
	Routers int
}

// NewOperator is what the caller supplies.
type NewOperator struct {
	LegalName string

	// RateMinorPerGB is what we will pay per GB, in minor units per 10^9 bytes.
	// 15000 is 150.00 YER per GB. Zero means no rate agreed yet, which is
	// allowed — an operator is often created before the price is settled.
	//
	// A whole number, never a float, for the same reason every other amount in
	// this system is: a price stored as 150.00 becomes 149.99999 on some machine
	// and then an invoice that does not reconcile.
	RateMinorPerGB int64

	// RateFrom is the date the rate applies from, in Asia/Aden. Zero means
	// today. Ignored when RateMinorPerGB is zero.
	RateFrom time.Time
}

func (a *Admin) CreateOperator(ctx context.Context, actor audit.Actor,
	in NewOperator) (Operator, error) {

	if !actor.Valid() {
		return Operator{}, ErrBadActor
	}
	if in.LegalName == "" {
		return Operator{}, invalid("a legal name is required")
	}
	if in.RateMinorPerGB < 0 {
		return Operator{}, invalid(
			"a rate of %d is not a price", in.RateMinorPerGB)
	}

	var op Operator
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		// revenue_share_bps is not written. It still exists, unread, so that a
		// rollback to the previous binary works — see migration 0014. Its
		// default of 0 is what new rows get.
		const q = `
			INSERT INTO operators (id, legal_name, status)
			VALUES ($1, $2, 'active')
			RETURNING id, legal_name, status, onboarded_at, created_at`

		if err := tx.QueryRow(ctx, q, uuid.New(), in.LegalName).
			Scan(&op.ID, &op.LegalName, &op.Status,
				&op.OnboardedAt, &op.CreatedAt); err != nil {
			return fmt.Errorf("insert operator: %w", err)
		}

		after := map[string]any{
			"legalName": op.LegalName,
			"status":    op.Status,
		}

		// The rate goes in the same transaction. An operator created with a
		// price, whose price then failed to save, is an operator somebody
		// believes has a rate and who cannot be invoiced.
		if in.RateMinorPerGB > 0 {
			from := in.RateFrom
			if from.IsZero() {
				from = Today()
			}
			from = from.In(billingLoc)
			from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, billingLoc)

			const rate = `
				INSERT INTO operator_rates
				    (id, operator_id, minor_per_gb, effective_from, created_by)
				VALUES ($1, $2, $3, $4, $5)`

			if _, err := tx.Exec(ctx, rate, uuid.New(), op.ID,
				in.RateMinorPerGB, from, actor.ID); err != nil {
				return fmt.Errorf("insert initial rate: %w", err)
			}

			// The weight, in the same transaction as the rate, exactly as
			// SetOperatorRate does it.
			//
			// Without this an operator created WITH a price kept the default
			// weight of 1.0 — "this operator costs exactly the standard" —
			// whatever price was typed. It was only ever computed when a price
			// was later CHANGED, so getting the price right first time was the
			// one way to be billed wrong: an operator at 200/GB served a 1 GB
			// card as 1000 MB instead of 750 and lost 50 rials a card, and one
			// at 142/GB short-changed the customer by 56 MB.
			//
			// The rate only takes effect `from`, which may be in the future.
			// recomputeWeight reads the rate in force TODAY and finds none in
			// that case, which leaves the weight at 1.0 until the day arrives
			// — correct, and the same answer SetOperatorRate gives.
			if err := recomputeWeight(ctx, tx, op.ID); err != nil {
				return err
			}

			// Recorded in this row rather than a second operator.rate_set one.
			//
			// Not a style choice: audit.Log cannot safely write two rows in one
			// transaction. `at` comes from now(), which in PostgreSQL is the
			// transaction's start time and so identical for both, and the chain
			// orders by (at, id) with id being a random UUIDv4 — so insertion
			// order and verification order disagree at random and Verify reports
			// the chain as broken.
			//
			// One row is also the more honest record: the rate was part of
			// creating this operator, not a separate decision. A later change to
			// it is its own operator.rate_set row, in its own transaction.
			after["rateMinorPerGb"] = in.RateMinorPerGB
			after["rateEffectiveFrom"] = from.Format("2006-01-02")
			op.RateMinorPerGB = &in.RateMinorPerGB
		}

		e := actor.Entry(audit.OperatorCreated)
		e.TargetType = "operator"
		e.TargetID = &op.ID
		e.After = after
		return audit.Log(ctx, tx, e)
	})
	return op, err
}

// OperatorPatch is a change to an operator. A nil field is left alone.
//
// Pointers rather than values, because zero is a real revenue share — it is
// what every operator starts on — and a struct of values cannot distinguish
// "set the share to nothing" from "do not touch the share".
// The rate is deliberately not here. It is effective-dated and append-only, so
// "change the rate" is not a patch to the operator — it is a new row, with its
// own date and its own audit entry. See SetOperatorRate.
type OperatorPatch struct {
	LegalName *string
	Status    *string
}

// operatorStatuses is the set the operators table's CHECK constraint allows.
//
// Checked here rather than left to the database, because a constraint violation
// arrives as an opaque pgx error and becomes a 500 — so the one person who most
// needs to be told "you meant suspended, not suspend" gets "something went
// wrong" instead. The list is duplicated from 0002_identity.sql, which is the
// cost of the better message; the test below fails if they ever disagree.
var operatorStatuses = map[string]bool{
	"pending": true, "active": true, "suspended": true, "ended": true,
}

func (a *Admin) UpdateOperator(ctx context.Context, actor audit.Actor,
	id uuid.UUID, patch OperatorPatch) (Operator, error) {

	if !actor.Valid() {
		return Operator{}, ErrBadActor
	}
	if patch.LegalName == nil && patch.Status == nil {
		return Operator{}, ErrNothingToSet
	}
	if patch.Status != nil && !operatorStatuses[*patch.Status] {
		return Operator{}, invalid(
			"%q is not an operator status; use pending, active, suspended or ended",
			*patch.Status)
	}

	var op Operator
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		// Read the old values first, inside the transaction. The audit row has
		// to say what a field was as well as what it became: "changed to
		// suspended" is not evidence of anything without the value it replaced.
		var before Operator
		const read = `
			SELECT id, legal_name, status, onboarded_at, created_at
			FROM operators WHERE id = $1 FOR UPDATE`

		if err := tx.QueryRow(ctx, read, id).Scan(&before.ID, &before.LegalName,
			&before.Status, &before.OnboardedAt, &before.CreatedAt); err != nil {

			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoOperator, id)
			}
			return err
		}

		// COALESCE against typed nulls, so one statement handles any combination
		// of fields instead of assembling SQL from strings.
		const q = `
			UPDATE operators
			SET legal_name = COALESCE($2, legal_name),
			    status     = COALESCE($3, status)
			WHERE id = $1
			RETURNING id, legal_name, status, onboarded_at, created_at,
			          (SELECT r.minor_per_gb FROM operator_rates r
			            WHERE r.operator_id = operators.id
			              AND r.effective_from <= $4
			            ORDER BY r.effective_from DESC LIMIT 1)`

		if err := tx.QueryRow(ctx, q, id, patch.LegalName, patch.Status, Today()).
			Scan(&op.ID, &op.LegalName, &op.Status, &op.OnboardedAt,
				&op.CreatedAt, &op.RateMinorPerGB); err != nil {
			return fmt.Errorf("update operator: %w", err)
		}

		e := actor.Entry(audit.OperatorUpdated)
		e.TargetType = "operator"
		e.TargetID = &op.ID
		e.Before = map[string]any{
			"legalName": before.LegalName,
			"status":    before.Status,
		}
		e.After = map[string]any{
			"legalName": op.LegalName,
			"status":    op.Status,
		}
		return audit.Log(ctx, tx, e)
	})
	return op, err
}

func (a *Admin) ListOperators(ctx context.Context) ([]Operator, error) {
	// The counts come from the same query. Two round trips per operator is what
	// turns a list of forty into a page that takes a second to open.
	const q = `
		SELECT o.id, o.legal_name, o.status,
		       o.onboarded_at, o.created_at,
		       (SELECT r.minor_per_gb FROM operator_rates r
		         WHERE r.operator_id = o.id AND r.effective_from <= $1
		         ORDER BY r.effective_from DESC LIMIT 1),
		       (SELECT count(*) FROM sites   s WHERE s.operator_id = o.id),
		       (SELECT count(*) FROM routers r WHERE r.operator_id = o.id
		                                         AND r.status <> 'removed')
		FROM operators o
		ORDER BY o.legal_name`

	rows, err := a.p.db.Query(ctx, q, Today())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Operator{}
	for rows.Next() {
		var o Operator
		if err := rows.Scan(&o.ID, &o.LegalName, &o.Status,
			&o.OnboardedAt, &o.CreatedAt, &o.RateMinorPerGB,
			&o.Sites, &o.Routers); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (a *Admin) GetOperator(ctx context.Context, id uuid.UUID) (Operator, error) {
	const q = `
		SELECT o.id, o.legal_name, o.status,
		       o.onboarded_at, o.created_at,
		       (SELECT r.minor_per_gb FROM operator_rates r
		         WHERE r.operator_id = o.id AND r.effective_from <= $2
		         ORDER BY r.effective_from DESC LIMIT 1),
		       (SELECT count(*) FROM sites   s WHERE s.operator_id = o.id),
		       (SELECT count(*) FROM routers r WHERE r.operator_id = o.id
		                                         AND r.status <> 'removed')
		FROM operators o WHERE o.id = $1`

	var o Operator
	err := a.p.db.QueryRow(ctx, q, id, Today()).Scan(&o.ID, &o.LegalName, &o.Status,
		&o.OnboardedAt, &o.CreatedAt, &o.RateMinorPerGB, &o.Sites, &o.Routers)

	if errors.Is(err, pgx.ErrNoRows) {
		return Operator{}, fmt.Errorf("%w: %s", ErrNoOperator, id)
	}
	return o, err
}

// ─── Sites ───────────────────────────────────────────────────────────────

// Site is one shop, cafe or building.
type Site struct {
	ID         uuid.UUID
	OperatorID uuid.UUID
	Name       string
	City       string
	District   *string
	Status     string
	CreatedAt  time.Time

	// OperatorName so a list of sites is readable without a second request.
	OperatorName string
	Routers      int
}

type NewSite struct {
	OperatorID uuid.UUID
	Name       string
	City       string
	District   string
}

func (a *Admin) CreateSite(ctx context.Context, actor audit.Actor,
	in NewSite) (Site, error) {

	if !actor.Valid() {
		return Site{}, ErrBadActor
	}
	if in.Name == "" || in.City == "" {
		return Site{}, invalid("a name and a city are required")
	}

	var s Site
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		// Checked here so the error names the operator instead of quoting a
		// foreign key constraint at somebody who typed one wrong character.
		if err := tx.QueryRow(ctx,
			`SELECT legal_name FROM operators WHERE id = $1`,
			in.OperatorID).Scan(&s.OperatorName); err != nil {

			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoOperator, in.OperatorID)
			}
			return err
		}

		const q = `
			INSERT INTO sites (id, operator_id, name, city, district, status)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), 'active')
			RETURNING id, operator_id, name, city, district, status, created_at`

		if err := tx.QueryRow(ctx, q, uuid.New(), in.OperatorID, in.Name,
			in.City, in.District).Scan(&s.ID, &s.OperatorID, &s.Name, &s.City,
			&s.District, &s.Status, &s.CreatedAt); err != nil {
			return fmt.Errorf("insert site: %w", err)
		}

		e := actor.Entry(audit.SiteCreated)
		e.TargetType = "site"
		e.TargetID = &s.ID
		e.After = map[string]any{
			"operatorId": s.OperatorID.String(),
			"name":       s.Name,
			"city":       s.City,
		}
		return audit.Log(ctx, tx, e)
	})
	return s, err
}

// OperatorOfSite answers the one question enrolment needs about a site.
//
// A router's operator is always taken from its site, never from the request.
// Accepting both is accepting that they can disagree, and a router filed under
// the wrong operator credits its sessions — and its money — to the wrong person.
func (a *Admin) OperatorOfSite(ctx context.Context, siteID uuid.UUID) (uuid.UUID, error) {
	var operatorID uuid.UUID
	err := a.p.db.QueryRow(ctx,
		`SELECT operator_id FROM sites WHERE id = $1`, siteID).Scan(&operatorID)

	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("%w: %s", ErrNoSite, siteID)
	}
	return operatorID, err
}

// ListSites returns every site, or only one operator's when operatorID is set.
func (a *Admin) ListSites(ctx context.Context, operatorID *uuid.UUID) ([]Site, error) {
	// $1 IS NULL OR ... rather than two queries. One statement cannot drift
	// away from the other when a column is added to the list.
	const q = `
		SELECT s.id, s.operator_id, s.name, s.city, s.district, s.status,
		       s.created_at, o.legal_name,
		       (SELECT count(*) FROM routers r WHERE r.site_id = s.id
		                                         AND r.status <> 'removed')
		FROM sites s
		JOIN operators o ON o.id = s.operator_id
		WHERE ($1::uuid IS NULL OR s.operator_id = $1)
		ORDER BY o.legal_name, s.city, s.name`

	rows, err := a.p.db.Query(ctx, q, operatorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Site{}
	for rows.Next() {
		var s Site
		if err := rows.Scan(&s.ID, &s.OperatorID, &s.Name, &s.City, &s.District,
			&s.Status, &s.CreatedAt, &s.OperatorName, &s.Routers); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ─── Routers ─────────────────────────────────────────────────────────────

// Router is one MikroTik, with everything a person asks about it.
//
// Reads only. Creating a router means minting secrets and rendering a config,
// which is internal/provision's job — this reports on what that produced.
type Router struct {
	ID         uuid.UUID
	SiteID     uuid.UUID
	OperatorID uuid.UUID
	Name       string
	NAS        string
	Status     string
	Version    *string
	Board      *string
	LastSeenAt *time.Time
	CreatedAt  time.Time

	SiteName     string
	OperatorName string

	// TunnelIP is empty until an address is assigned, which is never in
	// practice — Enrol assigns one — but the LEFT JOIN makes it possible and a
	// listing must not fail on it.
	TunnelIP string

	// HasKey is the difference between a router that can connect and one that
	// is still waiting for its operator to run the config.
	HasKey bool

	// Revision is the highest config revision recorded for this router.
	Revision int
}

type RouterFilter struct {
	OperatorID *uuid.UUID
	SiteID     *uuid.UUID
	Status     string
}

func (a *Admin) ListRouters(ctx context.Context, f RouterFilter) ([]Router, error) {
	const q = `
		SELECT r.id, r.site_id, r.operator_id, r.name, r.nas_identifier,
		       r.status, r.routeros_version, r.board_model, r.last_seen_at,
		       r.created_at, s.name, o.legal_name,
		       COALESCE(host(p.allowed_ip), ''),
		       (p.public_key IS NOT NULL),
		       COALESCE((SELECT max(revision) FROM config_revisions c
		                 WHERE c.router_id = r.id), 0)
		FROM routers r
		JOIN sites     s ON s.id = r.site_id
		JOIN operators o ON o.id = r.operator_id
		LEFT JOIN wg_peers p ON p.router_id = r.id
		WHERE r.status <> 'removed'
		  AND ($1::uuid IS NULL OR r.operator_id = $1)
		  AND ($2::uuid IS NULL OR r.site_id     = $2)
		  AND ($3 = ''         OR r.status       = $3)
		ORDER BY o.legal_name, s.name, r.name`

	rows, err := a.p.db.Query(ctx, q, f.OperatorID, f.SiteID, f.Status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanRouters(rows)
}

func (a *Admin) GetRouter(ctx context.Context, id uuid.UUID) (Router, error) {
	const q = `
		SELECT r.id, r.site_id, r.operator_id, r.name, r.nas_identifier,
		       r.status, r.routeros_version, r.board_model, r.last_seen_at,
		       r.created_at, s.name, o.legal_name,
		       COALESCE(host(p.allowed_ip), ''),
		       (p.public_key IS NOT NULL),
		       COALESCE((SELECT max(revision) FROM config_revisions c
		                 WHERE c.router_id = r.id), 0)
		FROM routers r
		JOIN sites     s ON s.id = r.site_id
		JOIN operators o ON o.id = r.operator_id
		LEFT JOIN wg_peers p ON p.router_id = r.id
		WHERE r.id = $1`

	rows, err := a.p.db.Query(ctx, q, id)
	if err != nil {
		return Router{}, err
	}
	defer rows.Close()

	list, err := scanRouters(rows)
	if err != nil {
		return Router{}, err
	}
	if len(list) == 0 {
		return Router{}, fmt.Errorf("%w: %s", ErrNoRouterRow, id)
	}
	return list[0], nil
}

// ErrNoRouterRow is separate from provision.ErrNoRouter on purpose: this
// package must not import provision, which imports nothing from here either.
var ErrNoRouterRow = errors.New("router does not exist")

func scanRouters(rows pgx.Rows) ([]Router, error) {
	out := []Router{}
	for rows.Next() {
		var r Router
		if err := rows.Scan(&r.ID, &r.SiteID, &r.OperatorID, &r.Name, &r.NAS,
			&r.Status, &r.Version, &r.Board, &r.LastSeenAt, &r.CreatedAt,
			&r.SiteName, &r.OperatorName, &r.TunnelIP, &r.HasKey,
			&r.Revision); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ─── Packages ────────────────────────────────────────────────────────────

// Package is one thing a customer can buy.
type Package struct {
	ID       uuid.UUID
	NameAR   string
	NameEN   string
	Price    int64
	Currency string
	Region   *string

	// DataBytes and TimeSeconds are nil for unlimited. Zero is not unlimited
	// and the database refuses it — see migration 0003.
	DataBytes   *int64
	TimeSeconds *int64

	ValiditySeconds int64
	UploadBPS       int64
	DownloadBPS     int64

	SessionTimeoutSeconds *int64
	IdleTimeoutSeconds    *int64

	Active    bool
	SortOrder int
	CreatedAt time.Time
}

// NewPackage is what a person types. The nil-means-unlimited rule is the
// caller's to get right, and it is the one thing about packages that is easy to
// get wrong: a package created with a zero data limit is a package that sells
// and then lets nobody online.
type NewPackage struct {
	NameAR string
	NameEN string
	Price  int64
	Region string

	DataBytes   *int64
	TimeSeconds *int64

	ValiditySeconds int64
	UploadBPS       int64
	DownloadBPS     int64

	SessionTimeoutSeconds *int64
	IdleTimeoutSeconds    *int64
}

func (a *Admin) CreatePackage(ctx context.Context, actor audit.Actor,
	in NewPackage) (Package, error) {

	if !actor.Valid() {
		return Package{}, ErrBadActor
	}
	switch {
	case in.NameAR == "":
		// Arabic is not optional. Most customers cannot read the English name,
		// and a package they cannot read is a package they will not buy.
		return Package{}, invalid("an Arabic name is required")
	case in.ValiditySeconds <= 0:
		return Package{}, invalid("validity is required: a card must expire eventually")
	case in.Price < 0:
		return Package{}, invalid("a price cannot be negative")
	case in.UploadBPS <= 0 || in.DownloadBPS <= 0:
		return Package{}, invalid("upload and download speeds are required")
	case in.DataBytes != nil && *in.DataBytes <= 0:
		return Package{}, invalid(
			"a data limit of zero is not unlimited; leave it unset for unlimited")
	case in.TimeSeconds != nil && *in.TimeSeconds <= 0:
		return Package{}, invalid(
			"a time limit of zero is not unlimited; leave it unset for unlimited")
	}

	name := map[string]string{"ar": in.NameAR}
	if in.NameEN != "" {
		name["en"] = in.NameEN
	}
	nameJSON, err := json.Marshal(name)
	if err != nil {
		return Package{}, err
	}

	var p Package
	err = a.inTx(ctx, func(tx pgx.Tx) error {
		const q = `
			INSERT INTO packages
				(id, name, price_minor, currency, region,
				 data_limit_bytes, time_limit_seconds, validity_seconds,
				 upload_bps, download_bps,
				 session_timeout_seconds, idle_timeout_seconds, is_active)
			VALUES ($1, $2, $3, 'YER', NULLIF($4, ''), $5, $6, $7, $8, $9,
			        $10, $11, true)
			RETURNING id, price_minor, currency, region, data_limit_bytes,
			          time_limit_seconds, validity_seconds, upload_bps,
			          download_bps, session_timeout_seconds,
			          idle_timeout_seconds, is_active, sort_order, created_at`

		if err := tx.QueryRow(ctx, q, uuid.New(), nameJSON, in.Price, in.Region,
			in.DataBytes, in.TimeSeconds, in.ValiditySeconds,
			in.UploadBPS, in.DownloadBPS,
			in.SessionTimeoutSeconds, in.IdleTimeoutSeconds).
			Scan(&p.ID, &p.Price, &p.Currency, &p.Region, &p.DataBytes,
				&p.TimeSeconds, &p.ValiditySeconds, &p.UploadBPS, &p.DownloadBPS,
				&p.SessionTimeoutSeconds, &p.IdleTimeoutSeconds, &p.Active,
				&p.SortOrder, &p.CreatedAt); err != nil {
			return fmt.Errorf("insert package: %w", err)
		}
		p.NameAR, p.NameEN = in.NameAR, in.NameEN

		e := actor.Entry(audit.PackageCreated)
		e.TargetType = "package"
		e.TargetID = &p.ID
		e.After = map[string]any{
			"nameAr":     p.NameAR,
			"priceMinor": p.Price,
			// Recorded as the words, not the numbers, because "unlimited" is
			// the fact that matters and a nil in a jsonb field reads as absent
			// rather than as a decision somebody made.
			"limit":    describePackageLimit(p.DataBytes, p.TimeSeconds),
			"validity": p.ValiditySeconds,
		}
		return audit.Log(ctx, tx, e)
	})
	return p, err
}

// RetirePackage takes a package off sale.
//
// It is never deleted. Cards already sold reference it for their speed limits
// and validity, and a card whose package vanished is a card that cannot be
// authenticated.
func (a *Admin) RetirePackage(ctx context.Context, actor audit.Actor, id uuid.UUID) error {
	if !actor.Valid() {
		return ErrBadActor
	}

	return a.inTx(ctx, func(tx pgx.Tx) error {
		var wasActive bool
		var nameAR *string
		if err := tx.QueryRow(ctx,
			`SELECT is_active, name->>'ar' FROM packages WHERE id = $1 FOR UPDATE`,
			id).Scan(&wasActive, &nameAR); err != nil {

			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoPackage, id)
			}
			return err
		}
		if !wasActive {
			// Not an error. Retiring a retired package is the state the caller
			// wanted, and failing would make a retry look like a problem.
			return nil
		}

		if _, err := tx.Exec(ctx,
			`UPDATE packages SET is_active = false WHERE id = $1`, id); err != nil {
			return fmt.Errorf("retire package: %w", err)
		}

		e := actor.Entry(audit.PackageRetired)
		e.TargetType = "package"
		e.TargetID = &id
		e.Before = map[string]any{"isActive": true, "nameAr": nameAR}
		e.After = map[string]any{"isActive": false}
		return audit.Log(ctx, tx, e)
	})
}

// ListPackages returns the catalogue. Retired ones are included only when asked
// for, because the common question is what is on sale now.
func (a *Admin) ListPackages(ctx context.Context, includeRetired bool) ([]Package, error) {
	const q = `
		SELECT id,
		       COALESCE(name->>'ar', ''), COALESCE(name->>'en', ''),
		       price_minor, currency, region,
		       data_limit_bytes, time_limit_seconds, validity_seconds,
		       upload_bps, download_bps,
		       session_timeout_seconds, idle_timeout_seconds,
		       is_active, sort_order, created_at
		FROM packages
		WHERE ($1 OR is_active)
		ORDER BY sort_order, price_minor`

	rows, err := a.p.db.Query(ctx, q, includeRetired)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Package{}
	for rows.Next() {
		var p Package
		if err := rows.Scan(&p.ID, &p.NameAR, &p.NameEN, &p.Price, &p.Currency,
			&p.Region, &p.DataBytes, &p.TimeSeconds, &p.ValiditySeconds,
			&p.UploadBPS, &p.DownloadBPS, &p.SessionTimeoutSeconds,
			&p.IdleTimeoutSeconds, &p.Active, &p.SortOrder,
			&p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// describePackageLimit says what a package gives, in words.
func describePackageLimit(dataBytes, timeSeconds *int64) string {
	const gb = billing.BytesPerGB
	switch {
	case dataBytes == nil && timeSeconds == nil:
		return "unlimited"
	case dataBytes == nil:
		return fmt.Sprintf("%.0f hours, unlimited data", float64(*timeSeconds)/3600)
	case timeSeconds == nil:
		return fmt.Sprintf("%.2f GB", float64(*dataBytes)/gb)
	default:
		return fmt.Sprintf("%.2f GB or %.0f hours",
			float64(*dataBytes)/gb, float64(*timeSeconds)/3600)
	}
}

// ─── Staff and admin logins ──────────────────────────────────────────────

// NewStaff creates a login for somebody on the team.
//
// PasswordHash, not a password: hashing belongs to internal/auth and this
// package must not be able to choose a weaker one. A staff account with a
// weaker hash than a customer's would be the easiest way in.
type NewStaff struct {
	Phone        string
	FullName     string
	PasswordHash string

	// Role is 'staff' or 'admin'. Nothing here may create a customer or a
	// supplier: those come from registration, which clamps the role itself.
	Role string
}

func (a *Admin) CreateStaff(ctx context.Context, actor audit.Actor,
	in NewStaff, phoneHash []byte) (uuid.UUID, error) {

	if !actor.Valid() {
		return uuid.Nil, ErrBadActor
	}
	switch {
	case in.Phone == "":
		return uuid.Nil, invalid("a phone number is required")
	case in.FullName == "":
		return uuid.Nil, invalid("a name is required")
	case in.PasswordHash == "":
		return uuid.Nil, invalid("a password hash is required")
	case in.Role != "staff" && in.Role != "admin":
		// Refused rather than defaulted to staff. A typo'd role that quietly
		// became the lower privilege would be a puzzling permission failure
		// later; one that quietly became the higher would be much worse.
		return uuid.Nil, invalid("role must be staff or admin, not %q", in.Role)
	case len(phoneHash) != 32:
		return uuid.Nil, invalid("a phone hash must be 32 bytes (sha-256)")
	}

	id := uuid.New()
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		const q = `
			INSERT INTO users (id, phone_e164, phone_hash, full_name, role,
			                   status, password_hash, locale)
			VALUES ($1, $2, $3, $4, $5, 'active', $6, 'ar')`

		if _, err := tx.Exec(ctx, q, id, in.Phone, phoneHash, in.FullName,
			in.Role, in.PasswordHash); err != nil {

			// 23505 is unique_violation. Reported as the thing that happened,
			// because "insert failed" sends somebody to the logs to find out
			// that a colleague already has an account.
			var pge *pgconn.PgError
			if errors.As(err, &pge) && pge.Code == "23505" {
				return fmt.Errorf("%w: %s", ErrPhoneTaken, in.Phone)
			}
			return fmt.Errorf("insert user: %w", err)
		}

		e := actor.Entry(audit.StaffCreated)
		e.TargetType = "user"
		e.TargetID = &id
		// The phone number is in the row already and this table is read by
		// reports and exported for disputes. The name and role are what a
		// reader needs; the number adds nothing and spreads it further.
		e.After = map[string]any{"fullName": in.FullName, "role": in.Role}
		return audit.Log(ctx, tx, e)
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// ─── Changing what an account is ─────────────────────────────────────────

// promotableRoles is what SetUserRole may set, and it is a short list on
// purpose.
//
// staff and admin are absent. Those are team membership and they are created by
// CreateStaff with a password somebody hands over deliberately. Allowing this
// path to reach them would turn "give this reseller wholesale prices" and "give
// this person the keys" into the same endpoint, which is exactly the confusion
// that produced the bug this function exists to replace.
var promotableRoles = map[string]bool{
	"customer": true,
	"supplier": true,
}

// SetUserRole moves an existing account between customer and supplier.
//
// ─── Why this function exists ────────────────────────────────────────────
//
// Registration used to let the caller pick. `if role != "supplier" { role =
// "customer" }` honoured the request precisely when it asked for supplier, so
// anybody could POST {"role":"supplier"} to /v1/auth/register and read wholesale
// prices — our buy prices, and therefore our margin — from a catalogue endpoint
// that needs no token.
//
// Registration now always creates a customer. This is the only way to become a
// supplier, it is admin-only at the HTTP layer, and it writes an audit row in
// the same transaction as the change. So the question "who gave this account
// wholesale prices, and when, and why" always has an answer.
//
// reason is required rather than optional. Every other admin write takes one
// through X-Reason; here it is the whole value of the record — "promoted to
// supplier" with no reason tells a reader nothing they could not already see.
func (a *Admin) SetUserRole(ctx context.Context, actor audit.Actor,
	userID uuid.UUID, role, reason string) error {

	if !actor.Valid() {
		return ErrBadActor
	}
	if !promotableRoles[role] {
		return invalid("%q is not a role this may set; use customer or "+
			"supplier (staff and admin are created with `staff add`)", role)
	}
	if strings.TrimSpace(reason) == "" {
		return invalid("a reason is required for a role change")
	}

	return a.inTx(ctx, func(tx pgx.Tx) error {
		// The old role is read inside the transaction and locked, so two
		// concurrent changes cannot both record the same "before" and leave the
		// audit log describing a history that did not happen.
		var was string
		err := tx.QueryRow(ctx,
			`SELECT role FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&was)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: %s", ErrNoUser, userID)
		}
		if err != nil {
			return fmt.Errorf("read the current role: %w", err)
		}

		// Refused, not silently accepted. Demoting a member of the team through
		// an endpoint meant for resellers would be a privilege change nobody
		// reviewed, and it would be recorded as if it were routine.
		if !promotableRoles[was] {
			return invalid("that account is %s, not a customer or supplier. "+
				"Team accounts are not changed here", was)
		}

		if was == role {
			// Not an error, and not a write either. Recording a change that did
			// not happen puts noise in a log whose value is that every row in it
			// means something.
			return nil
		}

		if _, err := tx.Exec(ctx,
			`UPDATE users SET role = $2, updated_at = now() WHERE id = $1`,
			userID, role); err != nil {
			return fmt.Errorf("update the role: %w", err)
		}

		e := actor.Entry(audit.UserRoleChanged)
		e.TargetType = "user"
		e.TargetID = &userID
		e.Before = map[string]any{"role": was}
		e.After = map[string]any{"role": role}
		e.Reason = reason
		return audit.Log(ctx, tx, e)
	})
}

// ─── Reading the audit log ───────────────────────────────────────────────

// AuditRow is one recorded action, ready to display.
type AuditRow struct {
	ID         uuid.UUID
	At         time.Time
	ActorID    *uuid.UUID
	ActorType  string
	ActorName  string
	Action     string
	TargetType *string
	TargetID   *uuid.UUID
	Before     json.RawMessage
	After      json.RawMessage
	Reason     *string
}

type AuditFilter struct {
	ActorID    *uuid.UUID
	Action     string
	TargetID   *uuid.UUID
	Since      *time.Time
	Until      *time.Time
	Limit      int
	BeforeTime *time.Time // keyset paging: rows older than this
}

// VerifyAudit walks the hash chain and reports the first row that does not
// follow from the one before it. nil means intact.
//
// A thin pass-through, so the HTTP layer does not have to hold a *pgxpool.Pool
// of its own just to reach internal/audit. The reasoning for the chain, and for
// hashing in PostgreSQL rather than in Go, is in that package.
func (a *Admin) VerifyAudit(ctx context.Context) (*audit.Break, error) {
	return audit.Verify(ctx, a.p.db)
}

// ListAudit reads the log newest first.
//
// Paged by timestamp rather than OFFSET. This table only grows, and an OFFSET
// deep into it re-reads everything before it — so the further back somebody
// looks, the slower it gets, which is exactly backwards for a table whose
// oldest rows are the ones a dispute is about.
func (a *Admin) ListAudit(ctx context.Context, f AuditFilter) ([]AuditRow, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	const q = `
		SELECT l.id, l.at, l.actor_id, l.actor_type,
		       COALESCE(u.full_name, ''),
		       l.action, l.target_type, l.target_id,
		       l.before, l.after, l.reason
		FROM audit_log l
		LEFT JOIN users u ON u.id = l.actor_id
		WHERE ($1::uuid IS NULL        OR l.actor_id  = $1)
		  AND ($2 = ''                 OR l.action    = $2)
		  AND ($3::uuid IS NULL        OR l.target_id = $3)
		  AND ($4::timestamptz IS NULL OR l.at >= $4)
		  AND ($5::timestamptz IS NULL OR l.at <= $5)
		  AND ($6::timestamptz IS NULL OR l.at <  $6)
		ORDER BY l.at DESC, l.id DESC
		LIMIT $7`

	rows, err := a.p.db.Query(ctx, q, f.ActorID, f.Action, f.TargetID,
		f.Since, f.Until, f.BeforeTime, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []AuditRow{}
	for rows.Next() {
		var r AuditRow
		if err := rows.Scan(&r.ID, &r.At, &r.ActorID, &r.ActorType, &r.ActorName,
			&r.Action, &r.TargetType, &r.TargetID, &r.Before, &r.After,
			&r.Reason); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ─── Customers ───────────────────────────────────────────────────────────
//
// ─── Why this did not exist ──────────────────────────────────────────────
//
// The dashboard had nine screens — operators, routers, sites, packages,
// staff, statements, support, applications, audit — and every one of them is
// about our side of the business. Nothing listed the people who pay us.
//
// The sharpest symptom was a pair of routes: POST /v1/admin/users/{id}/role
// existed and GET /v1/admin/users did not, so a role could only be changed by
// somebody who already knew a UUID. There was no way to find one.
//
// It also hid a real problem for months. One customer held eleven cards with
// eleven gigabytes spread across them, unreachable because GET /cards/active
// returns one card; a list showing "cards held" would have made that obvious
// on any Tuesday.

// CustomerRow is one customer as the list shows them.
type CustomerRow struct {
	ID        uuid.UUID
	FullName  string
	Phone     string
	Email     *string
	Role      string
	Status    string
	CreatedAt time.Time

	// Cards they hold that can still be used, and what is left on them.
	//
	// DataRemaining is nil when any of those cards is unlimited: summing a
	// limit with "no limit" gives a number that is smaller than the truth,
	// and a support agent reading it would tell the customer something false.
	LiveCards     int
	DataRemaining *int64

	// SpentMinor is what they have actually paid — fulfilled orders only.
	// Counting pending ones would inflate every figure on the page by the
	// twelve orders that have been stuck since October.
	SpentMinor int64

	// Permissions this person has been granted. Always 0 for an admin, who
	// holds no rows and passes every check by role — the team screen says
	// "everything" for them rather than printing this.
	Permissions int
}

// ListCustomers searches users by name, phone or email.
//
// `q` is matched case-insensitively against all three. Empty means everybody.
// Role is filtered separately because "show me the suppliers" and "find this
// person" are different questions asked from the same screen.
func (a *Admin) ListCustomers(ctx context.Context, q, role string,
	limit, offset int) ([]CustomerRow, int, error) {

	if limit <= 0 || limit > 200 {
		limit = 50
	}

	// ILIKE on three columns rather than a trigram index: twenty-one users
	// today, and a sequential scan over a few thousand is still under a
	// millisecond. The index is worth adding when a search gets slow, not
	// before — and this comment is here so that is a decision and not an
	// oversight.
	const where = `
		WHERE ($1 = '' OR u.full_name ILIKE '%%' || $1 || '%%'
		              OR u.phone_e164 ILIKE '%%' || $1 || '%%'
		              OR COALESCE(u.email, '') ILIKE '%%' || $1 || '%%')
		  AND ($2 = '' OR u.role = $2)`

	var total int
	if err := a.p.db.QueryRow(ctx,
		`SELECT count(*) FROM users u`+where, q, role).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count customers: %w", err)
	}

	// The three aggregates are subqueries rather than joins, because a join
	// to cards and another to orders multiplies the rows and every count
	// afterwards is wrong in a way that looks plausible.
	const sel = `
		SELECT u.id, u.full_name, u.phone_e164, u.email, u.role, u.status,
		       u.created_at,
		       (SELECT count(*) FROM cards c
		         WHERE c.owner_user_id = u.id
		           AND c.status IN ('active','unused')),
		       (SELECT CASE WHEN bool_or(b.data_entitled IS NULL) THEN NULL
		                    ELSE COALESCE(sum(b.data_entitled - b.data_used), 0) END
		          FROM cards c JOIN card_balances b ON b.card_id = c.id
		         WHERE c.owner_user_id = u.id
		           AND c.status IN ('active','unused')),
		       (SELECT COALESCE(sum(o.total_minor), 0) FROM orders o
		         WHERE o.user_id = u.id AND o.status = 'fulfilled'),
		       (SELECT count(*) FROM staff_permissions sp
		         WHERE sp.user_id = u.id)
		FROM users u` + where + `
		ORDER BY u.created_at DESC
		LIMIT $3 OFFSET $4`

	rows, err := a.p.db.Query(ctx, sel, q, role, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list customers: %w", err)
	}
	defer rows.Close()

	out := []CustomerRow{}
	for rows.Next() {
		var c CustomerRow
		if err := rows.Scan(&c.ID, &c.FullName, &c.Phone, &c.Email, &c.Role,
			&c.Status, &c.CreatedAt, &c.LiveCards, &c.DataRemaining,
			&c.SpentMinor, &c.Permissions); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// CustomerCard is one of a customer's cards, as staff may see it.
//
// ─── What is deliberately not here ───────────────────────────────────────
//
// The code. There is no password in this system — aaa.Service says so:
// "Either works, because there is no separate password" — so the code IS the
// credential. A staff member who can read it can use that customer's
// internet, and nothing afterwards could tell the two apart.
//
// internal/store already refuses to decrypt one, on purpose: "keeping the key
// out of this layer means a query cannot leak one by accident." Putting codes
// on an admin screen would undo that deliberately, to solve a problem support
// does not have — a customer who cannot read their own code can be given a
// new one with Rotate, which is one click and is audited.
//
// So: the id, the status, the balance, the dates. Never the code.
type CustomerCard struct {
	ID          uuid.UUID
	PackageName string
	Status      string

	DataEntitled  *int64
	DataUsed      int64
	DataRemaining *int64

	ActivatedAt *time.Time
	ExpiresAt   *time.Time
	CreatedAt   time.Time

	// ForSomeoneElse marks a code bought as a gift, so a support agent
	// looking at four cards knows which one is the customer's own.
	ForSomeoneElse bool
}

// CustomerDetail is one customer and what they hold.
type CustomerDetail struct {
	CustomerRow
	Cards []CustomerCard

	// Counts rather than lists. A support agent needs to know an order
	// history exists before deciding to open it, and loading every order for
	// a three-year-old account to render one number is work nobody asked for.
	OrdersFulfilled int
	OrdersPending   int
	Devices         int
	OpenTickets     int
}

// CustomerByID is one customer, their cards and a few counts.
func (a *Admin) CustomerByID(ctx context.Context, id uuid.UUID,
	locale string) (CustomerDetail, error) {

	var d CustomerDetail
	const head = `
		SELECT u.id, u.full_name, u.phone_e164, u.email, u.role, u.status,
		       u.created_at,
		       (SELECT count(*) FROM cards c
		         WHERE c.owner_user_id = u.id
		           AND c.status IN ('active','unused')),
		       (SELECT CASE WHEN bool_or(b.data_entitled IS NULL) THEN NULL
		                    ELSE COALESCE(sum(b.data_entitled - b.data_used), 0) END
		          FROM cards c JOIN card_balances b ON b.card_id = c.id
		         WHERE c.owner_user_id = u.id
		           AND c.status IN ('active','unused')),
		       (SELECT COALESCE(sum(o.total_minor), 0) FROM orders o
		         WHERE o.user_id = u.id AND o.status = 'fulfilled'),
		       (SELECT count(*) FROM orders o
		         WHERE o.user_id = u.id AND o.status = 'fulfilled'),
		       (SELECT count(*) FROM orders o
		         WHERE o.user_id = u.id AND o.status = 'pending'),
		       (SELECT count(*) FROM devices dv WHERE dv.user_id = u.id),
		       (SELECT count(*) FROM support_tickets t
		         WHERE t.user_id = u.id AND t.status <> 'closed')
		FROM users u WHERE u.id = $1`

	err := a.p.db.QueryRow(ctx, head, id).Scan(
		&d.ID, &d.FullName, &d.Phone, &d.Email, &d.Role, &d.Status,
		&d.CreatedAt, &d.LiveCards, &d.DataRemaining, &d.SpentMinor,
		&d.OrdersFulfilled, &d.OrdersPending, &d.Devices, &d.OpenTickets)

	if errors.Is(err, pgx.ErrNoRows) {
		return CustomerDetail{}, ErrNoUser
	}
	if err != nil {
		return CustomerDetail{}, fmt.Errorf("read customer: %w", err)
	}

	// Every card, including expired and replaced ones. The list screen counts
	// only live ones; here the history is the point — "where did my gigabytes
	// go" is answered by the replaced card above the current one.
	const cardsQ = `
		SELECT c.id,
		       COALESCE(pk.name ->> $2, pk.name ->> 'en', pk.name ->> 'ar', ''),
		       c.status, b.data_entitled, b.data_used,
		       CASE WHEN b.data_entitled IS NULL THEN NULL
		            ELSE greatest(b.data_entitled - b.data_used, 0) END,
		       c.activated_at, c.expires_at, c.created_at, c.for_someone_else
		FROM cards c
		JOIN card_balances b ON b.card_id = c.id
		LEFT JOIN packages pk ON pk.id = c.package_id
		WHERE c.owner_user_id = $1
		ORDER BY c.created_at DESC`

	rows, err := a.p.db.Query(ctx, cardsQ, id, locale)
	if err != nil {
		return CustomerDetail{}, fmt.Errorf("read customer cards: %w", err)
	}
	defer rows.Close()

	d.Cards = []CustomerCard{}
	for rows.Next() {
		var c CustomerCard
		if err := rows.Scan(&c.ID, &c.PackageName, &c.Status,
			&c.DataEntitled, &c.DataUsed, &c.DataRemaining,
			&c.ActivatedAt, &c.ExpiresAt, &c.CreatedAt,
			&c.ForSomeoneElse); err != nil {
			return CustomerDetail{}, err
		}
		d.Cards = append(d.Cards, c)
	}
	return d, rows.Err()
}

// ─── Staff permissions ───────────────────────────────────────────────────

// PermissionsFor returns everything one staff member has been granted.
//
// An empty slice is a real answer, not an error: a staff member created
// after migration 0030 starts with nothing until an admin grants something.
func (a *Admin) PermissionsFor(ctx context.Context, userID uuid.UUID) ([]string, error) {
	const q = `SELECT permission FROM staff_permissions
	            WHERE user_id = $1 ORDER BY permission`

	rows, err := a.p.db.Query(ctx, q, userID)
	if err != nil {
		return nil, fmt.Errorf("read permissions: %w", err)
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// HasPermission answers the question the middleware asks on every request.
//
// ─── Why this does not consider the role ─────────────────────────────────
//
// It answers only "is this row present". Whether an admin bypasses the check
// is a decision for the caller, and keeping it there means this function
// cannot be the reason an admin is locked out — the bypass is one `if` in
// middleware that is read every time somebody looks at the route, rather
// than a branch buried in SQL.
func (a *Admin) HasPermission(ctx context.Context, userID uuid.UUID,
	permission string) (bool, error) {

	const q = `SELECT EXISTS (
	             SELECT 1 FROM staff_permissions
	              WHERE user_id = $1 AND permission = $2)`

	var ok bool
	if err := a.p.db.QueryRow(ctx, q, userID, permission).Scan(&ok); err != nil {
		return false, fmt.Errorf("check permission: %w", err)
	}
	return ok, nil
}

// SetPermissions replaces one staff member's grants with exactly this set.
//
// ─── Why replace rather than add and remove ──────────────────────────────
//
// The screen shows a list of checkboxes and the admin presses Save. What
// they mean is "this is the set now", and sending the set is the only
// version of that which is correct when two admins have the screen open:
// the second save wins completely, instead of resurrecting a permission the
// first one removed because the diff was computed against a stale view.
//
// The audit row records the whole before and after for the same reason —
// "granted statements.read" is not enough to reconstruct what somebody could
// do on a given day.
func (a *Admin) SetPermissions(ctx context.Context, actor audit.Actor,
	userID uuid.UUID, permissions []string) error {

	if !actor.Valid() {
		return ErrBadActor
	}

	tx, err := a.p.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Locked, and the role read inside the transaction, so a user promoted
	// to admin between the check and the write cannot end up holding rows
	// that will never be read again.
	var role string
	if err := tx.QueryRow(ctx,
		`SELECT role FROM users WHERE id = $1 FOR UPDATE`, userID).
		Scan(&role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoUser
		}
		return fmt.Errorf("read user: %w", err)
	}
	if role != "staff" {
		// Granting permissions to a customer would be meaningless — no admin
		// route lets them past the role gate — and granting them to an admin
		// implies the rows matter, which they never do.
		return fmt.Errorf("%w: permissions are for staff, and this user is %s",
			ErrNothingToSet, role)
	}

	before, err := permissionsIn(ctx, tx, userID)
	if err != nil {
		return err
	}

	if _, err := tx.Exec(ctx,
		`DELETE FROM staff_permissions WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("clear permissions: %w", err)
	}

	for _, p := range permissions {
		if _, err := tx.Exec(ctx,
			`INSERT INTO staff_permissions (user_id, permission, granted_by)
			 VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			userID, p, actor.ID); err != nil {
			return fmt.Errorf("grant %s: %w", p, err)
		}
	}

	// Last in the transaction, like every audit.Log in this codebase.
	e := actor.Entry(audit.PermissionsChanged)
	e.TargetType = "user"
	e.TargetID = &userID
	e.Before = map[string]any{"permissions": before}
	e.After = map[string]any{"permissions": permissions}
	if err := audit.Log(ctx, tx, e); err != nil {
		return fmt.Errorf("record the permission change: %w", err)
	}

	return tx.Commit(ctx)
}

func permissionsIn(ctx context.Context, q pgx.Tx, userID uuid.UUID) ([]string, error) {
	rows, err := q.Query(ctx,
		`SELECT permission FROM staff_permissions WHERE user_id = $1 ORDER BY permission`,
		userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ─── Broadcasts ──────────────────────────────────────────────────────────
//
// Writing a notification to many customers at once.
//
// ─── Why this is only an INSERT ──────────────────────────────────────────
//
// Nothing here talks to Expo. jobs.PushNotifications already reads
// notifications that have not been pushed and sends them, fifty at a time,
// handling dead tokens and receipts. A broadcast that pushed directly would
// be a second delivery path with its own bugs, and the bell would disagree
// with the banner.
//
// So a broadcast writes rows. The worker notices within a minute.

// Broadcast is one message to many customers.
type Broadcast struct {
	// Type is 'promo' or 'system', and the difference is whether the
	// customer's opt-out applies. A promotion a customer switched off must
	// not arrive; a service announcement is not something they opted into
	// receiving in the first place, and "we are down tonight" is not
	// marketing.
	Type string

	// Audience is 'all', 'active' or 'inactive'.
	Audience string

	TitleAr, TitleEn string
	BodyAr, BodyEn   string
	DeepLink         string
}

// broadcastWhere is the one predicate that decides who receives this.
//
// Shared by the count and the insert, deliberately: a preview that showed a
// different number from what was then sent would be worse than no preview,
// because it is the number somebody approves before pressing send.
//
// $1 is the type, $2 the audience.
const broadcastWhere = `
	FROM users u
	WHERE u.role = 'customer'
	  AND u.status = 'active'
	  AND ($1 <> 'promo' OR u.alert_promotions)
	  AND ($2 = 'all'
	       OR ($2 = 'active' AND EXISTS (
	             SELECT 1 FROM cards c
	              WHERE c.owner_user_id = u.id
	                AND c.status IN ('active','unused')))
	       OR ($2 = 'inactive' AND NOT EXISTS (
	             SELECT 1 FROM cards c
	              WHERE c.owner_user_id = u.id
	                AND c.status IN ('active','unused'))))`

// CountBroadcastAudience is the preview: how many customers would receive it.
func (a *Admin) CountBroadcastAudience(ctx context.Context, b Broadcast) (int, error) {
	var n int
	err := a.p.db.QueryRow(ctx,
		`SELECT count(*)::int `+broadcastWhere, b.Type, b.Audience).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count the audience: %w", err)
	}
	return n, nil
}

// SendBroadcast writes the notification to everybody in the audience.
//
// Returns how many rows were written, which is the number of people who will
// see it in the bell — not the number of phones that will buzz. Those are
// different, and the difference is every customer who has not installed the
// app or has notifications switched off at the OS level. Reporting the first
// as if it were the second is the mistake this whole codebase keeps making.
func (a *Admin) SendBroadcast(ctx context.Context, actor audit.Actor,
	b Broadcast) (int, error) {

	if !actor.Valid() {
		return 0, ErrBadActor
	}

	tx, err := a.p.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	// One statement rather than a row at a time. A broadcast to ten thousand
	// customers as ten thousand round trips is a minute of held transaction,
	// and a partial failure halfway through would leave some people notified
	// and no way to tell who.
	//
	// gen_random_uuid rather than the uuid.NewV7 used elsewhere: the ids are
	// generated inside the database because the rows are, and the list query
	// orders by (created_at, id) where created_at leads, so time-ordering the
	// id buys nothing here.
	const ins = `
		INSERT INTO notifications
			(id, user_id, type, title_ar, title_en, body_ar, body_en, deep_link)
		SELECT gen_random_uuid(), u.id, $1, $3, $4, $5, $6, NULLIF($7, '')
		` + broadcastWhere

	tag, err := tx.Exec(ctx, ins, b.Type, b.Audience,
		b.TitleAr, b.TitleEn, b.BodyAr, b.BodyEn, b.DeepLink)
	if err != nil {
		return 0, fmt.Errorf("write the broadcast: %w", err)
	}
	sent := int(tag.RowsAffected())

	// Audited with the message itself, not just the count.
	//
	// This is the only write in the system that reaches people outside the
	// company and cannot be recalled. "A promo went to 8,000 customers on
	// Tuesday" is not enough six months later; what it said is the thing
	// somebody will be asked about.
	e := actor.Entry(audit.BroadcastSent)
	e.TargetType = "broadcast"
	e.After = map[string]any{
		"type":       b.Type,
		"audience":   b.Audience,
		"recipients": sent,
		"titleAr":    b.TitleAr,
		"titleEn":    b.TitleEn,
		"bodyAr":     b.BodyAr,
		"bodyEn":     b.BodyEn,
		"deepLink":   b.DeepLink,
	}
	if err := audit.Log(ctx, tx, e); err != nil {
		return 0, fmt.Errorf("record the broadcast: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return sent, nil
}
