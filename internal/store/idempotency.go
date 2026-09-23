package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Idempotency is what stops a customer being charged twice.
//
// API.md section 1.6 is blunt about why: "Yemeni mobile data drops
// constantly, the client retries on timeout, and without this a customer
// gets charged twice for one tap."
//
// So a retry is not an edge case here. It is the normal way a request
// arrives, and every money-moving write has to survive it.
type Idempotency struct{ p *Postgres }

func (p *Postgres) Idempotency() *Idempotency { return &Idempotency{p: p} }

var (
	// ErrInFlight means the first attempt is still running. The client
	// retried before we finished, which on a slow connection is ordinary.
	ErrInFlight = errors.New("that request is still being processed")

	// ErrKeyReused means the same key arrived with a different body.
	//
	// That is a client bug, and a dangerous one: honouring it would let one
	// key stand for two different purchases. Refusing is the only safe
	// answer, because we cannot tell which of the two the customer meant.
	ErrKeyReused = errors.New("that key was used for a different request")
)

// Stored is a completed response, kept so a retry returns the same thing.
type Stored struct {
	Status int
	Body   json.RawMessage
}

// Begin claims a key for this request.
//
// Three outcomes:
//
//	nil, nil        first time. Go ahead, then call Finish.
//	stored, nil     already done. Replay it verbatim, do not act again.
//	_, err          in flight, or the key was used for something else.
//
// The claim is a plain INSERT, so the primary key decides the race: two
// requests with the same key arrive together, one inserts, the other gets a
// unique violation and is told the work is in flight.
func (i *Idempotency) Begin(ctx context.Context, userID uuid.UUID, key,
	endpoint string, body []byte) (*Stored, error) {

	hash := hashRequest(endpoint, body)

	const claim = `
		INSERT INTO idempotency_keys (user_id, key, endpoint, request_hash)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, key) DO NOTHING`

	tag, err := i.p.db.Exec(ctx, claim, userID, key, endpoint, hash)
	if err != nil {
		return nil, fmt.Errorf("claim idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil, nil // ours
	}

	// Somebody got here first. It may have been us, a moment ago.
	const read = `
		SELECT request_hash, response_status, response_body
		FROM idempotency_keys
		WHERE user_id = $1 AND key = $2`

	var (
		storedHash []byte
		status     *int
		respBody   *string
	)
	if err := i.p.db.QueryRow(ctx, read, userID, key).
		Scan(&storedHash, &status, &respBody); err != nil {

		if errors.Is(err, pgx.ErrNoRows) {
			// Claimed and then rolled back between the two statements.
			// Treat as in flight; the client retries and wins next time.
			return nil, ErrInFlight
		}
		return nil, err
	}

	// The same key with a different body is a client bug. Honouring it
	// would let one key stand for two different purchases, and there is no
	// way to tell which one the customer meant.
	if !bytesEqual(storedHash, hash) {
		return nil, ErrKeyReused
	}

	if status == nil {
		return nil, ErrInFlight
	}

	out := Stored{Status: *status}
	if respBody != nil {
		out.Body = json.RawMessage(*respBody)
	}
	return &out, nil
}

// Finish records the response so a later retry replays it.
//
// A failure to record is logged by the caller but must not fail the request:
// the work is already done, and telling the customer it failed would be
// worse than the small risk of doing it twice on a retry.
func (i *Idempotency) Finish(ctx context.Context, userID uuid.UUID, key string,
	status int, body []byte) error {

	const q = `
		UPDATE idempotency_keys
		SET response_status = $3, response_body = $4
		WHERE user_id = $1 AND key = $2 AND response_status IS NULL`

	_, err := i.p.db.Exec(ctx, q, userID, key, status, string(body))
	return err
}

// Release drops a claim whose work failed before anything was committed.
//
// Without it, a request that failed on a transient fault would be replayed
// as the same failure for ever, and the customer could never retry.
func (i *Idempotency) Release(ctx context.Context, userID uuid.UUID, key string) error {
	const q = `
		DELETE FROM idempotency_keys
		WHERE user_id = $1 AND key = $2 AND response_status IS NULL`

	_, err := i.p.db.Exec(ctx, q, userID, key)
	return err
}

// Purge removes keys past their retention.
//
// API.md section 1.6 asks for at least 24 hours. A week is kept, because a
// customer whose phone was off for a day should still not be charged twice
// when it comes back and retries.
func (i *Idempotency) Purge(ctx context.Context, now time.Time) (int64, error) {
	const q = `DELETE FROM idempotency_keys WHERE created_at < $1`

	tag, err := i.p.db.Exec(ctx, q, now.Add(-7*24*time.Hour))
	return tag.RowsAffected(), err
}

// hashRequest binds a key to the request it was used for.
//
// The endpoint is part of it, so the same key on two different endpoints is
// caught rather than silently replaying one response for the other.
func hashRequest(endpoint string, body []byte) []byte {
	h := sha256.New()
	h.Write([]byte("netlink-idempotency-v1"))
	h.Write([]byte{0})
	h.Write([]byte(endpoint))
	h.Write([]byte{0})
	h.Write(body)
	return h.Sum(nil)
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
