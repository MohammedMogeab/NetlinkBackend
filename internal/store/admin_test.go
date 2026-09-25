package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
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
		LegalName: "Al-Noor Internet", RevenueShareBPS: 1500,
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
		RevenueShareBPS: intPtr(2000),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.RevenueShareBPS != 2000 {
		t.Errorf("revenue share is %d, want 2000", updated.RevenueShareBPS)
	}

	if err := a.RetirePackage(ctx, actor, pkg.ID); err != nil {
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
	} {
		if n := countAudit(t, pool, c.target, c.action); n != 1 {
			t.Errorf("%s recorded %d rows as %q, want exactly 1", c.what, n, c.action)
		}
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

func intPtr(v int) *int { return &v }

func strPtr(v string) *string { return &v }

// "changed to 20%" is not evidence of anything without the number it replaced.
func TestUpdatingAnOperatorRecordsWhatTheShareWas(t *testing.T) {
	a, pool := admin(t)
	ctx := context.Background()

	op, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{
		LegalName: "Share Test", RevenueShareBPS: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := a.UpdateOperator(ctx, staffActor(t), op.ID, store.OperatorPatch{
		RevenueShareBPS: intPtr(2500),
	}); err != nil {
		t.Fatal(err)
	}

	var before, after *int
	err = pool.QueryRow(ctx,
		`SELECT (before->>'revenueShareBps')::int, (after->>'revenueShareBps')::int
		 FROM audit_log WHERE target_id = $1 AND action = $2`,
		op.ID, audit.OperatorUpdated).Scan(&before, &after)
	if err != nil {
		t.Fatal(err)
	}

	if before == nil || *before != 1000 {
		t.Errorf("before = %v, want the share it replaced (1000)", before)
	}
	if after == nil || *after != 2500 {
		t.Errorf("after = %v, want 2500", after)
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
		{"a share above 100%", func() error {
			_, err := a.CreateOperator(ctx, actor,
				store.NewOperator{LegalName: "Too much", RevenueShareBPS: 10001})
			return err
		}, store.ErrInvalid},

		{"a negative share", func() error {
			_, err := a.CreateOperator(ctx, actor,
				store.NewOperator{LegalName: "Negative", RevenueShareBPS: -1})
			return err
		}, store.ErrInvalid},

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
				store.OperatorPatch{RevenueShareBPS: intPtr(500)})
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
		store.OperatorPatch{RevenueShareBPS: intPtr(750)}); err != nil {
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
