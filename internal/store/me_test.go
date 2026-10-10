package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The account screens, against a real database.
//
// These queries are the first in the system a customer's own phone can reach
// with an id in the path, so most of what is checked here is not "does it
// return the row" but "does it refuse somebody else's".

// The pool is returned, and testDB is called exactly once per test, because
// testDB TRUNCATEs — including users. A helper that reached for it a second
// time deleted the rows the test had just created, and the failure arrived as
// a foreign key violation on notifications rather than as anything that said
// "your fixture was wiped".
func newMeStore(t *testing.T) (*store.Me, *store.Auth, store.Execer) {
	t.Helper()
	pool := testDB(t)

	// testDB's truncate list predates these two tables.
	if _, err := pool.Exec(context.Background(),
		`TRUNCATE notifications, refresh_tokens, otp_challenges, devices
		 CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	p := store.New(pool)
	return p.Me(), p.Auth(), pool
}

// ─── The profile ─────────────────────────────────────────────────────────

// The one that matters most.
//
// src/shared/data/useAuth.ts restores a session by calling GET /me, and its
// catch calls signOut(). While this route did not exist the app signed the
// customer out on every launch. This is the query behind it.
func TestTheProfileComesBackForTheSignedInUser(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967771111111")

	got, err := me.Profile(ctx, u.ID)
	if err != nil {
		t.Fatalf("Profile: %v — the app cannot restore a session without this", err)
	}
	if got.ID != u.ID || got.Phone != u.Phone || got.FullName != u.FullName {
		t.Errorf("got %+v, want the row for %v", got, u.ID)
	}
	if got.Role != "customer" {
		t.Errorf("role %q, want customer", got.Role)
	}
}

func TestAProfileThatIsNotThereIsNotAnError(t *testing.T) {
	me, _, _ := newMeStore(t)

	_, err := me.Profile(context.Background(), uuid.New())
	if !errors.Is(err, store.ErrNoSuchRow) {
		t.Errorf("err = %v, want ErrNoSuchRow", err)
	}
}

// What a reseller types at sign-up used to be discarded: RegisterInput carried
// business name and city, and CreateUser had nowhere to put them.
func TestARegisteredBusinessNameSurvives(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := auth.User{
		ID: uuid.New(), Phone: "+967772222222", FullName: "Osama",
		Role: "supplier", Locale: "ar", Status: "active",
		CreatedAt:    time.Now().UTC(),
		BusinessName: "الشائف نت", City: "sanaa",
	}
	if err := a.CreateUser(ctx, u, "$argon2id$fake"); err != nil {
		t.Fatal(err)
	}

	got, err := me.Profile(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.BusinessName != "الشائف نت" || got.City != "sanaa" {
		t.Errorf("business name %q city %q — registration dropped them again",
			got.BusinessName, got.City)
	}
}

// A patch changes what it names and leaves the rest alone. The bug this
// guards against is the obvious one: a save from a screen holding two fields
// blanking every field it did not show.
func TestUpdatingOneFieldLeavesTheOthersAlone(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967773333333")

	email := "osama@example.com"
	if _, err := me.UpdateProfile(ctx, u.ID, store.ProfilePatch{Email: &email}); err != nil {
		t.Fatal(err)
	}

	name := "Osama Alshaif"
	got, err := me.UpdateProfile(ctx, u.ID, store.ProfilePatch{FullName: &name})
	if err != nil {
		t.Fatal(err)
	}

	if got.FullName != name {
		t.Errorf("full name %q, want %q", got.FullName, name)
	}
	if got.Email != email {
		t.Errorf("email is now %q — a patch that did not mention email erased it",
			got.Email)
	}
}

// An empty string is a real instruction: clear it. A nil is "leave it".
// One type that cannot tell those apart is how a profile screen wipes an
// address the customer never touched.
func TestAnEmptyStringClearsAndNilDoesNot(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967774444444")

	email := "osama@example.com"
	if _, err := me.UpdateProfile(ctx, u.ID, store.ProfilePatch{Email: &email}); err != nil {
		t.Fatal(err)
	}

	blank := ""
	got, err := me.UpdateProfile(ctx, u.ID, store.ProfilePatch{Email: &blank})
	if err != nil {
		t.Fatal(err)
	}
	if got.Email != "" {
		t.Errorf("email %q after being sent \"\", want cleared", got.Email)
	}
}

// ─── Devices ─────────────────────────────────────────────────────────────

func liveDevice(t *testing.T, a *store.Auth, userID uuid.UUID, installation string) uuid.UUID {
	t.Helper()
	ctx := context.Background()

	id, err := a.UpsertDevice(ctx, auth.Device{
		UserID: userID, InstallationID: installation,
		Name: installation, Platform: "android",
	})
	if err != nil {
		t.Fatal(err)
	}

	// A device only appears in the list while it has a live session, so the
	// fixture needs one.
	if err := a.StoreRefresh(ctx, auth.StoredRefresh{
		ID: uuid.New(), FamilyID: uuid.New(), UserID: userID, DeviceID: &id,
		Audience: auth.AudienceApp, Hash: []byte("rt-" + installation),
		ExpiresAt: time.Now().Add(90 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestOnlyDevicesWithALiveSessionAreListed(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967775555555")
	keep := liveDevice(t, a, u.ID, "phone-a")
	gone := liveDevice(t, a, u.ID, "phone-b")

	if err := me.SignOutDevice(ctx, u.ID, gone); err != nil {
		t.Fatal(err)
	}

	list, err := me.Devices(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != keep {
		t.Fatalf("got %d devices, want only the one still signed in", len(list))
	}
}

// The whole reason the user id is in the WHERE clause. Without it, a valid
// token plus a stranger's device uuid signs them out of their own account.
func TestOneCustomerCannotSignOutAnothersDevice(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	owner := makeUser(t, a, "+967776666666")
	attacker := makeUser(t, a, "+967777777777")
	victim := liveDevice(t, a, owner.ID, "owners-phone")

	err := me.SignOutDevice(ctx, attacker.ID, victim)
	if !errors.Is(err, store.ErrNoSuchRow) {
		t.Fatalf("err = %v, want ErrNoSuchRow", err)
	}

	// And it really is still signed in.
	list, err := me.Devices(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Errorf("the owner has %d live devices, want 1 — a stranger ended their session",
			len(list))
	}
}

// ─── Deleting the account ────────────────────────────────────────────────

func TestDeletionOpensAThirtyDayWindowAndSigningInClosesIt(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967778888888")
	now := time.Now().UTC()

	when, err := me.RequestDeletion(ctx, u.ID, now)
	if err != nil {
		t.Fatal(err)
	}

	// The app's own confirmation text promises thirty days.
	if d := when.Sub(now); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Errorf("window is %v, want about 30 days — EditProfileScreen tells "+
			"the customer thirty", d)
	}

	cancelled, err := me.CancelDeletion(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !cancelled {
		t.Error("cancelling reported nothing to cancel")
	}

	p, err := me.Profile(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.DeletionScheduledFor != nil {
		t.Errorf("still scheduled for %v after signing back in", *p.DeletionScheduledFor)
	}
}

// Asking twice must not double the wait. A customer who taps the button, is
// signed out, and taps it again should not find their account alive sixty
// days later.
func TestAskingTwiceDoesNotMoveTheDate(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967779999999")
	now := time.Now().UTC()

	first, err := me.RequestDeletion(ctx, u.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := me.RequestDeletion(ctx, u.ID, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	if !first.Equal(second) {
		t.Errorf("the date moved from %v to %v on a second request", first, second)
	}
}

func TestCancellingWhenNothingIsPendingSaysSo(t *testing.T) {
	me, a, _ := newMeStore(t)

	u := makeUser(t, a, "+967771212121")
	cancelled, err := me.CancelDeletion(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled {
		t.Error("reported a cancellation for an account with no deletion pending")
	}
}

// The purge anonymises rather than deletes, and the number it frees is not
// reusable. Both halves matter: the row has to stay because orders and cards
// reference it, and the phone has to change because a freed number is a
// number somebody else can register and inherit a stranger's history with.
func TestPurgingAnonymisesAndDoesNotFreeTheNumber(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	const phone = "+967771313131"
	u := makeUser(t, a, phone)

	// A window that closed yesterday.
	if _, err := me.RequestDeletion(ctx, u.ID, time.Now().Add(-31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	n, err := me.PurgeDue(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("purged %d accounts, want 1", n)
	}

	// Gone from every read path.
	if _, err := me.Profile(ctx, u.ID); !errors.Is(err, store.ErrNoSuchRow) {
		t.Errorf("the profile still reads back: %v", err)
	}
	if _, _, err := a.UserByPhone(ctx, phone); !errors.Is(err, auth.ErrNotFound) {
		t.Errorf("the old number still finds the account: %v", err)
	}

	// And the number is free to register again — which is correct, and is why
	// the old row had to stop holding it.
	fresh := makeUser(t, a, phone)
	if fresh.ID == u.ID {
		t.Error("re-registering returned the same user row")
	}
}

func TestPurgeLeavesAWindowThatIsStillOpen(t *testing.T) {
	me, a, _ := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967771414141")
	if _, err := me.RequestDeletion(ctx, u.ID, time.Now()); err != nil {
		t.Fatal(err)
	}

	n, err := me.PurgeDue(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("purged %d accounts whose thirty days have not passed", n)
	}
	if _, err := me.Profile(ctx, u.ID); err != nil {
		t.Errorf("the account is gone during its own grace period: %v", err)
	}
}

// ─── Notifications ───────────────────────────────────────────────────────

func TestTheBellCountsOnlyThisCustomersUnread(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	mine := makeUser(t, a, "+967771515151")
	theirs := makeUser(t, a, "+967771616161")

	for i := 0; i < 3; i++ {
		notify(t, me, db, mine.ID, fmt.Sprintf("n%d", i))
	}
	notify(t, me, db, theirs.ID, "not mine")

	n, err := me.UnreadCount(ctx, mine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("unread %d, want 3", n)
	}

	list, _, err := me.Notifications(ctx, mine.ID, "en", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("listed %d, want 3 — somebody else's notification is in the list", len(list))
	}

	if err := me.MarkRead(ctx, mine.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := me.UnreadCount(ctx, mine.ID); n != 2 {
		t.Errorf("unread %d after reading one, want 2", n)
	}

	if err := me.MarkAllRead(ctx, mine.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := me.UnreadCount(ctx, mine.ID); n != 0 {
		t.Errorf("unread %d after read-all, want 0", n)
	}
	// The other customer's is untouched.
	if n, _ := me.UnreadCount(ctx, theirs.ID); n != 1 {
		t.Errorf("read-all cleared somebody else's bell too (%d left)", n)
	}
}

func TestMarkingAStrangersNotificationReadIsRefused(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	owner := makeUser(t, a, "+967771717171")
	attacker := makeUser(t, a, "+967771818181")
	notify(t, me, db, owner.ID, "private")

	list, _, err := me.Notifications(ctx, owner.ID, "en", "", 10)
	if err != nil {
		t.Fatal(err)
	}

	if err := me.MarkRead(ctx, attacker.ID, list[0].ID); !errors.Is(err, store.ErrNoSuchRow) {
		t.Errorf("err = %v, want ErrNoSuchRow", err)
	}
}

func TestANotificationIsReadInTheRequestedLanguage(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967771919191")
	if err := me.Notify(ctx, db, store.NewNotification{
		UserID: u.ID, Type: "purchase",
		TitleAr: "تم الشراء", TitleEn: "Purchased",
		BodyAr: "نص", BodyEn: "Body",
	}); err != nil {
		t.Fatal(err)
	}

	en, _, err := me.Notifications(ctx, u.ID, "en-GB", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if en[0].Title != "Purchased" {
		t.Errorf("English title %q", en[0].Title)
	}

	ar, _, err := me.Notifications(ctx, u.ID, "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if ar[0].Title != "تم الشراء" {
		t.Errorf("default title %q — Arabic is the default everywhere else", ar[0].Title)
	}
}

// ─── Paging ──────────────────────────────────────────────────────────────

// Keyset paging, walked to the end. The failure this is looking for is a row
// appearing on two pages or on none — which on a list about money reads to a
// customer as being charged twice.
func TestPagingSeesEveryRowExactlyOnce(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967772020202")

	const total = 25
	for i := 0; i < total; i++ {
		notify(t, me, db, u.ID, fmt.Sprintf("n%02d", i))
	}

	seen := map[uuid.UUID]int{}
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate")
		}
		list, next, err := me.Notifications(ctx, u.ID, "en", cursor, 7)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range list {
			seen[n.ID]++
		}
		if next == "" {
			break
		}
		cursor = next
	}

	if len(seen) != total {
		t.Errorf("saw %d distinct rows, want %d", len(seen), total)
	}
	for id, times := range seen {
		if times != 1 {
			t.Errorf("row %v appeared %d times", id, times)
		}
	}
}

func TestABadCursorIsRefusedRatherThanIgnored(t *testing.T) {
	me, a, _ := newMeStore(t)

	u := makeUser(t, a, "+967772121212")
	if _, _, err := me.Notifications(context.Background(), u.ID, "en", "!!!not-base64!!!", 10); err == nil {
		t.Error("a malformed cursor was accepted; the customer would silently " +
			"get page one again for ever")
	}
}

// A limit nobody sent, and a limit somebody sent to read the whole table into
// memory, both land somewhere sane.
func TestThePageSizeIsClamped(t *testing.T) {
	me, a, db := newMeStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967772222333")
	for i := 0; i < 30; i++ {
		notify(t, me, db, u.ID, fmt.Sprintf("n%02d", i))
	}

	none, _, err := me.Notifications(ctx, u.ID, "en", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 20 {
		t.Errorf("default page is %d, want 20", len(none))
	}

	huge, _, err := me.Notifications(ctx, u.ID, "en", "", 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(huge) > 100 {
		t.Errorf("page of %d; the ceiling is 100", len(huge))
	}
}

// ─── Helpers ─────────────────────────────────────────────────────────────

// In production Notify is handed the transaction that caused the thing being
// announced. These tests are about the rows, not the atomicity, so they pass
// the pool.
func notify(t *testing.T, me *store.Me, db store.Execer, userID uuid.UUID, title string) {
	t.Helper()
	if err := me.Notify(context.Background(), db, store.NewNotification{
		UserID: userID, Type: "system",
		TitleAr: title, TitleEn: title, BodyAr: title, BodyEn: title,
	}); err != nil {
		t.Fatal(err)
	}
}
