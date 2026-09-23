package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

func newIdem(t *testing.T) (*store.Idempotency, *store.Auth, uuid.UUID) {
	t.Helper()
	pool := testDB(t)

	if _, err := pool.Exec(context.Background(),
		`TRUNCATE idempotency_keys, refresh_tokens, otp_challenges, devices, users CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	pg := store.New(pool)
	a := pg.Auth()

	u := auth.User{
		ID: id(), Phone: "+967771234567", FullName: "Test",
		Role: "customer", Locale: "ar", Status: "active",
		CreatedAt: time.Now(),
	}
	if err := a.CreateUser(context.Background(), u, "$argon2id$fake"); err != nil {
		t.Fatal(err)
	}

	return pg.Idempotency(), a, u.ID
}

var body = []byte(`{"packageId":"pkg_5gb","quantity":1}`)

func TestFirstUseClaimsTheKey(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	stored, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body)
	if err != nil {
		t.Fatal(err)
	}
	if stored != nil {
		t.Fatal("a fresh key returned a stored response")
	}
}

// The whole point: one tap, one charge, however many times the phone
// resends it on a bad connection.
func TestARetryReplaysTheSameResponse(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	if _, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body); err != nil {
		t.Fatal(err)
	}

	response := []byte(`{"id":"ord_1","status":"awaitingPayment"}`)
	if err := idem.Finish(ctx, user, "key-1", 201, response); err != nil {
		t.Fatal(err)
	}

	stored, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body)
	if err != nil {
		t.Fatal(err)
	}
	if stored == nil {
		t.Fatal("a completed key did not replay; the customer would be charged again")
	}
	if stored.Status != 201 {
		t.Errorf("status = %d, want 201", stored.Status)
	}
	if !json.Valid(stored.Body) || string(stored.Body) != string(response) {
		t.Errorf("body = %s, want %s", stored.Body, response)
	}
}

// A key from one customer must never return another's response.
// API.md section 12.9.
func TestKeysAreScopedToTheCustomer(t *testing.T) {
	idem, a, mine := newIdem(t)
	ctx := context.Background()

	theirs := id()
	if err := a.CreateUser(ctx, auth.User{
		ID: theirs, Phone: "+967779998888", FullName: "Other",
		Role: "customer", Locale: "ar", Status: "active", CreatedAt: time.Now(),
	}, "$argon2id$fake"); err != nil {
		t.Fatal(err)
	}

	// I use a key and finish.
	if _, err := idem.Begin(ctx, mine, "shared-key", "POST /v1/orders", body); err != nil {
		t.Fatal(err)
	}
	if err := idem.Finish(ctx, mine, "shared-key", 201, []byte(`{"id":"ord_mine"}`)); err != nil {
		t.Fatal(err)
	}

	// Somebody else picks the same key. They must get a fresh claim, not
	// my order.
	stored, err := idem.Begin(ctx, theirs, "shared-key", "POST /v1/orders", body)
	if err != nil {
		t.Fatalf("another customer's identical key was refused: %v", err)
	}
	if stored != nil {
		t.Fatalf("another customer received my stored response: %s", stored.Body)
	}
}

// Honouring this would let one key stand for two different purchases, and
// there is no way to tell which one the customer meant.
func TestTheSameKeyWithADifferentBodyIsRefused(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	if _, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body); err != nil {
		t.Fatal(err)
	}
	if err := idem.Finish(ctx, user, "key-1", 201, []byte(`{"id":"ord_1"}`)); err != nil {
		t.Fatal(err)
	}

	other := []byte(`{"packageId":"pkg_50gb","quantity":10}`)
	if _, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", other); !errors.Is(err, store.ErrKeyReused) {
		t.Errorf("err = %v, want ErrKeyReused", err)
	}
}

// The endpoint is part of the hash, so one key cannot replay an order's
// response for a wallet top-up.
func TestTheSameKeyOnADifferentEndpointIsRefused(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	if _, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body); err != nil {
		t.Fatal(err)
	}
	if err := idem.Finish(ctx, user, "key-1", 201, []byte(`{"id":"ord_1"}`)); err != nil {
		t.Fatal(err)
	}

	_, err := idem.Begin(ctx, user, "key-1", "POST /v1/supplier/wallet/top-ups", body)
	if !errors.Is(err, store.ErrKeyReused) {
		t.Errorf("err = %v, want ErrKeyReused", err)
	}
}

// A retry that arrives while the first attempt is still running must not
// start a second one.
func TestAnInFlightRequestIsNotStartedTwice(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	if _, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body); err != nil {
		t.Fatal(err)
	}

	// No Finish yet: the first attempt is still working.
	if _, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body); !errors.Is(err, store.ErrInFlight) {
		t.Errorf("err = %v, want ErrInFlight", err)
	}
}

// The race that matters. Twenty copies of one tap arrive together, which on
// a bad connection is exactly what happens. Only one may proceed.
func TestOnlyOneOfManySimultaneousRetriesProceeds(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	const callers = 20

	var (
		start    = make(chan struct{})
		wg       sync.WaitGroup
		mu       sync.Mutex
		proceed  int
		inFlight int
	)

	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start

			stored, err := idem.Begin(ctx, user, "key-race", "POST /v1/orders", body)

			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil && stored == nil:
				proceed++
			case errors.Is(err, store.ErrInFlight):
				inFlight++
			case err != nil:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}

	close(start)
	wg.Wait()

	if proceed != 1 {
		t.Fatalf("%d callers were allowed to proceed. Exactly one may, or "+
			"the customer is charged that many times.", proceed)
	}
	if inFlight != callers-1 {
		t.Errorf("%d were told in-flight, want %d", inFlight, callers-1)
	}
}

// A request that failed before anything was committed must be retryable.
// Without this it would replay the same failure for ever.
func TestReleaseLetsTheCustomerTryAgain(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	if _, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body); err != nil {
		t.Fatal(err)
	}

	// The work failed on a transient fault, so the claim is dropped.
	if err := idem.Release(ctx, user, "key-1"); err != nil {
		t.Fatal(err)
	}

	stored, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body)
	if err != nil {
		t.Fatalf("the customer could not retry: %v", err)
	}
	if stored != nil {
		t.Fatal("expected a fresh claim")
	}
}

// Release must not undo finished work, or a retry after a successful
// purchase would charge the customer again.
func TestReleaseCannotUndoACompletedRequest(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	if _, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body); err != nil {
		t.Fatal(err)
	}
	if err := idem.Finish(ctx, user, "key-1", 201, []byte(`{"id":"ord_1"}`)); err != nil {
		t.Fatal(err)
	}

	if err := idem.Release(ctx, user, "key-1"); err != nil {
		t.Fatal(err)
	}

	stored, err := idem.Begin(ctx, user, "key-1", "POST /v1/orders", body)
	if err != nil {
		t.Fatal(err)
	}
	if stored == nil {
		t.Fatal("a completed request was released; a retry would charge again")
	}
}

// API.md section 1.6 asks for at least 24 hours. A week is kept, so a
// customer whose phone was off for a day is still not charged twice when it
// comes back and retries.
func TestPurgeKeepsRecentKeys(t *testing.T) {
	idem, _, user := newIdem(t)
	ctx := context.Background()

	if _, err := idem.Begin(ctx, user, "key-recent", "POST /v1/orders", body); err != nil {
		t.Fatal(err)
	}
	if err := idem.Finish(ctx, user, "key-recent", 201, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}

	if _, err := idem.Purge(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	stored, err := idem.Begin(ctx, user, "key-recent", "POST /v1/orders", body)
	if err != nil {
		t.Fatal(err)
	}
	if stored == nil {
		t.Error("a key from moments ago was purged; a retry would charge again")
	}
}
