package store_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
	"github.com/MohammedMogeab/NetlinkBackend/internal/schema"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// These tests need a real PostgreSQL. They are the only place some things can
// be proven at all — you cannot fake a race on the lease upsert with a
// pretend database, and the lease is what stops one code working on two
// phones at the same time.
//
// Locally:
//
//	make db-up
//	TEST_DATABASE_URL='postgres://postgres:devonly@localhost:5432/netlink?sslmode=disable' go test ./internal/store/
//
// In CI a service container provides it. Without it, these skip.

var (
	migrateOnce sync.Once
	migrateErr  error
)

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping store tests")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	// One implementation of "apply the migrations", shared with the audit and
	// provisioning tests. Three copies against one database is how the schema
	// got created by something that did not record it.
	migrateOnce.Do(func() {
		_, migrateErr = schema.Apply(ctx, pool, filepath.Join("..", "..", "migrations"))
	})
	if migrateErr != nil {
		if errors.Is(migrateErr, schema.ErrNeedsRebuild) {
			t.Fatalf("migrate: %v%s", migrateErr, schema.Rebuild)
		}
		t.Fatalf("migrate: %v", migrateErr)
	}

	truncate(t, pool)
	return pool
}

// truncate resets the database between tests.
//
// jobs and audit_log are in the list because leaving them out made the suite
// pass once and fail the second time on the same database:
//
//   - the jobs tests claim from a shared queue, and once a few hundred rows
//     have piled up the job they just enqueued is not in the first fifty
//     claimed, so they fail looking for it
//   - audit_log is a hash chain, and the chain verification walks whatever is
//     there, so rows from earlier runs decide whether a later run passes
//
// Both showed up as "tests broken" in a mutation run that had changed nothing,
// which is the kind of false signal that makes a test suite worth less than no
// test suite.
func truncate(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	const q = `
		TRUNCATE usage_events, card_leases, sessions, card_balances,
		         card_entitlements, cards, packages, routers, sites,
		         operators, users, jobs, audit_log, unattributed_usage
		CASCADE`
	if _, err := pool.Exec(context.Background(), q); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	// billing_policy is one row that the migration seeds, so truncating it
	// would delete the thing every later test expects to exist. It is reset
	// instead.
	//
	// Leaving it alone is not an option, and this is the third time this file
	// has learned that lesson: a test that turns weighting ON leaves it on,
	// and the next test to assert "a byte spends a byte" fails against a
	// policy it never set. Same shape as the jobs and audit_log rows above —
	// state that survives a truncate decides whether a later test passes.
	const policy = `
		UPDATE billing_policy
		   SET standard_minor_per_gb = NULL, custom_minor_per_gb = NULL`
	if _, err := pool.Exec(context.Background(), policy); err != nil {
		t.Fatalf("reset billing policy: %v", err)
	}

	// The custom package is seeded by migration 0033 and lives in packages,
	// which IS truncated above — so unlike billing_policy it has to be put
	// back rather than reset.
	//
	// Every custom card points at it, so without this a quote fails with
	// "no rows in result set" from a query nobody would think to look at,
	// and the failure reads like a bug in quoting.
	const custom = `
		INSERT INTO packages (
		    id, name, price_minor, currency,
		    data_limit_bytes, time_limit_seconds, validity_seconds,
		    upload_bps, download_bps, is_active, icon_type, sort_order)
		VALUES (
		    '11111111-1111-4111-8111-111111111111',
		    '{"ar": "باقة مخصصة", "en": "Custom package"}'::jsonb,
		    0, 'YER', NULL, NULL, 86400,
		    2000000, 4000000, false, 'power', 9999)
		ON CONFLICT (id) DO NOTHING`
	if _, err := pool.Exec(context.Background(), custom); err != nil {
		t.Fatalf("restore the custom package: %v", err)
	}
}

// ─── Seed helpers ────────────────────────────────────────────────────────

type fixture struct {
	pool     *pgxpool.Pool
	pg       *store.Postgres
	operator uuid.UUID
	site     uuid.UUID
	routerA  uuid.UUID
	routerB  uuid.UUID
	pkg      uuid.UUID
	card     uuid.UUID
	lookup   []byte
}

func seed(t *testing.T) *fixture {
	t.Helper()
	pool := testDB(t)
	ctx := context.Background()

	f := &fixture{
		pool:     pool,
		pg:       store.New(pool),
		operator: id(),
		site:     id(),
		routerA:  id(),
		routerB:  id(),
		pkg:      id(),
		card:     id(),
		lookup:   []byte("lookup-value-16b"),
	}

	exec(t, pool, `INSERT INTO operators (id, legal_name, status)
	               VALUES ($1, 'Test Operator', 'active')`, f.operator)

	exec(t, pool, `INSERT INTO sites (id, operator_id, name, city)
	               VALUES ($1, $2, 'Test Site', 'Taiz')`, f.site, f.operator)

	for _, r := range []struct {
		id  uuid.UUID
		nas string
	}{{f.routerA, "R1"}, {f.routerB, "R2"}} {
		exec(t, pool, `INSERT INTO routers
		               (id, site_id, operator_id, name, nas_identifier, status)
		               VALUES ($1, $2, $3, $4, $4, 'live')`,
			r.id, f.site, f.operator, r.nas)
	}

	exec(t, pool, `INSERT INTO packages
	               (id, name, price_minor, currency, data_limit_bytes,
	                validity_seconds, upload_bps, download_bps)
	               VALUES ($1, '{"en":"5 GB"}', 150000, 'YER', $2,
	                       604800, 2000000, 4000000)`,
		f.pkg, int64(5)<<30)

	exec(t, pool, `INSERT INTO cards
	               (id, code_mac, code_lookup, realm, status, package_id)
	               VALUES ($1, $2, $3, 'nl', 'active', $4)`,
		f.card, []byte("mac"), f.lookup, f.pkg)

	exec(t, pool, `INSERT INTO card_balances
	               (card_id, data_entitled, data_used, expires_at,
	                upload_bps, download_bps)
	               VALUES ($1, $2, 0, now() + interval '7 days', 2000000, 4000000)`,
		f.card, int64(5)<<30)

	exec(t, pool, `UPDATE cards SET activated_at = now(),
	               expires_at = now() + interval '7 days' WHERE id = $1`, f.card)

	_ = ctx
	return f
}

func id() uuid.UUID {
	v, err := uuid.NewV7()
	if err != nil {
		panic(err)
	}
	return v
}

func exec(t *testing.T, pool *pgxpool.Pool, q string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), q, args...); err != nil {
		t.Fatalf("seed: %v\n%s", err, q)
	}
}

// ─── Routers ─────────────────────────────────────────────────────────────

func TestRouterByNAS(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	r, err := f.pg.RouterByNAS(ctx, "R1")
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != f.routerA {
		t.Errorf("id = %s, want %s", r.ID, f.routerA)
	}
	if !r.Live {
		t.Error("Live = false, want true")
	}

	if _, err := f.pg.RouterByNAS(ctx, "NOPE"); err != aaa.ErrRouterNotFound {
		t.Errorf("err = %v, want ErrRouterNotFound", err)
	}
}

// A router that has not passed its checks, including the walled garden test,
// must not serve customers.
func TestRouterNotLive(t *testing.T) {
	f := seed(t)
	exec(t, f.pool, `UPDATE routers SET status = 'enrolling' WHERE id = $1`, f.routerA)

	r, err := f.pg.RouterByNAS(context.Background(), "R1")
	if err != nil {
		t.Fatal(err)
	}
	if r.Live {
		t.Error("a router that is not live reported Live = true")
	}
}

// ─── The login query ─────────────────────────────────────────────────────

func TestCardByLookup(t *testing.T) {
	f := seed(t)

	rec, err := f.pg.CardByLookup(context.Background(), f.lookup)
	if err != nil {
		t.Fatal(err)
	}

	if rec.CardID != f.card {
		t.Errorf("card id = %s, want %s", rec.CardID, f.card)
	}
	if rec.Card.Status != domain.CardActive {
		t.Errorf("status = %s, want active", rec.Card.Status)
	}
	if rec.Balance.DataEntitled == nil {
		t.Fatal("DataEntitled is nil; this card has a limit")
	}
	if want := int64(5) << 30; *rec.Balance.DataEntitled != want {
		t.Errorf("DataEntitled = %d, want %d", *rec.Balance.DataEntitled, want)
	}
	if rec.Lease.Held {
		t.Error("a fresh card should not hold a lease")
	}
}

// NULL means unlimited. This is the shape that fixes the monthly package.
func TestCardByLookupUnlimited(t *testing.T) {
	f := seed(t)
	exec(t, f.pool, `UPDATE card_balances SET data_entitled = NULL WHERE card_id = $1`, f.card)

	rec, err := f.pg.CardByLookup(context.Background(), f.lookup)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Balance.DataEntitled != nil {
		t.Errorf("DataEntitled = %d, want nil for unlimited", *rec.Balance.DataEntitled)
	}
}

// A card on the custom package must still authenticate.
//
// The custom package is is_active false on purpose — that is how one shared
// row stays out of the catalogue instead of filling it with a package per
// purchase. The login query reads the same column to mean "withdrawn from
// sale", so for six weeks every custom card was rejected with
// package_inactive. Nobody noticed because nothing asked this question.
func TestCardByLookupOnTheCustomPackageIsStillActive(t *testing.T) {
	f := seed(t)

	const customPkg = "11111111-1111-4111-8111-111111111111"
	exec(t, f.pool, `UPDATE cards SET package_id = $1 WHERE id = $2`, customPkg, f.card)

	// The row really is inactive; the exemption, not the data, is what makes
	// this pass.
	var active bool
	if err := f.pool.QueryRow(context.Background(),
		`SELECT is_active FROM packages WHERE id = $1`, customPkg).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active {
		t.Fatal("the custom package is active; this test proves nothing")
	}

	rec, err := f.pg.CardByLookup(context.Background(), f.lookup)
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Card.PackageActive {
		t.Error("a custom card reads as package_inactive, so it can never log in")
	}
}

// And a package that really was withdrawn must still reject, or the exemption
// above has quietly disabled the check for everyone.
func TestCardByLookupOnARetiredPackageIsNotActive(t *testing.T) {
	f := seed(t)
	exec(t, f.pool, `UPDATE packages SET is_active = false WHERE id = $1`, f.pkg)

	rec, err := f.pg.CardByLookup(context.Background(), f.lookup)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Card.PackageActive {
		t.Error("a retired package reads as active; the withdrawal check is gone")
	}
}

func TestCardByLookupNotFound(t *testing.T) {
	f := seed(t)
	_, err := f.pg.CardByLookup(context.Background(), []byte("no-such-lookup"))
	if err != aaa.ErrCardNotFound {
		t.Errorf("err = %v, want ErrCardNotFound", err)
	}
}

// ─── The lease. This is the important one. ───────────────────────────────

func allowance() aaa.Allowance {
	b := int64(250) << 20
	return aaa.Allowance{Bytes: &b, TTL: 10 * time.Minute}
}

func TestLeaseIsGrantedOnce(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	first, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Granted {
		t.Fatal("the first request did not get the lease")
	}

	second, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if second.Granted {
		t.Fatal("a second router got the same card; one code would work on two phones")
	}
	if second.HeldBy != f.routerA {
		t.Errorf("HeldBy = %s, want %s", second.HeldBy, f.routerA)
	}
}

// The whole point of the lease. Fifty routers ask for the same card at the
// same moment; exactly one may win.
//
// This cannot be tested against a fake store. It is the reason this file
// exists.
func TestOnlyOneRouterWinsARace(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	const routers = 50

	// Each goroutine is a different router.
	//
	// The names carry a unique prefix. They used to be RACE0, RACE1… which
	// collided with the identical names in the provisioning tests when both
	// packages ran against the same database.
	ids := make([]uuid.UUID, routers)
	for i := range ids {
		ids[i] = id()
		exec(t, f.pool, `INSERT INTO routers
		                 (id, site_id, operator_id, name, nas_identifier, status)
		                 VALUES ($1, $2, $3, $4, $4, 'live')`,
			ids[i], f.site, f.operator,
			fmt.Sprintf("store-race-%s-%d", ids[i].String()[:8], i))
	}

	var (
		start   = make(chan struct{})
		wg      sync.WaitGroup
		mu      sync.Mutex
		granted []uuid.UUID
		errs    []error
	)

	for i := 0; i < routers; i++ {
		wg.Add(1)
		go func(rid uuid.UUID) {
			defer wg.Done()
			<-start // all fire together

			res, err := f.pg.AcquireLease(ctx, f.card, rid, f.operator, allowance(), now)

			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			if res.Granted {
				granted = append(granted, rid)
			}
		}(ids[i])
	}

	close(start)
	wg.Wait()

	for _, err := range errs {
		t.Errorf("AcquireLease: %v", err)
	}
	if len(granted) != 1 {
		t.Fatalf("%d routers were granted the same card at once, want exactly 1. "+
			"Two would mean one code working on two phones.", len(granted))
	}
}

// The fix for a customer locked out of a card they paid for.
//
// A router loses power. It never sends Accounting-Stop, so the lease is
// still there. Today, with Simultaneous-Use, that lock has no timeout and
// the customer cannot connect anywhere. Here the lease has expired, so the
// card is free.
func TestExpiredLeaseIsFree(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	// Router A took the card, then lost power.
	past := time.Now().Add(-time.Hour)
	res, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator,
		aaa.Allowance{TTL: time.Minute}, past)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Granted {
		t.Fatal("setup: router A did not get the lease")
	}

	// An hour later the customer tries somewhere else.
	res, err = f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator,
		allowance(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Granted {
		t.Fatal("a customer was refused because of a lease left behind by a " +
			"router that lost power. They paid for this card.")
	}
}

func TestSameRouterCanRenew(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	first, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}

	// The same customer reconnecting at the same hotspot must not be
	// refused by their own earlier session.
	second, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator,
		allowance(), now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !second.Granted {
		t.Fatal("the same router could not renew its own lease")
	}
	if second.FencingToken <= first.FencingToken {
		t.Errorf("fencing token did not move: %d then %d",
			first.FencingToken, second.FencingToken)
	}
}

// A late release from an older holder must not free a lease that has since
// been granted to somebody else.
func TestReleaseNeedsTheRightFencingToken(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	res, _ := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now)

	if err := f.pg.ReleaseLease(ctx, f.card, res.FencingToken+99); err != nil {
		t.Fatal(err)
	}

	// Still held.
	check, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if check.Granted {
		t.Error("a release with the wrong token freed the lease")
	}

	// The right token works.
	if err := f.pg.ReleaseLease(ctx, f.card, res.FencingToken); err != nil {
		t.Fatal(err)
	}
	check, err = f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !check.Granted {
		t.Error("the correct token did not free the lease")
	}
}

// ─── Activation ──────────────────────────────────────────────────────────

// Validity starts at the first successful login, not at purchase. Two logins
// arriving together must not push the expiry date forward twice.
func TestActivateOnlyMovesAnUnusedCard(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	exec(t, f.pool, `UPDATE cards SET status='unused', activated_at=NULL,
	                 expires_at=NULL WHERE id=$1`, f.card)

	at := time.Now().Truncate(time.Second)
	if err := f.pg.ActivateCard(ctx, f.card, at, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}

	var status string
	var expires time.Time
	row := f.pool.QueryRow(ctx, `SELECT status, expires_at FROM cards WHERE id=$1`, f.card)
	if err := row.Scan(&status, &expires); err != nil {
		t.Fatal(err)
	}
	if status != "active" {
		t.Errorf("status = %s, want active", status)
	}

	// A second activation must change nothing.
	if err := f.pg.ActivateCard(ctx, f.card, at.Add(48*time.Hour), 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}

	var after time.Time
	if err := f.pool.QueryRow(ctx,
		`SELECT expires_at FROM cards WHERE id=$1`, f.card).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !after.Equal(expires) {
		t.Errorf("a second activation moved the expiry from %v to %v. "+
			"The customer would get free days on every login.", expires, after)
	}
}

// ─── Accounting ──────────────────────────────────────────────────────────

// Routers repeat Accounting-Start. A repeat must not open a second session.
func TestOpenSessionIsIdempotent(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	open := aaa.SessionOpen{
		CardID:        f.card,
		RouterID:      f.routerA,
		OperatorID:    f.operator,
		AcctSessionID: "8a2f0001",
		FramedIP:      "10.5.50.37",
		At:            time.Now(),
	}

	first, err := f.pg.OpenSession(ctx, open)
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.pg.OpenSession(ctx, open)
	if err != nil {
		t.Fatal(err)
	}

	if first != second {
		t.Fatalf("a repeated Accounting-Start opened a second session: %s then %s",
			first, second)
	}

	var n int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*) FROM sessions WHERE card_id=$1`, f.card).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d session rows, want 1", n)
	}
}

func TestApplyUsageMovesTheBalance(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "8a2f0002", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	// A 5 GiB session — the case that is counted wrong today.
	raw := domain.SessionCounters{
		InputOctets:    1 << 30,
		InputGigawords: 1, // one full 4 GiB wrap
		SessionSeconds: 600,
	}
	delta := domain.Delta{InputBytes: raw.InputBytes(), Seconds: 600}

	after, err := f.pg.ApplyUsage(ctx, aaa.Usage{
		SessionID: sid, RouterID: f.routerA, OperatorID: f.operator,
		Delta: delta, Raw: raw, At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	// The returned balance is what the accounting path judges the card on, so
	// it has to be the state after this update, not before it.
	if want := int64(5) << 30; after.DataUsed != want {
		t.Errorf("returned balance says data_used = %d, want %d",
			after.DataUsed, want)
	}
	if after.DataEntitled == nil || *after.DataEntitled != int64(5)<<30 {
		t.Errorf("returned balance lost the entitlement: %v", after.DataEntitled)
	}

	var used, timeUsed int64
	if err := f.pool.QueryRow(ctx,
		`SELECT data_used, time_used FROM card_balances WHERE card_id=$1`,
		f.card).Scan(&used, &timeUsed); err != nil {
		t.Fatal(err)
	}

	if want := int64(5) << 30; used != want {
		t.Errorf("data_used = %d, want %d. Reading only the octets field "+
			"would give %d and the customer gets 4 GiB free.",
			used, want, int64(raw.InputOctets))
	}
	if timeUsed != 600 {
		t.Errorf("time_used = %d, want 600", timeUsed)
	}

	// One packet writes no usage_events row. It used to write one per packet,
	// which is fifteen times what migration 0004 sized the table for. The usage
	// is in the accumulator instead, and the test below proves it comes out.
	rows, _, _ := recorded(t, f, sid)
	if rows != 0 {
		t.Errorf("%d usage rows after one packet, want 0 — usage accumulates "+
			"on the session row until the window is up", rows)
	}

	in, _, secs, since := pendingOn(t, f, sid)
	if in != delta.InputBytes || secs != 600 {
		t.Errorf("accumulator holds %d bytes and %d seconds, want %d and 600",
			in, secs, delta.InputBytes)
	}
	if since == nil {
		t.Error("pending_since was not set, so nothing will ever flush this window")
	}
}

func TestCloseSessionFreesTheCard(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	if _, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator, allowance(), now); err != nil {
		t.Fatal(err)
	}
	sid, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "8a2f0003", At: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := f.pg.CloseSession(ctx, sid, "User-Request", now); err != nil {
		t.Fatal(err)
	}

	// The customer can connect somewhere else straight away, without
	// waiting for the lease to time out.
	res, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Granted {
		t.Error("the card was not freed when the session ended")
	}
}

// A repeated Accounting-Stop must not fail or double-count.
func TestCloseSessionTwiceIsSafe(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	sid, _ := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "8a2f0004", At: now,
	})

	if err := f.pg.CloseSession(ctx, sid, "User-Request", now); err != nil {
		t.Fatal(err)
	}
	if err := f.pg.CloseSession(ctx, sid, "User-Request", now.Add(time.Minute)); err != nil {
		t.Fatalf("a repeated Accounting-Stop failed: %v", err)
	}
}

// ─── The zombie session ──────────────────────────────────────────────────

// What really happens when a reaped router starts talking again.
//
// This test exists because the comment on LiveSessionFor in customer.go is easy
// to read as a money bug, and it is not. Written down here so nobody "fixes"
// it the way I first tried to.
//
// The reaper ends a session three minutes after the last accounting packet and
// writes 'Lost-Carrier'. If the router was never actually down, its next packet
// arrives on a session row that says ended.
//
// The thing that makes this survivable is that LiveSession does NOT filter on
// ended_at. Accounting still finds the row, still computes a delta against its
// stored counters, and still charges it. Usage is not lost.
//
// What IS wrong is narrower and worth knowing:
//
//   - LiveSessionFor (the Connect tab) filters ended_at IS NULL, so the
//     customer is told "not connected" while browsing.
//   - The reaper deleted the lease on its way out, so the session's fencing
//     token is stale: RenewLease fails and holdCard asks for a disconnect.
//
// The tempting fix is to clear ended_at in OpenSession's ON CONFLICT when the
// cause is 'Lost-Carrier'. Do not do that on its own. It makes the token NULL
// instead of stale, which turns "ask for a disconnect" into "neither renew nor
// disconnect" — the session keeps being charged while holding no lease, so a
// second router can take the same card and one code runs in two places. A real
// fix has to re-acquire the lease, not just reopen the row.
func TestAReapedSessionIsStillChargedWhenTheRouterComesBack(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	if _, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "zombie01", At: now.Add(-10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := f.pg.ReapStaleSessions(ctx, now, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	var ended *time.Time
	if err := f.pool.QueryRow(ctx,
		`SELECT ended_at FROM sessions WHERE acct_session_id = 'zombie01'`).
		Scan(&ended); err != nil {
		t.Fatal(err)
	}
	if ended == nil {
		t.Fatal("the reaper did not close the session; the rest proves nothing")
	}

	// The accounting path still finds it. This is the load-bearing fact: if
	// LiveSession ever grows an `ended_at IS NULL` filter, traffic on a reaped
	// session stops being charged and the customer browses for free.
	sess, ok, err := f.pg.LiveSession(ctx, f.routerA, "zombie01")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("LiveSession stopped returning a reaped session — usage " +
			"arriving on it is now silently uncharged")
	}

	// And it can still be charged.
	if _, err := f.pg.ApplyUsage(ctx, aaa.Usage{
		SessionID: sess.ID, CardID: f.card, RouterID: f.routerA,
		OperatorID: f.operator,
		Delta:      domain.Delta{InputBytes: 1 << 20, Seconds: 60},
		At:         now,
	}); err != nil {
		t.Fatalf("ApplyUsage on a reaped session: %v", err)
	}

	var used int64
	if err := f.pool.QueryRow(ctx,
		`SELECT data_used FROM card_balances WHERE card_id = $1`, f.card).
		Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != 1<<20 {
		t.Errorf("data_used = %d after charging a reaped session, want %d",
			used, 1<<20)
	}
}

// The other half: the Connect tab is the thing that lies.
func TestTheConnectTabHidesAReapedSessionThatIsStillRunning(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	owner := newUser(t, f)
	exec(t, f.pool, `UPDATE cards SET owner_user_id = $2 WHERE id = $1`, f.card, owner)

	if _, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "zombie02", At: now.Add(-10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	// Visible while it is open.
	if _, err := f.pg.Me().LiveSessionFor(ctx, owner); err != nil {
		t.Fatalf("LiveSessionFor on an open session: %v", err)
	}

	if _, err := f.pg.ReapStaleSessions(ctx, now, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	// Gone from the customer's screen, even though accounting would still
	// charge traffic arriving on it. This is the actual defect, and it is a
	// display one.
	if _, err := f.pg.Me().LiveSessionFor(ctx, owner); !errors.Is(err, store.ErrNoSuchRow) {
		t.Errorf("LiveSessionFor returned %v; today a reaped session is hidden "+
			"from the Connect tab and this test is the record of that", err)
	}
}

// ─── Stale sessions ──────────────────────────────────────────────────────

// A router that loses power never sends Accounting-Stop. Without this the
// session stays open forever and the card stays locked.
func TestReapStaleSessions(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now()

	old := now.Add(-10 * time.Minute)

	if _, err := f.pg.AcquireLease(ctx, f.card, f.routerA, f.operator,
		aaa.Allowance{TTL: time.Hour}, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: "8a2f0005", At: old,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := f.pg.ReapStaleSessions(ctx, now, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	var ended *time.Time
	var cause *string
	if err := f.pool.QueryRow(ctx,
		`SELECT ended_at, terminate_cause FROM sessions WHERE acct_session_id='8a2f0005'`).
		Scan(&ended, &cause); err != nil {
		t.Fatal(err)
	}
	if ended == nil {
		t.Error("a session that stopped reporting was not closed")
	}

	// And the card is usable again. The lease had an hour left on it, so
	// only the reaper can have freed it.
	res, err := f.pg.AcquireLease(ctx, f.card, f.routerB, f.operator, allowance(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Granted {
		t.Error("the card is still locked after its session was reaped")
	}
}

// ─── The usage accumulator ───────────────────────────────────────────────
//
// Migration 0004 sized usage_events for one row per session every fifteen
// minutes and wrote, above the table, that the Go service would keep the
// numbers in memory to achieve it. Nothing did: a row went in on every
// accounting packet, and internal/aaa asks routers for one a minute.
//
// What follows is the behaviour migration 0018 introduced. Two things are
// being protected at once, and they pull in opposite directions:
//
//	fewer rows      the table has to stop growing fifteen times too fast
//	no lost bytes   every byte charged to a customer is a byte an operator
//	                invoices us for, so usage that never reaches usage_events
//	                is money we pay twice and cannot explain
//
// So most of these tests are about the second one.

// pendingOn reads the accumulator straight from the row, on a connection the
// code under test is not holding.
//
// That is the point of the test as much as the values are: if these numbers
// were kept in memory, as 0004 proposed, there would be nothing here to read
// and a restart would drop them.
func pendingOn(t *testing.T, f *fixture, sessionID uuid.UUID) (in, out, secs int64, since *time.Time) {
	t.Helper()
	const q = `
		SELECT pending_in_bytes, pending_out_bytes, pending_seconds, pending_since
		FROM sessions WHERE id = $1`
	if err := f.pool.QueryRow(context.Background(), q, sessionID).
		Scan(&in, &out, &secs, &since); err != nil {
		t.Fatalf("read accumulator: %v", err)
	}
	return in, out, secs, since
}

// recorded is what reached usage_events for a session: how many rows, and the
// totals carried on them.
func recorded(t *testing.T, f *fixture, sessionID uuid.UUID) (rows int, bytes, secs int64) {
	t.Helper()
	const q = `
		SELECT count(*),
		       COALESCE(sum(delta_in_bytes + delta_out_bytes), 0),
		       COALESCE(sum(delta_seconds), 0)
		FROM usage_events WHERE session_id = $1`
	if err := f.pool.QueryRow(context.Background(), q, sessionID).
		Scan(&rows, &bytes, &secs); err != nil {
		t.Fatalf("read usage rows: %v", err)
	}
	return rows, bytes, secs
}

func dataUsed(t *testing.T, f *fixture) (bytes, secs int64) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(),
		`SELECT data_used, time_used FROM card_balances WHERE card_id = $1`,
		f.card).Scan(&bytes, &secs); err != nil {
		t.Fatalf("read balance: %v", err)
	}
	return bytes, secs
}

// stream sends one accounting packet a minute, the way a router does.
//
// RADIUS counters are cumulative for the life of a session, so each packet
// carries the running total and the delta is the increment. bytesEach is kept
// small enough that the 32-bit octets field never wraps, because the gigaword
// pairing is tested elsewhere and is not what these tests are about.
func stream(t *testing.T, f *fixture, sessionID uuid.UUID, start time.Time,
	packets int, bytesEach, secsEach int64) (lastAt time.Time) {
	t.Helper()
	ctx := context.Background()

	var totalBytes, totalSecs int64
	for i := 0; i < packets; i++ {
		totalBytes += bytesEach
		totalSecs += secsEach
		lastAt = start.Add(time.Duration(i) * time.Minute)

		_, err := f.pg.ApplyUsage(ctx, aaa.Usage{
			SessionID:  sessionID,
			CardID:     f.card,
			RouterID:   f.routerA,
			OperatorID: f.operator,
			Delta:      domain.Delta{InputBytes: bytesEach, Seconds: secsEach},
			Raw: domain.SessionCounters{
				InputOctets:    uint32(totalBytes),
				SessionSeconds: totalSecs,
			},
			At: lastAt,
		})
		if err != nil {
			t.Fatalf("packet %d of %d: %v", i+1, packets, err)
		}
	}
	return lastAt
}

// openAt is a session started at a chosen moment, so a test can place one
// either side of a date boundary.
func openAt(t *testing.T, f *fixture, acct string, at time.Time) uuid.UUID {
	t.Helper()
	id, err := f.pg.OpenSession(context.Background(), aaa.SessionOpen{
		CardID: f.card, RouterID: f.routerA, OperatorID: f.operator,
		AcctSessionID: acct, At: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// quietHour is a past moment far from any Asia/Aden midnight.
//
// flushDue closes a window when the Aden day changes, on purpose — a window
// may not span two billing days. Every test below asserts an exact number of
// usage rows, so a stream built from time.Now() gets one extra the moment it
// straddles midnight in Aden.
//
// That is 21:00 UTC, so TestAnHourOfPacketsIsNotAnHourOfRows passed on every
// CI run except the ones in that hour, and read as flakiness rather than as a
// boundary being crossed. Anchoring to midday leaves twelve hours of clearance
// on each side of a stream that is twenty minutes long.
//
// TestAWindowIsClosedAtTheAdenDayBoundary pins its own fixed date for exactly
// the same reason, in the other direction: it wants the boundary.
func quietHour() time.Time {
	aden := billing.MustLocation()
	now := time.Now().In(aden)
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, aden)
	if !noon.Before(now) {
		// Before midday in Aden, so today's noon has not happened. These
		// streams must be in the past.
		noon = noon.AddDate(0, 0, -1)
	}
	return noon
}

// The headline: twenty packets used to be twenty rows.
func TestAnHourOfPacketsIsNotAnHourOfRows(t *testing.T) {
	f := seed(t)
	start := quietHour()
	sid := openAt(t, f, "8a2f0010", start)

	const perMinute = 1_000_000 // 1 MB a minute, nowhere near a wrap
	stream(t, f, sid, start, 20, perMinute, 60)

	rows, _, _ := recorded(t, f, sid)

	// Twenty packets cross the fifteen-minute mark once, so exactly one row.
	// Before 0018 this was twenty — which at 50,000 customers is the 72 million
	// rows a day migration 0004 warned about in writing.
	if rows != 1 {
		t.Errorf("%d usage rows from 20 packets, want 1", rows)
	}
}

// The invariant the nightly reconciliation depends on. If this is ever false,
// netlink_balance_reconciliation_drift is non-zero and somebody is woken up.
func TestWhatWasChargedIsEitherRecordedOrStillWaiting(t *testing.T) {
	f := seed(t)
	start := quietHour()
	sid := openAt(t, f, "8a2f0011", start)

	const perMinute = 1_000_000
	stream(t, f, sid, start, 20, perMinute, 60)

	usedBytes, usedSecs := dataUsed(t, f)
	_, recBytes, recSecs := recorded(t, f, sid)
	in, out, pendSecs, _ := pendingOn(t, f, sid)

	// data_used moves on every packet; usage_events lags by whatever is in the
	// accumulator. The two must add up to it exactly, because that sum is what
	// reconcile.sql section 2 compares and what an operator is paid from.
	if got := recBytes + in + out; got != usedBytes {
		t.Errorf("recorded %d + waiting %d = %d bytes, but the customer was "+
			"charged %d. The difference is usage nobody will ever be paid for.",
			recBytes, in+out, got, usedBytes)
	}
	if got := recSecs + pendSecs; got != usedSecs {
		t.Errorf("recorded %d + waiting %d = %d seconds, charged %d",
			recSecs, pendSecs, got, usedSecs)
	}
	if want := int64(20) * perMinute; usedBytes != want {
		t.Errorf("data_used = %d, want %d — the balance must still move on "+
			"every packet, or a customer who runs out is not cut off",
			usedBytes, want)
	}
}

// Statements bucket usage by Asia/Aden day, so which timestamp the flushed row
// carries decides which day — and at a month end, which invoice.
func TestTheFlushedRowIsStampedWhenTheWindowOpened(t *testing.T) {
	f := seed(t)
	start := quietHour()
	sid := openAt(t, f, "8a2f0012", start)

	const perMinute = 1_000_000
	stream(t, f, sid, start, 16, perMinute, 60)

	var at time.Time
	if err := f.pool.QueryRow(context.Background(),
		`SELECT time FROM usage_events WHERE session_id = $1`, sid).
		Scan(&at); err != nil {
		t.Fatalf("expected one flushed row: %v", err)
	}

	// The window opened on the first packet. Stamping it at the flush instead
	// would move fifteen minutes of traffic forward, and a window that opened
	// before midnight into the next day.
	if !at.Equal(start) {
		t.Errorf("row stamped %s, want the window start %s",
			at.UTC().Format(time.RFC3339), start.UTC().Format(time.RFC3339))
	}
}

// The expensive case: a window left to span midnight on the first of a month
// puts its whole content into the wrong invoice.
func TestAWindowIsClosedAtTheAdenDayBoundary(t *testing.T) {
	f := seed(t)
	aden := billing.MustLocation()

	// Five minutes before the end of October, Aden time. Two packets, seven
	// minutes apart — far short of fifteen, so only the date can flush this.
	start := time.Date(2026, 10, 31, 23, 55, 0, 0, aden)
	sid := openAt(t, f, "8a2f0013", start)

	const perMinute = 1_000_000
	stream(t, f, sid, start, 1, perMinute, 60)

	if rows, _, _ := recorded(t, f, sid); rows != 0 {
		t.Fatalf("%d rows after one packet, want 0", rows)
	}

	// 00:02 on 1 November: a different day, a different month, a different
	// statement.
	stream(t, f, sid, start.Add(7*time.Minute), 1, perMinute, 60)

	var at time.Time
	if err := f.pool.QueryRow(context.Background(),
		`SELECT time FROM usage_events WHERE session_id = $1`, sid).
		Scan(&at); err != nil {
		t.Fatalf("the window was not closed at the date boundary: %v", err)
	}

	y, m, d := at.In(aden).Date()
	if y != 2026 || m != time.October || d != 31 {
		t.Errorf("the flushed row falls on %04d-%02d-%02d in Aden, want "+
			"2026-10-31. October's traffic has been billed to November.",
			y, m, d)
	}
}

// Most sessions do not last a multiple of fifteen minutes, so most end with
// usage still waiting. On a short session that is all of it.
func TestClosingASessionWritesTheUsageStillWaiting(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	start := quietHour()
	sid := openAt(t, f, "8a2f0014", start)

	const perMinute = 1_000_000
	last := stream(t, f, sid, start, 5, perMinute, 60)

	if rows, _, _ := recorded(t, f, sid); rows != 0 {
		t.Fatalf("%d rows before the Stop, want 0", rows)
	}

	if err := f.pg.CloseSession(ctx, sid, "User-Request", last); err != nil {
		t.Fatal(err)
	}

	rows, bytes, secs := recorded(t, f, sid)
	if rows != 1 {
		t.Fatalf("%d usage rows after the Stop, want 1. A five-minute session "+
			"would otherwise be served, charged, and never billed.", rows)
	}
	if want := int64(5) * perMinute; bytes != want {
		t.Errorf("the flushed row carries %d bytes, want %d", bytes, want)
	}
	if secs != 300 {
		t.Errorf("the flushed row carries %d seconds, want 300", secs)
	}

	in, out, pendSecs, since := pendingOn(t, f, sid)
	if in != 0 || out != 0 || pendSecs != 0 || since != nil {
		t.Errorf("the accumulator was not cleared: %d/%d/%d since=%v. "+
			"Left behind, it is counted again at the next flush and an "+
			"operator is paid twice.", in, out, pendSecs, since)
	}
}

// A router retransmits when our answer is lost. Paying an operator twice for
// the same bytes is the failure to avoid.
func TestARepeatedStopDoesNotWriteTheUsageTwice(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	start := quietHour()
	sid := openAt(t, f, "8a2f0015", start)

	const perMinute = 1_000_000
	last := stream(t, f, sid, start, 5, perMinute, 60)

	for i := 0; i < 3; i++ {
		if err := f.pg.CloseSession(ctx, sid, "User-Request", last); err != nil {
			t.Fatalf("Stop %d: %v", i+1, err)
		}
	}

	rows, bytes, _ := recorded(t, f, sid)
	if rows != 1 {
		t.Errorf("%d usage rows after three Stop packets, want 1", rows)
	}
	if want := int64(5) * perMinute; bytes != want {
		t.Errorf("%d bytes recorded, want %d", bytes, want)
	}
}

// The worst case to lose: a router that loses power sends no Stop at all, so
// the only thing that closes the session is the reaper.
func TestAReapedSessionKeepsTheUsageItHadWaiting(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	// Anchored like the others, and `now` derived from it rather than from the
	// clock, so the twenty-minute span cannot straddle midnight in Aden and
	// flush a row before the reaper has run. The gap is what the test needs:
	// the last packet lands at start+4, so at `now` the session is sixteen
	// minutes stale against a three-minute threshold.
	start := quietHour()
	now := start.Add(20 * time.Minute)

	sid := openAt(t, f, "8a2f0016", start)

	// Five minutes of traffic, then the power goes. last_seen_at stays at the
	// final packet, which is what makes the session stale.
	const perMinute = 1_000_000
	stream(t, f, sid, start, 5, perMinute, 60)

	if rows, _, _ := recorded(t, f, sid); rows != 0 {
		t.Fatalf("%d rows before the reap, want 0", rows)
	}

	if _, err := f.pg.ReapStaleSessions(ctx, now, 3*time.Minute); err != nil {
		t.Fatal(err)
	}

	rows, bytes, secs := recorded(t, f, sid)
	if rows != 1 {
		t.Fatalf("%d usage rows after the reap, want 1. The usage was charged "+
			"to the customer and would never have been billed to us.", rows)
	}
	if want := int64(5) * perMinute; bytes != want {
		t.Errorf("the flushed row carries %d bytes, want %d", bytes, want)
	}
	if secs != 300 {
		t.Errorf("the flushed row carries %d seconds, want 300", secs)
	}

	// And the reconciliation invariant still holds afterwards.
	usedBytes, _ := dataUsed(t, f)
	in, out, _, _ := pendingOn(t, f, sid)
	if got := bytes + in + out; got != usedBytes {
		t.Errorf("recorded %d + waiting %d = %d, charged %d",
			bytes, in+out, got, usedBytes)
	}
}

// A session with nothing waiting must not produce an empty row. A zero-byte
// usage_events row is a row somebody has to explain.
func TestClosingAnIdleSessionWritesNoUsageRow(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Minute)

	sid := openAt(t, f, "8a2f0017", now)

	if err := f.pg.CloseSession(ctx, sid, "User-Request", now); err != nil {
		t.Fatal(err)
	}

	if rows, _, _ := recorded(t, f, sid); rows != 0 {
		t.Errorf("%d usage rows for a session that used nothing, want 0", rows)
	}
}

// ─── Usage stranded on a closed session ──────────────────────────────────

// strand reproduces what happened in production.
//
// The reaper closes a session that has gone quiet. Packets then arrive anyway
// — ApplyUsage has no `ended_at IS NULL` guard, so they accumulate on the
// closed row. The window never reaches fifteen minutes, the customer moves to
// another router, and no further packet ever comes. CloseSession and the
// reaper both require ended_at IS NULL, so neither will touch it again.
func strand(t *testing.T, f *fixture, acct string, start time.Time,
	packets int, perMinute int64) uuid.UUID {

	t.Helper()
	ctx := context.Background()

	sid := openAt(t, f, acct, start)
	if err := f.pg.CloseSession(ctx, sid, "Lost-Carrier", start); err != nil {
		t.Fatal(err)
	}
	stream(t, f, sid, start.Add(time.Minute), packets, perMinute, 60)

	if rows, _, _ := recorded(t, f, sid); rows != 0 {
		t.Fatalf("%d usage rows before the sweep: nothing is stranded, so this "+
			"test would pass against the bug", rows)
	}
	if in, out, _, since := pendingOn(t, f, sid); in+out == 0 || since == nil {
		t.Fatal("the accumulator is empty, so this test would pass against the bug")
	}
	return sid
}

// 18.4 MB of real traffic sat on a closed session with nothing able to write
// it. The operator had carried it and could never be paid.
func TestUsageStrandedOnAClosedSessionIsStillWritten(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	start := quietHour()

	const perMinute = 1_000_000
	sid := strand(t, f, "8a2f0020", start, 4, perMinute)

	n, tooOld, err := f.pg.FlushStrandedUsage(ctx, start.Add(20*time.Minute), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("swept %d sessions, want 1", n)
	}
	if tooOld != 0 {
		t.Errorf("tooOld = %d, want 0", tooOld)
	}

	rows, bytes, _ := recorded(t, f, sid)
	if rows != 1 {
		t.Fatalf("%d usage rows after the sweep, want 1", rows)
	}
	if want := int64(4) * perMinute; bytes != want {
		t.Errorf("wrote %d bytes, want %d", bytes, want)
	}

	in, out, secs, since := pendingOn(t, f, sid)
	if in != 0 || out != 0 || secs != 0 || since != nil {
		t.Errorf("accumulator not cleared: %d/%d/%d since=%v. Left behind, the "+
			"next sweep writes it again and the operator is paid twice.",
			in, out, secs, since)
	}
}

// The one that costs money if it is wrong. usage_events has no unique
// constraint, so a second row for the same window is simply a second payment.
func TestSweepingTwiceDoesNotPayTwice(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	start := quietHour()

	const perMinute = 1_000_000
	sid := strand(t, f, "8a2f0021", start, 4, perMinute)

	at := start.Add(20 * time.Minute)
	if _, _, err := f.pg.FlushStrandedUsage(ctx, at, time.Hour); err != nil {
		t.Fatal(err)
	}
	n, _, err := f.pg.FlushStrandedUsage(ctx, at, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("the second sweep took %d sessions, want 0", n)
	}

	rows, bytes, _ := recorded(t, f, sid)
	if rows != 1 {
		t.Errorf("%d usage rows after two sweeps, want 1 — the operator is paid "+
			"once per window", rows)
	}
	if want := int64(4) * perMinute; bytes != want {
		t.Errorf("%d bytes after two sweeps, want %d", bytes, want)
	}
}

// An open session is somebody else's job. ApplyUsage flushes it when the
// window fills, and taking it early would cut a window in half and timestamp
// the remainder wrongly.
func TestTheSweepLeavesOpenSessionsAlone(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	start := quietHour()

	sid := openAt(t, f, "8a2f0022", start)
	const perMinute = 1_000_000
	stream(t, f, sid, start, 4, perMinute, 60)

	n, _, err := f.pg.FlushStrandedUsage(ctx, start.Add(20*time.Minute), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("the sweep took %d open sessions, want 0", n)
	}
	if rows, _, _ := recorded(t, f, sid); rows != 0 {
		t.Errorf("%d usage rows for an open session, want 0", rows)
	}
	if in, _, _, since := pendingOn(t, f, sid); in == 0 || since == nil {
		t.Error("the open session's accumulator was cleared without being written")
	}
}

// A window older than maxAge is reported, not written.
//
// flushPending timestamps the row at the window start, so writing an old one
// drops usage into a month whose statement may already be issued and paid, or
// into a usage_events chunk that compression has closed. That is a decision
// for a person.
func TestAnOldStrandedWindowIsCountedAndNotWritten(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	start := quietHour()

	const perMinute = 1_000_000
	sid := strand(t, f, "8a2f0023", start, 4, perMinute)

	// maxAge of one minute, twenty minutes later: the window is well outside.
	n, tooOld, err := f.pg.FlushStrandedUsage(ctx, start.Add(20*time.Minute), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("wrote %d old sessions, want 0", n)
	}
	if tooOld != 1 {
		t.Errorf("tooOld = %d, want 1 — an operator is owed and nobody is told", tooOld)
	}

	if rows, _, _ := recorded(t, f, sid); rows != 0 {
		t.Errorf("%d usage rows, want 0: an old window must not rewrite a settled month", rows)
	}
	if in, _, _, since := pendingOn(t, f, sid); in == 0 || since == nil {
		t.Error("the accumulator was cleared without being written — the debt is now lost")
	}
}
