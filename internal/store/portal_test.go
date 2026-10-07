package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The operator's own view.
//
// Almost everything here is about one question: can an operator see somebody
// else's money. The rest of the file is the arithmetic on their own screen.

var portalPhones atomic.Int64

// linkedOperator creates an operator with a login and returns both, plus a
// Scope resolved the way a real request resolves it — through the user id.
func linkedOperator(t *testing.T, pool *pgxpool.Pool, name string) (
	operatorID, userID uuid.UUID) {

	t.Helper()
	ctx := context.Background()
	a := store.New(pool).Admin()

	op, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{LegalName: name})
	if err != nil {
		t.Fatal(err)
	}

	n := portalPhones.Add(1)
	userID, err = a.LinkOperatorContact(ctx, staffActor(t), op.ID, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     name + " contact",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return op.ID, userID
}

func scopeOf(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID) store.Scope {
	t.Helper()
	s, err := store.New(pool).Portal().ScopeFor(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// ─── Every read, once ────────────────────────────────────────────────────

// TestEveryPortalReadRuns calls all seven, and asserts nothing about what they
// return.
//
// It exists because Account() shipped with `u.phone` in its SELECT and the
// column is `phone_e164`. That compiles, vets and passes every other test in
// this file — a query is a string, and Go has no opinion about its contents.
// It failed the first time a browser opened the account screen, as a 500.
//
// So: one test that executes every statement in the package against a real
// schema. It cannot check the numbers; it does not try. It catches the whole
// class of "this SQL has never been run", which is the class that reaches
// production looking finished.
func TestEveryPortalReadRuns(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()
	now := time.Now()

	// Enough state that each query has a row to touch rather than returning
	// early on an empty table.
	p := lastMonth()
	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(12*time.Hour), 2*gb, 1*gb)
	usage(t, f, f.routerB, now.Add(-2*time.Hour), 3*gb, 1*gb)
	if _, err := a.Issue(ctx, staffActor(t), f.operator, p, ""); err != nil {
		t.Fatal(err)
	}

	n := portalPhones.Add(1)
	userID, err := a.LinkOperatorContact(ctx, staffActor(t), f.operator, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Owner",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := scopeOf(t, f.pool, userID)

	from, to := now.AddDate(0, 0, -30), now

	reads := []struct {
		name string
		run  func() error
	}{
		{"Summary", func() error { _, err := portal.Summary(ctx, s, now); return err }},
		{"DailyUsage", func() error { _, err := portal.DailyUsage(ctx, s, from, to); return err }},
		{"UsageByRouter", func() error { _, err := portal.UsageByRouter(ctx, s, from, to); return err }},
		{"HourlyProfile", func() error { _, err := portal.HourlyProfile(ctx, s, from, to); return err }},
		{"Statements", func() error { _, err := portal.Statements(ctx, s); return err }},
		{"Routers", func() error { _, err := portal.Routers(ctx, s, now); return err }},
		{"Account", func() error { _, err := portal.Account(ctx, s); return err }},
		{"ContactOf", func() error { _, _, err := a.ContactOf(ctx, f.operator); return err }},
		{"ListApplications", func() error { _, err := a.ListApplications(ctx, ""); return err }},
	}

	for _, r := range reads {
		t.Run(r.name, func(t *testing.T) {
			if err := r.run(); err != nil {
				t.Fatalf("%s: %v\n\nThe query has never been executed against a "+
					"real schema. Compiling proves nothing about SQL.", r.name, err)
			}
		})
	}

	// And one assertion, so this is not purely a smoke test: Account must come
	// back with the contact it was just linked to, which is the field the
	// original bug was in.
	acc, err := portal.Account(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if acc.ContactName != "Owner" || acc.ContactPhone == "" {
		t.Errorf("account contact is %q / %q, want the linked contact with a phone",
			acc.ContactName, acc.ContactPhone)
	}
	if len(acc.Rates) == 0 {
		t.Error("account has no rates, but one was agreed")
	}
}

// ─── The thing that must never happen ────────────────────────────────────

// This is the whole reason store.Scope has no exported constructor.
//
// A 404 and not a 403: a 403 would confirm the id is real, and an id that is
// real is worth guessing at. The test asserts the error, because the HTTP layer
// maps exactly this error to exactly that status.
func TestAnOperatorCannotReadAnotherOperatorsStatement(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()
	p := lastMonth()

	// The seeded operator has a month's usage and an issued statement.
	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(12*time.Hour), 4*gb, 0)

	mine, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	// Attach a login to that operator, and make a second, unrelated operator.
	n := portalPhones.Add(1)
	_, err = a.LinkOperatorContact(ctx, staffActor(t), f.operator, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Owner One",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}

	_, strangerUser := linkedOperator(t, f.pool, "Somebody Else")
	stranger := scopeOf(t, f.pool, strangerUser)

	// The stranger knows the id. That is the realistic case — ids travel in
	// screenshots, support tickets and WhatsApp messages.
	_, err = portal.Statement(ctx, stranger, mine.ID)
	if !errors.Is(err, store.ErrNoStatement) {
		t.Fatalf("reading another operator's statement gave %v, want "+
			"ErrNoStatement.\n"+
			"This is the one failure that matters in this package: it shows "+
			"one operator what we pay another, with their shop names and "+
			"daily traffic.", err)
	}

	// And it must not appear in their list either, which is the quieter way
	// the same leak happens.
	list, err := portal.Statements(ctx, stranger)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.ID == mine.ID {
			t.Fatal("another operator's statement appeared in the list")
		}
	}
	if len(list) != 0 {
		t.Errorf("a brand new operator has %d statements, want 0", len(list))
	}
}

// Writing is scoped too. Without the ownership check inside Claim, a stranger
// could overwrite what an operator invoiced us for — which changes what we
// believe we owe and is recorded under their name.
func TestAnOperatorCannotClaimAgainstAnotherOperatorsStatement(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(12*time.Hour), 4*gb, 0)
	mine, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	_, strangerUser := linkedOperator(t, f.pool, "Somebody Else")
	stranger := scopeOf(t, f.pool, strangerUser)

	_, err = portal.Claim(ctx, stranger, audit.Operator(strangerUser), mine.ID,
		999*gb, 99999999, "mine, actually", true)
	if !errors.Is(err, store.ErrNoStatement) {
		t.Fatalf("claiming on another operator's statement gave %v, want ErrNoStatement", err)
	}

	// And nothing was written.
	after, err := a.StatementByID(ctx, mine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.ClaimedBytes != nil {
		t.Error("a stranger's claim was recorded on the statement")
	}
	if after.Status != "issued" {
		t.Errorf("status is %q, want issued — a stranger changed it", after.Status)
	}
}

// ─── Resolving a scope ───────────────────────────────────────────────────

func TestAScopeOnlyComesFromALinkedLogin(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	portal := store.New(f.pool).Portal()

	// An ordinary customer, with a perfectly valid user id.
	customer := seedCustomer(t, f.pool)
	if _, err := portal.ScopeFor(ctx, customer); !errors.Is(err, store.ErrNotAnOperator) {
		t.Errorf("a customer resolved to %v, want ErrNotAnOperator", err)
	}

	// The zero uuid, which is what a missing token leaves on the context.
	if _, err := portal.ScopeFor(ctx, uuid.Nil); !errors.Is(err, store.ErrNotAnOperator) {
		t.Errorf("the nil uuid resolved to %v, want ErrNotAnOperator", err)
	}

	// A real one.
	opID, userID := linkedOperator(t, f.pool, "Shabwah Net")
	s, err := portal.ScopeFor(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if s.OperatorID() != opID {
		t.Errorf("scope is operator %s, want %s", s.OperatorID(), opID)
	}
	if s.Name() != "Shabwah Net" {
		t.Errorf("scope name is %q, want Shabwah Net", s.Name())
	}
}

// One login, one operator. The unique index is what makes ScopeFor's single-row
// assumption true, so it is worth a test of its own: without it a second link
// succeeds and ScopeFor starts returning an arbitrary one of two operators.
func TestOneLoginCannotSpeakForTwoOperators(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := store.New(f.pool).Admin()

	_, userID := linkedOperator(t, f.pool, "First Network")

	second, err := a.CreateOperator(ctx, staffActor(t), store.NewOperator{
		LegalName: "Second Network",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Point the second operator at the first one's user, directly — the API
	// has no way to ask for this, so the index is the only thing stopping it.
	_, err = f.pool.Exec(ctx,
		`UPDATE operators SET contact_user_id = $2 WHERE id = $1`, second.ID, userID)
	if err == nil {
		t.Fatal("one user was linked to two operators. ScopeFor would then " +
			"return whichever row the planner happened to produce, and an " +
			"operator would be reading somebody else's money with no error " +
			"anywhere. operators_contact_user_unique is missing.")
	}
}

// Creating a second login for one operator is refused rather than silently
// replacing the first — otherwise a mistyped operator id moves somebody else's
// login and leaves the old contact holding a token that resolves to nothing.
func TestAnOperatorCannotQuietlyGetASecondLogin(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	a := store.New(f.pool).Admin()

	opID, _ := linkedOperator(t, f.pool, "Hodeidah Net")

	n := portalPhones.Add(1)
	_, err := a.LinkOperatorContact(ctx, staffActor(t), opID, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Second Person",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if !errors.Is(err, store.ErrContactAlreadySet) {
		t.Fatalf("a second login gave %v, want ErrContactAlreadySet", err)
	}
}

// Replacing is allowed, and the old contact loses the role rather than the
// account — they are often a customer too.
func TestReplacingAContactDemotesTheOldOneWithoutDeletingIt(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()

	opID, oldUser := linkedOperator(t, f.pool, "Mukalla Net")

	n := portalPhones.Add(1)
	newUser, err := a.ReplaceOperatorContact(ctx, staffActor(t), opID, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "New Owner",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}

	if got := roleOf(t, f.pool, oldUser); got != "customer" {
		t.Errorf("the old contact is still %q, want customer", got)
	}
	if _, err := portal.ScopeFor(ctx, oldUser); !errors.Is(err, store.ErrNotAnOperator) {
		t.Errorf("the old contact still resolves to an operator: %v", err)
	}

	s, err := portal.ScopeFor(ctx, newUser)
	if err != nil {
		t.Fatal(err)
	}
	if s.OperatorID() != opID {
		t.Error("the new contact does not resolve to the operator")
	}
}

// ─── Confirming and disputing ────────────────────────────────────────────

// Agreement is a record, not silence. It writes the claim equal to our numbers
// and leaves the status alone.
func TestConfirmingAStatementRecordsAgreementAndChangesNothingElse(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(12*time.Hour), 4*gb, 0)
	issued, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	n := portalPhones.Add(1)
	userID, err := a.LinkOperatorContact(ctx, staffActor(t), f.operator, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Owner",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := scopeOf(t, f.pool, userID)

	got, err := portal.Claim(ctx, s, audit.Operator(userID), issued.ID,
		issued.TotalBytes, issued.AmountMinor, "", false)
	if err != nil {
		t.Fatal(err)
	}

	if got.Status != "issued" {
		t.Errorf("status is %q after agreeing, want issued", got.Status)
	}
	if got.ClaimedBytes == nil || *got.ClaimedBytes != issued.TotalBytes {
		t.Error("agreement did not record the claim, so nothing distinguishes " +
			"an operator who agreed from one who has not looked")
	}
	if drift, ok := got.DriftPercent(); !ok || drift != 0 {
		t.Errorf("drift is %v (ok=%v) on an exact agreement, want 0", drift, ok)
	}
	if got.AmountMinor != issued.AmountMinor {
		t.Error("the amount moved")
	}
}

// A dispute changes the status and never the amount. The invoice is frozen —
// a disagreement is recorded beside it, not by editing it.
func TestDisputingChangesTheStatusAndNeverTheAmount(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(12*time.Hour), 4*gb, 0)
	issued, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}

	n := portalPhones.Add(1)
	userID, err := a.LinkOperatorContact(ctx, staffActor(t), f.operator, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Owner",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := scopeOf(t, f.pool, userID)

	// They claim 5 GB where we recorded 4.
	got, err := portal.Claim(ctx, s, audit.Operator(userID), issued.ID,
		5*gb, 75000, "my router says 5 GB", true)
	if err != nil {
		t.Fatal(err)
	}

	if got.Status != "disputed" {
		t.Errorf("status is %q, want disputed", got.Status)
	}
	if got.AmountMinor != issued.AmountMinor {
		t.Errorf("the amount changed from %d to %d. An issued statement is "+
			"frozen; the operator is holding a number on paper and a screen "+
			"that disagrees with it helps nobody.",
			issued.AmountMinor, got.AmountMinor)
	}
	if got.TotalBytes != issued.TotalBytes {
		t.Error("our byte total changed")
	}

	drift, ok := got.ByteDrift()
	if !ok || drift != gb {
		t.Errorf("byte drift is %d (ok=%v), want %d", drift, ok, gb)
	}
	pct, _ := got.DriftPercent()
	if pct != 25 {
		t.Errorf("drift is %v%%, want 25 (1 GB on 4 GB)", pct)
	}
}

// ─── The charts ──────────────────────────────────────────────────────────

// A day with no traffic is a zero, not a missing point. A chart that skips
// empty days draws a straight line across an outage and makes the worst week of
// the month look like the quietest.
func TestDailyUsageReturnsZeroDaysRatherThanSkippingThem(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	portal := store.New(f.pool).Portal()

	n := portalPhones.Add(1)
	a := store.New(f.pool).Admin()
	userID, err := a.LinkOperatorContact(ctx, staffActor(t), f.operator, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Owner",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := scopeOf(t, f.pool, userID)

	now := time.Now()
	from := now.AddDate(0, 0, -6)

	// Traffic on exactly one day in the middle.
	usage(t, f, f.routerA, now.AddDate(0, 0, -3), 2*gb, 1*gb)

	days, err := portal.DailyUsage(ctx, s, from, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) < 6 {
		t.Fatalf("got %d days for a 6 day window, want one point per day", len(days))
	}

	var withTraffic, total int64
	for _, d := range days {
		total += d.Bytes()
		if d.Bytes() > 0 {
			withTraffic++
		}
	}
	if withTraffic != 1 {
		t.Errorf("%d days have traffic, want 1", withTraffic)
	}
	if total != 3*gb {
		t.Errorf("total over the window is %d, want %d", total, 3*gb)
	}
}

// A range nobody could want is refused rather than attempted. An unbounded date
// picker is a request for four years of rows that times out and looks like a
// broken page.
func TestAnAbsurdDateRangeIsRefused(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	portal := store.New(f.pool).Portal()

	_, userID := linkedOperator(t, f.pool, "Aden Net")
	s := scopeOf(t, f.pool, userID)

	now := time.Now()
	if _, err := portal.DailyUsage(ctx, s, now.AddDate(-4, 0, 0), now); !errors.Is(err, store.ErrRangeTooWide) {
		t.Errorf("four years gave %v, want ErrRangeTooWide", err)
	}
	if _, err := portal.DailyUsage(ctx, s, now, now.AddDate(0, 0, -1)); err == nil {
		t.Error("a backwards range was accepted")
	}
}

// ─── The home screen ─────────────────────────────────────────────────────

// A rate that starts today is in force at one in the morning, not at three.
//
// Summary compared the rate's Aden date against dateArg(now), and dateArg
// formats whatever zone the value carries. The API server runs in UTC and
// passes time.Now(), so for the first three hours of every Aden day it asked
// for yesterday's date and found no rate at all — RateKnown false and a zero
// estimate on the operator's own dashboard, on the day their new price came
// into force.
//
// The instant is built deliberately: 01:00 on today's Aden date, then .UTC()
// so the value carries UTC exactly as it does in production. Without the
// .UTC() this passes against the bug, because store.Today() returns a
// time.Time already anchored in the billing zone.
func TestARateStartingTodayAppliesFromMidnightInAden(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()

	n := portalPhones.Add(1)
	userID, err := a.LinkOperatorContact(ctx, staffActor(t), f.operator, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Owner",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := scopeOf(t, f.pool, userID)

	// Half past midnight in Aden, carried as UTC — the previous calendar day.
	earlyAden := store.Today().Add(30 * time.Minute).UTC()

	rate(t, f, a, 15000, store.Today())

	sum, err := portal.Summary(ctx, s, earlyAden)
	if err != nil {
		t.Fatal(err)
	}
	if !sum.RateKnown {
		t.Fatalf("a rate effective %s was not in force at %s (%s in Aden)",
			store.Today().Format("2006-01-02"),
			earlyAden.Format(time.RFC3339),
			earlyAden.Add(3*time.Hour).Format("2006-01-02 15:04"))
	}
	if sum.MonthMinorPerGB != 15000 {
		t.Errorf("rate = %d, want 15000", sum.MonthMinorPerGB)
	}
}

// No rate is a real state and a different sentence from "you earned nothing".
// RateKnown is what lets the screen say which.
func TestTheMonthEstimateSaysWhenThereIsNoAgreedRate(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()

	n := portalPhones.Add(1)
	userID, err := a.LinkOperatorContact(ctx, staffActor(t), f.operator, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Owner",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := scopeOf(t, f.pool, userID)
	now := time.Now()

	// Usage this month, but no rate has ever been agreed.
	usage(t, f, f.routerA, now.Add(-time.Hour), 3*gb, 1*gb)

	sum, err := portal.Summary(ctx, s, now)
	if err != nil {
		t.Fatal(err)
	}
	if sum.RateKnown {
		t.Error("RateKnown is true with no rate in operator_rates")
	}
	if sum.MonthEstimateMinor != 0 {
		t.Errorf("estimate is %d with no rate, want 0 and RateKnown=false",
			sum.MonthEstimateMinor)
	}
	if sum.MonthBytes != 4*gb {
		t.Errorf("month bytes = %d, want %d", sum.MonthBytes, 4*gb)
	}

	// Now agree one, and the estimate appears.
	rate(t, f, a, 15000, store.Today())
	sum, err = portal.Summary(ctx, s, now)
	if err != nil {
		t.Fatal(err)
	}
	if !sum.RateKnown {
		t.Fatal("RateKnown is false after setting a rate effective today")
	}
	// 4 GB at 150.00 YER is 600.00, which is 60000 minor units.
	if sum.MonthEstimateMinor != 60000 {
		t.Errorf("estimate = %d, want 60000", sum.MonthEstimateMinor)
	}
}

// A disputed month is still money we owe. Leaving it out of the unpaid total
// would quietly understate what the company has to pay.
func TestUnpaidIncludesDisputedMonths(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	pg := store.New(f.pool)
	a, portal := pg.Admin(), pg.Portal()
	p := lastMonth()

	rate(t, f, a, 15000, p.Start)
	usage(t, f, f.routerA, p.Start.Add(12*time.Hour), 4*gb, 0)
	issued, err := a.Issue(ctx, staffActor(t), f.operator, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetStatementStatus(ctx, staffActor(t), issued.ID, "disputed"); err != nil {
		t.Fatal(err)
	}

	n := portalPhones.Add(1)
	userID, err := a.LinkOperatorContact(ctx, staffActor(t), f.operator, store.NewContact{
		Phone:        fmt.Sprintf("+9671%08d", n%100000000),
		FullName:     "Owner",
		PasswordHash: "$argon2id$not-a-real-hash",
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := scopeOf(t, f.pool, userID)

	sum, err := portal.Summary(ctx, s, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if sum.UnpaidMinor != issued.AmountMinor {
		t.Errorf("unpaid = %d, want %d — a disputed month is still owed; the "+
			"disagreement is about how much, not whether",
			sum.UnpaidMinor, issued.AmountMinor)
	}
}
