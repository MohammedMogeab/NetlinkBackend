// Package store is the PostgreSQL side of the AAA service.
//
// Every query here is on the login or accounting path, so every one of them
// is written to be a single round trip. Nothing in this file adds up history.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

type Postgres struct {
	db *pgxpool.Pool
}

func New(db *pgxpool.Pool) *Postgres { return &Postgres{db: db} }

// ─── Routers ─────────────────────────────────────────────────────────────

func (p *Postgres) RouterByNAS(ctx context.Context, nasID string) (aaa.Router, error) {
	// COALESCE, so a router whose operator row is missing still authenticates
	// at weight 1.0. A customer refused because of a dangling foreign key
	// would be the wrong way to discover one.
	const q = `
		SELECT r.id, r.operator_id, r.nas_identifier, r.status = 'live',
		       COALESCE(o.cost_weight_bps, 10000)
		FROM routers r
		LEFT JOIN operators o ON o.id = r.operator_id
		WHERE r.nas_identifier = $1 AND r.status <> 'removed'`

	var r aaa.Router
	err := p.db.QueryRow(ctx, q, nasID).
		Scan(&r.ID, &r.OperatorID, &r.NASIdentifier, &r.Live, &r.CostWeightBps)

	if errors.Is(err, pgx.ErrNoRows) {
		return aaa.Router{}, aaa.ErrRouterNotFound
	}
	return r, err
}

// ─── The login query ─────────────────────────────────────────────────────

// CardByLookup reads the card, its balance and any lease in one query.
//
// This is the query on the hot path. It reads one row from card_balances
// instead of adding up radacct, which is what makes login O(1) rather than
// getting slower every month.
func (p *Postgres) CardByLookup(ctx context.Context, lookup []byte) (aaa.CardRecord, error) {
	const q = `
		SELECT
			c.id,
			c.code_mac,
			c.status,
			c.activated_at,
			c.expires_at,

			b.data_entitled,
			b.data_used,
			b.time_entitled,
			b.time_used,
			b.upload_bps,
			b.download_bps,

			-- 0 means "not set on the package": the rules then fall back to
			-- the server default.
			COALESCE(b.session_timeout_seconds, 0),
			COALESCE(b.idle_timeout_seconds, 0),

			-- How long this card lives once it is first used.
			--
			-- The order of the three matters, and the middle one was missing.
			--
			-- An activated card answers from its own dates. An unused one has
			-- no dates yet, and this is the value that becomes its expiry a
			-- moment later in ActivateCard — so reading it from the wrong place
			-- does not just display a wrong number, it writes one.
			--
			-- A custom package is not a row per purchase: every custom card
			-- points at one shared placeholder package whose validity is a
			-- single fixed value. The days actually bought and paid for are in
			-- card_entitlements. Falling straight through to the package meant
			-- a card sold as 25 GB for 7 days, for 6,986 rials, activated with
			-- one day on it and the other six silently gone.
			--
			-- The package stays as the last resort, because that is right for
			-- every ordinary card: those have no per-card validity to read.
			COALESCE(
				EXTRACT(EPOCH FROM (c.expires_at - c.activated_at))::bigint,
				ent.validity_seconds,
				pk.validity_seconds,
				0
			) AS validity_seconds,

			l.router_id,
			l.expires_at
		FROM cards c
		JOIN card_balances b ON b.card_id = c.id
		LEFT JOIN packages   pk ON pk.id = c.package_id
		LEFT JOIN card_leases l ON l.card_id = c.id

		-- LATERAL with LIMIT 1 rather than a plain join: the table is one row
		-- per grant, keyed (card_id, granted_at), so a top-up adds a second.
		-- A plain join would then return two rows to a QueryRow and the card's
		-- validity would depend on which one the planner handed back first.
		--
		-- Earliest, so it is the purchase that sets the clock. A later grant
		-- adding data must not be able to shorten a card that was sold with
		-- longer validity.
		LEFT JOIN LATERAL (
			SELECT e.validity_seconds
			  FROM card_entitlements e
			 WHERE e.card_id = c.id AND e.validity_seconds IS NOT NULL
			 ORDER BY e.granted_at
			 LIMIT 1
		) ent ON true

		WHERE c.code_lookup = $1`

	var (
		rec       aaa.CardRecord
		status    string
		leaseRtr  *uuid.UUID
		leaseTill *time.Time
	)

	err := p.db.QueryRow(ctx, q, lookup).Scan(
		&rec.CardID,
		&rec.CodeMac,
		&status,
		&rec.Card.ActivatedAt,
		&rec.Card.ExpiresAt,

		&rec.Balance.DataEntitled,
		&rec.Balance.DataUsed,
		&rec.Balance.TimeEntitled,
		&rec.Balance.TimeUsed,
		&rec.Balance.UploadBps,
		&rec.Balance.DownloadBps,
		&rec.Balance.SessionTimeoutSeconds,
		&rec.Balance.IdleTimeoutSeconds,
		&rec.Balance.ValiditySeconds,

		&leaseRtr,
		&leaseTill,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return aaa.CardRecord{}, aaa.ErrCardNotFound
	}
	if err != nil {
		return aaa.CardRecord{}, fmt.Errorf("card by lookup: %w", err)
	}

	rec.Card.ID = rec.CardID
	rec.Card.Status = domain.CardStatus(status)

	if leaseRtr != nil && leaseTill != nil {
		rec.Lease = domain.Lease{
			Held:      true,
			RouterID:  *leaseRtr,
			ExpiresAt: *leaseTill,
		}
	}

	return rec, nil
}

// ─── The lease ───────────────────────────────────────────────────────────

// AcquireLease takes the card for this router, or reports who has it.
//
// Two things make this correct, and both are in the WHERE clause of the
// upsert:
//
//	card_leases.expires_at <= now      an expired lease is free
//	card_leases.router_id = $router    the same router may renew
//
// The first is the fix for the customer locked out of a card they paid for
// after a router lost power. There is no timeout in the current system, so
// that lock never releases.
//
// One statement, one round trip, and the primary key on card_id makes two
// holders impossible no matter how many requests arrive at once.
func (p *Postgres) AcquireLease(ctx context.Context, cardID, routerID, operatorID uuid.UUID,
	a aaa.Allowance, now time.Time) (aaa.LeaseResult, error) {

	const q = `
		WITH attempt AS (
			INSERT INTO card_leases AS l (
				card_id, router_id, operator_id, fencing_token,
				allowance_bytes, allowance_seconds, granted_at, expires_at)
			-- nextval in both branches. The insert one is the fix: this was a
			-- literal 1, so a card whose lease had been reaped was granted
			-- token 1 again and a stale session still holding it matched.
			--
			-- The conflict branch was l.fencing_token + 1, which is in fact
			-- equivalent — PostgreSQL evaluates this VALUES list before it
			-- detects the conflict, so the sequence advances on a conflicting
			-- insert too and the two stay in lockstep. nextval is used anyway
			-- because correctness should not rest on knowing that.
			VALUES ($1, $2, $3, nextval('card_lease_tokens'), $4, $5, $6, $7)
			ON CONFLICT (card_id) DO UPDATE SET
				router_id         = EXCLUDED.router_id,
				operator_id       = EXCLUDED.operator_id,
				fencing_token     = nextval('card_lease_tokens'),
				allowance_bytes   = EXCLUDED.allowance_bytes,
				allowance_seconds = EXCLUDED.allowance_seconds,
				granted_at        = EXCLUDED.granted_at,
				expires_at        = EXCLUDED.expires_at
			WHERE l.expires_at <= $6 OR l.router_id = $2
			RETURNING true AS granted, fencing_token, expires_at, router_id
		)
		SELECT granted, fencing_token, expires_at, router_id FROM attempt
		UNION ALL
		SELECT false, fencing_token, expires_at, router_id
		FROM card_leases
		WHERE card_id = $1 AND NOT EXISTS (SELECT 1 FROM attempt)`

	var res aaa.LeaseResult
	var holder uuid.UUID

	err := p.db.QueryRow(ctx, q,
		cardID, routerID, operatorID,
		a.Bytes, a.Seconds, now, now.Add(a.TTL),
	).Scan(&res.Granted, &res.FencingToken, &res.ExpiresAt, &holder)

	if errors.Is(err, pgx.ErrNoRows) {
		// Neither branch produced a row. This happens in a tight race, and
		// it is worth understanding why rather than treating it as a fault.
		//
		// Two requests arrive together. One inserts. The other hits the
		// conflict, finds the fresh row held by somebody else, and so
		// updates nothing — leaving `attempt` empty. The second branch then
		// reads card_leases, but the whole statement runs on one snapshot,
		// taken before the winner committed, so it sees no row either.
		//
		// The only way to get here is that somebody else has the card. It
		// can never mean the lease was free, because a free lease would
		// have been taken by the insert or the update.
		//
		// So: refuse. The holder is unknown, which only costs us a log
		// field. Refusing when unsure is always safe; granting is not.
		return aaa.LeaseResult{Granted: false}, nil
	}
	if err != nil {
		return aaa.LeaseResult{}, fmt.Errorf("acquire lease: %w", err)
	}

	if !res.Granted {
		res.HeldBy = holder
	}
	return res, nil
}

// RenewLease extends the lease a live session holds.
//
// This is what makes "one code, one session" last longer than LeaseTTL. It is
// called on every accounting update, so a session that keeps reporting keeps
// its card, and one that stops reporting loses it when the lease expires.
//
// ─── Why not AcquireLease ────────────────────────────────────────────────
//
// AcquireLease would appear to work: its ON CONFLICT branch already permits
// `l.router_id = $2`, the same router renewing. But it also does
// `fencing_token = l.fencing_token + 1` on every update, so the token would
// change on every interim — and the session recorded the old one. Release
// would then match nothing, and the token would stop meaning "this grant".
//
// A renewal is not a grant. The token must not move.
//
// ─── What the token check buys ───────────────────────────────────────────
//
// Matching on card_id alone would let a stale session extend a lease that now
// belongs to a different router, quietly keeping the wrong holder alive. The
// token makes that impossible, and returns false so the caller can act on it.
//
// ─── Why the expiry is not checked ───────────────────────────────────────
//
// Tokens come from a sequence (migration 0012), so one is never issued twice.
// That makes the token alone sufficient, and it gives the kinder behaviour:
//
// Expired and another router took it: the token moved, so false.
// Expired, reaped, then re-granted: a new row with a new token, so false.
// Expired and nobody took it: still ours, so renewed.
//
// The last line matters. Ten consecutive interim updates have to be lost for a
// lease to lapse, which is a real outage — and if nobody claimed the card in
// the meantime, cutting off a customer who is still connected would be a
// punishment for our own packet loss.
func (p *Postgres) RenewLease(ctx context.Context, cardID uuid.UUID, token int64,
	a aaa.Allowance, now time.Time) (bool, error) {

	const q = `
		UPDATE card_leases
		SET expires_at        = $3,
		    allowance_bytes   = $4,
		    allowance_seconds = $5
		WHERE card_id = $1 AND fencing_token = $2`

	tag, err := p.db.Exec(ctx, q,
		cardID, token, now.Add(a.TTL), a.Bytes, a.Seconds)
	if err != nil {
		return false, fmt.Errorf("renew lease: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseLease gives the card back at the end of a session.
//
// The fencing token means a late release from an older holder cannot free a
// lease that has since been granted to somebody else.
func (p *Postgres) ReleaseLease(ctx context.Context, cardID uuid.UUID, token int64) error {
	const q = `DELETE FROM card_leases WHERE card_id = $1 AND fencing_token = $2`
	_, err := p.db.Exec(ctx, q, cardID, token)
	return err
}

// ReapExpiredLeases frees leases left behind by routers that went away.
//
// Belt and braces: AcquireLease already treats an expired lease as free, so
// a customer is never blocked. This just keeps the table small.
func (p *Postgres) ReapExpiredLeases(ctx context.Context, now time.Time) (int64, error) {
	const q = `DELETE FROM card_leases WHERE expires_at <= $1`
	tag, err := p.db.Exec(ctx, q, now)
	return tag.RowsAffected(), err
}

// ─── Card lifecycle ──────────────────────────────────────────────────────

// ActivateCard is the first successful login of an unused card.
//
// The WHERE clause is what makes it safe: only a card still marked unused is
// touched. Two logins arriving at the same moment cannot push the expiry
// date forward twice.
func (p *Postgres) ActivateCard(ctx context.Context, cardID uuid.UUID,
	at time.Time, validity time.Duration) error {

	// The validity goes in as seconds through make_interval, not as a Go
	// duration. A time.Duration reaches PostgreSQL as a plain number of
	// nanoseconds, which is not an interval, and $2 has to be cast because
	// it is used both on its own and in the addition.
	secs := validity.Seconds()

	const q = `
		UPDATE cards
		SET status       = 'active',
		    activated_at = $2::timestamptz,
		    expires_at   = $2::timestamptz + make_interval(secs => $3)
		WHERE id = $1 AND status = 'unused'`

	if _, err := p.db.Exec(ctx, q, cardID, at, secs); err != nil {
		return fmt.Errorf("activate card: %w", err)
	}

	// Keep the balance snapshot in step, but only for a card we just moved.
	const b = `
		UPDATE card_balances b
		SET expires_at = $2::timestamptz + make_interval(secs => $3),
		    updated_at = now()
		FROM cards c
		WHERE b.card_id = $1 AND c.id = b.card_id AND c.activated_at = $2::timestamptz`

	if _, err := p.db.Exec(ctx, b, cardID, at, secs); err != nil {
		return fmt.Errorf("activate card balance: %w", err)
	}
	return nil
}

// ExpireCard records which of the three limits ended the card.
func (p *Postgres) ExpireCard(ctx context.Context, cardID uuid.UUID,
	reason domain.ExpireReason, at time.Time) error {

	const q = `
		UPDATE cards
		SET status = 'expired', expire_reason = $2
		WHERE id = $1 AND status IN ('unused','active')`

	_, err := p.db.Exec(ctx, q, cardID, string(reason))
	return err
}

// ─── Accounting ──────────────────────────────────────────────────────────

// OpenSession records an Accounting-Start.
//
// Idempotent on (router_id, acct_session_id). Routers repeat this packet,
// and without the unique constraint a repeat would open a second session and
// charge the customer twice.
func (p *Postgres) OpenSession(ctx context.Context, s aaa.SessionOpen) (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, err
	}

	// The fencing token is read from the lease this session is starting under.
	// It has to be captured here, because RADIUS carries nothing from the
	// Access-Accept into the Accounting-Start — the two are separate requests
	// and the token cannot ride along in an attribute.
	//
	// A LEFT JOIN, not an inner one, so a missing lease still opens the
	// session. NULL then means "we do not know which grant this is", and the
	// accounting path leaves that lease alone rather than guessing.
	const q = `
		INSERT INTO sessions (
			id, card_id, router_id, operator_id, acct_session_id,
			framed_ip, nas_port_id, started_at, last_seen_at, fencing_token)
		SELECT $1::uuid, $2::uuid, $3::uuid, $4::uuid, $5::text,
		       NULLIF($6::text,'')::inet, NULLIF($7::text,''),
		       COALESCE($9::timestamptz, $8::timestamptz), $8::timestamptz,
		       l.fencing_token
		FROM (SELECT 1) AS one
		LEFT JOIN card_leases l ON l.card_id = $2::uuid AND l.router_id = $3::uuid
		ON CONFLICT (router_id, acct_session_id) DO UPDATE
			SET last_seen_at = EXCLUDED.last_seen_at
		RETURNING id`

	// A zero StartedAt means "same as At", handled by COALESCE above rather
	// than here, so a recovered session can backdate its start without a
	// second statement.
	var startedAt *time.Time
	if !s.StartedAt.IsZero() {
		startedAt = &s.StartedAt
	}

	var out uuid.UUID
	err = p.db.QueryRow(ctx, q,
		id, s.CardID, s.RouterID, s.OperatorID, s.AcctSessionID,
		s.FramedIP, s.NASPortID, s.At, startedAt,
	).Scan(&out)

	return out, err
}

// RecordUnattributed records usage that belongs to no card we can find.
//
// These bytes were served and cannot be billed. We buy bandwidth from operators
// per GB, so they land on an operator invoice regardless — which is why they are
// written down instead of logged and forgotten.
//
// ─── Why GREATEST and not addition ───────────────────────────────────────
//
// RADIUS counters are cumulative for the life of a session, so the newest packet
// already carries the total. Adding each packet would multiply the usage by the
// number of updates. GREATEST also survives packets arriving out of order, which
// on UDP they do.
//
// The one case it undercounts is a router restarting a session and reusing the
// id, where the true total is more than the peak. That is acceptable here: this
// is an error path whose purpose is to make a hidden loss visible, and a number
// that can only be too low is safer than one that can be far too high.
func (p *Postgres) RecordUnattributed(ctx context.Context, u aaa.UnattributedUsage) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}

	const q = `
		INSERT INTO unattributed_usage (
			id, router_id, operator_id, acct_session_id, code_lookup,
			input_bytes, output_bytes, duration_seconds,
			updates, first_seen_at, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 1, $9, $9)
		ON CONFLICT (router_id, acct_session_id) DO UPDATE SET
			input_bytes      = GREATEST(unattributed_usage.input_bytes, EXCLUDED.input_bytes),
			output_bytes     = GREATEST(unattributed_usage.output_bytes, EXCLUDED.output_bytes),
			duration_seconds = GREATEST(unattributed_usage.duration_seconds, EXCLUDED.duration_seconds),
			updates          = unattributed_usage.updates + 1,
			last_seen_at     = GREATEST(unattributed_usage.last_seen_at, EXCLUDED.last_seen_at)`

	_, err = p.db.Exec(ctx, q,
		id, u.RouterID, u.OperatorID, u.AcctSessionID, u.CodeLookup,
		u.Counters.InputBytes(), u.Counters.OutputBytes(), u.Counters.SessionSeconds,
		u.At)
	if err != nil {
		return fmt.Errorf("record unattributed usage: %w", err)
	}
	return nil
}

// LiveSession returns everything the accounting path needs about a session we
// are already tracking: the counters to work a delta against, the card to
// charge, and the lease grant it belongs to. One row, one query.
func (p *Postgres) LiveSession(ctx context.Context, routerID uuid.UUID,
	acctSessionID string) (aaa.Session, bool, error) {

	const q = `
		SELECT id, card_id, input_bytes, output_bytes, duration_seconds,
		       fencing_token
		FROM sessions
		WHERE router_id = $1 AND acct_session_id = $2`

	var (
		out      aaa.Session
		in, eg   int64
		duration int64
		token    *int64
	)
	err := p.db.QueryRow(ctx, q, routerID, acctSessionID).
		Scan(&out.ID, &out.CardID, &in, &eg, &duration, &token)

	if errors.Is(err, pgx.ErrNoRows) {
		return aaa.Session{}, false, nil
	}
	if err != nil {
		return aaa.Session{}, false, err
	}

	// NULL becomes zero, which aaa.Session documents as "unknown grant" and
	// the caller treats as "do not touch the lease". A real token can never be
	// zero: the sequence starts at 1.
	if token != nil {
		out.FencingToken = *token
	}

	// Stored as real byte counts, so split them back into the RADIUS pair
	// shape that DeltaSince works with.
	inLow, inGiga := domain.SplitCounter(in)
	outLow, outGiga := domain.SplitCounter(eg)

	out.Counters = domain.SessionCounters{
		InputOctets:     inLow,
		InputGigawords:  inGiga,
		OutputOctets:    outLow,
		OutputGigawords: outGiga,
		SessionSeconds:  duration,
	}
	return out, true, nil
}

// BalanceByCard reads what is left on a card.
//
// Used on the accounting path when a session reported no new usage, so there
// was no ApplyUsage call to return the balance.
func (p *Postgres) BalanceByCard(ctx context.Context, cardID uuid.UUID) (domain.Balance, error) {
	const q = `
		SELECT data_entitled, data_used, time_entitled, time_used,
		       upload_bps, download_bps,
		       COALESCE(session_timeout_seconds, 0), COALESCE(idle_timeout_seconds, 0)
		FROM card_balances
		WHERE card_id = $1`

	var b domain.Balance
	err := p.db.QueryRow(ctx, q, cardID).Scan(
		&b.DataEntitled, &b.DataUsed, &b.TimeEntitled, &b.TimeUsed,
		&b.UploadBps, &b.DownloadBps,
		&b.SessionTimeoutSeconds, &b.IdleTimeoutSeconds)
	if err != nil {
		return domain.Balance{}, fmt.Errorf("balance by card: %w", err)
	}
	return b, nil
}

// RequestDisconnect records that a live session should be ended.
//
// It does not end anything ITSELF. It writes the decision down, and the
// session.disconnect job in internal/jobs drains the row every minute and
// sends the RADIUS Disconnect-Request through internal/coa.
//
// The split is deliberate and is explained where the job lives: delivery is a
// UDP round trip to a router across a tunnel, and a router that is switched
// off would otherwise hold up the accounting packet queued behind it —
// charging nothing while it waited.
//
// ─── What this comment used to say ───────────────────────────────────────
//
// "It does not end anything — nothing in the system can, because there is no
// RADIUS Disconnect-Message client yet."
//
// That stopped being true when internal/coa was written, and the comment was
// not changed. It is the kind of staleness that costs more than a wrong
// variable name: somebody reading this function concluded the product could
// not disconnect anybody, said so, and was believed. A comment that describes
// a missing capability has to die with the capability's arrival, because
// nothing else in the file contradicts it.
//
// COALESCE keeps the first reason and the first time: the question worth
// answering later is when a session should have been cut off, not when we
// last noticed again.
func (p *Postgres) RequestDisconnect(ctx context.Context, sessionID uuid.UUID,
	reason string, at time.Time) error {

	const q = `
		UPDATE sessions
		SET disconnect_requested_at = COALESCE(disconnect_requested_at, $2),
		    disconnect_reason       = COALESCE(disconnect_reason, $3)
		WHERE id = $1 AND ended_at IS NULL`

	_, err := p.db.Exec(ctx, q, sessionID, at, reason)
	return err
}

// ─── The usage accumulator ───────────────────────────────────────────────
//
// Migration 0004 sized usage_events for one row per session every 15 minutes
// and said the Go service would keep the numbers in memory to achieve it.
// Nothing did, so a row went in on every accounting packet — fifteen times the
// planned volume, because internal/aaa asks for Acct-Interim-Interval: 60.
//
// The accumulator lives on the session row rather than in memory, which is
// migration 0018's subject. The short version: a crash would drop up to fifteen
// minutes of usage for every open session at once, and that usage is money owed
// to an operator.

// flushEvery is how long usage waits on the session row before it becomes a
// usage_events row.
//
// Fifteen minutes because that is the figure migration 0004 sized the
// hypertable, its compression policy and its retention policy for. Changing it
// here without revisiting those is how the table quietly outgrows them again.
const flushEvery = 15 * time.Minute

// The Aden timezone this uses is billingLoc, declared once in rates.go. It is
// resolved at package init rather than per call because flushDue runs on every
// accounting packet, which is the busiest path in the system.

// pendingUsage is one accumulated window, ready to become a row.
type pendingUsage struct {
	SessionID  uuid.UUID
	CardID     uuid.UUID
	RouterID   uuid.UUID
	OperatorID uuid.UUID

	// Since is the window start, and the timestamp the row carries. See
	// flushPending for why it is not the flush moment.
	Since time.Time

	InBytes  int64
	OutBytes int64
	Seconds  int64
}

func (w pendingUsage) empty() bool {
	return w.Since.IsZero() ||
		(w.InBytes == 0 && w.OutBytes == 0 && w.Seconds == 0)
}

// flushDue says whether an accumulated window should become a row now.
//
// Two reasons, and the second one is about money.
//
//	the window is full          fifteen minutes, the whole point
//	the Aden day has changed    a window may not span two billing days
//
// The day check matters because store.Statements buckets usage by Asia/Aden day
// and sums those days into a month. A window left to span midnight on the first
// of a month would put its whole content — up to fifteen minutes for every
// session online at the time — into the wrong invoice.
//
// Flushing at the boundary bounds that error to one interim interval, which is
// the single packet that genuinely straddles midnight and cannot be split
// without per-second data no router sends us.
func flushDue(since, at time.Time) bool {
	if since.IsZero() {
		return false
	}
	if at.Sub(since) >= flushEvery {
		return true
	}

	sy, sm, sd := since.In(billingLoc).Date()
	ay, am, ad := at.In(billingLoc).Date()
	return sy != ay || sm != am || sd != ad
}

// flushPending writes an accumulated window as one usage_events row and clears
// the accumulator.
//
// Both statements, always in the caller's transaction. If the row went in and
// the clearing did not, the usage would be written again at the next flush and
// an operator would be paid twice for it; if the clearing went in and the row
// did not, we would pay nothing for bytes we had already charged a customer
// for. Neither is allowed to happen alone.
//
// The row is timestamped at the window START, not at the flush. Statements
// bucket by Asia/Aden day, so a window that opened at 23:52 and flushes at
// 00:07 belongs to the earlier day — which is the day its traffic was served.
func flushPending(ctx context.Context, tx pgx.Tx, w pendingUsage) error {
	const ev = `
		INSERT INTO usage_events (
			time, card_id, router_id, operator_id, session_id,
			delta_in_bytes, delta_out_bytes, delta_seconds)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`

	if _, err := tx.Exec(ctx, ev,
		w.Since, w.CardID, w.RouterID, w.OperatorID, w.SessionID,
		w.InBytes, w.OutBytes, w.Seconds); err != nil {
		return fmt.Errorf("flush usage: %w", err)
	}

	const clear = `
		UPDATE sessions
		SET pending_in_bytes  = 0,
		    pending_out_bytes = 0,
		    pending_seconds   = 0,
		    pending_since     = NULL
		WHERE id = $1`

	if _, err := tx.Exec(ctx, clear, w.SessionID); err != nil {
		return fmt.Errorf("clear usage accumulator: %w", err)
	}
	return nil
}

// ApplyUsage removes the delta from the balance and accumulates the usage.
//
// All of it in one transaction. If the balance moves but the accumulator does
// not, the two disagree and the nightly reconciliation raises an alarm for
// something that was really a crash halfway through.
//
// It returns the balance after the update. The row is already locked by that
// update inside this transaction, so RETURNING it costs nothing and saves the
// caller a second query on the busiest path in the system.
//
// The usage_events row is written every fifteenth packet or so rather than every
// packet — see flushEvery. The balance is still charged on every one, so nothing
// about when a customer is cut off has changed.
func (p *Postgres) ApplyUsage(ctx context.Context, u aaa.Usage) (domain.Balance, error) {
	var zero domain.Balance

	tx, err := p.db.Begin(ctx)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback(ctx)

	// 1. The session's absolute counters, from the raw RADIUS pairs, and the
	//    accumulator in the same statement — this UPDATE was happening anyway.
	//
	//    COALESCE on pending_since opens a window on the first packet after a
	//    flush and leaves it alone afterwards, so it stays the window start.
	//
	//    router_id and operator_id are read back rather than taken from the
	//    caller: the accumulated window belongs to the session, and a flush
	//    must credit the session's own router even if it is triggered by a
	//    packet that resolved one some other way.
	const sess = `
		UPDATE sessions
		SET input_bytes       = $2,
		    output_bytes      = $3,
		    duration_seconds  = $4,
		    last_seen_at      = $5,
		    pending_in_bytes  = pending_in_bytes  + $6,
		    pending_out_bytes = pending_out_bytes + $7,
		    pending_seconds   = pending_seconds   + $8,
		    pending_since     = COALESCE(pending_since, $5)
		WHERE id = $1
		RETURNING card_id, router_id, operator_id,
		          pending_in_bytes, pending_out_bytes, pending_seconds,
		          pending_since`

	window := pendingUsage{SessionID: u.SessionID}
	err = tx.QueryRow(ctx, sess,
		u.SessionID, u.Raw.InputBytes(), u.Raw.OutputBytes(),
		u.Raw.SessionSeconds, u.At,
		u.Delta.InputBytes, u.Delta.OutputBytes, u.Delta.Seconds,
	).Scan(&window.CardID, &window.RouterID, &window.OperatorID,
		&window.InBytes, &window.OutBytes, &window.Seconds, &window.Since)
	if err != nil {
		return zero, fmt.Errorf("update session: %w", err)
	}
	cardID := window.CardID

	// 2. The balance. Only the delta, never the absolute value.
	//
	// ─── Weighted by what this operator's coverage costs ─────────────────
	//
	// The deduction is the delta multiplied by the operator's weight, so a
	// gigabyte served somewhere twice as expensive spends twice as much of
	// the card.
	//
	// The operator is already in hand — it came back from the session update
	// three statements above — so this costs one indexed lookup of a column
	// that changes a few times a year, not a join per packet.
	//
	// A weight of 10000 is 1.0 and is what every operator has until an admin
	// sets a standard rate. Until then this multiplies by one, which is the
	// behaviour that existed before weighting did.
	//
	// Rounded UP, deliberately. A packet of a few hundred bytes at a weight
	// of 1.5 would round down to the same few hundred, and fifteen packets a
	// minute of rounding in the customer's favour across a fleet is a real
	// amount of bandwidth nobody is paying for. Up by at most one byte per
	// packet is the error worth having.
	weighted, err := weighDelta(ctx, tx, window.OperatorID, u.Delta.TotalBytes())
	if err != nil {
		return zero, err
	}

	const bal = `
		UPDATE card_balances
		SET data_used  = data_used + $2,
		    time_used  = time_used + $3,
		    version    = version + 1,
		    updated_at = $4
		WHERE card_id = $1
		RETURNING data_entitled, data_used, time_entitled, time_used,
		          upload_bps, download_bps,
		          COALESCE(session_timeout_seconds, 0),
		          COALESCE(idle_timeout_seconds, 0)`

	var after domain.Balance
	err = tx.QueryRow(ctx, bal,
		cardID, weighted, u.Delta.Seconds, u.At).Scan(
		&after.DataEntitled, &after.DataUsed, &after.TimeEntitled, &after.TimeUsed,
		&after.UploadBps, &after.DownloadBps,
		&after.SessionTimeoutSeconds, &after.IdleTimeoutSeconds)
	if err != nil {
		return zero, fmt.Errorf("update balance: %w", err)
	}

	// 3. The usage row, for reports and what we owe operators — but only when
	//    the window is up. Fourteen packets out of fifteen stop at step 1.
	if flushDue(window.Since, u.At) {
		if err := flushPending(ctx, tx, window); err != nil {
			return zero, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return zero, err
	}
	return after, nil
}

// CloseSession records an Accounting-Stop, flushes the accumulator and frees
// the lease.
//
// ─── Why the accumulator is read before the row is closed ────────────────
//
// Most sessions do not last a multiple of fifteen minutes, so most end with
// usage still waiting. Without this, every session would lose its last partial
// window — usage already charged to the customer and already owed to an
// operator, with no row to show for it. On short sessions that is all of it.
//
// It cannot be done in the UPDATE below, because an UPDATE's RETURNING gives
// the new values and this needs the old ones. So the row is locked and read
// first, in the same transaction, and FOR UPDATE is what stops a late
// accounting packet adding to a window between the read and the clearing.
func (p *Postgres) CloseSession(ctx context.Context, sessionID uuid.UUID,
	cause string, at time.Time) error {

	tx, err := p.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	const take = `
		SELECT card_id, router_id, operator_id,
		       pending_in_bytes, pending_out_bytes, pending_seconds, pending_since
		FROM sessions
		WHERE id = $1 AND ended_at IS NULL
		FOR UPDATE`

	// pending_since is NULL whenever nothing is waiting — a session that used
	// no data, or one closing immediately after a flush. ApplyUsage can scan it
	// straight into a time.Time because its COALESCE always writes a value;
	// here there may be none, so it is read as a pointer and left zero.
	// pendingUsage.empty() treats a zero Since as nothing to flush.
	window := pendingUsage{SessionID: sessionID}
	var since *time.Time

	err = tx.QueryRow(ctx, take, sessionID).Scan(
		&window.CardID, &window.RouterID, &window.OperatorID,
		&window.InBytes, &window.OutBytes, &window.Seconds, &since)
	if errors.Is(err, pgx.ErrNoRows) {
		// Already closed, or never existed. A repeated Stop packet lands here,
		// and its accumulator was flushed by the first one.
		return nil
	}
	if err != nil {
		return err
	}
	if since != nil {
		window.Since = *since
	}

	if !window.empty() {
		if err := flushPending(ctx, tx, window); err != nil {
			return err
		}
	}

	const q = `
		UPDATE sessions
		SET ended_at = $2, terminate_cause = NULLIF($3,''),
		    pending_in_bytes  = 0,
		    pending_out_bytes = 0,
		    pending_seconds   = 0,
		    pending_since     = NULL
		WHERE id = $1 AND ended_at IS NULL
		RETURNING card_id, fencing_token`

	var cardID uuid.UUID
	var token *int64
	err = tx.QueryRow(ctx, q, sessionID, at, cause).Scan(&cardID, &token)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // already closed; a repeated Stop packet
	}
	if err != nil {
		return err
	}

	// Hand the card back straight away, so the customer can reconnect
	// somewhere else without waiting for the lease to time out.
	//
	// Only the grant this session actually held. This used to be a bare
	// `DELETE ... WHERE card_id = $1`, which meant a late Stop from a finished
	// session freed a lease that had since been granted to a different router
	// — taking the exclusivity away from a customer who was still online.
	//
	// A NULL token means we never knew which grant this was, so there is
	// nothing we can prove is ours to delete. The lease expires on its own,
	// and the cost of waiting is bounded by LeaseTTL.
	if token != nil {
		const rel = `DELETE FROM card_leases WHERE card_id = $1 AND fencing_token = $2`
		if _, err := tx.Exec(ctx, rel, cardID, *token); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// ─── Stale sessions ──────────────────────────────────────────────────────

// ReapStaleSessions closes sessions that stopped reporting.
//
// A router that loses power never sends Accounting-Stop. Without this, the
// session stays open forever and its usage is never finalised.
//
// older is normally three times the interim interval.
//
// ─── Why the token is in the DELETE ──────────────────────────────────────
//
// This had the same bug CloseSession did: `DELETE FROM card_leases WHERE
// card_id IN (SELECT card_id FROM dead)`, with no token.
//
// A router loses power, so its session goes stale. Meanwhile that lease
// expires and another router legitimately takes the card for a new customer.
// The reaper then closes the stale session and deletes the lease by card id —
// which is now the live one, belonging to somebody else. That customer keeps
// browsing with no lease, and their card can be picked up by a third router.
//
// Matching the token too means only the grant the dead session actually held
// is removed. A NULL token matches nothing, which is the right answer: a
// session we cannot tie to a grant leaves the lease alone and it expires on
// its own.
// ─── Why the accumulator is flushed here too ─────────────────────────────
//
// This is the path a router that lost power takes, and it is the path where
// losing the accumulator would hurt most: nobody sent a Stop, so CloseSession
// never runs, and whatever was waiting on the row is the usage from the minutes
// before the power went. Dropping it would mean the busiest failure in the
// system is also the one that quietly stops billing.
//
// ─── Why it is all one statement ─────────────────────────────────────────
//
// `stale` is a CTE with FOR UPDATE, so every row is locked before anything is
// written, and it is referenced twice — which stops PostgreSQL inlining it. The
// two writers therefore both read the same materialised snapshot of the rows as
// they were: `flushed` sees the accumulator, `closed` then clears it. Splitting
// this into two statements would leave a gap in which a late accounting packet
// could add to a window that the second statement then zeroed.
func (p *Postgres) ReapStaleSessions(ctx context.Context, now time.Time,
	older time.Duration) (int64, error) {

	const q = `
		WITH stale AS (
			SELECT id, card_id, router_id, operator_id, fencing_token,
			       last_seen_at,
			       pending_in_bytes, pending_out_bytes, pending_seconds,
			       pending_since
			FROM sessions
			WHERE ended_at IS NULL AND last_seen_at < $1
			FOR UPDATE
		),
		flushed AS (
			INSERT INTO usage_events (
				time, card_id, router_id, operator_id, session_id,
				delta_in_bytes, delta_out_bytes, delta_seconds)
			SELECT pending_since, card_id, router_id, operator_id, id,
			       pending_in_bytes, pending_out_bytes, pending_seconds
			FROM stale
			WHERE pending_since IS NOT NULL
			  AND (pending_in_bytes > 0
			    OR pending_out_bytes > 0
			    OR pending_seconds > 0)
		),
		dead AS (
			UPDATE sessions s
			SET ended_at          = s.last_seen_at,
			    terminate_cause   = 'Lost-Carrier',
			    pending_in_bytes  = 0,
			    pending_out_bytes = 0,
			    pending_seconds   = 0,
			    pending_since     = NULL
			FROM stale
			WHERE s.id = stale.id
			RETURNING s.card_id, stale.fencing_token
		)
		DELETE FROM card_leases l
		USING dead d
		WHERE l.card_id = d.card_id AND l.fencing_token = d.fencing_token`

	tag, err := p.db.Exec(ctx, q, now.Add(-older))
	return tag.RowsAffected(), err
}

// FlushStrandedUsage writes out accumulators left on sessions that are closed.
//
// ─── How usage gets stranded ─────────────────────────────────────────────
//
// Four things flush an accumulator, and every one of them can miss:
//
//	ApplyUsage           only when the window is full, so a window that never
//	                     reaches fifteen minutes waits for the next packet
//	CloseSession         WHERE ended_at IS NULL
//	ReapStaleSessions    WHERE ended_at IS NULL
//	this                 the gap the other three leave
//
// So a window is stranded when its session is closed AND no further packet
// arrives for it. Seen in production: a customer moved from one router to
// another four minutes into a window, on a session the reaper had already
// closed, leaving 18.4 MB that nothing would ever write. The operator had
// served that traffic and could never be paid for it.
//
// ApplyUsage has no `ended_at IS NULL` guard, which is why a closed session
// can accumulate at all. Adding one there would stop the bytes being recorded
// rather than stop them being lost — the customer is charged either way, so
// the operator must still be credited.
//
// ─── Why it is bounded by age ────────────────────────────────────────────
//
// flushPending timestamps the row at the window START, so a very old stranded
// window lands in the month it happened. Two things object to that: an
// operator_statements row for that month may already be issued and paid, and
// usage_events is a hypertable whose chunks are compressed after thirty days,
// where an insert can simply fail.
//
// So this only writes windows newer than `maxAge` and counts the rest. An
// older one is a real debt and is reported rather than silently written into a
// settled invoice — a decision for a person, not for a sweep on a timer.
//
// ─── Why it cannot pay twice ─────────────────────────────────────────────
//
// Exactly the shape of ReapStaleSessions above, for the same reason.
// `stranded` is a CTE with FOR UPDATE referenced twice, so the rows are locked
// before anything is written and PostgreSQL cannot inline it: `flushed` sees
// the accumulator and `cleared` zeroes the same snapshot. usage_events has no
// unique constraint, so a second insert of one window would be money paid
// twice with nothing to catch it.
//
// Against the other three flushers the row lock is what serialises us. Whoever
// commits first clears the accumulator; the other then reads zeroes and writes
// nothing, because every writer here is guarded on the counters being above
// zero.
func (p *Postgres) FlushStrandedUsage(ctx context.Context, now time.Time,
	maxAge time.Duration) (flushed int64, tooOld int64, err error) {

	oldest := now.Add(-maxAge)

	const q = `
		WITH stranded AS (
			SELECT id, card_id, router_id, operator_id,
			       pending_in_bytes, pending_out_bytes, pending_seconds,
			       pending_since
			FROM sessions
			WHERE ended_at IS NOT NULL
			  AND pending_since IS NOT NULL
			  AND pending_since >= $1
			  AND (pending_in_bytes > 0
			    OR pending_out_bytes > 0
			    OR pending_seconds > 0)
			FOR UPDATE
		),
		flushed AS (
			INSERT INTO usage_events (
				time, card_id, router_id, operator_id, session_id,
				delta_in_bytes, delta_out_bytes, delta_seconds)
			SELECT pending_since, card_id, router_id, operator_id, id,
			       pending_in_bytes, pending_out_bytes, pending_seconds
			FROM stranded
		)
		UPDATE sessions s
		SET pending_in_bytes  = 0,
		    pending_out_bytes = 0,
		    pending_seconds   = 0,
		    pending_since     = NULL
		FROM stranded
		WHERE s.id = stranded.id`

	tag, err := p.db.Exec(ctx, q, oldest)
	if err != nil {
		return 0, 0, fmt.Errorf("flush stranded usage: %w", err)
	}

	// Counted separately and deliberately not written. Whoever reads this
	// number has to decide what to do about an invoice that is already out.
	const old = `
		SELECT count(*)::bigint
		FROM sessions
		WHERE ended_at IS NOT NULL
		  AND pending_since IS NOT NULL
		  AND pending_since < $1
		  AND (pending_in_bytes > 0
		    OR pending_out_bytes > 0
		    OR pending_seconds > 0)`

	if err := p.db.QueryRow(ctx, old, oldest).Scan(&tooOld); err != nil {
		// The flush already committed. Report it rather than losing it to an
		// error about the thing we were only going to count.
		return tag.RowsAffected(), 0, fmt.Errorf("count old stranded usage: %w", err)
	}

	return tag.RowsAffected(), tooOld, nil
}

// Ping checks the database is reachable, for the health endpoint.
func (p *Postgres) Ping(ctx context.Context) error { return p.db.Ping(ctx) }
