// Package schema applies the migration files to a database, once each.
//
// It exists because there were three copies of this loop — in
// internal/store, internal/audit and internal/provision — and they ran
// against the SAME database, one after another, in whatever order `go test
// ./...` happened to pick. Each one created the schema and none of them
// recorded that it had.
//
// That was survivable while every migration could be replayed. It stopped
// being survivable at 0019, which adds 'operator' to users_role_valid: 0011
// drops that constraint and adds it back without 'operator', so replaying 0011
// against a database that now holds an operator user fails with
//
//	check constraint "users_role_valid" is violated by some row
//
// Fixing one copy and leaving two was worse than fixing none, because the
// remaining two create the schema before the fixed one runs — which is exactly
// how this surfaced: the store tests refused to start, naming a problem caused
// by the audit and provisioning tests.
//
// So: one implementation, a ledger, and the same table name the deploy uses.
// A test harness that applies the schema differently from the deploy is a
// harness that can pass on a schema nobody will ever run.
package schema

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Conn is the part of a pgx pool or connection this needs.
//
// The signatures are pgx's exactly, so *pgxpool.Pool, *pgx.Conn and pgx.Tx all
// satisfy it without an adapter. An earlier version declared Exec as returning
// `any` to avoid importing pgconn — which compiles on its own and is satisfied
// by nothing, because Go interfaces match signatures exactly.
type Conn interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ErrNeedsRebuild is a database holding a schema that predates the ledger.
//
// There is no way to work out which files already ran, and replaying them is
// what this package exists to avoid. The caller should say so and stop.
var ErrNeedsRebuild = errors.New(
	"this database has a schema but no migration ledger, so there is no record " +
		"of which files ran and replaying them is not safe")

// Apply runs every migration in dir that has not run yet, oldest first.
//
// Returns how many it applied. Safe to call from several test packages against
// one database: the first creates the ledger and the schema, the rest find
// everything recorded and do nothing.
//
// Checksums are recorded but not enforced. The deploy refuses a file that
// changed after it was applied; locally, editing a migration you are still
// writing is ordinary.
func Apply(ctx context.Context, db Conn, dir string) (int, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return 0, err
	}
	sort.Strings(files)

	// The same table app.yml creates, with the same name, for the same reason.
	if _, err := db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			filename   text        PRIMARY KEY,
			checksum   text        NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return 0, fmt.Errorf("ledger: %w", err)
	}

	var recorded int
	if err := db.QueryRow(ctx,
		`SELECT count(*)::int FROM schema_migrations`).Scan(&recorded); err != nil {
		return 0, fmt.Errorf("read ledger: %w", err)
	}

	if recorded == 0 {
		var hasSchema bool
		if err := db.QueryRow(ctx,
			`SELECT to_regclass('public.users') IS NOT NULL`).Scan(&hasSchema); err != nil {
			return 0, err
		}
		if hasSchema {
			return 0, ErrNeedsRebuild
		}
	}

	applied := 0
	for _, f := range files {
		name := filepath.Base(f)

		var done bool
		if err := db.QueryRow(ctx,
			`SELECT true FROM schema_migrations WHERE filename = $1`, name).
			Scan(&done); err == nil && done {
			continue
		}

		b, err := os.ReadFile(f)
		if err != nil {
			return applied, err
		}
		if _, err := db.Exec(ctx, string(b)); err != nil {
			return applied, fmt.Errorf("%s: %w", name, err)
		}

		sum := sha256.Sum256(b)
		if _, err := db.Exec(ctx, `
			INSERT INTO schema_migrations (filename, checksum) VALUES ($1, $2)
			ON CONFLICT (filename) DO NOTHING`,
			name, hex.EncodeToString(sum[:])); err != nil {
			return applied, fmt.Errorf("record %s: %w", name, err)
		}
		applied++
	}
	return applied, nil
}

// Rebuild is the sentence to print when Apply returns ErrNeedsRebuild.
//
// Here rather than at three call sites, because it is the same instruction
// every time and the database in question always holds nothing but test rows.
const Rebuild = "\n\n    make db-down && make db-up\n\nIt holds nothing but test rows."
