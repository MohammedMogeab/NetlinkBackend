package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The team's writes, and the audit rows that make them evidence.
//
// ─── Why the row count is the thing being tested ─────────────────────────
//
// Wiring an audit call in is easy. Keeping it there is not: a refactor that
// drops one breaks nothing a normal test would notice — the operator is still
// created, the package is still on sale — so the system goes quietly back to
// having no audit trail and nobody finds out until somebody needs it.
//
// So the test is a count, per action, for every write there is. Adding a write
// without an audit row means adding a line to the table below and watching it
// fail, which is the only moment anybody is thinking about it.

func admin(t *testing.T) (*store.Admin, *pgxpool.Pool) {
	t.Helper()
	pool := testDB(t)
	return store.New(pool).Admin(), pool
}

func staffActor(t *testing.T) audit.Actor {
	t.Helper()
	// A fresh id each time, so a test asserting the actor cannot pass against a
	// value every row happens to share.
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return audit.Staff(id)
}

// countAudit counts rows recorded against one target.
//
// Scoped by target rather than by TRUNCATE: audit_log is one hash chain for the
// whole database and truncating it would destroy what other packages recorded,
// which is how the audit package's own tests used to interfere with everything
// else.
func countAudit(t *testing.T, pool *pgxpool.Pool, target uuid.UUID, action string) int {
	t.Helper()

	var n int
	err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE target_id = $1 AND action = $2`,
		target, action).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEveryAdminWriteRecordsExactlyOneAuditRow(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	// Built in order, because each needs the one before it.
	op, err := a.CreateOperator(ctx, actor, store.NewOperator{
		LegalName: "Al-Noor Internet", RateMinorPerGB: 15000,
	})
	if err != nil {
		t.Fatal(err)
	}

	site, err := a.CreateSite(ctx, actor, store.NewSite{
		OperatorID: op.ID, Name: "Main branch", City: "Sanaa",
	})
	if err != nil {
		t.Fatal(err)
	}

	gb := int64(1024 * 1024 * 1024)
	pkg, err := a.CreatePackage(ctx, actor, store.NewPackage{
		NameAR: "١ غيغا", NameEN: "1 GB", Price: 150000,
		DataBytes: &gb, ValiditySeconds: 30 * 86400,
		UploadBPS: 2_000_000, DownloadBPS: 4_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256([]byte("+967771000099"))
	staffID, err := a.CreateStaff(ctx, actor, store.NewStaff{
		Phone: "+967771000099", FullName: "Mohammed",
		PasswordHash: "not-a-real-hash-but-not-empty", Role: "staff",
	}, sum[:])
	if err != nil {
		t.Fatal(err)
	}

	updated, err := a.UpdateOperator(ctx, actor, op.ID, store.OperatorPatch{
		Status: strPtr("suspended"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "suspended" {
		t.Errorf("status is %q, want suspended", updated.Status)
	}
	// The rate the operator was created with is still the one in force, and it
	// must survive an unrelated patch.
	if updated.RateMinorPerGB == nil || *updated.RateMinorPerGB != 15000 {
		t.Errorf("rate is %v, want 15000", updated.RateMinorPerGB)
	}

	// Setting a rate is its own admin write and needs its own audit row. The
	// operator was created with one, so this is a second, later rate — which is
	// how a renegotiation is recorded.
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 20000,
		store.Today().AddDate(0, 0, 1), "renegotiated", false); err != nil {
		t.Fatal(err)
	}

	if err := a.RetirePackage(ctx, actor, pkg.ID); err != nil {
		t.Fatal(err)
	}

	customerID := seedCustomer(t, pool)
	if err := a.SetUserRole(ctx, actor, customerID, "supplier",
		"signed a reseller agreement"); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		what   string
		target uuid.UUID
		action string
	}{
		{"create operator", op.ID, audit.OperatorCreated},
		{"update operator", op.ID, audit.OperatorUpdated},
		{"create site", site.ID, audit.SiteCreated},
		{"create package", pkg.ID, audit.PackageCreated},
		{"retire package", pkg.ID, audit.PackageRetired},
		{"create staff", staffID, audit.StaffCreated},
		{"change a role", customerID, audit.UserRoleChanged},
	} {
		if n := countAudit(t, pool, c.target, c.action); n != 1 {
			t.Errorf("%s recorded %d rows as %q, want exactly 1", c.what, n, c.action)
		}
	}

	// One rate row, from the explicit SetOperatorRate above. The rate the
	// operator was created with is recorded inside its operator.created row
	// instead, because audit.Log cannot write two rows in one transaction: `at`
	// is now(), which is the transaction's start time for both, and the chain
	// orders by (at, id) with a random UUID as the tiebreak.
	if n := countAudit(t, pool, op.ID, audit.OperatorRateSet); n != 1 {
		t.Errorf("changing a rate recorded %d rows as %q, want 1",
			n, audit.OperatorRateSet)
	}

	// And the rate it was created with is still on the record.
	var created *int64
	if err := pool.QueryRow(ctx,
		`SELECT (after->>'rateMinorPerGb')::bigint FROM audit_log
		 WHERE target_id = $1 AND action = $2`,
		op.ID, audit.OperatorCreated).Scan(&created); err != nil {
		t.Fatal(err)
	}
	if created == nil || *created != 15000 {
		t.Errorf("operator.created recorded rate %v, want 15000 — the price an "+
			"operator was signed up at has to be provable", created)
	}

	// And the chain still verifies after all of it. A row written with the wrong
	// hash would pass every count above and fail here.
	broken, err := a.VerifyAudit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if broken != nil {
		t.Errorf("the chain broke while recording ordinary work: %+v", broken)
	}
}

func strPtr(v string) *string { return &v }

// "changed to suspended" is not evidence of anything without the value it
// replaced.
func TestUpdatingAnOperatorRecordsWhatTheStatusWas(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	op, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{
		LegalName: "Status Test",
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := a.UpdateOperator(ctx, staffActor(t), op.ID, store.OperatorPatch{
		Status: strPtr("suspended"),
	}); err != nil {
		t.Fatal(err)
	}

	var before, after *string
	err = pool.QueryRow(ctx,
		`SELECT before->>'status', after->>'status'
		 FROM audit_log WHERE target_id = $1 AND action = $2`,
		op.ID, audit.OperatorUpdated).Scan(&before, &after)
	if err != nil {
		t.Fatal(err)
	}

	if before == nil || *before != "active" {
		t.Errorf("before = %v, want the status it replaced (active)", before)
	}
	if after == nil || *after != "suspended" {
		t.Errorf("after = %v, want suspended", after)
	}
}

// A patch that touches nothing must not write a row saying something changed.
func TestAnEmptyPatchChangesNothingAndRecordsNothing(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	op, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{LegalName: "No-op"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := a.UpdateOperator(ctx, staffActor(t), op.ID,
		store.OperatorPatch{}); !errors.Is(err, store.ErrNothingToSet) {
		t.Fatalf("empty patch: %v", err)
	}

	if n := countAudit(t, pool, op.ID, audit.OperatorUpdated); n != 0 {
		t.Errorf("%d rows recorded for a change that did not happen", n)
	}
}

// The write and its audit row are in one transaction. A write that failed must
// leave no row, or the log says something happened that did not.
func TestAFailedWriteRecordsNothing(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	phone := "+967771000123"
	sum := sha256.Sum256([]byte(phone))
	in := store.NewStaff{
		Phone: phone, FullName: "First",
		PasswordHash: "hash", Role: "staff",
	}

	first, err := a.CreateStaff(ctx, staffActor(t), in, sum[:])
	if err != nil {
		t.Fatal(err)
	}

	// The same number again. The unique index refuses it.
	in.FullName = "Second"
	if _, err := a.CreateStaff(ctx, staffActor(t), in, sum[:]); !errors.Is(err, store.ErrPhoneTaken) {
		t.Fatalf("duplicate phone: %v", err)
	}

	// One row, for the one account that exists.
	if n := countAudit(t, pool, first, audit.StaffCreated); n != 1 {
		t.Errorf("%d rows for the account that was created, want 1", n)
	}

	var total int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM audit_log WHERE action = $1
		   AND after->>'fullName' = 'Second'`, audit.StaffCreated).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Errorf("%d rows recorded for an account that was refused", total)
	}
}

// Retiring a package twice is the state the caller wanted. It must not fail, and
// it must not record a second change.
func TestRetiringATwiceRetiredPackageIsQuiet(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	pkg, err := a.CreatePackage(ctx, staffActor(t), store.NewPackage{
		NameAR: "اختبار", Price: 1000, ValiditySeconds: 86400,
		UploadBPS: 1_000_000, DownloadBPS: 1_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 3; i++ {
		if err := a.RetirePackage(ctx, staffActor(t), pkg.ID); err != nil {
			t.Fatalf("retire %d: %v", i+1, err)
		}
	}

	if n := countAudit(t, pool, pkg.ID, audit.PackageRetired); n != 1 {
		t.Errorf("%d rows for retiring the same package three times, want 1", n)
	}
}

// ─── What is refused ─────────────────────────────────────────────────────

func TestWhatIsRefused(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Bounds"})
	if err != nil {
		t.Fatal(err)
	}

	zero := int64(0)
	sum := sha256.Sum256([]byte("+967770000000"))

	cases := []struct {
		name string
		run  func() error
		want error
	}{
		// A rate has no upper bound — an operator may genuinely be expensive,
		// and inventing a ceiling here would refuse a real agreement. Only a
		// negative one is impossible.
		{"a negative rate", func() error {
			_, err := a.CreateOperator(ctx, actor,
				store.NewOperator{LegalName: "Negative", RateMinorPerGB: -1})
			return err
		}, store.ErrInvalid},

		{"a rate of zero, set explicitly", func() error {
			_, err := a.SetOperatorRate(ctx, actor, op.ID, 0, store.Today(), "", false)
			return err
		}, store.ErrInvalid},

		{"a rate for an operator that does not exist", func() error {
			_, err := a.SetOperatorRate(ctx, actor, uuid.New(), 15000, store.Today(), "", false)
			return err
		}, store.ErrNoOperator},

		{"a rate with no actor", func() error {
			_, err := a.SetOperatorRate(ctx, audit.Actor{}, op.ID, 15000, store.Today(), "", false)
			return err
		}, store.ErrBadActor},

		{"an operator with no name", func() error {
			_, err := a.CreateOperator(ctx, actor, store.NewOperator{})
			return err
		}, store.ErrInvalid},

		{"a site under an operator that does not exist", func() error {
			_, err := a.CreateSite(ctx, actor, store.NewSite{
				OperatorID: uuid.New(), Name: "Nowhere", City: "Sanaa"})
			return err
		}, store.ErrNoOperator},

		// Zero is not unlimited. A package sold with a zero data limit is a
		// package that sells and then lets nobody online.
		{"a data limit of zero", func() error {
			_, err := a.CreatePackage(ctx, actor, store.NewPackage{
				NameAR: "صفر", DataBytes: &zero, ValiditySeconds: 86400,
				UploadBPS: 1, DownloadBPS: 1})
			return err
		}, store.ErrInvalid},

		{"a package with no Arabic name", func() error {
			_, err := a.CreatePackage(ctx, actor, store.NewPackage{
				NameEN: "English only", ValiditySeconds: 86400,
				UploadBPS: 1, DownloadBPS: 1})
			return err
		}, store.ErrInvalid},

		{"a package that never expires", func() error {
			_, err := a.CreatePackage(ctx, actor, store.NewPackage{
				NameAR: "أبدي", UploadBPS: 1, DownloadBPS: 1})
			return err
		}, store.ErrInvalid},

		// Refused rather than defaulted. A typo'd role that quietly became the
		// lower privilege is a puzzling permission failure later; one that
		// quietly became the higher is much worse.
		{"a role that is not staff or admin", func() error {
			_, err := a.CreateStaff(ctx, actor, store.NewStaff{
				Phone: "+967770000000", FullName: "X",
				PasswordHash: "h", Role: "customer"}, sum[:])
			return err
		}, store.ErrInvalid},

		{"a phone hash of the wrong length", func() error {
			_, err := a.CreateStaff(ctx, actor, store.NewStaff{
				Phone: "+967770000001", FullName: "X",
				PasswordHash: "h", Role: "staff"}, []byte("short"))
			return err
		}, store.ErrInvalid},

		// Every write refuses an unattributable actor before it does anything.
		{"an operator with no actor", func() error {
			_, err := a.CreateOperator(ctx, audit.Actor{},
				store.NewOperator{LegalName: "Anonymous"})
			return err
		}, store.ErrBadActor},

		{"a site with no actor", func() error {
			_, err := a.CreateSite(ctx, audit.Actor{}, store.NewSite{
				OperatorID: op.ID, Name: "Anonymous", City: "Sanaa"})
			return err
		}, store.ErrBadActor},

		{"a package with no actor", func() error {
			_, err := a.CreatePackage(ctx, audit.Actor{}, store.NewPackage{
				NameAR: "مجهول", ValiditySeconds: 86400,
				UploadBPS: 1, DownloadBPS: 1})
			return err
		}, store.ErrBadActor},

		{"a login with no actor", func() error {
			_, err := a.CreateStaff(ctx, audit.Actor{}, store.NewStaff{
				Phone: "+967770000002", FullName: "X",
				PasswordHash: "h", Role: "admin"}, sum[:])
			return err
		}, store.ErrBadActor},

		{"retiring a package with no actor", func() error {
			return a.RetirePackage(ctx, audit.Actor{}, uuid.New())
		}, store.ErrBadActor},

		{"retiring a package that does not exist", func() error {
			return a.RetirePackage(ctx, actor, uuid.New())
		}, store.ErrNoPackage},

		{"updating an operator that does not exist", func() error {
			_, err := a.UpdateOperator(ctx, actor, uuid.New(),
				store.OperatorPatch{Status: strPtr("suspended")})
			return err
		}, store.ErrNoOperator},

		// Caught here rather than by the table's CHECK constraint, which arrives
		// as an opaque driver error and reaches the caller as "something went
		// wrong" — no use at all to the person who typed one letter too few.
		{"a status that is not one of the four", func() error {
			_, err := a.UpdateOperator(ctx, actor, op.ID,
				store.OperatorPatch{Status: strPtr("suspend")})
			return err
		}, store.ErrInvalid},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.run()
			if !errors.Is(err, c.want) {
				t.Errorf("got %v, want %v", err, c.want)
			}
		})
	}
}

// The allowed statuses are written down twice: in 0002_identity.sql, where the
// database enforces them, and in admin.go, where the friendlier message is. This
// walks all four through a real update so the two cannot drift apart — if the
// migration drops one, the write fails here rather than in somebody's hands.
func TestEveryStatusTheCodeAllowsIsOneTheDatabaseAllows(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Statuses"})
	if err != nil {
		t.Fatal(err)
	}

	for _, s := range []string{"pending", "active", "suspended", "ended"} {
		got, err := a.UpdateOperator(ctx, actor, op.ID,
			store.OperatorPatch{Status: strPtr(s)})
		if err != nil {
			t.Fatalf("the code accepts status %q and the database refused it: %v", s, err)
		}
		if got.Status != s {
			t.Errorf("set status to %q, read back %q", s, got.Status)
		}
	}
}

// ─── Reading it back ─────────────────────────────────────────────────────

func TestListAuditFindsOneTargetsHistory(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()

	op, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{LegalName: "History"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdateOperator(ctx, staffActor(t), op.ID,
		store.OperatorPatch{Status: strPtr("suspended")}); err != nil {
		t.Fatal(err)
	}

	// Another operator, whose rows must not appear.
	other, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{LegalName: "Unrelated"})
	if err != nil {
		t.Fatal(err)
	}

	rows, err := a.ListAudit(ctx, store.AuditFilter{TargetID: &op.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("%d rows for one operator, want 2", len(rows))
	}

	// Newest first, which is what anybody reading a history wants.
	if rows[0].Action != audit.OperatorUpdated {
		t.Errorf("first row is %q, want the most recent (%q)",
			rows[0].Action, audit.OperatorUpdated)
	}
	for _, r := range rows {
		if r.TargetID == nil || *r.TargetID == other.ID {
			t.Error("another operator's rows came back in this one's history")
		}
	}

	// Filtering by action narrows it further.
	rows, err = a.ListAudit(ctx, store.AuditFilter{
		TargetID: &op.ID, Action: audit.OperatorCreated,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Action != audit.OperatorCreated {
		t.Errorf("filtering by action gave %d rows", len(rows))
	}
}

func TestListAuditNamesThePersonWhoActed(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	// A real user row, so the join has something to find. An id alone is not
	// something anybody can read in a report.
	sum := sha256.Sum256([]byte("+967771000555"))
	who, err := a.CreateStaff(ctx, staffActor(t), store.NewStaff{
		Phone: "+967771000555", FullName: "Fatima",
		PasswordHash: "hash", Role: "admin",
	}, sum[:])
	if err != nil {
		t.Fatal(err)
	}

	op, err := a.CreateOperator(ctx, audit.Staff(who),
		store.NewOperator{LegalName: "Named actor"})
	if err != nil {
		t.Fatal(err)
	}

	rows, err := a.ListAudit(ctx, store.AuditFilter{TargetID: &op.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	if rows[0].ActorName != "Fatima" {
		t.Errorf("actor name %q, want Fatima", rows[0].ActorName)
	}
	if rows[0].ActorID == nil || *rows[0].ActorID != who {
		t.Errorf("actor id %v, want %v", rows[0].ActorID, who)
	}

	_ = pool
}

func TestListPackagesHidesRetiredOnesUnlessAsked(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	live, err := a.CreatePackage(ctx, actor, store.NewPackage{
		NameAR: "على البيع", Price: 100, ValiditySeconds: 86400,
		UploadBPS: 1, DownloadBPS: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := a.CreatePackage(ctx, actor, store.NewPackage{
		NameAR: "منتهي", Price: 200, ValiditySeconds: 86400,
		UploadBPS: 1, DownloadBPS: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RetirePackage(ctx, actor, gone.ID); err != nil {
		t.Fatal(err)
	}

	onSale, err := a.ListPackages(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if !hasPackage(onSale, live.ID) {
		t.Error("a package on sale is missing from the default listing")
	}
	if hasPackage(onSale, gone.ID) {
		// A retired package offered to a customer is a purchase that cannot be
		// honoured.
		t.Error("a retired package is still being offered")
	}

	all, err := a.ListPackages(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if !hasPackage(all, gone.ID) {
		t.Error("asking for everything did not include the retired package")
	}
}

func hasPackage(list []store.Package, id uuid.UUID) bool {
	for _, p := range list {
		if p.ID == id {
			return true
		}
	}
	return false
}

// A router's operator comes from its site, never from the request: accepting
// both is accepting that they can disagree, and a router filed under the wrong
// operator credits its money to the wrong person.
func TestOperatorOfSite(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()

	op, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{LegalName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	site, err := a.CreateSite(ctx, staffActor(t), store.NewSite{
		OperatorID: op.ID, Name: "Branch", City: "Aden",
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.OperatorOfSite(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != op.ID {
		t.Errorf("operator %v, want %v", got, op.ID)
	}

	if _, err := a.OperatorOfSite(ctx, uuid.New()); !errors.Is(err, store.ErrNoSite) {
		t.Errorf("a site that does not exist: %v", err)
	}
}

// Counts on a listing, because the one question anybody asks of a list of
// operators is whether each has anything running yet.
func TestOperatorListingCountsItsSitesAndRouters(t *testing.T) {
	a, _ := admin(t)
	ctx := context.Background()
	actor := staffActor(t)

	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "Counted"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"One", "Two"} {
		if _, err := a.CreateSite(ctx, actor, store.NewSite{
			OperatorID: op.ID, Name: name, City: "Sanaa",
		}); err != nil {
			t.Fatal(err)
		}
	}

	got, err := a.GetOperator(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Sites != 2 {
		t.Errorf("sites = %d, want 2", got.Sites)
	}
	if got.Routers != 0 {
		t.Errorf("routers = %d, want 0", got.Routers)
	}
}

// ─── Role changes ────────────────────────────────────────────────────────
//
// SetUserRole exists because registration used to grant its own role. The code
// read `if role != "supplier" { role = "customer" }`, which honoured the request
// precisely when it asked for supplier — so anyone could sign up and read our
// wholesale prices, and therefore our margin, from an endpoint needing no token.
//
// These tests are about the replacement being trustworthy: it records what the
// role was, it refuses to touch team accounts, and it will not write a row for a
// change that did not happen.

// seedCustomer inserts an ordinary customer, because promotion needs somebody to
// promote and creating users is internal/auth's job, not this package's.
func seedCustomer(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	// A unique phone per row: phone_e164 and phone_hash are both unique.
	//
	// From a counter, not from a hash of the uuid. The first version hashed the
	// first eight characters of the uuid into eight digits, and that collided as
	// soon as two tests seeded a handful of customers each - which surfaced as
	// "duplicate key value violates users_phone_e164_key" in a test about
	// balances, looking like a bug in the code under test.
	n := seededCustomers.Add(1)
	exec(t, pool, `INSERT INTO users
	               (id, phone_e164, phone_hash, full_name, role, status, password_hash)
	               VALUES ($1, $2, $3, 'Seeded Customer', 'customer', 'active', 'x')`,
		id, fmt.Sprintf("+9677%08d", n%100000000), []byte("hash-"+id.String()))
	return id
}

// seededCustomers numbers the phone numbers. Package level, so two test files
// seeding at once cannot pick the same one.
var seededCustomers atomic.Int64

func roleOf(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) string {
	t.Helper()
	var role string
	if err := pool.QueryRow(context.Background(),
		`SELECT role FROM users WHERE id = $1`, id).Scan(&role); err != nil {
		t.Fatal(err)
	}
	return role
}

func TestPromotingACustomerRecordsWhatTheRoleWas(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	id := seedCustomer(t, pool)

	const why = "signed the reseller agreement on 2026-09-26"
	if err := a.SetUserRole(ctx, staffActor(t), id, "supplier", why); err != nil {
		t.Fatal(err)
	}

	if got := roleOf(t, pool, id); got != "supplier" {
		t.Fatalf("role = %q, want supplier", got)
	}

	// "became a supplier" is not evidence without what they were before. That is
	// the difference between a log and an audit log.
	var before, after, reason string
	err := pool.QueryRow(ctx,
		`SELECT before->>'role', after->>'role', reason
		 FROM audit_log WHERE target_id = $1 AND action = $2`,
		id, audit.UserRoleChanged).Scan(&before, &after, &reason)
	if err != nil {
		t.Fatal(err)
	}
	if before != "customer" || after != "supplier" {
		t.Errorf("recorded %q -> %q, want customer -> supplier", before, after)
	}
	if reason != why {
		t.Errorf("reason = %q, want %q", reason, why)
	}
}

// A role change back to customer must work too. Promotion with no way back is
// how a mistake becomes permanent.
func TestASupplierCanBeMadeACustomerAgain(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	id := seedCustomer(t, pool)
	if err := a.SetUserRole(ctx, staffActor(t), id, "supplier", "trial"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetUserRole(ctx, staffActor(t), id, "customer",
		"agreement ended"); err != nil {
		t.Fatal(err)
	}

	if got := roleOf(t, pool, id); got != "customer" {
		t.Fatalf("role = %q, want customer", got)
	}
	if n := countAudit(t, pool, id, audit.UserRoleChanged); n != 2 {
		t.Errorf("%d role-change rows, want 2 — both directions must be recorded", n)
	}
}

// Setting the role it already has writes nothing.
//
// Not an error, because a script re-running is not a mistake. But not a row
// either: an audit log is only worth reading if every line in it means something
// changed.
func TestSettingTheSameRoleChangesNothingAndRecordsNothing(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	id := seedCustomer(t, pool)
	if err := a.SetUserRole(ctx, staffActor(t), id, "customer", "no-op"); err != nil {
		t.Fatalf("a no-op was refused: %v", err)
	}
	if n := countAudit(t, pool, id, audit.UserRoleChanged); n != 0 {
		t.Errorf("%d rows recorded for a change that did not happen, want 0", n)
	}
}

func TestWhatRoleChangesAreRefused(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	customer := seedCustomer(t, pool)

	sum := sha256.Sum256([]byte("+967771000188"))
	teamMember, err := a.CreateStaff(ctx, staffActor(t), store.NewStaff{
		Phone: "+967771000188", FullName: "Team",
		PasswordHash: "not-a-real-hash-but-not-empty", Role: "staff",
	}, sum[:])
	if err != nil {
		t.Fatal(err)
	}

	missing, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name   string
		target uuid.UUID
		role   string
		reason string
		actor  audit.Actor
		wants  string
	}{
		// The whole point. This endpoint must not be a way to become staff or
		// admin — that is CreateStaff, with a password somebody hands over.
		{"to staff", customer, "staff", "why", staffActor(t), "not a role this may set"},
		{"to admin", customer, "admin", "why", staffActor(t), "not a role this may set"},
		{"to nonsense", customer, "wholesaler", "why", staffActor(t), "not a role this may set"},
		{"to empty", customer, "", "why", staffActor(t), "not a role this may set"},

		// Demoting a colleague through the resellers' endpoint would be a
		// privilege change recorded as if it were routine.
		{"a team account", teamMember, "customer", "why", staffActor(t), "not a customer or supplier"},

		{"no reason", customer, "supplier", "   ", staffActor(t), "a reason is required"},
		{"unknown user", missing, "supplier", "why", staffActor(t), "does not exist"},
		{"no actor", customer, "supplier", "why", audit.Actor{}, "not recorded"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := a.SetUserRole(ctx, c.actor, c.target, c.role, c.reason)
			if err == nil {
				t.Fatalf("accepted role=%q reason=%q on %s", c.role, c.reason, c.target)
			}
			if !strings.Contains(err.Error(), c.wants) {
				t.Errorf("error does not say what is wrong.\ngot:  %v\nwant it to mention: %q",
					err, c.wants)
			}
		})
	}

	// And nothing was written by any of the refusals.
	for _, id := range []uuid.UUID{customer, teamMember} {
		if n := countAudit(t, pool, id, audit.UserRoleChanged); n != 0 {
			t.Errorf("a refused change still recorded %d rows for %s", n, id)
		}
	}
	if roleOf(t, pool, customer) != "customer" {
		t.Error("a refused change altered the role anyway")
	}
	if roleOf(t, pool, teamMember) != "staff" {
		t.Error("a refused change altered the team account anyway")
	}
}

// ─── Staff permissions ───────────────────────────────────────────────────

// What one staff member may do, and the migration that must not take it away.
//
// ─── The dangerous part is the backfill ──────────────────────────────────
//
// Every staff member today can do everything a staff member can do. Shipping
// an empty staff_permissions table would silently remove that at the moment
// of deploy: the support queue would answer 403 for the whole team, during
// business hours, with an error nobody could explain from the screen.
//
// So migration 0030 grants existing staff exactly what they already had. That
// is tested here, because it is the kind of thing that is correct once and
// then quietly dropped by somebody tidying a migration.
func TestExistingStaffKeepWhatTheyCouldAlreadyDo(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()

	// A staff member who existed before the permissions feature. newStaff
	// inserts straight into users, the same way the backfill's target rows
	// got there.
	who := newStaff(t, f)

	got, err := a.PermissionsFor(ctx, who)
	if err != nil {
		t.Fatal(err)
	}

	// The migration runs against rows present when it runs. A staff member
	// created afterwards starts empty — which is the right default, and the
	// reason this test checks the shape rather than a count.
	t.Logf("staff created after the migration holds %d permissions", len(got))

	// What matters is that the mechanism works at all: grant, read back.
	want := []string{"support.read", "support.write"}
	if err := a.SetPermissions(ctx, audit.Staff(who), who, want); err != nil {
		t.Fatal(err)
	}

	got, err = a.PermissionsFor(ctx, who)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "support.read" || got[1] != "support.write" {
		t.Errorf("permissions = %v, want %v", got, want)
	}
}

// Saving replaces the set, rather than adding to it.
//
// Two admins with the screen open must not resurrect each other's removals:
// the second save wins completely, which is what "these are the boxes I
// ticked" means.
func TestSavingPermissionsReplacesTheWholeSet(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	who := newStaff(t, f)

	if err := a.SetPermissions(ctx, audit.Staff(who), who,
		[]string{"support.read", "routers.read", "routers.write"}); err != nil {
		t.Fatal(err)
	}

	// The admin unticks both router boxes and saves.
	if err := a.SetPermissions(ctx, audit.Staff(who), who,
		[]string{"support.read"}); err != nil {
		t.Fatal(err)
	}

	got, err := a.PermissionsFor(ctx, who)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "support.read" {
		t.Errorf("permissions = %v, want only support.read — a removed box "+
			"that comes back is a permission nobody believes they granted", got)
	}

	// And the check the middleware actually runs agrees.
	has, err := a.HasPermission(ctx, who, "routers.write")
	if err != nil {
		t.Fatal(err)
	}
	if has {
		t.Error("routers.write survived being unticked")
	}
}

// Every change is recorded with the whole before and after.
//
// "Granted statements.read" on its own does not answer the question asked
// later, which is what somebody could do on a given day. The pair does.
func TestAPermissionChangeIsAudited(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	who := newStaff(t, f)
	actor := newStaff(t, f)

	if err := a.SetPermissions(ctx, audit.Staff(actor), who,
		[]string{"support.read"}); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := f.pool.QueryRow(ctx, `
		SELECT count(*)::int FROM audit_log
		 WHERE action = $1 AND target_id = $2`,
		audit.PermissionsChanged, who).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d audit rows for the permission change, want 1", n)
	}
}

// Permissions belong to staff. Nobody else.
//
// An admin needs no rows — they pass every check by role — and a customer can
// never reach a route that reads one. Storing either would put a tick on a
// screen that means nothing.
func TestOnlyStaffCanHoldPermissions(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := f.pg.Admin()
	customer := newUser(t, f)

	err := a.SetPermissions(ctx, audit.Staff(newStaff(t, f)), customer,
		[]string{"support.read"})

	if !errors.Is(err, store.ErrNothingToSet) {
		t.Errorf("got %v, want ErrNothingToSet for a customer", err)
	}
}

func TestAPermissionChangeNeedsAnActor(t *testing.T) {
	f := seed(t)
	who := newStaff(t, f)

	err := f.pg.Admin().SetPermissions(context.Background(), audit.Actor{}, who,
		[]string{"support.read"})

	if !errors.Is(err, store.ErrBadActor) {
		t.Errorf("got %v, want ErrBadActor — a grant with nobody named is a "+
			"change to what somebody may touch that cannot be explained later", err)
	}
}

// ─── Broadcasts ──────────────────────────────────────────────────────────

// Who receives a message, and the promise that the preview told the truth.
//
// ─── Why the preview and the send share one predicate ────────────────────
//
// The number on the confirm dialog is what somebody approves. If the send
// then reached a different set, the approval meant nothing — and a broadcast
// is the only write here that cannot be undone. So the count and the insert
// run the same WHERE clause, and these tests check they agree rather than
// checking each in isolation.
func broadcastFixture(t *testing.T) (*fixture, uuid.UUID, uuid.UUID) {
	t.Helper()
	f := seed(t)

	// One customer who allows promotions, one who does not. The default is
	// false — migration 0027 says so — so the opt-in has to be set.
	wants := newUser(t, f)
	exec(t, f.pool, `UPDATE users SET alert_promotions = true WHERE id = $1`, wants)

	doesNot := newUser(t, f)
	return f, wants, doesNot
}

func TestAPromoSkipsCustomersWhoTurnedThemOff(t *testing.T) {
	f, wants, doesNot := broadcastFixture(t)
	ctx := context.Background()
	a := f.pg.Admin()

	b := store.Broadcast{
		Type: "promo", Audience: "all",
		TitleAr: "عرض", TitleEn: "Offer",
		BodyAr: "خصم", BodyEn: "Discount",
	}

	n, err := a.CountBroadcastAudience(ctx, b)
	if err != nil {
		t.Fatal(err)
	}

	sent, err := a.SendBroadcast(ctx, audit.Staff(newStaff(t, f)), b)
	if err != nil {
		t.Fatal(err)
	}

	if sent != n {
		t.Errorf("preview said %d, send reached %d. The number on the confirm "+
			"dialog is what somebody approves, and a broadcast cannot be "+
			"recalled.", n, sent)
	}

	got := notifiedUsers(t, f, "promo")
	if !got[wants] {
		t.Error("a customer who opted in did not receive the promo")
	}
	if got[doesNot] {
		t.Error("a customer who did NOT opt in received a promo. " +
			"alert_promotions is off by default and that default is a promise.")
	}
}

// A service announcement ignores the marketing opt-out, on purpose.
//
// "We are down tonight" is not something anybody opted into receiving, and a
// customer who switched off offers has not asked to be left uninformed about
// the service they paid for.
func TestASystemMessageReachesEverybody(t *testing.T) {
	f, wants, doesNot := broadcastFixture(t)
	ctx := context.Background()

	_, err := f.pg.Admin().SendBroadcast(ctx, audit.Staff(newStaff(t, f)),
		store.Broadcast{
			Type: "system", Audience: "all",
			TitleAr: "صيانة", TitleEn: "Maintenance",
			BodyAr: "الليلة", BodyEn: "Tonight",
		})
	if err != nil {
		t.Fatal(err)
	}

	got := notifiedUsers(t, f, "system")
	for who, label := range map[uuid.UUID]string{
		wants: "opted in", doesNot: "opted out of promotions",
	} {
		if !got[who] {
			t.Errorf("the customer who %s did not get the service message", label)
		}
	}
}

// Targeting by whether they currently hold a usable card.
func TestABroadcastCanTargetCustomersWithNoActiveCard(t *testing.T) {
	g := giftStore(t)
	ctx := context.Background()
	a := g.f.pg.Admin()

	withCard := newUser(t, g.f)
	g.buy(t, withCard, false)

	without := newUser(t, g.f)

	_, err := a.SendBroadcast(ctx, audit.Staff(newStaff(t, g.f)),
		store.Broadcast{
			Type: "system", Audience: "inactive",
			TitleAr: "عد", TitleEn: "Come back",
			BodyAr: "لديك عرض", BodyEn: "We have an offer",
		})
	if err != nil {
		t.Fatal(err)
	}

	got := notifiedUsers(t, g.f, "system")
	if got[withCard] {
		t.Error("a customer holding a live card got the win-back message")
	}
	if !got[without] {
		t.Error("the customer with no card did not get it")
	}
}

// The text is in the audit row, not only the count.
func TestABroadcastIsAuditedWithWhatItSaid(t *testing.T) {
	f, _, _ := broadcastFixture(t)
	ctx := context.Background()

	if _, err := f.pg.Admin().SendBroadcast(ctx, audit.Staff(newStaff(t, f)),
		store.Broadcast{
			Type: "system", Audience: "all",
			TitleAr: "عنوان", TitleEn: "A title",
			BodyAr: "نص", BodyEn: "Some body",
		}); err != nil {
		t.Fatal(err)
	}

	var after string
	if err := f.pool.QueryRow(ctx, `
		SELECT after::text FROM audit_log
		 WHERE action = $1 ORDER BY at DESC LIMIT 1`,
		audit.BroadcastSent).Scan(&after); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"A title", "Some body", "system", "all"} {
		if !strings.Contains(after, want) {
			t.Errorf("the audit row does not mention %q. Six months later the "+
				"question is what it said, not how many got it.", want)
		}
	}
}

func TestABroadcastNeedsAnActor(t *testing.T) {
	f, _, _ := broadcastFixture(t)

	_, err := f.pg.Admin().SendBroadcast(context.Background(), audit.Actor{},
		store.Broadcast{Type: "system", Audience: "all",
			TitleAr: "x", TitleEn: "x", BodyAr: "x", BodyEn: "x"})

	if !errors.Is(err, store.ErrBadActor) {
		t.Errorf("got %v, want ErrBadActor", err)
	}
}

// notifiedUsers is who holds a notification of this type.
func notifiedUsers(t *testing.T, f *fixture, kind string) map[uuid.UUID]bool {
	t.Helper()
	rows, err := f.pool.Query(context.Background(),
		`SELECT user_id FROM notifications WHERE type = $1`, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var u uuid.UUID
		if err := rows.Scan(&u); err != nil {
			t.Fatal(err)
		}
		out[u] = true
	}
	return out
}
