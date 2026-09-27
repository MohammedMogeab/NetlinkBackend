package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The job queue, against a real PostgreSQL.
//
// None of this can be proven any other way. SKIP LOCKED behaviour, whether a
// claim is atomic, and whether the partial indexes actually exclude what they are
// supposed to, are all properties of the database rather than of the Go.

func jobsStore(t *testing.T) (*store.Jobs, *pgxpool.Pool) {
	t.Helper()
	pool := testDB(t)
	return store.New(pool).Jobs(), pool
}

// uniqueKind keeps tests from seeing each other's rows.
//
// The jobs table is shared and not truncated, for the same reason audit_log is
// not: other packages' tests put rows in it, and a TRUNCATE here would make this
// file's results depend on execution order.
func uniqueKind(t *testing.T) string {
	t.Helper()
	return "test." + t.Name() + "." + uuid.New().String()[:8]
}

func claimOf(t *testing.T, q *store.Jobs, worker string) (store.Job, bool) {
	t.Helper()
	j, err := q.Claim(context.Background(), worker, time.Now())
	if errors.Is(err, store.ErrNoJob) {
		return store.Job{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return j, true
}

// claimKind claims repeatedly until it finds one of our kind, so rows left by
// other tests cannot make this one fail.
func claimKind(t *testing.T, q *store.Jobs, worker, kind string) (store.Job, bool) {
	t.Helper()
	for i := 0; i < 50; i++ {
		j, ok := claimOf(t, q, worker)
		if !ok {
			return store.Job{}, false
		}
		if j.Kind == kind {
			return j, true
		}
		// Not ours. Put it back so we do not consume another test's work.
		if err := q.Fail(context.Background(), j.ID, "borrowed by a test",
			time.Now(), false); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("claimed 50 jobs without finding %s", kind)
	return store.Job{}, false
}

func TestAJobIsEnqueuedClaimedAndFinished(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()
	kind := uniqueKind(t)

	id, err := q.Enqueue(ctx, kind, map[string]any{"cardId": "abc"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	j, ok := claimKind(t, q, "worker-1", kind)
	if !ok {
		t.Fatal("nothing claimable after enqueue")
	}
	if j.ID != id {
		t.Errorf("claimed %s, enqueued %s", j.ID, id)
	}
	if j.Attempts != 1 {
		t.Errorf("attempts = %d on the first claim, want 1", j.Attempts)
	}
	if string(j.Payload) == "" || string(j.Payload) == "null" {
		t.Errorf("payload did not survive: %q", j.Payload)
	}

	// Locked, so a second worker must not see it. This is the whole point of the
	// claim; without it two workers do the same work.
	if _, ok := claimKind2(t, q, "worker-2", kind); ok {
		t.Fatal("a second worker claimed a job that was already locked")
	}

	if err := q.Finish(ctx, id, time.Now()); err != nil {
		t.Fatal(err)
	}

	var finished *time.Time
	var lockedBy *string
	if err := pool.QueryRow(ctx,
		`SELECT finished_at, locked_by FROM jobs WHERE id = $1`, id).
		Scan(&finished, &lockedBy); err != nil {
		t.Fatal(err)
	}
	if finished == nil {
		t.Error("finished_at is still null")
	}
	if lockedBy != nil {
		t.Errorf("locked_by is still %q; jobs_stuck_idx would keep listing it", *lockedBy)
	}
}

// claimKind2 is claimKind without the fatal: used where finding nothing is the
// expected outcome.
func claimKind2(t *testing.T, q *store.Jobs, worker, kind string) (store.Job, bool) {
	t.Helper()
	for i := 0; i < 20; i++ {
		j, ok := claimOf(t, q, worker)
		if !ok {
			return store.Job{}, false
		}
		if j.Kind == kind {
			return j, true
		}
		if err := q.Fail(context.Background(), j.ID, "borrowed by a test",
			time.Now(), false); err != nil {
			t.Fatal(err)
		}
	}
	return store.Job{}, false
}

// A job scheduled for the future must not be claimable yet. Without this, every
// retry backoff is ignored and a failing job spins.
func TestAJobInTheFutureIsNotClaimable(t *testing.T) {
	q, _ := jobsStore(t)
	kind := uniqueKind(t)

	if _, err := q.Enqueue(context.Background(), kind, nil,
		time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	if _, ok := claimKind2(t, q, "worker-1", kind); ok {
		t.Fatal("claimed a job whose run_after is an hour away; backoff does nothing")
	}
}

// Two workers claiming at the same moment must take different rows.
//
// This is SKIP LOCKED doing its job. Without it the second claim waits for the
// first transaction, and the queue serialises — which is the usual reason people
// decide a database cannot be a queue.
func TestTwoWorkersNeverTakeTheSameJob(t *testing.T) {
	q, _ := jobsStore(t)
	ctx := context.Background()
	kind := uniqueKind(t)

	const n = 6
	for i := 0; i < n; i++ {
		if _, err := q.Enqueue(ctx, kind, map[string]int{"i": i}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	seen := map[uuid.UUID]string{}
	for i := 0; i < n; i++ {
		worker := fmt.Sprintf("worker-%d", i%2)
		j, ok := claimKind(t, q, worker, kind)
		if !ok {
			t.Fatalf("only claimed %d of %d", i, n)
		}
		if other, dup := seen[j.ID]; dup {
			t.Fatalf("job %s claimed twice, by %s and %s", j.ID, other, worker)
		}
		seen[j.ID] = worker
	}
	if len(seen) != n {
		t.Errorf("claimed %d distinct jobs, want %d", len(seen), n)
	}
}

// Fail must release the lock and push the retry into the future, or the row is
// invisible to jobs_ready_idx and the work silently stops.
func TestAFailedJobComesBackLater(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()
	kind := uniqueKind(t)

	id, err := q.Enqueue(ctx, kind, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := claimKind(t, q, "worker-1", kind); !ok {
		t.Fatal("nothing to claim")
	}

	retryAt := time.Now().Add(2 * time.Hour)
	if err := q.Fail(ctx, id, "the gateway timed out", retryAt, false); err != nil {
		t.Fatal(err)
	}

	var lockedBy, errText *string
	var finished *time.Time
	var runAfter time.Time
	if err := pool.QueryRow(ctx,
		`SELECT locked_by, error, finished_at, run_after FROM jobs WHERE id = $1`, id).
		Scan(&lockedBy, &errText, &finished, &runAfter); err != nil {
		t.Fatal(err)
	}

	if lockedBy != nil {
		t.Error("the lock was not released, so no worker can ever pick it up again")
	}
	if finished != nil {
		t.Error("finished_at was set on a retryable failure")
	}
	if errText == nil || *errText == "" {
		t.Error("the cause was not recorded")
	}
	if runAfter.Before(retryAt.Add(-time.Minute)) {
		t.Errorf("run_after = %v, want about %v", runAfter, retryAt)
	}
}

// Giving up must set finished_at as well as the error.
//
// A row that is neither finished nor retryable sits in the table looking
// claimable for ever, and neither partial index excludes it.
func TestGivingUpClosesTheRow(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()
	kind := uniqueKind(t)

	id, err := q.Enqueue(ctx, kind, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := claimKind(t, q, "worker-1", kind); !ok {
		t.Fatal("nothing to claim")
	}
	if err := q.Fail(ctx, id, "out of attempts", time.Now(), true); err != nil {
		t.Fatal(err)
	}

	var finished *time.Time
	var errText *string
	if err := pool.QueryRow(ctx,
		`SELECT finished_at, error FROM jobs WHERE id = $1`, id).
		Scan(&finished, &errText); err != nil {
		t.Fatal(err)
	}
	if finished == nil {
		t.Fatal("a job we gave up on has no finished_at, so it stays claimable for ever")
	}
	if errText == nil {
		t.Error("the reason for giving up was not kept")
	}

	// And it must not be claimable.
	if _, ok := claimKind2(t, q, "worker-2", kind); ok {
		t.Fatal("an abandoned job was claimed again")
	}
}

// A worker killed mid-job leaves a lock nothing clears. jobs_ready_idx excludes
// locked rows, so that kind of work stops for ever and nothing says so.
func TestAStuckLockIsReleasedWithoutLosingTheAttemptCount(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()
	kind := uniqueKind(t)

	id, err := q.Enqueue(ctx, kind, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	j, ok := claimKind(t, q, "worker-that-died", kind)
	if !ok {
		t.Fatal("nothing to claim")
	}

	// Backdate the lock, which is what a dead worker looks like.
	if _, err := pool.Exec(ctx,
		`UPDATE jobs SET locked_at = now() - interval '1 hour' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}

	n, err := q.ReleaseStuck(ctx, time.Now().Add(-30*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatal("the stuck lock was not released")
	}

	again, ok := claimKind(t, q, "worker-2", kind)
	if !ok {
		t.Fatal("still not claimable after the lock was released")
	}

	// The attempt is NOT given back. A job that reliably kills its worker must
	// eventually give up rather than restart for ever.
	if again.Attempts <= j.Attempts {
		t.Errorf("attempts went from %d to %d; a job that kills workers would "+
			"retry for ever", j.Attempts, again.Attempts)
	}
}

// EnqueueUnique is what stops a restarting worker queueing the same nightly
// check twenty times.
func TestEnqueueUniqueAddsOneAndOnlyOne(t *testing.T) {
	q, _ := jobsStore(t)
	ctx := context.Background()
	kind := uniqueKind(t)

	first, err := q.EnqueueUnique(ctx, kind, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if first == uuid.Nil {
		t.Fatal("the first EnqueueUnique added nothing")
	}

	for i := 0; i < 5; i++ {
		again, err := q.EnqueueUnique(ctx, kind, nil, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if again != uuid.Nil {
			t.Fatalf("queued %s while %s was still waiting; a worker restart loop "+
				"would fill the table", again, first)
		}
	}

	// Once it finishes, the next one is allowed. Otherwise the check runs once
	// and never again.
	if err := q.Finish(ctx, first, time.Now()); err != nil {
		t.Fatal(err)
	}
	next, err := q.EnqueueUnique(ctx, kind, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if next == uuid.Nil {
		t.Fatal("nothing was queued after the previous one finished, so the " +
			"recurring check would never run again")
	}
}

func TestPurgeRemovesOnlyFinishedJobs(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()
	kind := uniqueKind(t)

	done, err := q.Enqueue(ctx, kind, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := q.Enqueue(ctx, kind, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	// Finished a long time ago.
	if err := q.Finish(ctx, done, time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	if _, err := q.Purge(ctx, time.Now().Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	if n := countJobs(t, pool, done); n != 0 {
		t.Error("the finished job was not purged")
	}
	if n := countJobs(t, pool, waiting); n != 1 {
		t.Fatal("purge deleted a job that had not run yet")
	}
}

func countJobs(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM jobs WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEnqueueRefusesAJobWithNoKind(t *testing.T) {
	q, _ := jobsStore(t)
	if _, err := q.Enqueue(context.Background(), "", nil, time.Now()); err == nil {
		t.Fatal("accepted a job with no kind; nothing could ever handle it")
	}
}

// ─── balance.reconcile ───────────────────────────────────────────────────
//
// card_balances' comment in migration 0003 says "A job every night checks that
// this agrees with the rows above". These tests are that check's proof.
//
// The subtle case is unlimited. A NULL entitlement means unlimited, and
// card_entitlements' own comment says unlimited plus anything is still
// unlimited. SUM() ignores NULLs, so a naive SUM would add an unlimited grant to
// a 1 GB grant and get 1 GB — reporting drift on a correct card every hour until
// somebody deleted the check for crying wolf.

// seedCard creates a card and the user row it references.
func seedCard(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()

	user := seedCustomer(t, pool)
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}

	// The real columns: owner_user_id, and no username or cipher. The code
	// itself is never stored - code_lookup finds the card and code_mac verifies
	// what was typed, both made with keys kept outside the database.
	//
	// status 'unused' rather than 'active', because cards_unused_has_no_dates
	// and cards_reason_only_when_expired make 'unused' the only status that
	// needs no other column set. This test is about balances, not card state.
	short := id.String()
	exec(t, pool, `INSERT INTO cards
	               (id, owner_user_id, code_lookup, code_mac, realm, status)
	               VALUES ($1, $2, $3, $4, 'nl', 'unused')`,
		id, user,
		[]byte("lookup-"+short), []byte("mac-"+short))
	return id
}

func setBalance(t *testing.T, pool *pgxpool.Pool, card uuid.UUID, dataEnt, timeEnt *int64) {
	t.Helper()
	exec(t, pool, `INSERT INTO card_balances
	               (card_id, data_entitled, time_entitled, upload_bps, download_bps)
	               VALUES ($1, $2, $3, 1000000, 2000000)
	               ON CONFLICT (card_id) DO UPDATE
	                 SET data_entitled = EXCLUDED.data_entitled,
	                     time_entitled = EXCLUDED.time_entitled`,
		card, dataEnt, timeEnt)
}

func grant(t *testing.T, pool *pgxpool.Pool, card uuid.UUID, dataBytes, timeSeconds *int64) {
	t.Helper()
	exec(t, pool, `INSERT INTO card_entitlements
	               (id, card_id, data_bytes, time_seconds, validity_seconds)
	               VALUES ($1, $2, $3, $4, 2592000)`,
		uuid.New(), card, dataBytes, timeSeconds)
}

func i64(v int64) *int64 { return &v }

func TestACardWhoseBalanceMatchesItsGrantsIsNotDrift(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	before, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}

	card := seedCard(t, pool)
	grant(t, pool, card, i64(1_000), i64(60))
	grant(t, pool, card, i64(2_000), i64(30)) // a top-up
	setBalance(t, pool, card, i64(3_000), i64(90))

	after, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("a correct card was reported as drift (%d -> %d)", before, after)
	}
}

// The case a plain SUM gets wrong.
func TestAnUnlimitedGrantIsNotDrift(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	before, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}

	card := seedCard(t, pool)
	// Unlimited data plus a limited grant. Unlimited wins, so the balance is NULL.
	grant(t, pool, card, nil, i64(60))
	grant(t, pool, card, i64(5_000), i64(30))
	setBalance(t, pool, card, nil, i64(90))

	after, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("an unlimited card was reported as drift (%d -> %d).\n"+
			"This is the SUM() trap: SUM ignores NULL, so unlimited + 5000 "+
			"looks like 5000 and every unlimited card reads as broken.",
			before, after)
	}
}

func TestAWrongBalanceIsDrift(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	before, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}

	card := seedCard(t, pool)
	grant(t, pool, card, i64(1_000), i64(60))
	// A top-up that wrote the entitlement and did not update the balance —
	// exactly the bug this check exists to find.
	grant(t, pool, card, i64(2_000), i64(30))
	setBalance(t, pool, card, i64(1_000), i64(90))

	after, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after != before+1 {
		t.Fatalf("drift = %d, want %d. A balance short by 2000 bytes went unnoticed, "+
			"which is a customer who paid for data they cannot use.", after, before+1)
	}

	cards, err := q.DriftingCards(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, id := range cards {
		if id == card {
			found = true
		}
	}
	if !found {
		t.Error("the drifting card is not in DriftingCards, so the log would say " +
			"there is a problem and not which card")
	}
}

// Unlimited on one side only, in both directions. Either way round it is drift,
// and getting one direction right by accident is easy.
func TestUnlimitedOnOneSideOnlyIsDrift(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	for _, c := range []struct {
		name      string
		grantData *int64
		balData   *int64
	}{
		{"granted unlimited, balance says a number", nil, i64(9_000)},
		{"granted a number, balance says unlimited", i64(9_000), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			before, err := q.BalanceDrift(ctx)
			if err != nil {
				t.Fatal(err)
			}

			card := seedCard(t, pool)
			grant(t, pool, card, c.grantData, i64(60))
			setBalance(t, pool, card, c.balData, i64(60))

			after, err := q.BalanceDrift(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if after != before+1 {
				t.Errorf("drift = %d, want %d — unlimited must match on both sides "+
					"or it is drift", after, before+1)
			}
		})
	}
}

// A balance with no grant behind it at all.
//
// Counted separately because the JOIN in BalanceDrift cannot see it: with no
// entitlement rows the card never appears in `granted`, so it would be silently
// excluded from the comparison. It is the most serious version of this problem
// and the easiest one to miss.
func TestABalanceWithNoGrantIsCounted(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	beforeOrphans, err := q.BalancesWithoutEntitlements(ctx)
	if err != nil {
		t.Fatal(err)
	}

	card := seedCard(t, pool)
	setBalance(t, pool, card, i64(4_000), i64(60)) // and no grant rows

	orphans, err := q.BalancesWithoutEntitlements(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if orphans != beforeOrphans+1 {
		t.Fatalf("orphans = %d, want %d. A balance nobody was granted is data "+
			"a customer can use that we have no record of selling.",
			orphans, beforeOrphans+1)
	}
}

// ─── ipam.quarantine ─────────────────────────────────────────────────────

func TestOnlyExpiredQuarantineIsReleased(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	// Addresses chosen to sit outside the allocator's own test range.
	exec(t, pool, `INSERT INTO wg_address_quarantine (address, reusable_at)
	               VALUES ($1, now() - interval '1 day'),
	                      ($2, now() + interval '7 days')
	               ON CONFLICT (address) DO UPDATE SET reusable_at = EXCLUDED.reusable_at`,
		"10.99.250.7/32", "10.99.250.8/32")

	if _, err := q.ReleaseQuarantinedAddresses(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	var expired, future int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE address = '10.99.250.7/32'),
		        count(*) FILTER (WHERE address = '10.99.250.8/32')
		 FROM wg_address_quarantine`).Scan(&expired, &future); err != nil {
		t.Fatal(err)
	}

	if expired != 0 {
		t.Error("an expired quarantine row was not released")
	}
	if future != 1 {
		t.Fatal("a quarantine that has not expired was deleted — that address " +
			"could be handed to a new router while the old peer still uses it")
	}
}

// TestATimeOnlyMismatchIsDrift exists because mutation testing found it missing.
//
// Every other test here varies the data side and leaves time matching, so
// deleting the entire time comparison from BalanceDrift passed the whole file.
// A time-limited package — an hour of internet, which is most of what gets sold
// in a cafe — could have drifted with nothing to notice.
func TestATimeOnlyMismatchIsDrift(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	before, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}

	card := seedCard(t, pool)
	grant(t, pool, card, i64(1_000), i64(60))
	grant(t, pool, card, i64(2_000), i64(30))
	// Data is right; only the seconds are wrong.
	setBalance(t, pool, card, i64(3_000), i64(60))

	after, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after != before+1 {
		t.Fatalf("drift = %d, want %d. The time side of the comparison is not "+
			"working: 90 seconds were granted and the balance says 60.",
			after, before+1)
	}
}

// And unlimited time, on one side only, both ways round.
func TestUnlimitedTimeOnOneSideOnlyIsDrift(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	for _, c := range []struct {
		name      string
		grantTime *int64
		balTime   *int64
	}{
		{"granted unlimited time, balance says a number", nil, i64(600)},
		{"granted a number, balance says unlimited time", i64(600), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			before, err := q.BalanceDrift(ctx)
			if err != nil {
				t.Fatal(err)
			}

			card := seedCard(t, pool)
			grant(t, pool, card, i64(1_000), c.grantTime)
			setBalance(t, pool, card, i64(1_000), c.balTime)

			after, err := q.BalanceDrift(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if after != before+1 {
				t.Errorf("drift = %d, want %d", after, before+1)
			}
		})
	}
}

// A card granted unlimited time is not drift when the balance agrees.
func TestUnlimitedTimeOnBothSidesIsNotDrift(t *testing.T) {
	q, pool := jobsStore(t)
	ctx := context.Background()

	before, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}

	card := seedCard(t, pool)
	grant(t, pool, card, i64(1_000), nil)
	grant(t, pool, card, i64(2_000), i64(60))
	setBalance(t, pool, card, i64(3_000), nil)

	after, err := q.BalanceDrift(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("an unlimited-time card was reported as drift (%d -> %d)", before, after)
	}
}
