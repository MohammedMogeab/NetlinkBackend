package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
)

// ─── A fake store ────────────────────────────────────────────────────────

type fakeStore struct {
	pendingDeletion map[uuid.UUID]bool

	users      map[uuid.UUID]User
	byPhone    map[string]uuid.UUID
	hashes     map[uuid.UUID]string
	refresh    map[string]*StoredRefresh // keyed by hex of hash
	families   map[uuid.UUID]string      // family -> revoke reason
	devices    map[string]uuid.UUID
	challenges map[uuid.UUID]*Challenge
	sends      map[string][]time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		users:      map[uuid.UUID]User{},
		byPhone:    map[string]uuid.UUID{},
		hashes:     map[uuid.UUID]string{},
		refresh:    map[string]*StoredRefresh{},
		families:   map[uuid.UUID]string{},
		devices:    map[string]uuid.UUID{},
		challenges: map[uuid.UUID]*Challenge{},
		sends:      map[string][]time.Time{},
	}
}

func key(h []byte) string { return string(h) }

func (f *fakeStore) UserByPhone(_ context.Context, phone string) (User, string, error) {
	id, ok := f.byPhone[phone]
	if !ok {
		return User{}, "", ErrNotFound
	}
	return f.users[id], f.hashes[id], nil
}

func (f *fakeStore) UserByID(_ context.Context, id uuid.UUID) (User, error) {
	u, ok := f.users[id]
	if !ok {
		return User{}, ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) CreateUser(_ context.Context, u User, hash string) error {
	f.users[u.ID] = u
	f.byPhone[u.Phone] = u.ID
	f.hashes[u.ID] = hash
	return nil
}

func (f *fakeStore) UpdatePasswordHash(_ context.Context, id uuid.UUID, h string) error {
	f.hashes[id] = h
	return nil
}

func (f *fakeStore) CreateChallenge(_ context.Context, c Challenge) error {
	cp := c
	f.challenges[c.ID] = &cp
	f.sends[c.Phone] = append(f.sends[c.Phone], time.Now())
	return nil
}

func (f *fakeStore) ChallengeByID(_ context.Context, id uuid.UUID) (Challenge, error) {
	c, ok := f.challenges[id]
	if !ok {
		return Challenge{}, ErrNotFound
	}
	return *c, nil
}

func (f *fakeStore) ConsumeAttempt(_ context.Context, id uuid.UUID) (int, error) {
	c, ok := f.challenges[id]
	if !ok {
		return 0, ErrNotFound
	}
	c.AttemptsRemaining--
	if c.AttemptsRemaining < 0 {
		c.AttemptsRemaining = 0
	}
	return c.AttemptsRemaining, nil
}

func (f *fakeStore) ConsumeChallenge(_ context.Context, id uuid.UUID) error {
	c, ok := f.challenges[id]
	if !ok {
		return ErrNotFound
	}
	now := time.Now()
	c.ConsumedAt = &now
	return nil
}

func (f *fakeStore) RecentSends(_ context.Context, phone string, since time.Time) (int, error) {
	n := 0
	for _, at := range f.sends[phone] {
		if at.After(since) {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) UpsertDevice(_ context.Context, d Device) (uuid.UUID, error) {
	k := d.UserID.String() + "/" + d.InstallationID
	if id, ok := f.devices[k]; ok {
		return id, nil
	}
	id := uuid.New()
	f.devices[k] = id
	return id, nil
}

// A pending deletion, so Login's cancel has something to clear. The real
// store keeps this on the users table; the fake only needs to remember which
// ids are in a window.
func (f *fakeStore) CancelPendingDeletion(_ context.Context, userID uuid.UUID) (bool, error) {
	if f.pendingDeletion == nil || !f.pendingDeletion[userID] {
		return false, nil
	}
	delete(f.pendingDeletion, userID)
	return true, nil
}

func (f *fakeStore) StoreRefresh(_ context.Context, r StoredRefresh) error {
	c := r
	f.refresh[key(r.Hash)] = &c
	return nil
}

func (f *fakeStore) RefreshByHash(_ context.Context, h []byte) (StoredRefresh, error) {
	r, ok := f.refresh[key(h)]
	if !ok {
		return StoredRefresh{}, ErrNotFound
	}
	out := *r
	// A family revocation applies to every token in it.
	if _, revoked := f.families[r.FamilyID]; revoked && out.RevokedAt == nil {
		now := time.Now()
		out.RevokedAt = &now
	}
	return out, nil
}

func (f *fakeStore) MarkRefreshUsed(_ context.Context, id uuid.UUID) error {
	for _, r := range f.refresh {
		if r.ID == id {
			now := time.Now()
			r.UsedAt = &now
			return nil
		}
	}
	return ErrNotFound
}

func (f *fakeStore) RevokeFamily(_ context.Context, family uuid.UUID, reason string) error {
	f.families[family] = reason
	return nil
}

func (f *fakeStore) RevokeAllForUser(_ context.Context, user uuid.UUID, reason string) error {
	for _, r := range f.refresh {
		if r.UserID == user {
			f.families[r.FamilyID] = reason
		}
	}
	return nil
}

// ─── Setup ───────────────────────────────────────────────────────────────

type nopSender struct {
	sent []string
	// The challenge id each code was sent with. Recorded so a test can prove
	// the sender is told which challenge it is delivering, rather than only
	// that something was sent.
	challenges []uuid.UUID
}

func (n *nopSender) SendOTP(_ context.Context, _, code string, challengeID uuid.UUID) error {
	n.sent = append(n.sent, code)
	n.challenges = append(n.challenges, challengeID)
	return nil
}

const testPhone = "+967771234567"
const testPassword = "a-real-password-here"

// newService builds a service with one existing account.
func newService(t *testing.T) (*Service, *fakeStore, User) {
	svc, store, user, _ := newServiceWithSender(t)
	return svc, store, user
}

// newServiceWithSender also hands back the sender, for the tests that need
// to read the code that was "sent".
func newServiceWithSender(t *testing.T) (*Service, *fakeStore, User, *nopSender) {
	t.Helper()

	store := newFakeStore()
	issuer, err := NewIssuer(testKey)
	if err != nil {
		t.Fatal(err)
	}

	sender := &nopSender{}
	svc, err := NewService(store, issuer, sender,
		[]byte("otp-key-that-is-long-enough-here"), DefaultConfig(),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}

	hash, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}

	user := User{
		ID:     uuid.New(),
		Phone:  testPhone,
		Role:   "customer",
		Status: "active",
	}
	if err := store.CreateUser(context.Background(), user, hash); err != nil {
		t.Fatal(err)
	}

	return svc, store, user, sender
}

func login(t *testing.T, s *Service) Session {
	t.Helper()
	sess, err := s.Login(context.Background(), testPhone, testPassword,
		Device{InstallationID: "inst_1"}, AudienceApp)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	return sess
}

// ─── Login ───────────────────────────────────────────────────────────────

func TestLoginSucceeds(t *testing.T) {
	svc, _, user := newService(t)
	sess := login(t, svc)

	if sess.AccessToken == "" || sess.RefreshToken == "" {
		t.Fatal("a successful login returned no tokens")
	}
	if sess.User.ID != user.ID {
		t.Errorf("user = %s, want %s", sess.User.ID, user.ID)
	}
	if sess.ExpiresIn != 900 {
		t.Errorf("expiresIn = %d, want 900", sess.ExpiresIn)
	}
}

func TestWrongPasswordIsRejected(t *testing.T) {
	svc, _, _ := newService(t)

	_, err := svc.Login(context.Background(), testPhone, "wrong-password",
		Device{InstallationID: "inst_1"}, AudienceApp)

	if !errors.Is(err, ErrBadCredentials) {
		t.Errorf("err = %v, want ErrBadCredentials", err)
	}
}

// An unknown number and a wrong password must be indistinguishable.
// Answering differently tells an attacker which Yemeni numbers hold
// NetLink accounts. API.md section 12.3.
func TestUnknownNumberLooksLikeAWrongPassword(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	dev := Device{InstallationID: "inst_1"}

	_, errUnknown := svc.Login(ctx, "+967700000000", testPassword, dev, AudienceApp)
	_, errWrong := svc.Login(ctx, testPhone, "wrong-password", dev, AudienceApp)

	if errUnknown.Error() != errWrong.Error() {
		t.Errorf("unknown number gives %q, wrong password gives %q. "+
			"The difference reveals which numbers are registered.",
			errUnknown, errWrong)
	}
}

func TestSuspendedAccountIsRefused(t *testing.T) {
	svc, store, user := newService(t)

	u := store.users[user.ID]
	u.Status = "suspended"
	store.users[user.ID] = u

	_, err := svc.Login(context.Background(), testPhone, testPassword,
		Device{InstallationID: "inst_1"}, AudienceApp)

	if !errors.Is(err, ErrSuspended) {
		t.Errorf("err = %v, want ErrSuspended", err)
	}
}

// Signing in on a phone must not end the session on a tablet.
func TestEachLoginStartsItsOwnFamily(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()

	a, _ := svc.Login(ctx, testPhone, testPassword, Device{InstallationID: "phone"}, AudienceApp)
	b, _ := svc.Login(ctx, testPhone, testPassword, Device{InstallationID: "tablet"}, AudienceApp)

	ra, _ := store.RefreshByHash(ctx, HashRefreshToken(a.RefreshToken))
	rb, _ := store.RefreshByHash(ctx, HashRefreshToken(b.RefreshToken))

	if ra.FamilyID == rb.FamilyID {
		t.Fatal("two sign-ins share a family; signing out one device would " +
			"end the other")
	}
}

// ─── Refresh rotation ────────────────────────────────────────────────────

func TestRefreshRotates(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	first := login(t, svc)

	second, err := svc.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}

	if second.RefreshToken == first.RefreshToken {
		t.Fatal("the refresh token did not change; it is not being rotated")
	}
	if second.AccessToken == "" {
		t.Fatal("no new access token")
	}
}

func TestTheNewTokenWorksAndTheOldOneDoesNot(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	first := login(t, svc)
	second, err := svc.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}

	// The old one is dead.
	if _, err := svc.Refresh(ctx, first.RefreshToken); !errors.Is(err, ErrRefreshRejected) {
		t.Errorf("reusing the old token gave %v, want ErrRefreshRejected", err)
	}

	// And so is the new one, because reuse revoked the whole family.
	if _, err := svc.Refresh(ctx, second.RefreshToken); !errors.Is(err, ErrRefreshRejected) {
		t.Errorf("the family was not revoked: %v", err)
	}
}

// The heart of it.
//
// Rotation alone cannot detect theft. If the attacker refreshes first, the
// customer's next refresh just fails, they sign in again, and the attacker
// keeps a working session nobody notices.
//
// The second use of any token is the only visible signal, and it must end
// both sides.
func TestAStolenTokenEndsBothSessions(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()

	// The customer signs in. An attacker copies the refresh token.
	customer := login(t, svc)
	stolen := customer.RefreshToken

	// The attacker gets there first and now holds a working session.
	attacker, err := svc.Refresh(ctx, stolen)
	if err != nil {
		t.Fatalf("setup: the attacker's refresh failed: %v", err)
	}

	// The customer's app refreshes with the token it still has. This is
	// the moment the theft becomes visible.
	if _, err := svc.Refresh(ctx, stolen); !errors.Is(err, ErrRefreshRejected) {
		t.Fatalf("the customer's refresh gave %v, want rejection", err)
	}

	// The attacker's session must be dead too. If only the customer is
	// thrown out, the thief keeps the account.
	if _, err := svc.Refresh(ctx, attacker.RefreshToken); !errors.Is(err, ErrRefreshRejected) {
		t.Fatal("the attacker still holds a working session. Rotation " +
			"without family revocation throws out the victim and keeps " +
			"the thief.")
	}

	// And it is recorded as theft, not as an ordinary rotation.
	r, _ := store.RefreshByHash(ctx, HashRefreshToken(stolen))
	if reason := store.families[r.FamilyID]; reason != "reuse_detected" {
		t.Errorf("revoke reason = %q, want reuse_detected", reason)
	}
}

// One stolen session must not sign the customer out everywhere.
func TestRevokingOneFamilyLeavesTheOthersAlone(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	phone, _ := svc.Login(ctx, testPhone, testPassword, Device{InstallationID: "phone"}, AudienceApp)
	tablet, _ := svc.Login(ctx, testPhone, testPassword, Device{InstallationID: "tablet"}, AudienceApp)

	// The phone's token is stolen and reused.
	if _, err := svc.Refresh(ctx, phone.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refresh(ctx, phone.RefreshToken); !errors.Is(err, ErrRefreshRejected) {
		t.Fatal("expected the reuse to be rejected")
	}

	// The tablet is a different family and keeps working.
	if _, err := svc.Refresh(ctx, tablet.RefreshToken); err != nil {
		t.Errorf("the tablet's session was ended too: %v", err)
	}
}

func TestExpiredRefreshIsRejected(t *testing.T) {
	svc, store, _ := newService(t)
	ctx := context.Background()

	sess := login(t, svc)

	r := store.refresh[key(HashRefreshToken(sess.RefreshToken))]
	r.ExpiresAt = time.Now().Add(-time.Hour)

	if _, err := svc.Refresh(ctx, sess.RefreshToken); !errors.Is(err, ErrRefreshRejected) {
		t.Errorf("err = %v, want ErrRefreshRejected", err)
	}
}

func TestUnknownRefreshIsRejected(t *testing.T) {
	svc, _, _ := newService(t)

	_, err := svc.Refresh(context.Background(), "not-a-real-token")
	if !errors.Is(err, ErrRefreshRejected) {
		t.Errorf("err = %v, want ErrRefreshRejected", err)
	}
}

func TestRefreshRefusedForASuspendedAccount(t *testing.T) {
	svc, store, user := newService(t)
	ctx := context.Background()

	sess := login(t, svc)

	u := store.users[user.ID]
	u.Status = "suspended"
	store.users[user.ID] = u

	if _, err := svc.Refresh(ctx, sess.RefreshToken); !errors.Is(err, ErrSuspended) {
		t.Errorf("err = %v, want ErrSuspended", err)
	}
}

// ─── Logout ──────────────────────────────────────────────────────────────

func TestLogoutEndsTheSession(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	sess := login(t, svc)

	if err := svc.Logout(ctx, sess.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refresh(ctx, sess.RefreshToken); !errors.Is(err, ErrRefreshRejected) {
		t.Errorf("the session survived logout: %v", err)
	}
}

// The client clears its own tokens regardless, so logout must never fail
// from its point of view.
func TestLogoutWithAnUnknownTokenSucceeds(t *testing.T) {
	svc, _, _ := newService(t)

	if err := svc.Logout(context.Background(), "not-a-real-token"); err != nil {
		t.Errorf("logout with an unknown token failed: %v", err)
	}
}

// A customer changing their password after a scare expects it to throw
// everyone else out. API.md section 3.7 requires it on reset.
func TestRevokeEverythingEndsAllDevices(t *testing.T) {
	svc, _, user := newService(t)
	ctx := context.Background()

	phone, _ := svc.Login(ctx, testPhone, testPassword, Device{InstallationID: "phone"}, AudienceApp)
	tablet, _ := svc.Login(ctx, testPhone, testPassword, Device{InstallationID: "tablet"}, AudienceApp)

	if err := svc.RevokeEverything(ctx, user.ID, "password_change"); err != nil {
		t.Fatal(err)
	}

	for name, tok := range map[string]string{
		"phone":  phone.RefreshToken,
		"tablet": tablet.RefreshToken,
	} {
		if _, err := svc.Refresh(ctx, tok); !errors.Is(err, ErrRefreshRejected) {
			t.Errorf("%s still has a working session: %v", name, err)
		}
	}
}

// ─── Password upgrade ────────────────────────────────────────────────────

// A password stored under old, weaker parameters is upgraded at the next
// sign-in, while we have the plaintext. Otherwise raising the cost only
// protects people who sign up afterwards.
func TestWeakHashIsUpgradedOnLogin(t *testing.T) {
	svc, store, user := newService(t)
	ctx := context.Background()

	// A hash that still verifies, but under weaker parameters than we use
	// now. Built here rather than pasted, so it stays valid.
	weak, err := hashWith(testPassword, 4*1024, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	store.hashes[user.ID] = weak

	if !NeedsRehash(weak) {
		t.Fatal("setup: the weak hash does not report needing a rehash")
	}

	// Signing in must still work...
	if _, err := svc.Login(ctx, testPhone, testPassword,
		Device{InstallationID: "inst_1"}, AudienceApp); err != nil {
		t.Fatalf("login with an old hash failed: %v", err)
	}

	// ...and must have replaced the stored hash with a current one.
	//
	// Without this, raising the cost only ever protects people who sign up
	// afterwards, and the oldest accounts stay the weakest forever.
	if store.hashes[user.ID] == weak {
		t.Fatal("the weak hash was not upgraded at sign-in")
	}
	if NeedsRehash(store.hashes[user.ID]) {
		t.Error("the replacement hash is still weak")
	}

	// And the customer can sign in again with the same password.
	if _, err := svc.Login(ctx, testPhone, testPassword,
		Device{InstallationID: "inst_1"}, AudienceApp); err != nil {
		t.Errorf("login after the upgrade failed: %v", err)
	}
}
