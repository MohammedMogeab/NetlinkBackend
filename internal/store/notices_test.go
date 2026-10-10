package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// What makes the bell ring.
//
// Until now nothing wrote to notifications at all: store.Me.Notify had no
// callers outside its own test, so the bell showed zero and the screen was
// empty — and both of those are indistinguishable from "you have no
// notifications", which is why it was never reported.
//
// The thing to be strict about is the opposite failure. A nightly check that
// finds the same nearly-empty card every run would tell one customer the same
// thing every fifteen minutes for a week, which is how an app gets
// uninstalled.

func noticeCount(t *testing.T, f *fixture, userID uuid.UUID, kind string) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), `
		SELECT count(*)::int FROM notifications
		WHERE user_id = $1 AND type = $2`, userID, kind).Scan(&n); err != nil {
		t.Fatalf("count notifications: %v", err)
	}
	return n
}

// ─── A purchase ──────────────────────────────────────────────────────────

// Fulfilling an order tells the customer, in the same transaction.
//
// Outside it, the notification can exist for a card that does not — and before
// it, one survives a rollback and tells the customer they bought something
// they did not.
func TestFulfillingAnOrderTellsTheCustomer(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()

	user := newUser(t, f)
	o := paidOrder(t, f, s, user, false)

	cardID, err := s.IssueCard(ctx, issueFor(o, f.pkg))
	if err != nil {
		t.Fatalf("IssueCard: %v", err)
	}

	var kind, deepLink string
	var card *uuid.UUID
	if err := f.pool.QueryRow(ctx, `
		SELECT type, COALESCE(deep_link, ''), card_id FROM notifications
		WHERE user_id = $1`, user).Scan(&kind, &deepLink, &card); err != nil {
		t.Fatalf("no notification was written for a completed purchase: %v", err)
	}

	if kind != "purchase" {
		t.Errorf("type = %q, want purchase", kind)
	}
	if want := "netlink://cards/" + cardID.String(); deepLink != want {
		t.Errorf("deepLink = %q, want %q", deepLink, want)
	}

	// No card id, deliberately: a purchase is an event, and every one deserves
	// its own line. The dedupe index is for conditions.
	if card != nil {
		t.Error("a purchase notification carries a card id, so a second " +
			"purchase on the same card would be silently discarded")
	}
}

// Two purchases produce two notifications.
func TestTwoPurchasesProduceTwoNotifications(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	for i := 0; i < 2; i++ {
		o := paidOrder(t, f, s, user, false)
		if _, err := s.IssueCard(ctx, issueFor(o, f.pkg)); err != nil {
			t.Fatal(err)
		}
	}

	if got := noticeCount(t, f, user, "purchase"); got != 2 {
		t.Errorf("%d purchase notifications for two purchases, want 2", got)
	}
}

// ─── A voucher a supplier sent ───────────────────────────────────────────

// A registered recipient is told a code is waiting.
func TestASupplierVoucherTellsARegisteredRecipient(t *testing.T) {
	f := seed(t)
	sup := supplierStore(t, f)
	ctx := context.Background()

	supplier := newSupplier(t, f)
	buyer := newUser(t, f)

	var buyerPhone string
	if err := f.pool.QueryRow(ctx,
		`SELECT phone_e164 FROM users WHERE id = $1`, buyer).Scan(&buyerPhone); err != nil {
		t.Fatal(err)
	}

	resalable(t, f, 100000)
	fund(t, sup, f, supplier, 1000000)

	if _, err := sup.Distribute(ctx, store.DistributeRequest{
		SupplierID: supplier, PackageID: f.pkg, Channel: "sms",
		Recipients: []store.Recipient{{Phone: buyerPhone}},
		Actor:      audit.Supplier(supplier), Now: time.Now(),
	}); err != nil {
		t.Fatalf("Distribute: %v", err)
	}

	if got := noticeCount(t, f, buyer, "voucherReceived"); got != 1 {
		t.Errorf("%d voucherReceived notifications, want 1 — a customer with "+
			"the app should hear about a code sent to their number", got)
	}
}

// A number with no account gets nothing, and the distribution still happens.
//
// The common case: most people a supplier sells to have never installed the
// app, and the SMS is the whole delivery for them.
func TestAVoucherToSomebodyWithNoAccountStillSends(t *testing.T) {
	f := seed(t)
	sup := supplierStore(t, f)
	ctx := context.Background()
	supplier := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, sup, f, supplier, 1000000)

	res, err := sup.Distribute(ctx, store.DistributeRequest{
		SupplierID: supplier, PackageID: f.pkg, Channel: "sms",
		Recipients: []store.Recipient{{Phone: "+967700000777"}},
		Actor:      audit.Supplier(supplier), Now: time.Now(),
	})
	if err != nil {
		t.Fatalf("a voucher to an unregistered number was refused: %v", err)
	}
	if len(res.Distributions) != 1 {
		t.Errorf("%d distributions, want 1", len(res.Distributions))
	}

	var total int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM notifications WHERE type = 'voucherReceived'`).
		Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Errorf("%d notifications for a number with no account, want 0", total)
	}
}

// ─── The conditions ─────────────────────────────────────────────────────

// nearlyEmptyCard gives the fixture card an owner and almost no data left.
func nearlyEmptyCard(t *testing.T, f *fixture, owner uuid.UUID) {
	t.Helper()
	exec(t, f.pool, `UPDATE cards SET owner_user_id = $2, status = 'active'
	                 WHERE id = $1`, f.card, owner)
	// The package limit is 5 GB and migration 0025 backfills the threshold at
	// ten per cent, so 512 MB used leaves well under it.
	exec(t, f.pool, `UPDATE card_balances
	                 SET data_used = data_entitled - 1048576 WHERE card_id = $1`, f.card)
}

func TestACustomerNearlyOutOfDataIsToldOnce(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	owner := newUser(t, f)

	nearlyEmptyCard(t, f, owner)

	got, err := f.pg.Me().SweepNotices(ctx, time.Now())
	if err != nil {
		t.Fatalf("SweepNotices: %v", err)
	}
	if got.LowBalance != 1 {
		t.Fatalf("wrote %d low-balance notices, want 1", got.LowBalance)
	}

	// The sweep runs every fifteen minutes. This is the assertion that stops
	// one customer being told the same thing ninety-six times a day.
	for i := 0; i < 3; i++ {
		again, err := f.pg.Me().SweepNotices(ctx, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if again.LowBalance != 0 {
			t.Fatalf("run %d wrote %d more low-balance notices; the customer is "+
				"being told every fifteen minutes", i+2, again.LowBalance)
		}
	}

	if n := noticeCount(t, f, owner, "lowBalance"); n != 1 {
		t.Errorf("%d lowBalance notifications after four sweeps, want 1", n)
	}
}

// A card with plenty left is not warned about.
func TestACardWithPlentyLeftIsNotWarnedAbout(t *testing.T) {
	f := seed(t)
	owner := newUser(t, f)

	exec(t, f.pool, `UPDATE cards SET owner_user_id = $2, status = 'active'
	                 WHERE id = $1`, f.card, owner)
	// Untouched: 5 GB entitled, nothing used.

	got, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.LowBalance != 0 {
		t.Errorf("wrote %d low-balance notices for a full card", got.LowBalance)
	}
}

// An unlimited card has no balance to run low.
//
// data_entitled IS NULL is what unlimited means — see domain.Balance, where
// nil is unlimited and zero is zero. There is nothing to be a tenth of.
func TestAnUnlimitedCardIsNeverWarnedAboutBalance(t *testing.T) {
	f := seed(t)
	owner := newUser(t, f)

	exec(t, f.pool, `UPDATE cards SET owner_user_id = $2, status = 'active'
	                 WHERE id = $1`, f.card, owner)
	exec(t, f.pool, `UPDATE card_balances SET data_entitled = NULL,
	                 data_used = 99999999999 WHERE card_id = $1`, f.card)

	got, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.LowBalance != 0 {
		t.Errorf("wrote %d notices for an unlimited card", got.LowBalance)
	}
}

// A package that never had a threshold set still warns.
//
// This is the flaw the first version of the column had: the migration
// backfilled only the packages that existed when it ran, so every package
// created afterwards was NULL — and NULL meant "never warn". A field somebody
// forgot became silence, and the customer ran out with no warning.
func TestAPackageWithNoThresholdStillWarnsAtATenth(t *testing.T) {
	f := seed(t)
	owner := newUser(t, f)

	nearlyEmptyCard(t, f, owner)
	exec(t, f.pool, `UPDATE packages SET low_balance_bytes = NULL WHERE id = $1`, f.pkg)

	got, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.LowBalance != 1 {
		t.Errorf("wrote %d notices for a package with no threshold; NULL has "+
			"to mean the default, not silence", got.LowBalance)
	}
}

// And an explicit threshold overrides the default.
func TestAPackageCanSetItsOwnThreshold(t *testing.T) {
	f := seed(t)
	owner := newUser(t, f)

	exec(t, f.pool, `UPDATE cards SET owner_user_id = $2, status = 'active'
	                 WHERE id = $1`, f.card, owner)

	// Half the 5 GB grant remains. The default tenth would not fire; a
	// threshold of 60% must.
	exec(t, f.pool, `UPDATE card_balances
	                 SET data_used = data_entitled / 2 WHERE card_id = $1`, f.card)

	before, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if before.LowBalance != 0 {
		t.Fatalf("half a card fired the default threshold; it should not")
	}

	exec(t, f.pool, `UPDATE packages
	                 SET low_balance_bytes = (data_limit_bytes * 6) / 10
	                 WHERE id = $1`, f.pkg)

	after, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if after.LowBalance != 1 {
		t.Errorf("wrote %d notices with the package's own threshold set to 60%%",
			after.LowBalance)
	}
}

func TestACardAboutToExpireIsToldOnce(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	owner := newUser(t, f)

	exec(t, f.pool, `UPDATE cards
	                 SET owner_user_id = $2, status = 'active',
	                     activated_at = now(),
	                     expires_at = now() + interval '2 days'
	                 WHERE id = $1`, f.card, owner)

	got, err := f.pg.Me().SweepNotices(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Expiring != 1 {
		t.Fatalf("wrote %d expiry notices, want 1", got.Expiring)
	}

	again, err := f.pg.Me().SweepNotices(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if again.Expiring != 0 {
		t.Errorf("a second sweep wrote %d more; the customer is being told "+
			"repeatedly about the same card", again.Expiring)
	}
}

// A card with weeks left is not warned about.
func TestACardWithWeeksLeftIsNotWarnedAbout(t *testing.T) {
	f := seed(t)
	owner := newUser(t, f)

	exec(t, f.pool, `UPDATE cards
	                 SET owner_user_id = $2, status = 'active',
	                     activated_at = now(),
	                     expires_at = now() + interval '20 days'
	                 WHERE id = $1`, f.card, owner)

	got, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Expiring != 0 {
		t.Errorf("wrote %d expiry notices for a card with 20 days left",
			got.Expiring)
	}
}

// An unused card is not expiring.
//
// Validity starts at the first successful login, so a card in a drawer is not
// running out of anything and telling its owner otherwise would be false.
func TestAnUnusedCardIsNotToldItIsExpiring(t *testing.T) {
	f := seed(t)
	owner := newUser(t, f)

	exec(t, f.pool, `UPDATE cards
	                 SET owner_user_id = $2, status = 'unused',
	                     activated_at = NULL, expires_at = NULL
	                 WHERE id = $1`, f.card, owner)

	got, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Expiring != 0 {
		t.Errorf("wrote %d expiry notices for a card that has never been used",
			got.Expiring)
	}
}

// A card with no owner is nobody's to notify.
//
// Supplier stock sits in exactly this state: owned by the supplier until
// claimed, and sometimes owned by nobody at all.
func TestAnUnownedCardNotifiesNobody(t *testing.T) {
	f := seed(t)

	exec(t, f.pool, `UPDATE cards SET owner_user_id = NULL, status = 'active'
	                 WHERE id = $1`, f.card)
	exec(t, f.pool, `UPDATE card_balances
	                 SET data_used = data_entitled - 1048576 WHERE card_id = $1`, f.card)

	got, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("SweepNotices on an unowned card: %v", err)
	}
	if got.LowBalance != 0 || got.Expiring != 0 {
		t.Errorf("wrote %+v for a card nobody owns", got)
	}
}

// ─── Account-level notifications ─────────────────────────────────────────

// promo and system have no card, so they are never deduplicated.
func TestAnAccountNotificationCanRepeat(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	user := newUser(t, f)

	for i := 0; i < 3; i++ {
		if err := f.pg.Me().NotifyAccount(ctx, user, "system",
			"صيانة", "Maintenance", "سيكون هناك صيانة.", "There will be maintenance."); err != nil {
			t.Fatalf("NotifyAccount: %v", err)
		}
	}

	if n := noticeCount(t, f, user, "system"); n != 3 {
		t.Errorf("%d system notifications, want 3 — these are about the "+
			"account and must be allowed to repeat", n)
	}
}

// A card-shaped type must not come through the account route, which would
// skip the deduplication that type depends on.
func TestACardTypeIsRefusedByTheAccountRoute(t *testing.T) {
	f := seed(t)
	user := newUser(t, f)

	for _, kind := range []string{"lowBalance", "expiry", "purchase", "voucherReceived"} {
		if err := f.pg.Me().NotifyAccount(context.Background(), user, kind,
			"a", "a", "b", "b"); err == nil {
			t.Errorf("%q was accepted as an account notification; it is about "+
				"a card and must go through Notify so it is deduplicated", kind)
		}
	}
}

// ─── The customer asked us not to ────────────────────────────────────────

// The toggle on the Settings screen has to reach the thing doing the
// notifying.
//
// It was useState for the whole life of the app, then a device-local
// preference, and neither reached this query — so a customer who turned the
// warning off was warned anyway. A preference the acting system cannot see is
// not a preference, and fixing only the half the customer can see makes the
// remaining half HARDER to notice.
func TestACustomerWhoTurnedLowBalanceOffIsNotTold(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	owner := newUser(t, f)

	nearlyEmptyCard(t, f, owner)
	exec(t, f.pool, `UPDATE users SET alert_low_balance = false WHERE id = $1`, owner)

	got, err := f.pg.Me().SweepNotices(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.LowBalance != 0 {
		t.Errorf("wrote %d low-balance notices to somebody who turned them off",
			got.LowBalance)
	}
}

func TestACustomerWhoTurnedExpiryOffIsNotTold(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	owner := newUser(t, f)

	exec(t, f.pool, `UPDATE cards
	                 SET owner_user_id = $2, status = 'active',
	                     activated_at = now(),
	                     expires_at = now() + interval '2 days'
	                 WHERE id = $1`, f.card, owner)
	exec(t, f.pool, `UPDATE users SET alert_expiry = false WHERE id = $1`, owner)

	got, err := f.pg.Me().SweepNotices(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Expiring != 0 {
		t.Errorf("wrote %d expiry notices to somebody who turned them off",
			got.Expiring)
	}
}

// Turning one off does not turn the other off.
func TestTheTwoAlertsAreIndependent(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	owner := newUser(t, f)

	// Both conditions true at once: nearly empty AND nearly expired.
	exec(t, f.pool, `UPDATE cards
	                 SET owner_user_id = $2, status = 'active',
	                     activated_at = now(),
	                     expires_at = now() + interval '2 days'
	                 WHERE id = $1`, f.card, owner)
	exec(t, f.pool, `UPDATE card_balances
	                 SET data_used = data_entitled - 1048576 WHERE card_id = $1`, f.card)

	exec(t, f.pool, `UPDATE users SET alert_low_balance = false WHERE id = $1`, owner)

	got, err := f.pg.Me().SweepNotices(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.LowBalance != 0 {
		t.Errorf("low balance was written despite being turned off")
	}
	if got.Expiring != 1 {
		t.Errorf("expiry = %d, want 1 — turning one alert off must not turn "+
			"the other off", got.Expiring)
	}
}

// Everyone gets them unless they said otherwise.
//
// NOT NULL with a default of true, so an account that existed before the
// column did still gets warned. A nullable column would have needed a
// COALESCE in two queries, and forgetting it once means somebody silently
// stops being told their data is running out.
func TestAnExistingAccountStillGetsWarned(t *testing.T) {
	f := seed(t)
	owner := newUser(t, f)
	nearlyEmptyCard(t, f, owner)

	var low, expiry bool
	if err := f.pool.QueryRow(context.Background(),
		`SELECT alert_low_balance, alert_expiry FROM users WHERE id = $1`, owner).
		Scan(&low, &expiry); err != nil {
		t.Fatal(err)
	}
	if !low || !expiry {
		t.Fatalf("a new account defaults to low=%v expiry=%v; both must be on",
			low, expiry)
	}

	got, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.LowBalance != 1 {
		t.Errorf("wrote %d, want 1", got.LowBalance)
	}
}

// A suspended or deleted account is not notified.
//
// The row would be written against a user who cannot sign in to read it, and
// attached to a user row that account.purge is about to replace.
func TestASuspendedAccountIsNotNotified(t *testing.T) {
	f := seed(t)
	owner := newUser(t, f)
	nearlyEmptyCard(t, f, owner)

	exec(t, f.pool, `UPDATE users SET status = 'suspended' WHERE id = $1`, owner)

	got, err := f.pg.Me().SweepNotices(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.LowBalance != 0 {
		t.Errorf("wrote %d notices to a suspended account", got.LowBalance)
	}
}

// The preference round-trips through the profile the app actually reads.
func TestTheAlertPreferencesRideOnTheProfile(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	me := f.pg.Me()
	owner := newUser(t, f)

	before, err := me.Profile(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if !before.AlertLowBalance || !before.AlertExpiry || before.AlertPromotions {
		t.Errorf("defaults are %v/%v/%v, want true/true/false",
			before.AlertLowBalance, before.AlertExpiry, before.AlertPromotions)
	}

	off := false
	after, err := me.UpdateProfile(ctx, owner, store.ProfilePatch{AlertLowBalance: &off})
	if err != nil {
		t.Fatal(err)
	}
	if after.AlertLowBalance {
		t.Error("the patch did not turn low balance off")
	}

	// And the fields it did not mention are untouched. A plain bool here
	// would have turned the other two off as well, and the screen that sends
	// the most patches is the one editing a name.
	if !after.AlertExpiry {
		t.Error("patching one alert turned another off")
	}

	name := "Ahmed Renamed"
	renamed, err := me.UpdateProfile(ctx, owner, store.ProfilePatch{FullName: &name})
	if err != nil {
		t.Fatal(err)
	}
	if renamed.AlertLowBalance {
		t.Error("editing a name turned the alert back on")
	}
}
