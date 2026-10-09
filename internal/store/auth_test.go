package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

func newAuthStore(t *testing.T) *store.Auth {
	t.Helper()
	pool := testDB(t)

	// These tests own the auth tables.
	if _, err := pool.Exec(context.Background(),
		`TRUNCATE refresh_tokens, otp_challenges, devices, users CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return store.New(pool).Auth()
}

func makeUser(t *testing.T, a *store.Auth, phone string) auth.User {
	t.Helper()

	u := auth.User{
		ID:        id(),
		Phone:     phone,
		FullName:  "Test Person",
		Role:      "customer",
		Locale:    "ar",
		Status:    "active",
		CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	if err := a.CreateUser(context.Background(), u, "$argon2id$fake"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return u
}

// ─── Users ───────────────────────────────────────────────────────────────

func TestCreateAndReadUser(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	want := makeUser(t, a, "+967771111111")

	got, hash, err := a.UserByPhone(ctx, want.Phone)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != want.ID || got.Phone != want.Phone || got.Role != "customer" {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if hash != "$argon2id$fake" {
		t.Errorf("hash = %q", hash)
	}

	byID, err := a.UserByID(ctx, want.ID)
	if err != nil {
		t.Fatal(err)
	}
	if byID.Phone != want.Phone {
		t.Errorf("UserByID gave %q", byID.Phone)
	}
}

func TestUnknownPhoneIsNotFound(t *testing.T) {
	a := newAuthStore(t)

	_, _, err := a.UserByPhone(context.Background(), "+967700000000")
	if !errors.Is(err, auth.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// The phone number is the account, so two people must never hold one.
func TestTheSameNumberCannotRegisterTwice(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	const phone = "+967772222222"
	makeUser(t, a, phone)

	err := a.CreateUser(ctx, auth.User{
		ID: id(), Phone: phone, Role: "customer", Locale: "ar",
		Status: "active", CreatedAt: time.Now(),
	}, "$argon2id$other")

	if !errors.Is(err, auth.ErrPhoneTaken) {
		t.Errorf("err = %v, want ErrPhoneTaken", err)
	}
}

// ─── OTP attempts ────────────────────────────────────────────────────────

// The decrement must happen in the database. Five requests arriving together
// must not each read "3 left" and all be allowed.
func TestAttemptsCannotBeSpentTwice(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	c := auth.Challenge{
		ID: id(), Purpose: "register", Phone: "+967773333333",
		CodeHash: []byte("hash"), AttemptsRemaining: 5,
		ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	if err := a.CreateChallenge(ctx, c); err != nil {
		t.Fatal(err)
	}

	const tries = 20

	var (
		start = make(chan struct{})
		wg    sync.WaitGroup
		mu    sync.Mutex
		seen  = map[int]int{}
	)

	for i := 0; i < tries; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start

			left, err := a.ConsumeAttempt(ctx, c.ID)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				seen[left]++
			}
		}()
	}

	close(start)
	wg.Wait()

	// Every caller must have seen a different remaining count on the way
	// down. Two seeing the same number means one attempt was spent twice.
	for left, n := range seen {
		if left > 0 && n > 1 {
			t.Errorf("%d callers were told %d attempts remained; "+
				"an attempt was given away twice", n, left)
		}
	}

	got, err := a.ChallengeByID(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AttemptsRemaining != 0 {
		t.Errorf("attempts_remaining = %d, want 0", got.AttemptsRemaining)
	}
}

func TestConsumeChallengeIsFinal(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	c := auth.Challenge{
		ID: id(), Purpose: "register", Phone: "+967774444444",
		CodeHash: []byte("hash"), AttemptsRemaining: 5,
		ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	if err := a.CreateChallenge(ctx, c); err != nil {
		t.Fatal(err)
	}

	if err := a.ConsumeChallenge(ctx, c.ID); err != nil {
		t.Fatal(err)
	}

	got, _ := a.ChallengeByID(ctx, c.ID)
	if got.ConsumedAt == nil {
		t.Fatal("the challenge was not marked consumed")
	}
	first := *got.ConsumedAt

	// Consuming again must not move the timestamp, or a second use would
	// look like the first.
	if err := a.ConsumeChallenge(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = a.ChallengeByID(ctx, c.ID)
	if !got.ConsumedAt.Equal(first) {
		t.Error("consuming twice moved the timestamp")
	}
}

// Counted across every challenge for the number, or somebody could reset
// the hourly limit by starting a new registration.
func TestRecentSendsCountsAcrossChallenges(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	const phone = "+967775555555"

	for i := 0; i < 3; i++ {
		if err := a.CreateChallenge(ctx, auth.Challenge{
			ID: id(), Purpose: "register", Phone: phone,
			CodeHash: []byte("hash"), AttemptsRemaining: 5,
			ExpiresAt: time.Now().Add(5 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}

	n, err := a.RecentSends(ctx, phone, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("RecentSends = %d, want 3", n)
	}

	// A different number is unaffected.
	n, _ = a.RecentSends(ctx, "+967776666666", time.Now().Add(-time.Hour))
	if n != 0 {
		t.Errorf("another number reported %d sends", n)
	}
}

// ─── Devices ─────────────────────────────────────────────────────────────

// Reinstalling the app must not fill the customer's device list with
// duplicates of the same phone.
func TestDeviceUpsert(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967777777777")

	first, err := a.UpsertDevice(ctx, auth.Device{
		UserID: u.ID, InstallationID: "inst_1", Name: "Galaxy A14",
		Platform: "android",
	})
	if err != nil {
		t.Fatal(err)
	}

	second, err := a.UpsertDevice(ctx, auth.Device{
		UserID: u.ID, InstallationID: "inst_1", Name: "Galaxy A14",
		Platform: "android", AppVersion: "1.1.0",
	})
	if err != nil {
		t.Fatal(err)
	}

	if first != second {
		t.Errorf("the same installation produced two devices: %s and %s",
			first, second)
	}
}

// ─── Refresh tokens ──────────────────────────────────────────────────────

func storeToken(t *testing.T, a *store.Auth, userID, family uuid.UUID,
	hash []byte) uuid.UUID {

	t.Helper()
	tokenID := id()

	if err := a.StoreRefresh(context.Background(), auth.StoredRefresh{
		ID: tokenID, FamilyID: family, UserID: userID, Hash: hash,
		// Audience is NOT NULL with a CHECK, so it has to be a real one.
		// The empty string a zero-value struct carries is refused by the
		// database — which is the constraint working, and is how these
		// fixtures found out about it.
		Audience:  auth.AudienceApp,
		ExpiresAt: time.Now().Add(90 * 24 * time.Hour),
	}); err != nil {
		t.Fatalf("StoreRefresh: %v", err)
	}
	return tokenID
}

// The race that matters. Two requests arrive with the same refresh token —
// a genuine retry on a bad connection, or a thief racing the customer.
// Exactly one may win, and the loser must be treated as a reuse.
func TestOnlyOneExchangeOfARefreshTokenWins(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967778888888")
	tokenID := storeToken(t, a, u.ID, id(), []byte("token-hash-race"))

	const callers = 20

	var (
		start = make(chan struct{})
		wg    sync.WaitGroup
		mu    sync.Mutex
		won   int
		lost  int
	)

	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start

			err := a.MarkRefreshUsed(ctx, tokenID)

			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				won++
			case errors.Is(err, auth.ErrRefreshRejected):
				lost++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}

	close(start)
	wg.Wait()

	if won != 1 {
		t.Fatalf("%d callers exchanged the same refresh token. "+
			"Exactly one may.", won)
	}
	if lost != callers-1 {
		t.Errorf("%d callers were rejected, want %d", lost, callers-1)
	}
}

func TestRevokeFamilyEndsEveryTokenInIt(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967779999999")
	family := id()

	hashes := [][]byte{[]byte("fam-1"), []byte("fam-2"), []byte("fam-3")}
	for _, h := range hashes {
		storeToken(t, a, u.ID, family, h)
	}

	// A token from a different sign-in must survive.
	other := []byte("other-family")
	storeToken(t, a, u.ID, id(), other)

	if err := a.RevokeFamily(ctx, family, "reuse_detected"); err != nil {
		t.Fatal(err)
	}

	for _, h := range hashes {
		r, err := a.RefreshByHash(ctx, h)
		if err != nil {
			t.Fatal(err)
		}
		if r.RevokedAt == nil {
			t.Errorf("a token in the revoked family is still live")
		}
	}

	r, err := a.RefreshByHash(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	if r.RevokedAt != nil {
		t.Error("a token from another sign-in was revoked too. " +
			"One stolen session must not sign the customer out everywhere.")
	}
}

func TestRevokeAllForUser(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967771010101")
	mine := [][]byte{[]byte("mine-1"), []byte("mine-2")}
	for _, h := range mine {
		storeToken(t, a, u.ID, id(), h) // different families
	}

	other := makeUser(t, a, "+967771020202")
	theirs := []byte("theirs-1")
	storeToken(t, a, other.ID, id(), theirs)

	if err := a.RevokeAllForUser(ctx, u.ID, "password_reset"); err != nil {
		t.Fatal(err)
	}

	for _, h := range mine {
		r, _ := a.RefreshByHash(ctx, h)
		if r.RevokedAt == nil {
			t.Error("a session survived a password reset")
		}
	}

	r, _ := a.RefreshByHash(ctx, theirs)
	if r.RevokedAt != nil {
		t.Error("another customer's session was revoked")
	}
}

func TestUnknownRefreshIsNotFound(t *testing.T) {
	a := newAuthStore(t)

	_, err := a.RefreshByHash(context.Background(), []byte("no-such-token"))
	if !errors.Is(err, auth.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// An expired used token is kept for a while, because the family is what
// detects theft: deleting it the moment it expires would turn a detectable
// reuse into an unknown token.
func TestPurgeKeepsRecentlyExpiredTokens(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967771030303")

	recent := []byte("expired-yesterday")
	if err := a.StoreRefresh(ctx, auth.StoredRefresh{
		ID: id(), FamilyID: id(), UserID: u.ID, Hash: recent,
		Audience:  auth.AudienceApp,
		ExpiresAt: time.Now().Add(-24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	ancient := []byte("expired-long-ago")
	if err := a.StoreRefresh(ctx, auth.StoredRefresh{
		ID: id(), FamilyID: id(), UserID: u.ID, Hash: ancient,
		Audience:  auth.AudienceApp,
		ExpiresAt: time.Now().Add(-100 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := a.PurgeExpired(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	if _, err := a.RefreshByHash(ctx, recent); err != nil {
		t.Error("a token that expired yesterday was purged; a reuse of it " +
			"would now look like an unknown token instead of theft")
	}
	if _, err := a.RefreshByHash(ctx, ancient); !errors.Is(err, auth.ErrNotFound) {
		t.Error("a token that expired months ago was kept")
	}
}

// ─── The audience survives the database ──────────────────────────────────

// StoreRefresh and RefreshByHash each name their columns by hand, in two
// separate string literals. A column added to one and not the other, or
// scanned into the wrong field, compiles and passes every test that uses the
// in-memory fake — and then Refresh reads an audience that is not the one that
// was written.
//
// Which would be the quiet version of the bug audience.go exists to prevent:
// a session minted for the phone app coming back as something else.
func TestTheAudienceIsWhatComesBackOutOfPostgres(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967771010101")

	for i, want := range []string{
		auth.AudienceApp, auth.AudienceConsole, auth.AudienceOperator,
	} {
		hash := []byte(fmt.Sprintf("audience-round-trip-%d", i))

		if err := a.StoreRefresh(ctx, auth.StoredRefresh{
			ID: id(), FamilyID: id(), UserID: u.ID, Hash: hash,
			Audience:  want,
			ExpiresAt: time.Now().Add(90 * 24 * time.Hour),
		}); err != nil {
			t.Fatalf("StoreRefresh(%q): %v", want, err)
		}

		got, err := a.RefreshByHash(ctx, hash)
		if err != nil {
			t.Fatalf("RefreshByHash(%q): %v", want, err)
		}
		if got.Audience != want {
			t.Errorf("stored audience %q, read back %q", want, got.Audience)
		}

		// The neighbouring fields too: a mis-ordered Scan would shift every
		// column after the one that was inserted, and the audience happening
		// to be right says nothing about the rest of the row.
		if got.UserID != u.ID {
			t.Errorf("user id came back as %v, want %v — the Scan order in "+
				"RefreshByHash does not match the SELECT", got.UserID, u.ID)
		}
		if got.ExpiresAt.IsZero() || got.UsedAt != nil || got.RevokedAt != nil {
			t.Errorf("a fresh row read back as expires=%v used=%v revoked=%v",
				got.ExpiresAt, got.UsedAt, got.RevokedAt)
		}
	}
}

// The database refuses an audience that is not one of the three.
//
// internal/auth is what decides policy, but this column outlives any
// particular Go build: a row written by a future tool, a hand-run UPDATE
// during an incident, or a restored backup must not be able to invent a
// fourth audience that RequireAudience has never heard of.
func TestPostgresRefusesAnAudienceThatIsNotOneOfTheThree(t *testing.T) {
	a := newAuthStore(t)
	ctx := context.Background()

	u := makeUser(t, a, "+967771020202")

	for _, bad := range []string{"", "web", "APP", "root"} {
		err := a.StoreRefresh(ctx, auth.StoredRefresh{
			ID: id(), FamilyID: id(), UserID: u.ID,
			Hash:      []byte("bad-audience-" + bad),
			Audience:  bad,
			ExpiresAt: time.Now().Add(time.Hour),
		})
		if err == nil {
			t.Errorf("the database accepted audience %q", bad)
		}
	}
}
