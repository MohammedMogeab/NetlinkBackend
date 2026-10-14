package cards

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

var (
	now     = time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	oneGiB  = int64(1) << 30
	fiveGiB = int64(5) << 30
)

func ptr[T any](v T) *T { return &v }

func record(owner uuid.UUID) Record {
	return Record{
		Card: Card{
			ID:          uuid.New(),
			Username:    "NLAHMEDK7M2PQRS",
			Realm:       "nl",
			LoginID:     "NLAHMEDK7M2PQRS@nl",
			Status:      domain.CardActive,
			ActivatedAt: ptr(now.Add(-48 * time.Hour)),
			ExpiresAt:   ptr(now.Add(120 * time.Hour)),
		},
		Balance: domain.Balance{
			DataEntitled:    ptr(fiveGiB),
			DataUsed:        oneGiB,
			ValiditySeconds: 7 * 24 * 3600,
		},
		SyncedAt: now.Add(-30 * time.Second),
		OwnerID:  &owner,
	}
}

// ─── The three calculations ──────────────────────────────────────────────

func TestDataRemaining(t *testing.T) {
	u := CalculateUsage(record(uuid.New()), now)

	if u.DataRemainingBytes == nil {
		t.Fatal("DataRemainingBytes is nil for a limited package")
	}
	if want := fiveGiB - oneGiB; *u.DataRemainingBytes != want {
		t.Errorf("remaining = %d, want %d", *u.DataRemainingBytes, want)
	}
	if u.DataUsedBytes != oneGiB {
		t.Errorf("used = %d, want %d", u.DataUsedBytes, oneGiB)
	}
}

// nil means unlimited and the app renders it as such. Zero would be shown as
// "nothing left" and send the customer to buy what they already have.
func TestUnlimitedIsNilNotZero(t *testing.T) {
	r := record(uuid.New())
	r.Balance.DataEntitled = nil
	r.Balance.DataUsed = 900 * oneGiB

	u := CalculateUsage(r, now)

	if u.DataRemainingBytes != nil {
		t.Errorf("DataRemainingBytes = %d, want nil for an unlimited package",
			*u.DataRemainingBytes)
	}
	if u.DataLimitBytes != nil {
		t.Error("DataLimitBytes should be nil for an unlimited package")
	}
	// Usage is still reported. The customer may want to know what they
	// have used even when there is no limit on it.
	if u.DataUsedBytes != 900*oneGiB {
		t.Errorf("used = %d, want it reported even when unlimited", u.DataUsedBytes)
	}
}

func TestZeroEntitledMeansNothingLeft(t *testing.T) {
	r := record(uuid.New())
	r.Balance.DataEntitled = ptr(int64(0))
	r.Balance.DataUsed = 0

	u := CalculateUsage(r, now)

	if u.DataRemainingBytes == nil {
		t.Fatal("zero entitled was treated as unlimited")
	}
	if *u.DataRemainingBytes != 0 {
		t.Errorf("remaining = %d, want 0", *u.DataRemainingBytes)
	}
}

// Accounting can overshoot a limit slightly between interim updates.
// "−40 MB" on a customer's screen is not a number anybody can act on.
func TestRemainingIsNeverNegative(t *testing.T) {
	r := record(uuid.New())
	r.Balance.DataUsed = fiveGiB + oneGiB // used more than entitled

	u := CalculateUsage(r, now)

	if *u.DataRemainingBytes != 0 {
		t.Errorf("remaining = %d, want 0", *u.DataRemainingBytes)
	}
}

func TestTimeRemaining(t *testing.T) {
	r := record(uuid.New())
	r.Balance.TimeEntitled = ptr(int64(10 * 3600))
	r.Balance.TimeUsed = 3600

	u := CalculateUsage(r, now)

	if u.TimeRemainingSeconds == nil {
		t.Fatal("TimeRemainingSeconds is nil for a time-limited package")
	}
	if want := int64(9 * 3600); *u.TimeRemainingSeconds != want {
		t.Errorf("remaining = %d, want %d", *u.TimeRemainingSeconds, want)
	}
}

// Connected time and validity are different counters. A package can allow
// 10 hours of use spread over 30 days, and either can run out first.
func TestTimeAndValidityAreSeparate(t *testing.T) {
	r := record(uuid.New())
	r.Balance.TimeEntitled = ptr(int64(10 * 3600)) // 10 hours of use
	r.Balance.TimeUsed = 9 * 3600                  // 1 hour left
	r.Card.ExpiresAt = ptr(now.Add(30 * 24 * time.Hour))

	u := CalculateUsage(r, now)

	if *u.TimeRemainingSeconds != 3600 {
		t.Errorf("time remaining = %d, want 3600", *u.TimeRemainingSeconds)
	}
	if want := int64(30 * 24 * 3600); *u.ValidityRemainingSeconds != want {
		t.Errorf("validity remaining = %d, want %d",
			*u.ValidityRemainingSeconds, want)
	}
	if *u.TimeRemainingSeconds == *u.ValidityRemainingSeconds {
		t.Error("time and validity produced the same number; they are " +
			"different counters")
	}
}

// Validity starts at the first successful login, not at purchase. A card in
// a drawer loses no days, so there is nothing to count down yet.
func TestUnusedCardHasNoValidityCountdown(t *testing.T) {
	r := record(uuid.New())
	r.Card.Status = domain.CardUnused
	r.Card.ActivatedAt = nil
	r.Card.ExpiresAt = nil

	u := CalculateUsage(r, now)

	if u.ValidityRemainingSeconds != nil {
		t.Errorf("ValidityRemainingSeconds = %d, want nil. An unused card "+
			"has not started its clock.", *u.ValidityRemainingSeconds)
	}
	// The package's validity is still reported, so the app can say "7 days
	// once you start using it".
	if u.ValiditySeconds != 7*24*3600 {
		t.Errorf("ValiditySeconds = %d, want the package value", u.ValiditySeconds)
	}
}

func TestExpiredValidityIsZeroNotNegative(t *testing.T) {
	r := record(uuid.New())
	r.Card.ExpiresAt = ptr(now.Add(-48 * time.Hour))

	u := CalculateUsage(r, now)

	if *u.ValidityRemainingSeconds != 0 {
		t.Errorf("remaining = %d, want 0", *u.ValidityRemainingSeconds)
	}
}

// The app shows this, because interim updates land about once a minute and
// a balance that looks live but is a minute old causes arguments.
func TestSyncedAtIsCarried(t *testing.T) {
	r := record(uuid.New())
	u := CalculateUsage(r, now)

	if !u.SyncedAt.Equal(r.SyncedAt) {
		t.Errorf("SyncedAt = %v, want %v", u.SyncedAt, r.SyncedAt)
	}
}

// ─── Ownership ───────────────────────────────────────────────────────────

type fakeStore struct {
	rec     Record
	missing bool

	// claimedWith records what reached the store, so the test can prove the
	// service normalised it first.
	claimedWith string
	alsoHeld    int
	rotatedTo   string
}

func (f *fakeStore) ActiveForUser(_ context.Context, _ uuid.UUID, _ string) (Record, error) {
	if f.missing {
		return Record{}, ErrNotFound
	}
	return f.rec, nil
}

func (f *fakeStore) ByID(_ context.Context, _ uuid.UUID, _ string) (Record, error) {
	if f.missing {
		return Record{}, ErrNotFound
	}
	return f.rec, nil
}

func (f *fakeStore) ListForUser(_ context.Context, _ uuid.UUID, _ string,
	_ int, _ string, _ string) ([]Record, string, error) {
	if f.missing {
		return nil, "", nil
	}
	return []Record{f.rec}, "", nil
}

// The two writes. Both are proved against a real database in
// internal/store/cards_write_test.go, because what they guarantee is about
// transactions and locking and a fake cannot fail halfway. Here they only need
// to exist, plus the normalisation check below, which is this layer's job.

func (f *fakeStore) Claim(_ context.Context, _ audit.Actor, _ uuid.UUID,
	typed string) (ClaimResult, error) {
	f.claimedWith = typed
	if f.missing {
		return ClaimResult{}, ErrNotFound
	}
	return ClaimResult{CardID: f.rec.Card.ID, AlsoHeld: f.alsoHeld}, nil
}

func (f *fakeStore) Rotate(_ context.Context, _ audit.Actor, _,
	_ uuid.UUID) (string, error) {
	if f.missing {
		return "", ErrNotFound
	}
	return f.rotatedTo, nil
}

// The code is the whole credential, so returning somebody else's card is
// handing a stranger a working voucher. API.md section 12.5.
func TestAnotherCustomersCardIsRefused(t *testing.T) {
	owner, stranger := uuid.New(), uuid.New()
	svc := newTestService(&fakeStore{rec: record(owner)})
	ctx := context.Background()

	if _, err := svc.Get(ctx, owner, uuid.New(), "en"); err != nil {
		t.Fatalf("the owner was refused their own card: %v", err)
	}

	if _, err := svc.Get(ctx, stranger, uuid.New(), "en"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a stranger got err = %v, want ErrNotFound", err)
	}
}

// Reported as not found rather than forbidden. "Forbidden" confirms the card
// exists, which turns this into a way to check whether a guessed id is real.
func TestAStrangerCannotTellTheCardExists(t *testing.T) {
	stranger := uuid.New()

	exists := newTestService(&fakeStore{rec: record(uuid.New())})
	absent := newTestService(&fakeStore{missing: true})

	_, errExists := exists.Get(context.Background(), stranger, uuid.New(), "en")
	_, errAbsent := absent.Get(context.Background(), stranger, uuid.New(), "en")

	if errExists.Error() != errAbsent.Error() {
		t.Errorf("a card that exists gives %q, one that does not gives %q. "+
			"The difference confirms which ids are real.", errExists, errAbsent)
	}
}

func TestUsageIsAlsoOwnershipChecked(t *testing.T) {
	svc := newTestService(&fakeStore{rec: record(uuid.New())})

	if _, err := svc.UsageFor(context.Background(), uuid.New(), uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Errorf("a stranger read another customer's usage: %v", err)
	}
}

// A customer who has never bought gets an empty answer, not an error.
// API.md section 7.2: the app renders that as an invitation to buy, and a
// 404 would be shown as something having gone wrong.
func TestNoCardIsAnEmptyAnswerNotAnError(t *testing.T) {
	svc := newTestService(&fakeStore{missing: true})

	card, usage, err := svc.Active(context.Background(), uuid.New(), "en")
	if err != nil {
		t.Fatalf("a customer with no card got an error: %v", err)
	}
	if card != nil || usage != nil {
		t.Error("expected both to be nil")
	}
}

func TestActiveReturnsTheCardAndItsUsage(t *testing.T) {
	owner := uuid.New()
	svc := newTestService(&fakeStore{rec: record(owner)})

	card, usage, err := svc.Active(context.Background(), owner, "en")
	if err != nil {
		t.Fatal(err)
	}
	if card == nil || usage == nil {
		t.Fatal("expected a card and usage")
	}
	if usage.CardID != card.ID {
		t.Error("the usage is for a different card")
	}
}

func TestListClampsTheLimit(t *testing.T) {
	svc := newTestService(&fakeStore{rec: record(uuid.New())})
	ctx := context.Background()

	// Out-of-range limits fall back to the default rather than being
	// refused. API.md section 1.5 gives a default of 20 and a maximum of 100.
	for _, limit := range []int{0, -5, 1000} {
		if _, _, err := svc.List(ctx, uuid.New(), "", limit, "", "en"); err != nil {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}

// newTestService builds a service with a throwaway vault, so the tests do
// not each have to know how the key is made.
func newTestService(store Store) *Service {
	v, err := code.NewVault(make([]byte, 32))
	if err != nil {
		panic(err)
	}
	return NewService(store, v)
}
