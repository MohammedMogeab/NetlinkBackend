package provision_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
	"github.com/MohammedMogeab/NetlinkBackend/internal/schema"
)

// pubKey makes a distinct, correctly shaped WireGuard public key.
//
// These tests used "KEY1", "KX" and so on. Migration 0010 added
//
//	CHECK (public_key IS NULL OR length(public_key) = 44)
//
// which rejects them — correctly, because a Curve25519 key is 32 bytes and 44
// characters of base64, and "KEY1" is not a key. Short stand-ins had been
// passing only because nothing checked.
func pubKey(n int) string {
	var b [32]byte
	b[0] = byte(n)
	b[1] = byte(n >> 8)
	return base64.StdEncoding.EncodeToString(b[:])
}

// psk is already-encrypted bytes, because Assign takes ciphertext rather than a
// secret. IPAM never holds the vault key, so it cannot log a usable value even
// by accident. What is in here does not matter: it is stored and never read
// back by this package.
var psk = []byte("ciphertext, not a preshared key")

// These need a real PostgreSQL. Handing out addresses is a race by nature —
// two routers can enrol at the same instant — and a fake database cannot
// prove that only one of them gets 10.77.0.2.
//
//	make db-up
//	TEST_DATABASE_URL='postgres://postgres:devonly@localhost:5432/netlink?sslmode=disable' \
//	    go test ./internal/provision/

var (
	migrateOnce sync.Once
	migrateErr  error
)

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping IPAM tests")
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

	const q = `TRUNCATE wg_peers, wg_address_quarantine, routers, sites, operators CASCADE`
	if _, err := pool.Exec(ctx, q); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return pool
}

// newIPAM builds an allocator over 10.77.0.0/24 with the server on .1,
// which is the real layout.
func newIPAM(t *testing.T) (*provision.IPAM, *pgxpool.Pool) {
	t.Helper()
	db := testDB(t)

	a, err := provision.NewIPAM(db,
		netip.MustParsePrefix("10.77.0.0/24"),
		netip.MustParseAddr("10.77.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	return a, db
}

func newRouter(t *testing.T, db *pgxpool.Pool, name string) uuid.UUID {
	t.Helper()
	ctx := context.Background()

	var op, site uuid.UUID
	err := db.QueryRow(ctx, `SELECT id FROM operators LIMIT 1`).Scan(&op)
	if err != nil {
		op = must(uuid.NewV7())
		site = must(uuid.NewV7())
		mustExec(t, db, `INSERT INTO operators (id, legal_name, status)
		                 VALUES ($1, 'Test', 'active')`, op)
		mustExec(t, db, `INSERT INTO sites (id, operator_id, name, city)
		                 VALUES ($1, $2, 'Site', 'Taiz')`, site, op)
	} else {
		if err := db.QueryRow(ctx, `SELECT id FROM sites LIMIT 1`).Scan(&site); err != nil {
			t.Fatal(err)
		}
	}

	// The identifier carries the router's own id, because nas_identifier is
	// unique across the whole table and these tests share a database with
	// the store tests. Plain names like "R1" collided.
	id := must(uuid.NewV7())
	nas := fmt.Sprintf("prov-%s-%s", id.String()[:8], name)

	mustExec(t, db, `INSERT INTO routers
	                 (id, site_id, operator_id, name, nas_identifier, status)
	                 VALUES ($1, $2, $3, $4, $5, 'enrolling')`,
		id, site, op, name, nas)
	return id
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func mustExec(t *testing.T, db *pgxpool.Pool, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(context.Background(), q, args...); err != nil {
		t.Fatalf("%v\n%s", err, q)
	}
}

// ─── Allocation ──────────────────────────────────────────────────────────

// Addresses are handed out lowest first, so they stay readable. Somebody
// reading a packet capture at 2 a.m. should be able to tell which router a
// packet came from without opening a database.
func TestAddressesAreHandedOutInOrder(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	want := []string{"10.77.0.2", "10.77.0.3", "10.77.0.4"}

	for i, w := range want {
		r := newRouter(t, db, fmt.Sprintf("R%d", i))
		got, err := a.Assign(ctx, r, pubKey(i), psk)
		if err != nil {
			t.Fatal(err)
		}
		if got.String() != w {
			t.Errorf("router %d got %s, want %s", i, got, w)
		}
	}
}

// 10.77.0.1 is our own AAA server. Handing it to a router would break every
// router at once.
func TestServerAddressIsNeverHandedOut(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		r := newRouter(t, db, fmt.Sprintf("R%d", i))
		got, err := a.Assign(ctx, r, pubKey(i), psk)
		if err != nil {
			t.Fatal(err)
		}
		if got.String() == "10.77.0.1" {
			t.Fatal("the AAA server's own address was given to a router")
		}
	}
}

// A retry after a dropped connection must not consume a second address.
func TestAssignTwiceKeepsTheSameAddress(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	r := newRouter(t, db, "R1")

	first, err := a.Assign(ctx, r, pubKey(0), psk)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.Assign(ctx, r, pubKey(0), psk)
	if err != nil {
		t.Fatal(err)
	}

	if first != second {
		t.Errorf("a retry moved the router from %s to %s", first, second)
	}

	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM wg_peers`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d peer rows after a retry, want 1", n)
	}
}

// Two routers enrolling at the same instant must not get the same address.
// This is the whole reason a person must never pick these by hand.
func TestNoTwoRoutersGetTheSameAddress(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	const routers = 30

	ids := make([]uuid.UUID, routers)
	for i := range ids {
		ids[i] = newRouter(t, db, fmt.Sprintf("RACE%d", i))
	}

	var (
		start = make(chan struct{})
		wg    sync.WaitGroup
		mu    sync.Mutex
		got   = map[string]int{}
		errs  []error
	)

	for i, id := range ids {
		wg.Add(1)
		go func(i int, id uuid.UUID) {
			defer wg.Done()
			<-start

			addr, err := a.Assign(ctx, id, pubKey(i), psk)

			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			got[addr.String()]++
		}(i, id)
	}

	close(start)
	wg.Wait()

	for _, err := range errs {
		t.Errorf("Assign: %v", err)
	}
	for addr, n := range got {
		if n > 1 {
			t.Errorf("%s was given to %d routers at once", addr, n)
		}
	}
	if len(got) != routers {
		t.Errorf("%d distinct addresses for %d routers", len(got), routers)
	}
}

// ─── Release and quarantine ──────────────────────────────────────────────

// The architecture report §7 already warns that 10.77.0.5 had been used by
// an older peer. Handing an address straight back means two devices answer
// to it for as long as anyone still has the old peer configured, and the
// failures look like a network fault rather than a configuration one.
func TestReleasedAddressIsNotReusedImmediately(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	r1 := newRouter(t, db, "R1")
	first, err := a.Assign(ctx, r1, pubKey(1), psk)
	if err != nil {
		t.Fatal(err)
	}

	if err := a.Release(ctx, r1); err != nil {
		t.Fatal(err)
	}

	r2 := newRouter(t, db, "R2")
	second, err := a.Assign(ctx, r2, pubKey(2), psk)
	if err != nil {
		t.Fatal(err)
	}

	if second == first {
		t.Errorf("%s was handed straight back to another router. "+
			"A stale peer still holding it would answer to the same "+
			"address, and the failure looks like a network fault.", first)
	}
}

func TestQuarantineExpires(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	a.Quarantine = 0 // already reusable

	r1 := newRouter(t, db, "R1")
	first, err := a.Assign(ctx, r1, pubKey(1), psk)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Release(ctx, r1); err != nil {
		t.Fatal(err)
	}

	r2 := newRouter(t, db, "R2")
	second, err := a.Assign(ctx, r2, pubKey(2), psk)
	if err != nil {
		t.Fatal(err)
	}

	if second != first {
		t.Errorf("after the quarantine passed, got %s, want %s reused",
			second, first)
	}
}

func TestReleaseTwiceIsSafe(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	r := newRouter(t, db, "R1")
	if _, err := a.Assign(ctx, r, pubKey(0), psk); err != nil {
		t.Fatal(err)
	}

	if err := a.Release(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(ctx, r); err != nil {
		t.Errorf("releasing twice failed: %v", err)
	}
}

// ─── Lookup and stats ────────────────────────────────────────────────────

func TestAddressOf(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	r := newRouter(t, db, "R1")

	if _, err := a.AddressOf(ctx, r); !errors.Is(err, provision.ErrNotAllocated) {
		t.Errorf("err = %v, want ErrNotAllocated", err)
	}

	assigned, err := a.Assign(ctx, r, pubKey(0), psk)
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.AddressOf(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if got != assigned {
		t.Errorf("AddressOf = %s, want %s", got, assigned)
	}
}

func TestStats(t *testing.T) {
	a, db := newIPAM(t)
	ctx := context.Background()

	s, err := a.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// A /24 has .1 through .254 usable; .1 is ours.
	if s.Total != 253 {
		t.Errorf("Total = %d, want 253", s.Total)
	}

	r := newRouter(t, db, "R1")
	if _, err := a.Assign(ctx, r, pubKey(0), psk); err != nil {
		t.Fatal(err)
	}

	s, err = a.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.InUse != 1 || s.Free != 252 {
		t.Errorf("InUse = %d, Free = %d, want 1 and 252", s.InUse, s.Free)
	}
}

// ─── Configuration ───────────────────────────────────────────────────────

func TestBadPoolIsRefused(t *testing.T) {
	db := testDB(t)

	cases := map[string]struct {
		pool netip.Prefix
		self netip.Addr
	}{
		"too small": {
			netip.MustParsePrefix("10.77.0.0/31"),
			netip.MustParseAddr("10.77.0.1"),
		},
		"server outside the pool": {
			netip.MustParsePrefix("10.77.0.0/24"),
			netip.MustParseAddr("192.168.1.1"),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := provision.NewIPAM(db, tc.pool, tc.self); err == nil {
				t.Error("accepted a bad pool")
			}
		})
	}
}

// A pool that runs out must say so plainly rather than handing out an
// address that is already in use.
func TestPoolFull(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	// /29 gives .1 to .6 usable; .1 is ours, so four routers fit.
	a, err := provision.NewIPAM(db,
		netip.MustParsePrefix("10.99.0.0/29"),
		netip.MustParseAddr("10.99.0.1"))
	if err != nil {
		t.Fatal(err)
	}

	// .2 .3 .4 .5 .6 fit; .1 is ours and .7 is the broadcast address.
	const fits = 5

	for i := 0; i < fits; i++ {
		r := newRouter(t, db, fmt.Sprintf("FULL%d", i))
		if _, err := a.Assign(ctx, r, pubKey(i), psk); err != nil {
			t.Fatalf("router %d should have fitted: %v", i, err)
		}
	}

	r := newRouter(t, db, "OVERFLOW")
	_, err = a.Assign(ctx, r, pubKey(200), psk)

	if !errors.Is(err, provision.ErrPoolFull) {
		t.Errorf("err = %v, want ErrPoolFull. Handing out an address that "+
			"is already in use would be far worse than refusing.", err)
	}
}

var _ = time.Second

// A second enrolment must hand the router a preshared key the server will
// actually use.
//
// Enrol mints a fresh preshared key every time it runs and passes it to
// Assign. Assign keeps the address a router already has — correct, and the
// reason it is safe to retry after a dropped connection — but it used to
// return at that point without storing the new key.
//
// So re-enrolling produced a script containing a key the database had never
// seen. The RADIUS secret on the very next line of Enrol gets this right, and
// says why in a comment:
//
//	"A second Enrol for the same router mints a new secret and must store
//	 it, or the config handed out would not match what the server will
//	 accept."
//
// Exactly that, for the other half of the pair. The failure is a WireGuard
// handshake that never completes, on a router whose config looks perfect.
func TestASecondEnrolmentStoresTheNewPresharedKey(t *testing.T) {
	ipam, db := newIPAM(t)
	ctx := context.Background()
	router := newRouter(t, db, "re-enrol")

	first := must(ipam.Assign(ctx, router, "", []byte("sealed-key-one")))

	// Same router, a new key, as Enrol would on a second run.
	second := must(ipam.Assign(ctx, router, "", []byte("sealed-key-two")))

	if first != second {
		t.Fatalf("address changed on re-enrolment: %s then %s.\n"+
			"A router keeping its address is the point of this path.", first, second)
	}

	var stored []byte
	if err := db.QueryRow(ctx,
		`SELECT preshared_key_encrypted FROM wg_peers WHERE router_id = $1`,
		router).Scan(&stored); err != nil {
		t.Fatal(err)
	}

	if string(stored) != "sealed-key-two" {
		t.Fatalf("stored preshared key is %q, want the second one.\n\n"+
			"The router was handed a config containing the NEW key while the\n"+
			"server kept the OLD one. wg-netlink.conf is rendered from this\n"+
			"column, so the tunnel can never come up — and the config on the\n"+
			"router looks completely correct while it fails.", stored)
	}
}
