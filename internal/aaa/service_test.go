package aaa

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// ─── A fake store, so these tests need no database ───────────────────────

type fakeStore struct {
	router Router
	rec    CardRecord
	noCard bool

	leaseGranted bool
	leaseHeldBy  uuid.UUID

	activated   bool
	activatedAt time.Time
	validity    time.Duration

	expired       bool
	expiredReason domain.ExpireReason
}

func (f *fakeStore) RouterByNAS(_ context.Context, nas string) (Router, error) {
	if f.router.NASIdentifier != nas {
		return Router{}, ErrRouterNotFound
	}
	return f.router, nil
}

func (f *fakeStore) CardByLookup(_ context.Context, _ []byte) (CardRecord, error) {
	if f.noCard {
		return CardRecord{}, ErrCardNotFound
	}
	return f.rec, nil
}

func (f *fakeStore) AcquireLease(_ context.Context, _, _, _ uuid.UUID,
	_ Allowance, now time.Time) (LeaseResult, error) {
	if !f.leaseGranted {
		return LeaseResult{Granted: false, HeldBy: f.leaseHeldBy}, nil
	}
	return LeaseResult{Granted: true, FencingToken: 1, ExpiresAt: now.Add(10 * time.Minute)}, nil
}

func (f *fakeStore) ReleaseLease(context.Context, uuid.UUID, int64) error { return nil }

func (f *fakeStore) ActivateCard(_ context.Context, _ uuid.UUID, at time.Time,
	v time.Duration) error {
	f.activated, f.activatedAt, f.validity = true, at, v
	return nil
}

func (f *fakeStore) ExpireCard(_ context.Context, _ uuid.UUID,
	r domain.ExpireReason, _ time.Time) error {
	f.expired, f.expiredReason = true, r
	return nil
}

func (f *fakeStore) OpenSession(context.Context, SessionOpen) (uuid.UUID, error) {
	return uuid.New(), nil
}
func (f *fakeStore) SessionCounters(context.Context, uuid.UUID, string) (
	domain.SessionCounters, uuid.UUID, bool, error) {
	return domain.SessionCounters{}, uuid.Nil, false, nil
}
func (f *fakeStore) ApplyUsage(context.Context, Usage) error { return nil }
func (f *fakeStore) CloseSession(context.Context, uuid.UUID, string, time.Time) error {
	return nil
}

// ─── Setup ───────────────────────────────────────────────────────────────

const testCode = "NLAHMED0000"

var (
	svcNow   = time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	routerID = uuid.MustParse("aaaaaaaa-0000-0000-0000-000000000001")
	otherRtr = uuid.MustParse("bbbbbbbb-0000-0000-0000-000000000002")
	operator = uuid.MustParse("cccccccc-0000-0000-0000-000000000003")
	fiveGiB  = int64(5) << 30
	oneGiB   = int64(1) << 30
)

func ptr[T any](v T) *T { return &v }

func newService(t *testing.T, f *fakeStore) *Service {
	t.Helper()

	h, err := code.NewHasher([]byte("a-test-key-that-is-long-enough-32"))
	if err != nil {
		t.Fatal(err)
	}

	s := New(f, h, NewLimiter(DefaultLimits(), nil), DefaultConfig(),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.now = func() time.Time { return svcNow }
	return s
}

// goodStore is a card that should connect.
func goodStore(t *testing.T) *fakeStore {
	t.Helper()

	h, _ := code.NewHasher([]byte("a-test-key-that-is-long-enough-32"))

	return &fakeStore{
		router: Router{
			ID:            routerID,
			OperatorID:    operator,
			NASIdentifier: "R1",
			Live:          true,
		},
		leaseGranted: true,
		rec: CardRecord{
			CardID:  uuid.New(),
			CodeMac: h.Mac(testCode),
			Card: domain.Card{
				Status:        domain.CardActive,
				ActivatedAt:   ptr(svcNow.Add(-48 * time.Hour)),
				ExpiresAt:     ptr(svcNow.Add(120 * time.Hour)),
				PackageActive: true,
			},
			Balance: domain.Balance{
				DataEntitled:    ptr(fiveGiB),
				DataUsed:        oneGiB,
				ValiditySeconds: 7 * 24 * 3600,
				UploadBps:       2_000_000,
				DownloadBps:     4_000_000,
			},
		},
	}
}

func authorize(t *testing.T, s *Service, login string) AuthResponse {
	t.Helper()
	resp, err := s.Authorize(context.Background(), AuthRequest{
		Login:         login,
		Password:      testCode,
		NASIdentifier: "R1",
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	return resp
}

// ─── Tests ───────────────────────────────────────────────────────────────

func TestAcceptsAGoodCard(t *testing.T) {
	f := goodStore(t)
	resp := authorize(t, newService(t, f), testCode+"@free")

	if !resp.Accept {
		t.Fatalf("rejected: %s", resp.Reason)
	}
	if resp.RateLimit != "2M/4M" {
		t.Errorf("RateLimit = %q, want 2M/4M", resp.RateLimit)
	}
	if resp.InterimInterval != time.Minute {
		t.Errorf("InterimInterval = %v, want 1m", resp.InterimInterval)
	}
}

// One code works at every hotspot. The realm must not change the answer.
func TestRealmDoesNotChangeTheAnswer(t *testing.T) {
	for _, login := range []string{
		testCode,
		testCode + "@free",
		testCode + "@main",
		testCode + "@r2",
	} {
		f := goodStore(t)
		if resp := authorize(t, newService(t, f), login); !resp.Accept {
			t.Errorf("%q was rejected: %s", login, resp.Reason)
		}
	}
}

func TestWrongCodeIsRejected(t *testing.T) {
	f := goodStore(t)
	s := newService(t, f)

	resp, err := s.Authorize(context.Background(), AuthRequest{
		Login:         testCode,
		Password:      "NLWRONG99",
		NASIdentifier: "R1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accept {
		t.Error("a wrong code was accepted")
	}
}

func TestUnknownCodeIsRejected(t *testing.T) {
	f := goodStore(t)
	f.noCard = true

	if resp := authorize(t, newService(t, f), testCode); resp.Accept {
		t.Error("an unknown code was accepted")
	}
}

func TestPacketFromAnUnknownRouterIsRejected(t *testing.T) {
	f := goodStore(t)
	s := newService(t, f)

	resp, err := s.Authorize(context.Background(), AuthRequest{
		Login:         testCode,
		Password:      testCode,
		NASIdentifier: "R99", // not in our records
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accept {
		t.Error("a packet from an unknown router was accepted")
	}
}

// A router that has not passed its checks, including the walled garden test,
// must not serve customers.
func TestRouterThatIsNotLiveIsRejected(t *testing.T) {
	f := goodStore(t)
	f.router.Live = false

	if resp := authorize(t, newService(t, f), testCode); resp.Accept {
		t.Error("a router that is not live served a customer")
	}
}

// ─── The 4 GB fix, end to end ────────────────────────────────────────────

func TestDataLimitIsSplitAcrossBothAttributes(t *testing.T) {
	f := goodStore(t)
	// 5 GiB entitled, 1 GiB used → 4 GiB left, which does not fit in a
	// single 32-bit attribute.
	resp := authorize(t, newService(t, f), testCode)

	if !resp.Accept {
		t.Fatalf("rejected: %s", resp.Reason)
	}
	if !resp.SendDataLimit {
		t.Fatal("SendDataLimit is false for a limited package")
	}

	got := domain.CombineCounter(resp.DataLimitLow, resp.DataLimitGigawords)
	if want := fiveGiB - oneGiB; got != want {
		t.Errorf("the two attributes rebuild to %d, want %d", got, want)
	}
	if resp.DataLimitGigawords == 0 {
		t.Error("Gigawords is 0 for a 4 GiB quota; the router would get a " +
			"wrapped, much smaller number and cut the customer off early")
	}
}

func TestUnlimitedPackageSendsNoDataLimit(t *testing.T) {
	f := goodStore(t)
	f.rec.Balance.DataEntitled = nil // unlimited
	f.rec.Balance.DataUsed = 900 * oneGiB

	resp := authorize(t, newService(t, f), testCode)

	if !resp.Accept {
		t.Fatalf("an unlimited card was rejected: %s", resp.Reason)
	}
	if resp.SendDataLimit {
		t.Error("a data limit was sent for an unlimited package; " +
			"the customer would be cut off immediately")
	}
}

// ─── Limits ──────────────────────────────────────────────────────────────

func TestNoDataLeftRejectsAndExpiresTheCard(t *testing.T) {
	f := goodStore(t)
	f.rec.Balance.DataUsed = fiveGiB

	resp := authorize(t, newService(t, f), testCode)

	if resp.Accept {
		t.Fatal("a card with no data was accepted")
	}
	if !f.expired {
		t.Error("the card was not moved to expired")
	}
	if f.expiredReason != domain.ExpiredByData {
		t.Errorf("expire reason = %q, want data", f.expiredReason)
	}
}

// ─── One session at a time ───────────────────────────────────────────────

func TestCardInUseAtAnotherRouterIsRejected(t *testing.T) {
	f := goodStore(t)
	f.leaseGranted = false
	f.leaseHeldBy = otherRtr

	resp := authorize(t, newService(t, f), testCode)

	if resp.Accept {
		t.Fatal("the same card connected in two places at once")
	}
	if resp.Reason != domain.ReasonInUseElsewhere {
		t.Errorf("reason = %q, want in_use_elsewhere", resp.Reason)
	}
}

// ─── Activation ──────────────────────────────────────────────────────────

func TestFirstLoginStartsValidity(t *testing.T) {
	f := goodStore(t)
	f.rec.Card.Status = domain.CardUnused
	f.rec.Card.ActivatedAt = nil
	f.rec.Card.ExpiresAt = nil

	resp := authorize(t, newService(t, f), testCode)

	if !resp.Accept {
		t.Fatalf("an unused card was rejected: %s", resp.Reason)
	}
	if !f.activated {
		t.Fatal("the card was not activated on its first login")
	}
	if !f.activatedAt.Equal(svcNow) {
		t.Errorf("activated at %v, want %v", f.activatedAt, svcNow)
	}
	if want := 7 * 24 * time.Hour; f.validity != want {
		t.Errorf("validity = %v, want %v", f.validity, want)
	}
}

func TestAnAlreadyActiveCardIsNotActivatedAgain(t *testing.T) {
	f := goodStore(t)
	authorize(t, newService(t, f), testCode)

	if f.activated {
		t.Error("an already active card was activated again; " +
			"its expiry date would be pushed forward on every login")
	}
}

// ─── Rate limiting ───────────────────────────────────────────────────────

func TestRepeatedWrongCodesAreLockedOut(t *testing.T) {
	f := goodStore(t)
	f.noCard = true
	s := newService(t, f)

	for i := 0; i < 5; i++ {
		authorize(t, s, testCode)
	}

	// The sixth attempt must be refused by the limiter, before any query.
	f.noCard = false // even with the card now present
	if resp := authorize(t, s, testCode); resp.Accept {
		t.Error("a code was accepted after 5 failed attempts; it must be locked out")
	}
}

// A customer who has run out of data is a paying customer, not an attacker.
// Their code must never be locked out for it.
func TestRunningOutOfDataDoesNotLockTheCodeOut(t *testing.T) {
	f := goodStore(t)
	f.rec.Balance.DataUsed = fiveGiB
	s := newService(t, f)

	for i := 0; i < 10; i++ {
		authorize(t, s, testCode)
	}

	// Now they top up.
	f.rec.Balance.DataUsed = 0
	f.rec.Card.Status = domain.CardActive
	f.expired = false

	if resp := authorize(t, s, testCode); !resp.Accept {
		t.Errorf("after topping up, the customer was still refused: %s. "+
			"Running out of data must not count towards the lockout.", resp.Reason)
	}
}

// ─── Formatting ──────────────────────────────────────────────────────────

func TestRateLimitFormat(t *testing.T) {
	cases := []struct {
		up, down int64
		want     string
	}{
		{2_000_000, 4_000_000, "2M/4M"},
		{512_000, 1_000_000, "512k/1M"},
		{2_000_000, 3_000_000, "2M/3M"},
		{1_500_000, 3_000_000, "1500k/3M"},
	}
	for _, tc := range cases {
		if got := rateLimit(tc.up, tc.down); got != tc.want {
			t.Errorf("rateLimit(%d, %d) = %q, want %q", tc.up, tc.down, got, tc.want)
		}
	}
}
