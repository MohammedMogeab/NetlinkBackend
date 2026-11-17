// Package aaa is the brain FreeRADIUS asks.
//
// FreeRADIUS speaks the RADIUS protocol. It knows nothing about cards,
// packages or money. When a packet arrives it asks this service over HTTP on
// localhost, and this service answers.
//
// Everything in here is orchestration and I/O. The rules themselves live in
// internal/domain, where there is no database and no network, so they can be
// tested on their own.
package aaa

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

var (
	ErrCardNotFound   = errors.New("card not found")
	ErrRouterNotFound = errors.New("router not found")
	ErrLeaseTaken     = errors.New("lease held by another router")
)

// CardRecord is everything the store knows about one card, read in a single
// query. Login must never need a second round trip.
type CardRecord struct {
	CardID  uuid.UUID
	CodeMac []byte

	Card    domain.Card
	Balance domain.Balance
	Lease   domain.Lease
}

// Router is a MikroTik as we know it.
type Router struct {
	ID            uuid.UUID
	OperatorID    uuid.UUID
	NASIdentifier string
	Live          bool

	// CostWeightBps is how much balance one byte served here spends, in basis
	// points. 10000 is 1.0 and is what every operator has until an admin sets
	// a standard rate.
	//
	// It rides along on the router because RouterByNAS already runs on every
	// single login and the weight lives one join away. Fetching it separately
	// would be a second round trip on the hottest path in the system, to
	// answer a question whose answer changes a few times a year.
	CostWeightBps int
}

// Allowance is how much of a card's balance a lease is permitted to spend
// before it must be renewed.
//
// It bounds what any single session can consume between checks, so a router
// that goes silent cannot run a card into a large negative.
type Allowance struct {
	Bytes   *int64 // nil when the package is unlimited
	Seconds *int64
	TTL     time.Duration
}

// LeaseResult says what happened when we tried to take a lease.
type LeaseResult struct {
	Granted      bool
	FencingToken int64
	ExpiresAt    time.Time

	// HeldBy is set when Granted is false: the router that has it.
	HeldBy uuid.UUID
}

// Usage is one accounting report about a live session.
type Usage struct {
	SessionID  uuid.UUID
	CardID     uuid.UUID
	RouterID   uuid.UUID
	OperatorID uuid.UUID

	Delta domain.Delta
	Raw   domain.SessionCounters

	At time.Time
}

// Store is everything this service needs from PostgreSQL.
//
// It is an interface so the service can be tested against a fake, with no
// database running. The real one lives in internal/store.
type Store interface {
	// RouterByNAS finds the router that sent the packet.
	RouterByNAS(ctx context.Context, nasID string) (Router, error)

	// CardByLookup finds a card by its keyed lookup hash, together with its
	// balance and any lease, in one query.
	CardByLookup(ctx context.Context, lookup []byte) (CardRecord, error)

	// AcquireLease takes the lease for this card, or reports who holds it.
	//
	// It must be atomic, and it must treat an expired lease as free. That is
	// what releases a card left behind by a router that lost power.
	AcquireLease(ctx context.Context, cardID, routerID, operatorID uuid.UUID,
		a Allowance, now time.Time) (LeaseResult, error)

	// RenewLease extends the lease a live session is holding.
	//
	// This is called on every accounting update, and it is what makes "one
	// code, one session" true for longer than LeaseTTL. Without it the lease
	// expires mid-session, AcquireLease treats an expired lease as free, and
	// the same code works on a second router while the first customer is
	// still connected.
	//
	// The token is checked, not just the card id. A renewal from a session
	// whose lease has since been granted to somebody else must fail — and
	// that failure is how this service learns the session should be dropped.
	//
	// ok=false means the lease is gone or held by another router. It is not
	// an error: it is the answer.
	RenewLease(ctx context.Context, cardID uuid.UUID, token int64,
		a Allowance, now time.Time) (ok bool, err error)

	// ReleaseLease gives the card back when a session ends.
	ReleaseLease(ctx context.Context, cardID uuid.UUID, token int64) error

	// BalanceByCard reads what is left on a card.
	//
	// Needed on the accounting path for a session that reported no new usage,
	// where there is no ApplyUsage call to return it.
	BalanceByCard(ctx context.Context, cardID uuid.UUID) (domain.Balance, error)

	// ActivateCard is the first successful login of an unused card.
	// Validity starts here, not at purchase.
	ActivateCard(ctx context.Context, cardID uuid.UUID, at time.Time,
		validity time.Duration) error

	// ExpireCard moves a card to expired with the reason that ended it.
	ExpireCard(ctx context.Context, cardID uuid.UUID,
		reason domain.ExpireReason, at time.Time) error

	// OpenSession records an Accounting-Start. It must be idempotent on
	// (routerID, acctSessionID), because routers repeat packets.
	OpenSession(ctx context.Context, s SessionOpen) (uuid.UUID, error)

	// LiveSession returns what the accounting path needs about a session it is
	// already tracking. Returns ok=false for a session we have not seen.
	LiveSession(ctx context.Context, routerID uuid.UUID,
		acctSessionID string) (s Session, ok bool, err error)

	// ApplyUsage removes the delta from the balance and records the usage,
	// in one transaction.
	//
	// It returns the balance as it stands afterwards. The row is already
	// locked by the update inside the transaction, so returning it costs
	// nothing and saves a second query on the hot path — and the caller needs
	// it to decide whether the card is now exhausted.
	ApplyUsage(ctx context.Context, u Usage) (domain.Balance, error)

	// CloseSession records an Accounting-Stop and releases the lease, using
	// the token the session recorded, so a late Stop cannot free a lease that
	// now belongs to another router.
	CloseSession(ctx context.Context, sessionID uuid.UUID, cause string,
		at time.Time) error

	// RecordUnattributed records usage that cannot be charged to any card.
	//
	// Accounting arrived for a code that does not resolve, so there is nobody
	// to bill — but the bytes were served and the operator will invoice us for
	// them either way. Dropping this is money out with nothing written down.
	//
	// Must be idempotent on (router, acct session): routers repeat packets, and
	// the counters are absolute so the newest is the total.
	RecordUnattributed(ctx context.Context, u UnattributedUsage) error

	// RequestDisconnect records that a live session should be ended.
	//
	// It records the decision rather than acting on it. Delivery is a UDP round
	// trip to a router across a tunnel, and nothing on this path should wait for
	// that: a router that is switched off would hold up the accounting packet
	// queued behind it, charging nothing while it waited.
	//
	// internal/jobs drains these every minute through internal/coa.
	RequestDisconnect(ctx context.Context, sessionID uuid.UUID, reason string,
		at time.Time) error
}

// Session is a session we are already tracking, read in one query.
//
// Everything the accounting path needs comes from here, because every field is
// on the same row: the counters to work out a delta, the card to charge, and
// the lease grant this session belongs to.
type Session struct {
	ID     uuid.UUID
	CardID uuid.UUID

	// Counters are the last absolute values we recorded.
	Counters domain.SessionCounters

	// FencingToken is the card_leases grant this session was opened under.
	//
	// Zero means unknown — the session was opened without a lease visible,
	// which happens when the Start packet was lost and the session had to be
	// created from an interim update. A zero token must never be used to
	// renew or release a lease: doing that on the card id alone is exactly
	// the bug the token exists to prevent.
	FencingToken int64
}

// SessionOpen is an Accounting-Start.
type SessionOpen struct {
	CardID        uuid.UUID
	RouterID      uuid.UUID
	OperatorID    uuid.UUID
	AcctSessionID string
	FramedIP      string
	NASPortID     string

	// At is when we learned about this session, and becomes last_seen_at.
	At time.Time

	// StartedAt is when the session really began. Zero means At.
	//
	// They differ for a session recovered from an interim update, where the
	// Start packet was lost: the customer has already been connected for
	// Acct-Session-Time seconds. Recording started_at as "now" there would
	// produce a row whose duration is longer than the time between its start
	// and its end, which is impossible and makes every report built on it
	// wrong.
	StartedAt time.Time
}

// UnattributedUsage is accounting that belongs to no card we can find.
type UnattributedUsage struct {
	RouterID      uuid.UUID
	OperatorID    uuid.UUID
	AcctSessionID string

	// CodeLookup is the keyed hash of the login as the router sent it, never
	// the code. It joins to cards.code_lookup if the card turns up later.
	CodeLookup []byte

	Counters domain.SessionCounters
	At       time.Time
}

// Disconnector ends a live session on a router.
//
// This is RADIUS Disconnect-Message on UDP 3799, and internal/coa implements it.
// The three things it used to leave unenforced — rotate-code dropping the session
// it promises to drop, a card an admin disabled, and time or validity running out
// mid-session — are handled by the session.sweep and session.disconnect jobs.
//
// Kept as an interface and deliberately not called from this package. Requesting
// a disconnect is a row (see RequestDisconnect above); sending one is a job. An
// accounting packet must never wait on a router that may be switched off.
type Disconnector interface {
	Disconnect(ctx context.Context, routerID uuid.UUID, acctSessionID string) error
}
