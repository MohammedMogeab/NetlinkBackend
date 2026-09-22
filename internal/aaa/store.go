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

	// ReleaseLease gives the card back when a session ends.
	ReleaseLease(ctx context.Context, cardID uuid.UUID, token int64) error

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

	// SessionCounters returns the last counters we saw, so a delta can be
	// worked out. Returns ok=false for a session we have not seen.
	SessionCounters(ctx context.Context, routerID uuid.UUID,
		acctSessionID string) (c domain.SessionCounters, id uuid.UUID, ok bool, err error)

	// ApplyUsage removes the delta from the balance and records the usage,
	// in one transaction.
	ApplyUsage(ctx context.Context, u Usage) error

	// CloseSession records an Accounting-Stop.
	CloseSession(ctx context.Context, sessionID uuid.UUID, cause string,
		at time.Time) error
}

// SessionOpen is an Accounting-Start.
type SessionOpen struct {
	CardID        uuid.UUID
	RouterID      uuid.UUID
	OperatorID    uuid.UUID
	AcctSessionID string
	FramedIP      string
	NASPortID     string
	At            time.Time
}

// Disconnector ends a live session on a router.
//
// This is RADIUS CoA/Disconnect-Message on UDP 3799. Today nothing in the
// system can do this, which means:
//
//   - rotate-code cannot drop the session it promises to drop
//   - a card disabled by an admin keeps browsing until it reconnects
//   - time and validity running out mid-session are not enforced
type Disconnector interface {
	Disconnect(ctx context.Context, routerID uuid.UUID, acctSessionID string) error
}
