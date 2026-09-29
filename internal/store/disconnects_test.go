package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
)

// The queue of sessions that should be cut off.
//
// Every row that should be here and is not is a customer using data on a card we
// have already decided to stop. Every row that is here and cannot be delivered is
// the same thing, and the difference between them is the only thing that says
// where to look — which is why the two are counted separately.

// A WireGuard public key is 44 base64 characters, and wg_peers has a CHECK
// enforcing exactly that. A shorter placeholder is rejected by the database,
// which is the constraint doing its job.
const testPubKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// reachable gives a router a tunnel peer and a RADIUS client row, which is what
// makes it addressable for a Disconnect-Request.
func reachable(t *testing.T, f *fixture, router uuid.UUID, addr string) {
	t.Helper()
	exec(t, f.pool, `
		INSERT INTO wg_peers
		    (router_id, allowed_ip, public_key, preshared_key_encrypted)
		VALUES ($1, $2::inet, $4, $3)`,
		router, addr, []byte("sealed-psk"), testPubKey)
	exec(t, f.pool, `
		INSERT INTO radius_clients (router_id, secret_encrypted)
		VALUES ($1, $2)`, router, []byte("sealed-secret"))
}

// openSession starts a session and asks for it to be disconnected.
func openSession(t *testing.T, f *fixture, router uuid.UUID, acct string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	now := time.Now()

	id, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: router, OperatorID: f.operator,
		AcctSessionID: acct, At: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func requestDisconnect(t *testing.T, f *fixture, id uuid.UUID, reason string) {
	t.Helper()
	if err := f.pg.RequestDisconnect(context.Background(), id, reason, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// ─── The queue ───────────────────────────────────────────────────────────

func TestPendingDisconnectsCarriesEverythingNeededToReachTheRouter(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	reachable(t, f, f.routerA, "10.77.0.7")
	sid := openSession(t, f, f.routerA, "dc-queue-1")
	requestDisconnect(t, f, sid, "data_exhausted")

	pending, err := f.pg.PendingDisconnects(ctx, 5, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("%d pending, want 1", len(pending))
	}

	got := pending[0]
	if got.SessionID != sid {
		t.Errorf("session %v, want %v", got.SessionID, sid)
	}
	if got.AcctSessionID != "dc-queue-1" {
		t.Errorf("acct session %q, want dc-queue-1 — this is what names the "+
			"session to the router", got.AcctSessionID)
	}
	if got.NASIdentifier != "R1" {
		t.Errorf("NAS identifier %q, want R1. A request naming a different NAS "+
			"is silently ignored by RouterOS.", got.NASIdentifier)
	}
	if got.Address != "10.77.0.7" {
		t.Errorf("address %q, want 10.77.0.7 (bare, no port)", got.Address)
	}
	if string(got.SealedSecret) != "sealed-secret" {
		t.Errorf("sealed secret = %q, want the stored one", got.SealedSecret)
	}
	if got.Reason != "data_exhausted" {
		t.Errorf("reason %q, want data_exhausted", got.Reason)
	}
}

// The store must never hand out a plaintext secret. It hands out the sealed
// bytes and the caller holds the vault.
func TestPendingDisconnectsReturnsTheSecretStillSealed(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	reachable(t, f, f.routerA, "10.77.0.7")
	sid := openSession(t, f, f.routerA, "dc-queue-sealed")
	requestDisconnect(t, f, sid, "lease_lost")

	pending, err := f.pg.PendingDisconnects(ctx, 5, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("%d pending, want 1", len(pending))
	}
	// The fixture stores literal bytes rather than a real sealed value, so the
	// check is that it came back untouched — not decrypted, not decoded.
	if string(pending[0].SealedSecret) != "sealed-secret" {
		t.Errorf("secret = %q; the store must pass the sealed bytes through "+
			"without opening them", pending[0].SealedSecret)
	}
}

func TestASessionAlreadyAckedLeavesTheQueue(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	reachable(t, f, f.routerA, "10.77.0.7")
	sid := openSession(t, f, f.routerA, "dc-acked")
	requestDisconnect(t, f, sid, "data_exhausted")

	if err := f.pg.RecordDisconnectResult(ctx, sid, "acked", time.Now()); err != nil {
		t.Fatal(err)
	}

	pending, err := f.pg.PendingDisconnects(ctx, 5, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("%d pending after an ACK, want 0 — retrying a session the "+
			"router already dropped is wasted packets every minute", len(pending))
	}
}

// A refusal is not success, but it is a real answer. It stays in the queue so the
// attempt count can bound it, rather than being retried for ever.
func TestARefusedSessionStaysUntilItRunsOutOfAttempts(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	reachable(t, f, f.routerA, "10.77.0.7")
	sid := openSession(t, f, f.routerA, "dc-refused")
	requestDisconnect(t, f, sid, "data_exhausted")

	for i := 0; i < 3; i++ {
		if err := f.pg.RecordDisconnectResult(ctx, sid, "unreachable", time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	pending, err := f.pg.PendingDisconnects(ctx, 5, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("%d pending after 3 of 5 attempts, want 1", len(pending))
	}
	if pending[0].Attempts != 3 {
		t.Errorf("attempts = %d, want 3 — the count is what stops a switched-off "+
			"router being retried for ever", pending[0].Attempts)
	}

	// Two more takes it to the limit.
	for i := 0; i < 2; i++ {
		if err := f.pg.RecordDisconnectResult(ctx, sid, "unreachable", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	pending, err = f.pg.PendingDisconnects(ctx, 5, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("%d pending after 5 of 5 attempts, want 0", len(pending))
	}
}

// A session that ended on its own is no longer anybody's problem.
func TestAClosedSessionLeavesTheQueue(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	reachable(t, f, f.routerA, "10.77.0.7")
	sid := openSession(t, f, f.routerA, "dc-closed")
	requestDisconnect(t, f, sid, "data_exhausted")

	if err := f.pg.CloseSession(ctx, sid, "User-Request", time.Now()); err != nil {
		t.Fatal(err)
	}

	pending, err := f.pg.PendingDisconnects(ctx, 5, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("%d pending for a session that already ended, want 0", len(pending))
	}
}

// ─── The ones that cannot be reached at all ──────────────────────────────

// A router with no tunnel peer cannot be sent anything. It is excluded from the
// queue — otherwise the sender would fail on it every minute for ever — and
// counted separately, because excluding it silently is how a customer stays
// online with nothing recording that we gave up.
func TestARouterWithNoTunnelIsNotQueuedButIsCounted(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	// routerB gets a RADIUS client row but no wg_peers row.
	exec(t, f.pool, `INSERT INTO radius_clients (router_id, secret_encrypted)
	                 VALUES ($1, $2)`, f.routerB, []byte("sealed"))

	sid := openSession(t, f, f.routerB, "dc-no-tunnel")
	requestDisconnect(t, f, sid, "data_exhausted")

	pending, err := f.pg.PendingDisconnects(ctx, 5, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("%d pending for a router with no tunnel, want 0 — the sender "+
			"could only fail on it", len(pending))
	}

	n, err := f.pg.UndeliverableDisconnects(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("undeliverable = %d, want 1. A session excluded from the queue "+
			"and counted nowhere is a customer online with nothing recording "+
			"that we stopped trying.", n)
	}
}

func TestARouterWithNoRadiusClientRowIsCountedToo(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	// A tunnel but no shared secret: nothing to sign a packet with.
	exec(t, f.pool, `
		INSERT INTO wg_peers
		    (router_id, allowed_ip, public_key, preshared_key_encrypted)
		VALUES ($1, '10.77.0.9'::inet, $3, $2)`,
		f.routerB, []byte("sealed-psk"), testPubKey)

	sid := openSession(t, f, f.routerB, "dc-no-secret")
	requestDisconnect(t, f, sid, "data_exhausted")

	if pending, err := f.pg.PendingDisconnects(ctx, 5, 100); err != nil {
		t.Fatal(err)
	} else if len(pending) != 0 {
		t.Errorf("%d pending with no shared secret, want 0", len(pending))
	}

	n, err := f.pg.UndeliverableDisconnects(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("undeliverable = %d, want 1", n)
	}
	_ = sid
}

func TestASessionOutOfAttemptsIsCountedAsUndeliverable(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	reachable(t, f, f.routerA, "10.77.0.7")
	sid := openSession(t, f, f.routerA, "dc-exhausted-attempts")
	requestDisconnect(t, f, sid, "data_exhausted")

	for i := 0; i < 5; i++ {
		if err := f.pg.RecordDisconnectResult(ctx, sid, "unreachable", time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	n, err := f.pg.UndeliverableDisconnects(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("undeliverable = %d, want 1 — giving up must stay visible", n)
	}
}

func TestNothingRequestedMeansNothingUndeliverable(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	reachable(t, f, f.routerA, "10.77.0.7")
	openSession(t, f, f.routerA, "dc-happy")

	n, err := f.pg.UndeliverableDisconnects(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("undeliverable = %d for a session nobody asked to end, want 0", n)
	}
}

// ─── Recording the result ────────────────────────────────────────────────

// The attempt count rises on success too, so the number is how many times we
// tried rather than how many times we failed.
func TestTheAttemptCountRisesOnSuccessAsWell(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	reachable(t, f, f.routerA, "10.77.0.7")
	sid := openSession(t, f, f.routerA, "dc-count")
	requestDisconnect(t, f, sid, "data_exhausted")

	if err := f.pg.RecordDisconnectResult(ctx, sid, "acked", time.Now()); err != nil {
		t.Fatal(err)
	}

	var attempts int
	var result *string
	var sentAt *time.Time
	if err := f.pool.QueryRow(ctx, `
		SELECT disconnect_attempts, disconnect_result, disconnect_sent_at
		FROM sessions WHERE id = $1`, sid).Scan(&attempts, &result, &sentAt); err != nil {
		t.Fatal(err)
	}

	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if result == nil || *result != "acked" {
		t.Errorf("result = %v, want acked", result)
	}
	if sentAt == nil {
		t.Error("nothing recorded when the packet went out, so requested-but-" +
			"undelivered cannot be told from delivered")
	}
}

// ─── The sweep ───────────────────────────────────────────────────────────

// Validity expiring is the case the accounting path cannot see: nothing causes
// it, so no packet carries the news.
func TestTheSweepCatchesAnExpiredCard(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	sid := openSession(t, f, f.routerA, "dc-expired")
	exec(t, f.pool, `UPDATE cards SET expires_at = now() - interval '1 hour'
	                 WHERE id = $1`, f.card)

	marked, err := f.pg.SweepDeadCards(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if marked != 1 {
		t.Fatalf("marked %d sessions, want 1", marked)
	}

	var reason *string
	if err := f.pool.QueryRow(ctx,
		`SELECT disconnect_reason FROM sessions WHERE id = $1`, sid).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason == nil || *reason != "validity_expired" {
		t.Errorf("reason = %v, want validity_expired", reason)
	}
}

// A card an admin disabled used to keep browsing until it reconnected.
func TestTheSweepCatchesADisabledCard(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	sid := openSession(t, f, f.routerA, "dc-disabled")
	exec(t, f.pool, `UPDATE cards SET status = 'disabled' WHERE id = $1`, f.card)

	if _, err := f.pg.SweepDeadCards(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	var reason *string
	if err := f.pool.QueryRow(ctx,
		`SELECT disconnect_reason FROM sessions WHERE id = $1`, sid).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason == nil || *reason != "card_disabled" {
		t.Errorf("reason = %v, want card_disabled — the reason has to say which "+
			"of the two it was", reason)
	}
}

func TestTheSweepLeavesAHealthyCardAlone(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	sid := openSession(t, f, f.routerA, "dc-healthy")

	marked, err := f.pg.SweepDeadCards(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if marked != 0 {
		t.Errorf("marked %d sessions for an active, unexpired card, want 0", marked)
	}

	var requested *time.Time
	if err := f.pool.QueryRow(ctx,
		`SELECT disconnect_requested_at FROM sessions WHERE id = $1`, sid).
		Scan(&requested); err != nil {
		t.Fatal(err)
	}
	if requested != nil {
		t.Error("a healthy session was marked to be cut off")
	}
}

// Running twice must not overwrite the first reason. The first decision is the
// one worth keeping — later runs are only us noticing again.
func TestTheSweepDoesNotReMarkOrOverwriteTheReason(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	sid := openSession(t, f, f.routerA, "dc-twice")
	requestDisconnect(t, f, sid, "data_exhausted")

	exec(t, f.pool, `UPDATE cards SET status = 'disabled' WHERE id = $1`, f.card)

	marked, err := f.pg.SweepDeadCards(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if marked != 0 {
		t.Errorf("marked %d already-marked sessions, want 0", marked)
	}

	var reason *string
	if err := f.pool.QueryRow(ctx,
		`SELECT disconnect_reason FROM sessions WHERE id = $1`, sid).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason == nil || *reason != "data_exhausted" {
		t.Errorf("reason = %v, want the original data_exhausted", reason)
	}
}

func TestTheSweepIgnoresSessionsThatAlreadyEnded(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	sid := openSession(t, f, f.routerA, "dc-ended")
	if err := f.pg.CloseSession(ctx, sid, "User-Request", time.Now()); err != nil {
		t.Fatal(err)
	}
	exec(t, f.pool, `UPDATE cards SET status = 'disabled' WHERE id = $1`, f.card)

	marked, err := f.pg.SweepDeadCards(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if marked != 0 {
		t.Errorf("marked %d closed sessions, want 0", marked)
	}
}
