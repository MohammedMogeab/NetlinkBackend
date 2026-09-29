package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
)

// The lease, against a real database.
//
// These cannot be faked. The bugs here were all in SQL — a token that restarted
// at 1 after a row was deleted, a DELETE with no token in its WHERE clause, and
// a lease that nothing ever extended. A pretend database agrees with whatever
// you tell it.

// ─── The token has to be unique for all time ─────────────────────────────

// This is the collision that made the whole fencing mechanism unsound.
//
// The token used to be per-row, starting at 1. ReapExpiredLeases deletes expired
// rows. So a card whose lease lapsed and was reaped got token 1 again on the
// next grant — and a stale session still holding token 1 matched it.
func TestAFencingTokenIsNeverIssuedTwice(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	first, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Granted {
		t.Fatal("the first grant was refused")
	}

	// The lease lapses and the reaper removes the row, exactly as it does in
	// production every minute. granted_at moves too, because card_leases has
	// CHECK (expires_at > granted_at) and an expiry alone would violate it.
	exec(t, f.pool, `UPDATE card_leases SET granted_at = $1, expires_at = $2
	                 WHERE card_id = $3`,
		now.Add(-2*time.Minute), now.Add(-time.Minute), f.card)
	if _, err := f.pg.ReapExpiredLeases(ctx, now); err != nil {
		t.Fatal(err)
	}

	second, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Granted {
		t.Fatal("the card should have been free after the reaper ran")
	}

	if second.FencingToken == first.FencingToken {
		t.Fatalf("both grants got token %d. A token reused after a row is "+
			"deleted lets a finished session renew and release a lease that "+
			"now belongs to a different router — which is the one thing the "+
			"token exists to prevent.", first.FencingToken)
	}
}

// The subtler half of the same collision: every grant must take a sequence
// value, including the ones that update a row that is already there.
//
// Taking nextval() only on INSERT and doing fencing_token + 1 on UPDATE looks
// equivalent and is not, because the + 1 does not advance the sequence:
//
//	grant   card X inserted    nextval -> N
//	grant   card X updated     N + 1          sequence still at N
//	grant   card X updated     N + 2          sequence still at N
//	reaped  card X row deleted
//	grant   card X inserted    nextval -> N + 1   <- X already used N + 1
//
// So a session holding N+1 from the second grant matches the last one, and
// renews and releases a lease that is not its own. Only same-card collisions
// matter, because every check is on (card_id, fencing_token) — which is exactly
// what this sequence produces.
func TestEveryGrantTakesANewTokenEvenWhenTheRowAlreadyExists(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	seen := map[int64]int{}
	grant := func(label string) int64 {
		t.Helper()
		res, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Granted {
			t.Fatalf("%s: the holding router was refused its own card", label)
		}
		seen[res.FencingToken]++
		return res.FencingToken
	}

	// Three grants of the same card. The first inserts, the next two update.
	grant("first")
	grant("second")
	grant("third")

	// The lease lapses and the reaper removes the row.
	exec(t, f.pool, `UPDATE card_leases SET granted_at = $1, expires_at = $2
	                 WHERE card_id = $3`,
		now.Add(-2*time.Minute), now.Add(-time.Minute), f.card)
	if _, err := f.pg.ReapExpiredLeases(ctx, now); err != nil {
		t.Fatal(err)
	}

	// And it is granted again, which inserts a fresh row.
	last := grant("after the reaper")

	if seen[last] > 1 {
		t.Fatalf("token %d was issued twice for the same card. A stale session "+
			"holding it can renew and release a lease that now belongs to "+
			"another router.", last)
	}
	if len(seen) != 4 {
		t.Errorf("4 grants produced %d distinct tokens, want 4", len(seen))
	}
}

func TestRenewingDoesNotChangeTheToken(t *testing.T) {
	// A renewal is not a grant. If the token moved on every interim update the
	// session's recorded copy would be stale within a minute, and release
	// would match nothing.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	got, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}

	ok, err := f.pg.RenewLease(ctx, f.card, got.FencingToken, allowance(), now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("the holder could not renew its own lease")
	}

	var token int64
	if err := f.pool.QueryRow(ctx,
		`SELECT fencing_token FROM card_leases WHERE card_id=$1`, f.card).Scan(&token); err != nil {
		t.Fatal(err)
	}
	if token != got.FencingToken {
		t.Errorf("token moved from %d to %d on a renewal", got.FencingToken, token)
	}
}

// ─── Renewal ─────────────────────────────────────────────────────────────

func TestRenewLeavesTheCardHeldPastTheOriginalExpiry(t *testing.T) {
	// The bug: AcquireLease was called once at login and never again, so ten
	// minutes into a session the lease expired and the card became free while
	// the customer was still connected.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	held, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}

	// Nine minutes in, one interim update arrives and renews.
	nine := now.Add(9 * time.Minute)
	ok, err := f.pg.RenewLease(ctx, f.card, held.FencingToken, allowance(), nine)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("renewal refused")
	}

	// Eleven minutes in — past the original ten-minute expiry. Another router
	// must still not be able to take this card.
	eleven := now.Add(11 * time.Minute)
	other, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), eleven)
	if err != nil {
		t.Fatal(err)
	}
	if other.Granted {
		t.Fatal("a second router took a card that is still in use. One code " +
			"working on two routers at once, with one shared balance, is the " +
			"single thing the lease exists to prevent.")
	}
	if other.HeldBy != f.routerA {
		t.Errorf("held by %v, want router A %v", other.HeldBy, f.routerA)
	}
}

func TestRenewLeaseRefusesAStaleToken(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	held, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}

	ok, err := f.pg.RenewLease(ctx, f.card, held.FencingToken+1000, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("a token that was never issued renewed the lease")
	}
}

func TestRenewLeaseRefusesOnceAnotherRouterHasTheCard(t *testing.T) {
	// How a session learns it should be disconnected.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	mine, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}

	// The lease lapses and router B legitimately takes the card.
	later := now.Add(11 * time.Minute)
	theirs, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), later)
	if err != nil {
		t.Fatal(err)
	}
	if !theirs.Granted {
		t.Fatal("router B should have been able to take an expired lease")
	}

	// Router A's session comes back and tries to renew.
	ok, err := f.pg.RenewLease(ctx, f.card, mine.FencingToken, allowance(), later)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("a session whose card was taken by another router renewed anyway")
	}

	// And router B still holds it, untouched.
	var router string
	if err := f.pool.QueryRow(ctx,
		`SELECT router_id::text FROM card_leases WHERE card_id=$1`, f.card).Scan(&router); err != nil {
		t.Fatal(err)
	}
	if router != f.routerB.String() {
		t.Errorf("lease now held by %s, want router B %s", router, f.routerB)
	}
}

func TestRenewLeaseWritesAFreshAllowance(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	held, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}

	tighter := int64(1) << 20 // 1 MiB left
	secs := int64(30)
	ok, err := f.pg.RenewLease(ctx, f.card, held.FencingToken,
		aaa.Allowance{Bytes: &tighter, Seconds: &secs, TTL: 10 * time.Minute}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("renewal refused")
	}

	var gotBytes, gotSecs *int64
	if err := f.pool.QueryRow(ctx,
		`SELECT allowance_bytes, allowance_seconds FROM card_leases WHERE card_id=$1`,
		f.card).Scan(&gotBytes, &gotSecs); err != nil {
		t.Fatal(err)
	}
	if gotBytes == nil || *gotBytes != tighter {
		t.Errorf("allowance_bytes = %v, want %d — a renewal that keeps the "+
			"allowance granted at login lets one session spend it repeatedly",
			gotBytes, tighter)
	}
	if gotSecs == nil || *gotSecs != secs {
		t.Errorf("allowance_seconds = %v, want %d", gotSecs, secs)
	}
}

// ─── The session remembers its grant ─────────────────────────────────────

func TestOpenSessionRecordsTheLeaseToken(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	held, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}

	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "tok-0001", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	sess, ok, err := f.pg.LiveSession(ctx, f.routerA, "tok-0001")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("the session we just opened was not found")
	}
	if sess.ID != sid {
		t.Errorf("session id %v, want %v", sess.ID, sid)
	}
	if sess.CardID != f.card {
		t.Errorf("card %v, want %v", sess.CardID, f.card)
	}
	if sess.FencingToken != held.FencingToken {
		t.Errorf("session recorded token %d, want %d. Without it the session "+
			"cannot renew or release the lease it is actually holding.",
			sess.FencingToken, held.FencingToken)
	}
}

func TestASessionOpenedWithNoLeaseHasNoToken(t *testing.T) {
	// The Start packet arrived with no lease in the table. Zero means unknown,
	// and the accounting path leaves such a lease alone rather than guessing.
	f := seed(t)
	ctx := context.Background()

	if _, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "tok-0002", At: time.Now(),
	}); err != nil {
		t.Fatalf("a session must still open without a lease: %v", err)
	}

	sess, ok, err := f.pg.LiveSession(ctx, f.routerA, "tok-0002")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("session not found")
	}
	if sess.FencingToken != 0 {
		t.Errorf("token = %d, want 0 for a session opened with no lease", sess.FencingToken)
	}
}

// ─── A late Stop must not free somebody else's lease ─────────────────────

// The bug, in one test. CloseSession used to run
//
//	DELETE FROM card_leases WHERE card_id = $1
//
// with no token, so a Stop arriving late from a finished session deleted
// whatever lease the card had at that moment — taking exclusivity away from a
// customer on another router who was still online.
func TestALateStopCannotFreeAnotherRoutersLease(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	// Router A has the card and a session.
	if _, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now); err != nil {
		t.Fatal(err)
	}
	sidA, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "late-0001", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	// A's lease lapses and router B takes the card for a new customer.
	later := now.Add(11 * time.Minute)
	theirs, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), later)
	if err != nil {
		t.Fatal(err)
	}
	if !theirs.Granted {
		t.Fatal("router B should have taken the expired lease")
	}

	// Now A's Stop finally arrives.
	if err := f.pg.CloseSession(ctx, sidA, "Lost-Carrier", later); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*) FROM card_leases WHERE card_id=$1 AND router_id=$2`,
		f.card, f.routerB).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatal("a late Accounting-Stop from a finished session on one router " +
			"deleted the lease held by a live session on another. That router's " +
			"customer silently loses exclusivity on the card they are using.")
	}
}

// The same bug lived in ReapStaleSessions, which ran
//
//	DELETE FROM card_leases WHERE card_id IN (SELECT card_id FROM dead)
//
// A router loses power and its session goes stale. By the time the reaper runs,
// that lease has expired and another router has legitimately taken the card.
// Reaping by card id then deletes the live lease belonging to somebody else.
func TestReapingAStaleSessionCannotFreeAnotherRoutersLease(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	// Router A had the card, then lost power — its session never gets a Stop.
	old := now.Add(-30 * time.Minute)
	if _, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator,
		aaa.Allowance{TTL: 10 * time.Minute}, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "reap-0001", At: old,
	}); err != nil {
		t.Fatal(err)
	}

	// A's lease lapsed, so router B took the card and has a live customer.
	theirs, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !theirs.Granted {
		t.Fatal("router B should have taken the expired lease")
	}

	if _, err := f.pg.ReapStaleSessions(ctx, now, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	// A's session is closed, which is the reaper's job.
	var ended *time.Time
	if err := f.pool.QueryRow(ctx,
		`SELECT ended_at FROM sessions WHERE acct_session_id='reap-0001'`).Scan(&ended); err != nil {
		t.Fatal(err)
	}
	if ended == nil {
		t.Error("the stale session was not closed")
	}

	// And router B still holds its lease.
	var holder string
	err = f.pool.QueryRow(ctx,
		`SELECT router_id::text FROM card_leases WHERE card_id=$1`, f.card).Scan(&holder)
	if err != nil {
		t.Fatalf("reaping a stale session on one router deleted the live lease "+
			"held by another. That customer keeps browsing with no lease, and "+
			"their card can be taken by a third router: %v", err)
	}
	if holder != f.routerB.String() {
		t.Errorf("lease held by %s, want router B %s", holder, f.routerB)
	}
}

func TestReapingStillFreesTheLeaseItOwns(t *testing.T) {
	// The token check must not stop the reaper doing its actual job: a card
	// left behind by a dead router has to become usable again.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	old := now.Add(-30 * time.Minute)
	if _, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator,
		aaa.Allowance{TTL: time.Hour}, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "reap-0002", At: old,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := f.pg.ReapStaleSessions(ctx, now, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*) FROM card_leases WHERE card_id=$1`, f.card).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("the reaper did not release the lease of the session it closed, " +
			"so a customer stays locked out of a card they paid for")
	}
}

func TestCloseSessionStillFreesItsOwnLease(t *testing.T) {
	// The token check must not break the normal case: a session ending hands
	// its card straight back so the customer can connect somewhere else.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	if _, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now); err != nil {
		t.Fatal(err)
	}
	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "late-0002", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := f.pg.CloseSession(ctx, sid, "User-Request", now); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*) FROM card_leases WHERE card_id=$1`, f.card).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("a session that ended did not release its own lease")
	}
}

// ─── Disconnect requests ─────────────────────────────────────────────────

func TestRequestDisconnectRecordsTheFirstReason(t *testing.T) {
	// Nothing can end a live session yet. Recording the decision is what makes
	// "which sessions should have been cut off" answerable at all, and the
	// first reason is the one worth keeping — later ones are just us noticing
	// again on the next interim.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "dc-0001", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := f.pg.RequestDisconnect(ctx, sid, "data_exhausted", now); err != nil {
		t.Fatal(err)
	}
	if err := f.pg.RequestDisconnect(ctx, sid, "lease_lost", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	var reason string
	var at time.Time
	if err := f.pool.QueryRow(ctx,
		`SELECT disconnect_reason, disconnect_requested_at FROM sessions WHERE id=$1`,
		sid).Scan(&reason, &at); err != nil {
		t.Fatal(err)
	}
	if reason != "data_exhausted" {
		t.Errorf("reason = %q, want the first one, %q", reason, "data_exhausted")
	}
	if !at.Equal(now.UTC().Truncate(time.Microsecond)) && at.Sub(now).Abs() > time.Second {
		t.Errorf("requested_at = %v, want the first time, %v", at, now)
	}
}

func TestRequestDisconnectIgnoresAnEndedSession(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "dc-0002", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.pg.CloseSession(ctx, sid, "User-Request", now); err != nil {
		t.Fatal(err)
	}

	if err := f.pg.RequestDisconnect(ctx, sid, "data_exhausted", now); err != nil {
		t.Fatal(err)
	}

	var reason *string
	if err := f.pool.QueryRow(ctx,
		`SELECT disconnect_reason FROM sessions WHERE id=$1`, sid).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason != nil {
		t.Errorf("a session that already ended was marked for disconnect: %q", *reason)
	}
}

// ─── The balance, read on its own ────────────────────────────────────────

func TestBalanceByCardReadsWhatIsLeft(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	exec(t, f.pool, `UPDATE card_balances SET data_used = $1 WHERE card_id = $2`,
		int64(2)<<30, f.card)

	b, err := f.pg.BalanceByCard(ctx, f.card)
	if err != nil {
		t.Fatal(err)
	}

	if b.DataEntitled == nil {
		t.Fatal("entitlement came back nil (unlimited) for a 5 GiB card")
	}
	if want := int64(5) << 30; *b.DataEntitled != want {
		t.Errorf("data_entitled = %d, want %d", *b.DataEntitled, want)
	}
	if want := int64(2) << 30; b.DataUsed != want {
		t.Errorf("data_used = %d, want %d", b.DataUsed, want)
	}
	left, limited := b.DataRemaining()
	if !limited {
		t.Fatal("a 5 GiB card reported itself as unlimited")
	}
	if want := int64(3) << 30; left != want {
		t.Errorf("remaining = %d, want %d", left, want)
	}
}

func TestBalanceByCardKeepsUnlimitedUnlimited(t *testing.T) {
	// nil means unlimited and 0 means zero. Reading NULL as 0 here would cut
	// off every unlimited customer on their first interim update.
	f := seed(t)
	ctx := context.Background()

	exec(t, f.pool, `UPDATE card_balances SET data_entitled = NULL, time_entitled = NULL
	                 WHERE card_id = $1`, f.card)

	b, err := f.pg.BalanceByCard(ctx, f.card)
	if err != nil {
		t.Fatal(err)
	}
	if b.DataEntitled != nil {
		t.Errorf("data_entitled = %d, want nil (unlimited)", *b.DataEntitled)
	}
	if b.TimeEntitled != nil {
		t.Errorf("time_entitled = %d, want nil (unlimited)", *b.TimeEntitled)
	}
	if _, limited := b.DataRemaining(); limited {
		t.Error("an unlimited card reported a data limit")
	}
}
