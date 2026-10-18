package devseed_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/schema"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// ─── Why this is not in internal/store ───────────────────────────────────
//
// It was, and it broke CI.
//
// ci.yml has a step whose whole job is to notice when the store tests SKIP:
// without a database they skip silently, run zero assertions, and CI goes
// green on the most important tests in the repository. It greps the verbose
// output for "SKIP" and fails if it finds any.
//
// A seeder that is skipped unless DEV_SEED=1 puts a permanent SKIP into
// exactly that output, so the guard fired on every run — and the right answer
// is not to weaken a guard that is doing its job. It is to keep a development
// tool out of the package whose skip signal CI depends on.
//
// The helpers below are copied rather than imported because test helpers are
// not importable across packages. Three of them, forty lines, and the price of
// not degrading the check.

// testDB connects, migrates and truncates. Deliberately does NOT share the
// store package's fixture: this writes rows meant to survive.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := schema.Apply(ctx, pool, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Cleared first, so seeding twice does not stack three months of traffic
	// on top of three more.
	if _, err := pool.Exec(ctx, `
		TRUNCATE usage_events, card_leases, sessions, card_balances,
		         card_entitlements, cards, packages, routers, sites,
		         operators, users, jobs, audit_log, unattributed_usage,
		         operator_applications
		CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return pool
}

func exec(t *testing.T, pool *pgxpool.Pool, q string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), q, args...); err != nil {
		t.Fatalf("seed: %v\n%s", err, q)
	}
}

func staffActor(t *testing.T) audit.Actor {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return audit.Staff(id)
}

// A realistic operator, for looking at the portal with real numbers in it.
//
// Not a test — it asserts almost nothing and it deliberately does NOT truncate,
// because the whole point is to leave rows behind. It is skipped unless
// DEV_SEED=1, so `go test ./...` never runs it.
//
//	DEV_SEED=1 TEST_DATABASE_URL=... go test ./internal/store/ -run TestDevSeed -v
//
// Why a test file and not cmd/devseed: everything it needs is in internal/, and
// a throwaway binary in cmd/ is a thing that stays in cmd/ for ever.
func TestDevSeed(t *testing.T) {
	if os.Getenv("DEV_SEED") != "1" {
		t.Skip("DEV_SEED is not set")
	}

	pool := testDB(t) // migrates, and truncates — we seed after
	ctx := context.Background()
	a := store.New(pool).Admin()
	actor := staffActor(t)

	// An admin to act as, so the audit chain has a real actor id behind it.
	//
	// Obviously fake credentials, and deliberately so. A seeder is a file
	// everybody reads and nobody thinks about, which makes it the easiest place
	// in a repository to leave a real password — and this one is public on
	// GitHub the moment it is pushed.
	hash, err := auth.HashPassword("seed-admin-not-a-real-password")
	if err != nil {
		t.Fatal(err)
	}
	adminPhone := "+967700000001"
	adminSum := sha256.Sum256([]byte(adminPhone))
	if _, err := a.CreateStaff(ctx, actor, store.NewStaff{
		Phone: adminPhone, FullName: "Mohammed Mogeab",
		PasswordHash: hash, Role: "admin",
	}, adminSum[:]); err != nil {
		t.Fatal(err)
	}

	// ─── The operator ────────────────────────────────────────────────────
	op, err := a.CreateOperator(ctx, actor, store.NewOperator{LegalName: "شبكة شبوة للإنترنت"})
	if err != nil {
		t.Fatal(err)
	}

	opPass, err := auth.HashPassword("seed-operator-not-a-real-password")
	if err != nil {
		t.Fatal(err)
	}
	opPhone := "+967700000002"
	opSum := sha256.Sum256([]byte(opPhone))
	if _, err := a.LinkOperatorContact(ctx, actor, op.ID, store.NewContact{
		Phone: opPhone, FullName: "سالم أحمد", PasswordHash: opPass,
	}, opSum[:]); err != nil {
		t.Fatal(err)
	}

	// Two rates, so a month spans a price change and the ⚑ marker has
	// something to mark.
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 15000,
		time.Now().AddDate(0, 0, -120), "الاتفاق الأول", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetOperatorRate(ctx, actor, op.ID, 16000,
		time.Now().AddDate(0, 0, -45), "مراجعة السعر", false); err != nil {
		t.Fatal(err)
	}

	// ─── Shops and routers ───────────────────────────────────────────────
	type kit struct {
		site, router uuid.UUID
		siteName     string
		routerName   string
		city         string
		weight       float64 // how busy this shop is, relative to the others
	}
	kits := []kit{
		{uuid.New(), uuid.New(), "الشارع العام", "nl-shabwah-01", "عتق", 1.0},
		{uuid.New(), uuid.New(), "السوق المركزي", "nl-shabwah-02", "عتق", 0.55},
		{uuid.New(), uuid.New(), "فرع بيحان", "nl-bayhan-01", "بيحان", 0.22},
	}

	for _, k := range kits {
		exec(t, pool, `INSERT INTO sites (id, operator_id, name, city, status)
		               VALUES ($1,$2,$3,$4,'active')`, k.site, op.ID, k.siteName, k.city)
		exec(t, pool, `INSERT INTO routers
		               (id, site_id, operator_id, name, nas_identifier, status,
		                board_model, routeros_version, last_seen_at)
		               VALUES ($1,$2,$3,$4,$4,'live','hAP ac²','7.14.3',now())`,
			k.router, k.site, op.ID, k.routerName)
	}

	// One router that is live but has gone quiet, so the warning on the
	// routers page has something to show.
	quietSite, quietRouter := uuid.New(), uuid.New()
	exec(t, pool, `INSERT INTO sites (id, operator_id, name, city, status)
	               VALUES ($1,$2,'محل الجامعة','عتق','active')`, quietSite, op.ID)
	exec(t, pool, `INSERT INTO routers
	               (id, site_id, operator_id, name, nas_identifier, status,
	                board_model, routeros_version, last_seen_at)
	               VALUES ($1,$2,$3,'nl-shabwah-03','nl-shabwah-03','live',
	                       'hAP lite','7.11.2', now() - interval '2 days')`,
		quietRouter, quietSite, op.ID)

	// ─── A card to attribute usage to ────────────────────────────────────
	pkg, card := uuid.New(), uuid.New()
	exec(t, pool, `INSERT INTO packages
	               (id, name, price_minor, currency, data_limit_bytes,
	                validity_seconds, upload_bps, download_bps)
	               VALUES ($1,'{"ar":"٥ جيجا","en":"5 GB"}',150000,'YER',
	                       5000000000,604800,2000000,4000000)`, pkg)
	exec(t, pool, `INSERT INTO cards (id, code_mac, code_lookup, realm, status, package_id)
	               VALUES ($1,$2,$3,'nl','active',$4)`,
		card, []byte("seed-mac"), []byte("seed-lookup-16b"), pkg)

	// ─── 100 days of traffic ─────────────────────────────────────────────
	//
	// Shaped rather than uniform: a daily rhythm that peaks in the evening, a
	// weekly one that dips on Friday, and noise. A flat series makes every
	// chart look correct and proves nothing about the axis or the peak marker.
	rng := rand.New(rand.NewSource(7))
	const gbU = int64(1_000_000_000)

	hourWeight := func(h int) float64 {
		// Two humps: late morning and a much bigger evening.
		morning := math.Exp(-math.Pow(float64(h)-11, 2) / 8)
		evening := math.Exp(-math.Pow(float64(h)-21, 2) / 10)
		return 0.04 + 0.30*morning + 1.0*evening
	}

	rows := 0
	for d := 100; d >= 0; d-- {
		day := time.Now().AddDate(0, 0, -d)

		// Friday is quiet; one week in the middle had an outage at the main
		// shop, which is the kind of thing the chart exists to show.
		weekly := 1.0
		if day.Weekday() == time.Friday {
			weekly = 0.55
		}
		outage := d >= 61 && d <= 64

		for _, k := range kits {
			if outage && k.weight == 1.0 {
				continue
			}
			for h := 0; h < 24; h++ {
				at := time.Date(day.Year(), day.Month(), day.Day(), h, 30, 0, 0, time.UTC)
				if at.After(time.Now()) {
					continue
				}
				scale := k.weight * weekly * hourWeight(h) * (0.75 + rng.Float64()*0.5)
				down := int64(scale * 1.6 * float64(gbU))
				up := int64(scale * 0.22 * float64(gbU))
				if down+up == 0 {
					continue
				}
				exec(t, pool, `INSERT INTO usage_events
				               (time, card_id, router_id, operator_id, session_id,
				                delta_in_bytes, delta_out_bytes, delta_seconds)
				               VALUES ($1,$2,$3,$4,$5,$6,$7,900)`,
					at, card, k.router, op.ID, uuid.New(), up, down)
				rows++
			}
		}
	}
	t.Logf("usage_events: %d rows", rows)

	// A handful of live sessions, so "online now" is not zero.
	for i, k := range kits {
		for j := 0; j <= i+2; j++ {
			exec(t, pool, `INSERT INTO sessions
			               (id, card_id, router_id, operator_id, acct_session_id,
			                started_at, last_seen_at, input_bytes, output_bytes,
			                duration_seconds)
			               VALUES ($1,$2,$3,$4,$5, now() - interval '20 minutes',
			                       now() - interval '1 minute', 10000000, 90000000, 1200)`,
				uuid.New(), card, k.router, op.ID,
				fmt.Sprintf("live-%d-%d", i, j))
		}
	}

	// Some traffic we could not attribute, so the warning panel on the
	// statement has something to say. Small — this table should be near empty.
	exec(t, pool, `INSERT INTO unattributed_usage
	               (id, router_id, operator_id, acct_session_id, code_lookup,
	                input_bytes, output_bytes, duration_seconds, updates,
	                first_seen_at, last_seen_at)
	               VALUES ($1,$2,$3,'orphan-seed-1',$4, 900000000, 7400000000,
	                       3600, 4, now() - interval '9 days',
	                       now() - interval '9 days')`,
		uuid.New(), kits[0].router, op.ID, []byte("unknown-lookup16"))

	// ─── Statements for the finished months ──────────────────────────────
	for back := 3; back >= 1; back-- {
		p := store.MonthOf(time.Now().AddDate(0, -back, 0))
		st, err := a.Issue(ctx, actor, op.ID, p, "")
		if err != nil {
			t.Logf("month %s: %v", p.Start.Format("2006-01"), err)
			continue
		}
		t.Logf("statement %s: %d bytes, %d minor", p.Start.Format("2006-01"),
			st.TotalBytes, st.AmountMinor)

		switch back {
		case 3:
			if _, err := a.SetStatementStatus(ctx, actor, st.ID, "paid"); err != nil {
				t.Fatal(err)
			}
		case 2:
			// Their claim is about 4% above ours, which is the normal
			// direction and the normal size.
			claimed := st.TotalBytes + st.TotalBytes/24
			if _, err := a.RecordOperatorClaim(ctx, actor, st.ID, claimed,
				st.AmountMinor+st.AmountMinor/24, "عدّاد الراوتر يُظهر رقماً أعلى"); err != nil {
				t.Fatal(err)
			}
			if _, err := a.SetStatementStatus(ctx, actor, st.ID, "disputed"); err != nil {
				t.Fatal(err)
			}
		}
	}

	t.Logf("\n  operator: %s / seed-operator-not-a-real-password"+
		"\n  admin:    %s / seed-admin-not-a-real-password",
		opPhone, adminPhone)
}
