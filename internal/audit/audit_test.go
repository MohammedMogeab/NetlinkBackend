package audit_test

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
)

// These need a real PostgreSQL, because the hash is computed by PostgreSQL. That
// is the whole design: hashing in Go would hash what we sent, and jsonb stores
// something slightly different, so verification would fail on every row for
// reasons unrelated to tampering.
//
//	TEST_DATABASE_URL='postgres://...' go test ./internal/audit/

// testDB gives each test its own audit_log, in its own schema.
//
// ─── Why a schema and not a TRUNCATE ─────────────────────────────────────
//
// Verify walks the WHOLE table: a hash chain has no meaning over a subset, so
// there is no way to scope it to one test's rows. This used to TRUNCATE instead,
// which worked only while nothing else in the codebase wrote to audit_log.
//
// The moment internal/provision started recording enrolments, `go test ./...`
// began failing here — Go runs package tests in parallel, against one database,
// so provision's rows arrived in the middle of this package's chain and Verify
// correctly reported a break in a chain this test thought it owned.
//
// The tempting fix was to run the two packages separately. That hides the
// coupling instead of removing it, and the next package to write an audit row
// finds it again. A private table cannot be interfered with at all.
//
// LIKE public.audit_log INCLUDING ALL copies the real definition rather than
// restating it, so this cannot drift away from the migration. A hand-written
// copy of the DDL here would be a second source of truth for the shape of the
// table the whole design depends on.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}

	ctx := context.Background()

	// Migrations first, on a plain connection: the schema below is copied from
	// the table they create.
	setup, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer setup.Close()

	if err := migrate(ctx, setup); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Named from the test, so a schema left behind by a crash says which test
	// left it rather than being an anonymous uuid nobody dares drop.
	schema := "audit_" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, strings.ToLower(t.Name()))

	if _, err := setup.Exec(ctx, `DROP SCHEMA IF EXISTS `+schema+` CASCADE`); err != nil {
		t.Fatalf("drop schema: %v", err)
	}
	if _, err := setup.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	if _, err := setup.Exec(ctx,
		`CREATE TABLE `+schema+`.audit_log (LIKE public.audit_log INCLUDING ALL)`); err != nil {
		t.Fatalf("copy audit_log: %v", err)
	}

	// search_path puts this test's table first. public stays on the path so
	// anything else the code touches still resolves.
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect with search_path: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()

		// A fresh connection to clean up: the pool is closed, and the schema
		// cannot be dropped from inside it.
		drop, err := pgxpool.New(context.Background(), url)
		if err != nil {
			return
		}
		defer drop.Close()
		_, _ = drop.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
	})

	return pool
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	files, err := filepath.Glob(filepath.Join("..", "..", "migrations", "*.sql"))
	if err != nil {
		return err
	}
	sort.Strings(files)

	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if _, err := pool.Exec(ctx, string(b)); err != nil {
			s := err.Error()
			if !strings.Contains(s, "already exists") && !strings.Contains(s, "duplicate key") {
				return err
			}
		}
	}
	return nil
}

func entry(action string) audit.Entry {
	actor := uuid.New()
	target := uuid.New()
	return audit.Entry{
		ActorID:    &actor,
		ActorType:  audit.ActorStaff,
		Action:     action,
		TargetType: "router",
		TargetID:   &target,
		After:      map[string]any{"name": "Counter", "nas": "nl-sanaa-01"},
		Reason:     "first enrolment",
	}
}

func TestAnEntryIsWrittenWithAHash(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	if err := audit.Log(ctx, db, entry(audit.RouterEnrolled)); err != nil {
		t.Fatal(err)
	}

	var action string
	var hash []byte
	var prev []byte
	err := db.QueryRow(ctx,
		`SELECT action, hash, prev_hash FROM audit_log`).Scan(&action, &hash, &prev)
	if err != nil {
		t.Fatal(err)
	}

	if action != audit.RouterEnrolled {
		t.Errorf("action %q", action)
	}
	if len(hash) != 32 {
		t.Errorf("hash is %d bytes, want 32 (sha256)", len(hash))
	}
	if prev != nil {
		t.Errorf("the first row has a predecessor: %x", prev)
	}
}

// Each row must carry the hash of the one before it. Without that the rows are
// just a list, and a list can be edited freely.
func TestTheChainLinksRowToRow(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	for _, a := range []string{audit.OperatorCreated, audit.SiteCreated, audit.RouterEnrolled} {
		if err := audit.Log(ctx, db, entry(a)); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := db.Query(ctx,
		`SELECT hash, prev_hash FROM audit_log ORDER BY at, id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var hashes, prevs [][]byte
	for rows.Next() {
		var h, p []byte
		if err := rows.Scan(&h, &p); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
		prevs = append(prevs, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	if len(hashes) != 3 {
		t.Fatalf("%d rows, want 3", len(hashes))
	}
	for i := 1; i < len(hashes); i++ {
		if string(prevs[i]) != string(hashes[i-1]) {
			t.Errorf("row %d does not point at row %d", i, i-1)
		}
	}
}

func TestAnIntactChainVerifies(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		if err := audit.Log(ctx, db, entry(audit.RouterEnrolled)); err != nil {
			t.Fatal(err)
		}
	}

	got, err := audit.Verify(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("an untouched chain reported a break: %+v", got)
	}
}

// The point of the whole design. Somebody with SQL access changes one row to
// hide a mistake, and the check must notice.
func TestEditingARowIsDetected(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	for i := 0; i < 4; i++ {
		if err := audit.Log(ctx, db, entry(audit.RouterEnrolled)); err != nil {
			t.Fatal(err)
		}
	}

	// Quietly reassign the third router to a different operator — exactly the
	// change that would move somebody's money.
	var third uuid.UUID
	if err := db.QueryRow(ctx,
		`SELECT id FROM audit_log ORDER BY at, id OFFSET 2 LIMIT 1`).Scan(&third); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx,
		`UPDATE audit_log SET after = jsonb_set(after, '{nas}', '"nl-somewhere-else"')
		 WHERE id = $1`, third); err != nil {
		t.Fatal(err)
	}

	got, err := audit.Verify(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("a row was edited and the chain still verified")
	}
	if got.ID != third {
		t.Errorf("reported row %v, want the edited one %v", got.ID, third)
	}
	if got.Position != 3 {
		t.Errorf("position %d, want 3", got.Position)
	}
}

// Deleting a row is the other way to hide something.
func TestDeletingARowIsDetected(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	for i := 0; i < 4; i++ {
		if err := audit.Log(ctx, db, entry(audit.OrderSettled)); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := db.Exec(ctx,
		`DELETE FROM audit_log WHERE id = (
		     SELECT id FROM audit_log ORDER BY at, id OFFSET 1 LIMIT 1)`); err != nil {
		t.Fatal(err)
	}

	got, err := audit.Verify(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("a row was deleted and the chain still verified")
	}
	if !strings.Contains(got.Reason, "prev_hash") {
		t.Errorf("reason %q does not say the link is broken", got.Reason)
	}
}

// Back-dating a row must break the chain too, because the timestamp is what a
// dispute turns on: not whether something happened, but when.
func TestChangingATimestampIsDetected(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if err := audit.Log(ctx, db, entry(audit.RouterWentLive)); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := db.Exec(ctx,
		`UPDATE audit_log SET at = at - interval '3 days'
		 WHERE id = (SELECT id FROM audit_log ORDER BY at, id OFFSET 2 LIMIT 1)`); err != nil {
		t.Fatal(err)
	}

	got, err := audit.Verify(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("a timestamp was moved and the chain still verified")
	}
}

// An empty log is intact, not broken. A new server must not report tampering.
func TestAnEmptyLogIsFine(t *testing.T) {
	db := testDB(t)

	got, err := audit.Verify(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("an empty log reported a break: %+v", got)
	}
}

// A system job has no actor id, which is exactly why actor_type is required and
// separate. Without it, nobody reading the row can tell a job from a person.
func TestASystemEntryNeedsNoActorButStillNeedsAType(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	err := audit.Log(ctx, db, audit.Entry{
		ActorType: audit.ActorSystem,
		Action:    audit.ConfigSynced,
	})
	if err != nil {
		t.Fatalf("a system entry was refused: %v", err)
	}

	// And without a type it must be refused rather than guessed.
	if err := audit.Log(ctx, db, audit.Entry{Action: audit.ConfigSynced}); err == nil {
		t.Error("an entry with no actor type was accepted")
	}

	if err := audit.Log(ctx, db, audit.Entry{ActorType: audit.ActorSystem}); err == nil {
		t.Error("an entry with no action was accepted")
	}
}
