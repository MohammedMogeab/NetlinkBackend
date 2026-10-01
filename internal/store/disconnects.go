package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// The queue of sessions that should be ended, and what happened when we tried.
//
// internal/aaa decides (it sees the balance run out, or the lease lost); the jobs
// worker delivers. They are separated because delivery is a UDP round trip to a
// router on the other side of a tunnel, and nothing on the accounting hot path
// should wait for that — a router that is switched off would hold up the
// accounting packet behind it.

// PendingDisconnect is one session to end, with everything needed to reach its
// router.
type PendingDisconnect struct {
	SessionID     uuid.UUID
	AcctSessionID string
	CardID        uuid.UUID

	RouterID      uuid.UUID
	NASIdentifier string

	// Address is the router's tunnel address, from wg_peers. A bare address with
	// no port; the CoA client adds 3799.
	Address string

	// SealedSecret is the router's RADIUS shared secret, still encrypted. It is
	// opened by the caller, which holds the vault — this package deliberately
	// never sees a plaintext secret.
	SealedSecret []byte

	Reason   string
	Attempts int
}

// PendingDisconnects is the sessions waiting for a Disconnect-Request.
//
// ─── Why the join is inner on every side ─────────────────────────────────
//
// A session whose router has no tunnel peer or no RADIUS client row cannot be
// reached, so including it would produce rows the sender can only fail on, for
// ever, at whatever interval it runs. Excluding them means such a session is
// quietly never disconnected — which is why the count of requested-but-unsent is
// worth publishing separately, and is not the same number as this.
//
// maxAttempts bounds retrying: a router that is switched off is not going to
// answer, and the session ends on its own when ReapStaleSessions closes it.
func (p *Postgres) PendingDisconnects(ctx context.Context, maxAttempts, limit int) ([]PendingDisconnect, error) {
	const q = `
		SELECT s.id, s.acct_session_id, s.card_id,
		       r.id, r.nas_identifier, host(w.allowed_ip), c.secret_encrypted,
		       COALESCE(s.disconnect_reason, ''), s.disconnect_attempts
		FROM sessions s
		JOIN routers        r ON r.id = s.router_id
		JOIN wg_peers       w ON w.router_id = s.router_id
		JOIN radius_clients c ON c.router_id = s.router_id
		WHERE s.ended_at IS NULL
		  AND s.disconnect_requested_at IS NOT NULL
		  AND s.disconnect_result IS DISTINCT FROM 'acked'
		  AND s.disconnect_attempts < $1
		  AND w.public_key IS NOT NULL
		ORDER BY s.disconnect_requested_at
		LIMIT $2`

	rows, err := p.db.Query(ctx, q, maxAttempts, limit)
	if err != nil {
		return nil, fmt.Errorf("pending disconnects: %w", err)
	}
	defer rows.Close()

	out := []PendingDisconnect{}
	for rows.Next() {
		var d PendingDisconnect
		if err := rows.Scan(&d.SessionID, &d.AcctSessionID, &d.CardID,
			&d.RouterID, &d.NASIdentifier, &d.Address, &d.SealedSecret,
			&d.Reason, &d.Attempts); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RecordDisconnectResult writes down what the router said.
//
// The attempt count always increases, including on success, so that the number of
// tries is the truth rather than the number of failures.
func (p *Postgres) RecordDisconnectResult(ctx context.Context, sessionID uuid.UUID,
	result string, at time.Time) error {

	const q = `
		UPDATE sessions
		SET disconnect_sent_at  = $2,
		    disconnect_result   = $3,
		    disconnect_attempts = disconnect_attempts + 1
		WHERE id = $1`

	_, err := p.db.Exec(ctx, q, sessionID, at, result)
	return err
}

// UndeliverableDisconnects counts sessions we decided to end and could not.
//
// Separate from the pending queue on purpose. This includes the ones
// PendingDisconnects excludes — a session whose router has no tunnel peer or no
// RADIUS client row is unreachable, so it never appears in the queue and would
// otherwise be invisible for ever.
//
// A number that stays above zero means customers are using data on cards we have
// decided to cut off.
func (p *Postgres) UndeliverableDisconnects(ctx context.Context, maxAttempts int) (int, error) {
	const q = `
		SELECT count(*)::int
		FROM sessions s
		WHERE s.ended_at IS NULL
		  AND s.disconnect_requested_at IS NOT NULL
		  AND s.disconnect_result IS DISTINCT FROM 'acked'
		  AND (
		    s.disconnect_attempts >= $1
		    OR NOT EXISTS (
		      SELECT 1 FROM wg_peers w
		      WHERE w.router_id = s.router_id AND w.public_key IS NOT NULL
		    )
		    OR NOT EXISTS (
		      SELECT 1 FROM radius_clients c WHERE c.router_id = s.router_id
		    )
		  )`

	var n int
	err := p.db.QueryRow(ctx, q, maxAttempts).Scan(&n)
	return n, err
}

// ─── Finding sessions that should not still be running ───────────────────

// SweepDeadCards marks open sessions whose card can no longer be used.
//
// ─── What this covers that the accounting path cannot ────────────────────
//
// internal/aaa.exhausted only looks at data and time, and only when a packet
// arrives. Two things it deliberately leaves out need a sweep instead:
//
//	validity expired    nothing caused it, so no packet carries the news
//	card disabled       an admin did it, somewhere else entirely
//
// Both used to mean the customer kept browsing until they reconnected. On an
// unlimited package that is up to the whole Session-Timeout.
//
// It only requests; the sender delivers. Returns how many were newly marked.
func (p *Postgres) SweepDeadCards(ctx context.Context, now time.Time) (int64, error) {
	const q = `
		UPDATE sessions s
		SET disconnect_requested_at = $1,
		    disconnect_reason       = CASE
		        WHEN c.status <> 'active' THEN 'card_' || c.status
		        ELSE 'validity_expired'
		    END
		FROM cards c
		WHERE c.id = s.card_id
		  AND s.ended_at IS NULL
		  AND s.disconnect_requested_at IS NULL
		  AND (
		    c.status <> 'active'
		    OR (c.expires_at IS NOT NULL AND c.expires_at <= $1)
		  )`

	tag, err := p.db.Exec(ctx, q, now)
	if err != nil {
		return 0, fmt.Errorf("sweep dead cards: %w", err)
	}
	return tag.RowsAffected(), nil
}
