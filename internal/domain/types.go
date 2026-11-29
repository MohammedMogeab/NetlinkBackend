// Package domain holds the business rules.
//
// Nothing in this package touches a database, a network, or a file. It takes
// numbers in and gives an answer out. That is what makes every rule testable.
//
// This is the part that lives in MariaDB triggers today.
package domain

import (
	"time"

	"github.com/google/uuid"
)

// ─── Card ────────────────────────────────────────────────────────────────

// CardStatus is where a card is in its life.
//
//	unused → active → expired
//	           ↘ replaced   (a top-up gave the customer a new code)
//	           ↘ disabled   (an admin turned it off)
type CardStatus string

const (
	CardUnused   CardStatus = "unused"
	CardActive   CardStatus = "active"
	CardExpired  CardStatus = "expired"
	CardDisabled CardStatus = "disabled"
	CardReplaced CardStatus = "replaced"
)

// ExpireReason says which of the three limits ended the card.
type ExpireReason string

const (
	ExpiredByData     ExpireReason = "data"
	ExpiredByTime     ExpireReason = "time"
	ExpiredByValidity ExpireReason = "validity"
)

// Card is the customer's code, as far as the rules care about it.
//
// The code itself is not here. By the time we evaluate rules, the code has
// already been checked. The rules never see it.
type Card struct {
	ID     uuid.UUID
	Status CardStatus

	// ActivatedAt and ExpiresAt are nil while the card is unused.
	// Validity starts at the first successful login, not at purchase.
	ActivatedAt *time.Time
	ExpiresAt   *time.Time
}

// ─── Balance ─────────────────────────────────────────────────────────────

// Balance is everything the card is entitled to, and everything it has used.
//
// A nil limit means UNLIMITED. This is the fix for the bug where
// data_limit_bytes = 0 was read as "no data left".
//
// Zero means zero. Nil means no limit.
type Balance struct {
	DataEntitled *int64 // bytes. nil = unlimited
	DataUsed     int64  // bytes

	TimeEntitled *int64 // seconds of connected time. nil = unlimited
	TimeUsed     int64  // seconds

	// ValiditySeconds is how long the card lives once activated.
	// Always set — a card always expires eventually.
	ValiditySeconds int64

	UploadBps   int64
	DownloadBps int64

	// SessionTimeoutSeconds is how long before the customer has to type the
	// code again. It comes from the package, so every package decides its
	// own. 0 means use the server default.
	//
	// It is a safety net for one situation: the tunnel breaks and the router
	// keeps serving while we can neither see nor reach it. So the right
	// value depends on what the router can enforce alone. With a data limit
	// the router holds Mikrotik-Total-Limit and enforces it itself, so a
	// long timeout costs nothing. On an unlimited package it is the only
	// control left, so it should be short.
	SessionTimeoutSeconds int64

	// IdleTimeoutSeconds closes a session that stops passing traffic.
	// 0 means no idle timeout.
	//
	// This matters most on time-based packages. Without it, a customer who
	// walks away leaves the session open and his hours drain for nothing.
	IdleTimeoutSeconds int64
}

// DataRemaining returns bytes left, and whether there is a limit at all.
// ok=false means unlimited.
func (b Balance) DataRemaining() (remaining int64, ok bool) {
	if b.DataEntitled == nil {
		return 0, false
	}
	r := *b.DataEntitled - b.DataUsed
	if r < 0 {
		r = 0
	}
	return r, true
}

// TimeRemaining returns seconds of connection left, and whether there is a
// limit at all. ok=false means unlimited.
//
// Note: this is cumulative connected time, which is NOT the same thing as
// validity. A package can allow 10 hours spread over 30 days.
func (b Balance) TimeRemaining() (remaining int64, ok bool) {
	if b.TimeEntitled == nil {
		return 0, false
	}
	r := *b.TimeEntitled - b.TimeUsed
	if r < 0 {
		r = 0
	}
	return r, true
}

// ─── Lease ───────────────────────────────────────────────────────────────

// Lease is the lock that lets exactly one router use a card at a time.
//
// It replaces Simultaneous-Use, which locks a paying customer out of their
// own card when a router loses power without sending Accounting-Stop.
//
// A lease has an expiry. That is the whole point: a lease left behind by a
// dead router releases itself.
type Lease struct {
	Held      bool
	RouterID  uuid.UUID
	ExpiresAt time.Time
}

// HeldByAnother reports whether some other router currently holds this card.
// An expired lease is not held — this is what makes stale sessions heal.
func (l Lease) HeldByAnother(router uuid.UUID, now time.Time) bool {
	if !l.Held {
		return false
	}
	if !now.Before(l.ExpiresAt) {
		return false // expired, so free
	}
	return l.RouterID != router
}

// ─── The question and the answer ─────────────────────────────────────────

// Input is everything the rules need to decide.
type Input struct {
	// CardFound is false when the code matched nothing. Kept separate from
	// a nil Card so the caller cannot forget to handle it.
	CardFound bool
	Card      Card
	Balance   Balance
	Lease     Lease

	RouterID uuid.UUID
	Now      time.Time

	// MaxSession is the fallback when the package does not set its own
	// session timeout, and the ceiling no package may exceed.
	//
	// The package's own value is what normally decides this. MaxSession only
	// stops a badly configured package from letting a router stay away for a
	// week.
	MaxSession time.Duration
}

// RejectReason is why we said no. It goes into the logs and the dashboard.
type RejectReason string

const (
	ReasonNone         RejectReason = ""
	ReasonUnknownCode  RejectReason = "unknown_code"
	ReasonCardDisabled RejectReason = "card_disabled"
	ReasonCardReplaced RejectReason = "card_replaced"
	ReasonCardExpired  RejectReason = "card_expired"
	// ReasonPackageStopped is no longer produced by anything.
	//
	// It is kept because it is written into audit rows, logs and Grafana
	// queries going back to September, and a reason that used to exist is
	// better named than left as a bare string somebody has to go and look
	// up. Retiring a package no longer cancels the cards already sold from
	// it; see the comment where the check used to be in policy.go.
	ReasonPackageStopped RejectReason = "package_inactive"
	ReasonNoData         RejectReason = "no_data_left"
	ReasonNoTime         RejectReason = "no_time_left"
	ReasonValidityOver   RejectReason = "validity_over"
	ReasonInUseElsewhere RejectReason = "in_use_elsewhere"
)

// Decision is the answer. It carries everything FreeRADIUS needs to build an
// Access-Accept, or the reason for an Access-Reject.
type Decision struct {
	Allow  bool
	Reason RejectReason

	// Activate is true on the first successful login of an unused card.
	// The caller must then set activated_at and expires_at.
	// Validity starts here, not at purchase.
	Activate bool

	// Expire is set when a limit has run out. The caller must move the card
	// to expired with this reason.
	Expire       bool
	ExpireReason ExpireReason

	// SessionTimeout is the smallest of: time left, validity left, and the
	// package's own session timeout.
	SessionTimeout time.Duration

	// IdleTimeout closes the session if it stops passing traffic.
	// Zero means do not send the attribute.
	IdleTimeout time.Duration

	// DataLimit is what to send in Mikrotik-Total-Limit.
	// nil means UNLIMITED — do not send the attribute at all.
	DataLimit *int64

	UploadBps   int64
	DownloadBps int64
}
