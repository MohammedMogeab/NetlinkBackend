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
	const q = `
		SELECT id, operator_id, nas_identifier, status = 'live'
		FROM routers
		WHERE nas_identifier = $1 AND status <> 'removed'`

	var r aaa.Router
	err := p.db.QueryRow(ctx, q, nasID).
		Scan(&r.ID, &r.OperatorID, &r.NASIdentifier, &r.Live)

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
			COALESCE(pk.is_active, true)  AS package_active,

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

			COALESCE(
				EXTRACT(EPOCH FROM (c.expires_at - c.activated_at))::bigint,
				pk.validity_seconds,
				0
			) AS validity_seconds,

			l.router_id,
			l.expires_at
		FROM cards c
		JOIN card_balances b ON b.card_id = c.id
		LEFT JOIN packages   pk ON pk.id = c.package_id
		LEFT JOIN card_leases l ON l.card_id = c.id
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
		&rec.Card.PackageActive,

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
			VALUES ($1, $2, $3, 1, $4, $5, $6, $7)
			ON CONFLICT (card_id) DO UPDATE SET
				router_id         = EXCLUDED.router_id,
				operator_id       = EXCLUDED.operator_id,
				fencing_token     = l.fencing_token + 1,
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

	const q = `
		INSERT INTO sessions (
			id, card_id, router_id, operator_id, acct_session_id,
			framed_ip, nas_port_id, started_at, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6,'')::inet, NULLIF($7,''), $8, $8)
		ON CONFLICT (router_id, acct_session_id) DO UPDATE
			SET last_seen_at = EXCLUDED.last_seen_at
		RETURNING id`

	var out uuid.UUID
	err = p.db.QueryRow(ctx, q,
		id, s.CardID, s.RouterID, s.OperatorID, s.AcctSessionID,
		s.FramedIP, s.NASPortID, s.At,
	).Scan(&out)

	return out, err
}

// SessionCounters returns the last absolute counters we recorded, so a delta
// can be worked out against what just arrived.
func (p *Postgres) SessionCounters(ctx context.Context, routerID uuid.UUID,
	acctSessionID string) (domain.SessionCounters, uuid.UUID, bool, error) {

	const q = `
		SELECT id, input_bytes, output_bytes, duration_seconds
		FROM sessions
		WHERE router_id = $1 AND acct_session_id = $2`

	var (
		id       uuid.UUID
		in, out  int64
		duration int64
	)
	err := p.db.QueryRow(ctx, q, routerID, acctSessionID).
		Scan(&id, &in, &out, &duration)

	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SessionCounters{}, uuid.Nil, false, nil
	}
	if err != nil {
		return domain.SessionCounters{}, uuid.Nil, false, err
	}

	// Stored as real byte counts, so split them back into the RADIUS pair
	// shape that DeltaSince works with.
	inLow, inGiga := domain.SplitCounter(in)
	outLow, outGiga := domain.SplitCounter(out)

	return domain.SessionCounters{
		InputOctets:     inLow,
		InputGigawords:  inGiga,
		OutputOctets:    outLow,
		OutputGigawords: outGiga,
		SessionSeconds:  duration,
	}, id, true, nil
}

// ApplyUsage removes the delta from the balance and records the usage.
//
// All of it in one transaction. If the balance moves but the usage row is
// lost, the two disagree and the nightly reconciliation raises an alarm for
// something that was really a crash halfway through.
func (p *Postgres) ApplyUsage(ctx context.Context, u aaa.Usage) error {
	tx, err := p.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// 1. The session's absolute counters, from the raw RADIUS pairs.
	const sess = `
		UPDATE sessions
		SET input_bytes      = $2,
		    output_bytes     = $3,
		    duration_seconds = $4,
		    last_seen_at     = $5
		WHERE id = $1
		RETURNING card_id`

	var cardID uuid.UUID
	err = tx.QueryRow(ctx, sess,
		u.SessionID, u.Raw.InputBytes(), u.Raw.OutputBytes(),
		u.Raw.SessionSeconds, u.At,
	).Scan(&cardID)
	if err != nil {
		return fmt.Errorf("update session: %w", err)
	}

	// 2. The balance. Only the delta, never the absolute value.
	const bal = `
		UPDATE card_balances
		SET data_used  = data_used + $2,
		    time_used  = time_used + $3,
		    version    = version + 1,
		    updated_at = $4
		WHERE card_id = $1`

	if _, err := tx.Exec(ctx, bal,
		cardID, u.Delta.TotalBytes(), u.Delta.Seconds, u.At); err != nil {
		return fmt.Errorf("update balance: %w", err)
	}

	// 3. The usage row, for reports and operator revenue share.
	const ev = `
		INSERT INTO usage_events (
			time, card_id, router_id, operator_id, session_id,
			delta_in_bytes, delta_out_bytes, delta_seconds)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`

	if _, err := tx.Exec(ctx, ev,
		u.At, cardID, u.RouterID, u.OperatorID, u.SessionID,
		u.Delta.InputBytes, u.Delta.OutputBytes, u.Delta.Seconds); err != nil {
		return fmt.Errorf("insert usage: %w", err)
	}

	return tx.Commit(ctx)
}

// CloseSession records an Accounting-Stop and frees the lease.
func (p *Postgres) CloseSession(ctx context.Context, sessionID uuid.UUID,
	cause string, at time.Time) error {

	tx, err := p.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	const q = `
		UPDATE sessions
		SET ended_at = $2, terminate_cause = NULLIF($3,'')
		WHERE id = $1 AND ended_at IS NULL
		RETURNING card_id`

	var cardID uuid.UUID
	err = tx.QueryRow(ctx, q, sessionID, at, cause).Scan(&cardID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // already closed; a repeated Stop packet
	}
	if err != nil {
		return err
	}

	// Hand the card back straight away, so the customer can reconnect
	// somewhere else without waiting for the lease to time out.
	if _, err := tx.Exec(ctx, `DELETE FROM card_leases WHERE card_id = $1`, cardID); err != nil {
		return err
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
func (p *Postgres) ReapStaleSessions(ctx context.Context, now time.Time,
	older time.Duration) (int64, error) {

	const q = `
		WITH dead AS (
			UPDATE sessions
			SET ended_at = last_seen_at, terminate_cause = 'Lost-Carrier'
			WHERE ended_at IS NULL AND last_seen_at < $1
			RETURNING card_id
		)
		DELETE FROM card_leases WHERE card_id IN (SELECT card_id FROM dead)`

	tag, err := p.db.Exec(ctx, q, now.Add(-older))
	return tag.RowsAffected(), err
}

// Ping checks the database is reachable, for the health endpoint.
func (p *Postgres) Ping(ctx context.Context) error { return p.db.Ping(ctx) }
