package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// Usage we cannot charge to anybody, against a real database.
//
// These bytes were served and cannot be billed. We buy bandwidth per GB, so the
// operator invoices us for them regardless — which makes this table the only
// record of money going out with nothing coming in. It should always be empty;
// rows in it are the alarm.

func counters(bytesIn int64, seconds int64) domain.SessionCounters {
	low, giga := domain.SplitCounter(bytesIn)
	return domain.SessionCounters{
		InputOctets:    low,
		InputGigawords: giga,
		SessionSeconds: seconds,
	}
}

func TestUnattributedUsageIsRecorded(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	err := f.pg.RecordUnattributed(ctx, aaa.UnattributedUsage{
		RouterID:      f.routerA,
		OperatorID:    f.operator,
		AcctSessionID: "orphan-0001",
		CodeLookup:    []byte("lookup-value-16b"),
		Counters:      counters(int64(3)<<30, 600),
		At:            now,
	})
	if err != nil {
		t.Fatal(err)
	}

	var in, out, secs, updates int64
	if err := f.pool.QueryRow(ctx, `
		SELECT input_bytes, output_bytes, duration_seconds, updates
		FROM unattributed_usage WHERE acct_session_id = 'orphan-0001'`).
		Scan(&in, &out, &secs, &updates); err != nil {
		t.Fatal(err)
	}

	if want := int64(3) << 30; in != want {
		t.Errorf("input_bytes = %d, want %d. Reading only the octets field "+
			"loses 4 GiB per gigaword, which is the whole point of the pair.",
			in, want)
	}
	if secs != 600 {
		t.Errorf("duration_seconds = %d, want 600", secs)
	}
	if updates != 1 {
		t.Errorf("updates = %d, want 1", updates)
	}
}

// RADIUS counters are cumulative for the life of a session, so the newest packet
// already holds the total. Adding each packet would multiply the usage by the
// number of updates that arrived.
func TestRepeatedUnattributedPacketsDoNotAccumulate(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	record := func(bytesIn, secs int64, at time.Time) {
		t.Helper()
		if err := f.pg.RecordUnattributed(ctx, aaa.UnattributedUsage{
			RouterID: f.routerA, OperatorID: f.operator,
			AcctSessionID: "orphan-0002",
			Counters:      counters(bytesIn, secs),
			At:            at,
		}); err != nil {
			t.Fatal(err)
		}
	}

	oneGiB := int64(1) << 30
	record(oneGiB, 60, now)
	record(2*oneGiB, 120, now.Add(time.Minute))
	record(3*oneGiB, 180, now.Add(2*time.Minute))

	var in, secs, updates int64
	var rows int
	if err := f.pool.QueryRow(ctx, `
		SELECT count(*) OVER (), input_bytes, duration_seconds, updates
		FROM unattributed_usage WHERE acct_session_id = 'orphan-0002'`).
		Scan(&rows, &in, &secs, &updates); err != nil {
		t.Fatal(err)
	}

	if rows != 1 {
		t.Fatalf("%d rows for one session, want 1 — a router repeating packets "+
			"must not produce a row each time", rows)
	}
	if in != 3*oneGiB {
		t.Errorf("input_bytes = %d, want %d (the latest absolute total, not the "+
			"sum of every packet, which would be %d)",
			in, 3*oneGiB, 6*oneGiB)
	}
	if secs != 180 {
		t.Errorf("duration_seconds = %d, want 180", secs)
	}
	if updates != 3 {
		t.Errorf("updates = %d, want 3 — the count of packets is what shows "+
			"how long this went unnoticed", updates)
	}
}

// UDP delivers out of order. A packet that arrives late carries smaller counters
// than one already recorded, and must not reduce the total.
func TestAnOutOfOrderUnattributedPacketCannotReduceTheTotal(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	oneGiB := int64(1) << 30
	for _, c := range []struct {
		bytesIn, secs int64
		at            time.Time
	}{
		{5 * oneGiB, 300, now.Add(5 * time.Minute)}, // the newest, first
		{2 * oneGiB, 120, now},                      // an older one, late
	} {
		if err := f.pg.RecordUnattributed(ctx, aaa.UnattributedUsage{
			RouterID: f.routerA, OperatorID: f.operator,
			AcctSessionID: "orphan-0003",
			Counters:      counters(c.bytesIn, c.secs),
			At:            c.at,
		}); err != nil {
			t.Fatal(err)
		}
	}

	var in, secs int64
	var lastSeen time.Time
	if err := f.pool.QueryRow(ctx, `
		SELECT input_bytes, duration_seconds, last_seen_at
		FROM unattributed_usage WHERE acct_session_id = 'orphan-0003'`).
		Scan(&in, &secs, &lastSeen); err != nil {
		t.Fatal(err)
	}

	if in != 5*oneGiB {
		t.Errorf("input_bytes = %d, want %d — a late packet with smaller "+
			"counters must not shrink what we know was used", in, 5*oneGiB)
	}
	if secs != 300 {
		t.Errorf("duration_seconds = %d, want 300", secs)
	}
	if lastSeen.Before(now.Add(4 * time.Minute)) {
		t.Errorf("last_seen_at went backwards to %v", lastSeen)
	}
}

func TestUnattributedUsageIsSeparatePerRouter(t *testing.T) {
	// The same Acct-Session-Id from two routers is two different sessions.
	// Collapsing them would hide one operator's bandwidth inside another's.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	oneGiB := int64(1) << 30
	if err := f.pg.RecordUnattributed(ctx, aaa.UnattributedUsage{
		RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "shared-id", Counters: counters(oneGiB, 60), At: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.pg.RecordUnattributed(ctx, aaa.UnattributedUsage{
		RouterID: f.routerB, OperatorID: f.operator,
		AcctSessionID: "shared-id", Counters: counters(2*oneGiB, 120), At: now,
	}); err != nil {
		t.Fatal(err)
	}

	var rows int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*) FROM unattributed_usage WHERE acct_session_id='shared-id'`).
		Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 2 {
		t.Errorf("%d rows, want 2 — one per router", rows)
	}
}

// The row has to join back to a card if one turns up later, which is the only
// way to explain after the fact what this usage was.
func TestUnattributedUsageJoinsToACardByItsLookup(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	if err := f.pg.RecordUnattributed(ctx, aaa.UnattributedUsage{
		RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "orphan-0004",
		CodeLookup:    f.lookup, // the seeded card's lookup
		Counters:      counters(1<<30, 60),
		At:            time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	var cardID string
	err := f.pool.QueryRow(ctx, `
		SELECT c.id::text
		FROM unattributed_usage u
		JOIN cards c ON c.code_lookup = u.code_lookup
		WHERE u.acct_session_id = 'orphan-0004'`).Scan(&cardID)
	if err != nil {
		t.Fatalf("the row could not be matched back to its card: %v", err)
	}
	if cardID != f.card.String() {
		t.Errorf("matched card %s, want %s", cardID, f.card)
	}
}

// ─── A session recovered from an interim update ───────────────────────────

func TestARecoveredSessionRecordsWhenItReallyStarted(t *testing.T) {
	// The Start packet was lost, so we learn about the session mid-flight. The
	// customer has already been connected for Acct-Session-Time seconds.
	// Recording started_at as "now" gives a row whose duration is longer than
	// the gap between its start and its end, which is impossible.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()
	began := now.Add(-15 * time.Minute)

	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "recovered-0001",
		At:            now,
		StartedAt:     began,
	})
	if err != nil {
		t.Fatal(err)
	}

	var started, lastSeen time.Time
	if err := f.pool.QueryRow(ctx,
		`SELECT started_at, last_seen_at FROM sessions WHERE id=$1`, sid).
		Scan(&started, &lastSeen); err != nil {
		t.Fatal(err)
	}

	if started.Sub(began).Abs() > time.Second {
		t.Errorf("started_at = %v, want %v", started, began)
	}
	if lastSeen.Sub(now).Abs() > time.Second {
		t.Errorf("last_seen_at = %v, want %v", lastSeen, now)
	}
	if !started.Before(lastSeen) {
		t.Error("a recovered session must start before it was last seen")
	}
}

func TestANormalStartUsesTheSameTimeForBoth(t *testing.T) {
	// A zero StartedAt means "same as At", so the ordinary Accounting-Start
	// path is unchanged.
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "recovered-0002",
		At:            now,
		// StartedAt deliberately left zero.
	})
	if err != nil {
		t.Fatal(err)
	}

	var started, lastSeen time.Time
	if err := f.pool.QueryRow(ctx,
		`SELECT started_at, last_seen_at FROM sessions WHERE id=$1`, sid).
		Scan(&started, &lastSeen); err != nil {
		t.Fatal(err)
	}
	if !started.Equal(lastSeen) {
		t.Errorf("started_at %v and last_seen_at %v should be identical when "+
			"no start time was given", started, lastSeen)
	}
}
