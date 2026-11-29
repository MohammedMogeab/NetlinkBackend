// Package audit records who did what, in a log that cannot be quietly edited.
//
// It exists because of one fact about this system: a session is credited to an
// operator by the router's NAS-Identifier, so enrolling a router against the
// wrong operator pays the wrong person. Until now nothing wrote to audit_log at
// all — an enrolment could be done by anyone with a server login and leave no
// trace of who did it.
//
// ─── Why a hash chain ────────────────────────────────────────────────────
//
// A log is only evidence if changing it is detectable. Each row carries the
// hash of the row before it, so removing a row, reordering two, or editing a
// timestamp breaks the chain from that point on and a check notices.
//
// This is not protection against an attacker with the database and time — they
// can recompute the whole chain. It is protection against the realistic case:
// somebody with SQL access quietly changing one row to hide a mistake, and
// against a bug silently dropping entries.
//
// ─── Why the hash is computed in PostgreSQL ──────────────────────────────
//
// before and after are jsonb, and jsonb normalises what it stores: keys are
// sorted, whitespace goes, numbers are rewritten. So a hash computed in Go over
// the JSON we sent would not match a hash recomputed later from what PostgreSQL
// actually holds, and every verification would fail for a reason that has
// nothing to do with tampering.
//
// This is the same trap that migration 0009 fixed for idempotency, where a
// stored response had to become text to be replayed verbatim. Here the answer is
// different: hash the stored representation rather than the sent one, by letting
// PostgreSQL do the hashing. Verification then uses the identical expression and
// cannot disagree with itself.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Actor types. A row must say what kind of thing acted, because "no actor id"
// means two very different things: a system job, or an unauthenticated caller.
const (
	ActorStaff    = "staff"
	ActorOperator = "operator"
	ActorCustomer = "customer"
	ActorSystem   = "system"

	// ActorSupplier is a reseller acting on their own wallet and stock.
	//
	// Its own type rather than reusing customer, even though a supplier signs
	// in through the same app door. The question these rows get read to answer
	// is "who moved this money", and a wallet debit attributed to "customer"
	// sends the reader looking for a purchase that does not exist.
	ActorSupplier = "supplier"
)

// Actions, named subject-first so they group when read.
//
// Written as constants because a typo in a free-form string is invisible: the
// row still saves, and the action simply never appears in any report that
// filters for the correct spelling.
const (
	OperatorCreated = "operator.created"
	OperatorUpdated = "operator.updated"

	// OperatorRateSet is what we agreed to pay this operator per GB. It decides
	// every invoice we ever pay them, so it is recorded with who set it and why
	// — the same reason revenue share was admin-only rather than staff.
	OperatorRateSet = "operator.rate_set"

	// What a gigabyte of card balance is worth. Changing it changes what
	// every customer in the country receives for their money, so it is the
	// one setting whose history has to outlive whoever set it.
	BillingPolicySet = "billing.policy_set"

	// What a custom package sells for, and a correction to a fixed package's
	// price. Both change what every future customer pays, so both need a
	// history with a name on it.
	CustomPricingSet = "billing.custom_pricing_set"
	PackagePriceSet  = "package.price_set"

	// OperatorStatementIssued is a month's bill, frozen. This is the moment a
	// number becomes something we owe, so it is the single most important row in
	// here for answering "why did we pay that".
	OperatorStatementIssued = "operator.statement_issued"

	// OperatorStatementStatusChanged is paid, or disputed. Never the amount: a
	// disagreement is recorded beside an invoice, not by editing it.
	OperatorStatementStatusChanged = "operator.statement_status_changed"

	// OperatorClaimRecorded is what the operator invoiced us for, written down
	// beside our own number. Recorded because a claim that is entered, then
	// corrected, then entered again is exactly the sequence somebody will later
	// need to reconstruct.
	OperatorClaimRecorded = "operator.claim_recorded"

	// OperatorContactLinked gives one login the right to read an operator's
	// money. It is the only path to the 'operator' role — registration cannot
	// produce it and SetUserRole cannot reach it — so this row is the complete
	// record of who can see what we owe whom.
	OperatorContactLinked = "operator.contact_linked"

	// OperatorContactPasswordReset is a new password set by us for somebody
	// else's account. Recorded because for the moment between setting it and
	// the operator changing it, a member of our team knows their password.
	OperatorContactPasswordReset = "operator.contact_password_reset"

	// OperatorApplicationReviewed is approving or rejecting a request to join.
	// Approval creates an operator, a site and a login in one go, which makes
	// it the largest single thing one button does anywhere in the system.
	OperatorApplicationReviewed = "operator.application_reviewed"

	SiteCreated     = "site.created"
	RouterEnrolled  = "router.enrolled"
	RouterConfirmed = "router.confirmed"
	RouterWentLive  = "router.went_live"
	RouterRemoved   = "router.removed"
	PackageCreated  = "package.created"
	PackageUpdated  = "package.updated"
	PackageRetired  = "package.retired"
	OrderSettled    = "order.settled"
	CardDisabled    = "card.disabled"

	// CardClaimed moves a card between accounts — usually from the supplier
	// who sold it to the customer who paid for it. Audited because it moves
	// something worth money, and "why does this customer hold a card the
	// supplier says they sold to somebody else" needs an answer.
	CardClaimed = "card.claimed"

	// CardRotated replaced a card's code. Recorded without the code, ever:
	// audit_log is read by more people than cards is.
	CardRotated = "card.rotated"
	// TicketStatusChanged is support moving a complaint through the queue.
	//
	// Recorded because resolving is the transition that makes a ticket vanish
	// from the list, and the question asked afterwards is always "was this
	// ever actually looked at". before/after carry the statuses and Reason
	// carries the note, so the row answers it without opening the ticket.
	TicketStatusChanged = "support.ticket_status_changed"

	StaffCreated    = "staff.created"
	UserRoleChanged = "user.role_changed"
	ConfigSynced    = "config.synced"

	// What one staff member is allowed to touch.
	//
	// before and after both carry the whole set rather than the difference,
	// because the question asked later is "what could this person do on the
	// day it happened", and a list of individual grants spread over months
	// does not answer it without replaying all of them in order.
	PermissionsChanged = "staff.permissions_changed"

	// A message sent to customers.
	//
	// The only write in the system that reaches people outside the company
	// and cannot be recalled, which is why `after` carries the text and not
	// only the count. "A promo went to 8,000 people on Tuesday" is not the
	// question anybody asks six months later.
	BroadcastSent = "notification.broadcast_sent"

	// The supplier's money. Every one of these moves a wallet, which is why
	// they are audited at all: a balance is a number, and a number nobody can
	// explain the history of is a number a supplier will eventually dispute.
	//
	// The actor on a wallet credit is usually audit.System with the payment
	// provider's name, because nobody on the team approved it — a webhook did.
	WalletCredited      = "wallet.credited"
	StockPurchased      = "supplier.stock_purchased"
	VouchersDistributed = "supplier.vouchers_distributed"
)

var ErrNoAction = errors.New("an audit entry needs an action")

// Entry is one thing that happened.
type Entry struct {
	// ActorID is who did it. nil for a system job, which is why ActorType is
	// separate and required.
	ActorID   *uuid.UUID
	ActorType string

	Action string

	TargetType string
	TargetID   *uuid.UUID

	// Before and After are the state either side of the change. Both optional:
	// a creation has no before, a deletion has no after.
	//
	// Never put a secret in here. This table is read by reports, exported for
	// disputes, and is the one place people look without thinking about what it
	// might contain.
	Before any
	After  any

	// Reason is free text, for actions a human chose to take. "Operator asked
	// for the router to be moved" is worth more in six months than knowing only
	// that it was moved.
	Reason string
}

// Querier is whatever can run the statement — a pool or a transaction.
//
// An audit row belongs in the SAME transaction as the thing it records.
// Separately, a crash between them leaves either an action nobody can account
// for or a record of something that did not happen, and there is no way to tell
// afterwards which.
//
// Only Exec, because that is all this needs. A wider interface would have to be
// satisfied by every caller for no reason.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Log appends one entry.
//
// It takes an advisory lock first. A chain has to be linear: two appends running
// at once would both read the same previous hash and produce two rows claiming
// the same predecessor, which is a fork, and a fork is indistinguishable from
// tampering when somebody later tries to verify it.
//
// Serialising is affordable for administrative actions — a few a day, not a few
// a second — and correctness of the chain is worth more than concurrency we do
// not need.
//
// ─── Where that stops being true ─────────────────────────────────────────
//
// order.settled is written by OrdersStore.IssueCard, which is the customer
// purchase path, not an administrative one. Every card issued now takes this
// lock and holds it until that transaction commits, so purchases are serialised
// with each other and with every admin write.
//
// That is deliberate and currently free: settlement is a staff member typing a
// command, because no payment provider is wired up yet. It stops being free the
// day one is, and a webhook is issuing cards on its own. What to do then is a
// real decision and not a tuning exercise:
//
//   - a chain per stream (one for money, one for administration), so a purchase
//     does not wait behind an operator edit; or
//   - a monotonic sequence from a PostgreSQL sequence instead of a read of the
//     previous row, which removes the read-then-write race the lock exists for.
//
// Written down here rather than discovered under load. If you are reading this
// because purchases are timing out, this is the cause.
func Log(ctx context.Context, q Querier, e Entry) error {
	if e.Action == "" {
		return ErrNoAction
	}
	if e.ActorType == "" {
		// Refused rather than defaulted. A row with no actor type cannot be
		// read later: nobody can tell whether it was a person or a job.
		return errors.New("an audit entry needs an actor type")
	}

	before, err := toJSON(e.Before)
	if err != nil {
		return fmt.Errorf("audit before: %w", err)
	}
	after, err := toJSON(e.After)
	if err != nil {
		return fmt.Errorf("audit after: %w", err)
	}

	// 4_2_1_7 is arbitrary and constant: one lock for the whole chain.
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(4214217)`); err != nil {
		return fmt.Errorf("audit lock: %w", err)
	}

	// The hash covers everything that matters, including the timestamp, so a
	// row cannot be back-dated without breaking the chain. jsonb_build_object
	// then ::text gives a canonical, unambiguous encoding — sorted keys and no
	// field-separator to forge, which a concatenation of values would have.
	const q1 = `
		WITH prev AS (
		    SELECT hash FROM audit_log ORDER BY at DESC, id DESC LIMIT 1
		)
		INSERT INTO audit_log
		    (id, actor_id, actor_type, action, target_type, target_id,
		     before, after, reason, at, prev_hash, hash)
		SELECT
		    $1::uuid, $2::uuid, $3, $4, $5, $6::uuid,
		    $7::jsonb, $8::jsonb, NULLIF($9, ''), now(),
		    prev.hash,
		    sha256(
		        COALESCE(prev.hash, ''::bytea) ||
		        convert_to(jsonb_build_object(
		            'actor_id',    $2::uuid::text,
		            'actor_type',  $3::text,
		            'action',      $4::text,
		            'target_type', $5::text,
		            'target_id',   $6::uuid::text,
		            'before',      $7::jsonb,
		            'after',       $8::jsonb,
		            'reason',      NULLIF($9, ''),
		            'at',          now()
		        )::text, 'UTF8')
		    )
		FROM (SELECT 1) AS anchor
		LEFT JOIN prev ON true`

	if _, err := q.Exec(ctx, q1,
		uuid.New(), e.ActorID, e.ActorType, e.Action,
		nullIfEmpty(e.TargetType), e.TargetID,
		before, after, e.Reason); err != nil {
		return fmt.Errorf("write audit entry: %w", err)
	}
	return nil
}

// toJSON turns a value into jsonb, or NULL for nothing.
//
// Returns nil rather than "null" for an absent value: jsonb NULL and the JSON
// value null are different, and a report asking "which rows have a before" must
// not match creations.
func toJSON(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ─── Verifying the chain ─────────────────────────────────────────────────

// Break describes the first row whose hash does not follow from the one before.
type Break struct {
	ID       uuid.UUID
	Action   string
	Position int64
	Reason   string
}

// Verify walks the whole chain and reports the first row that does not follow.
//
// Recomputed with the identical expression used to write it, so a mismatch means
// the stored data changed — not that two pieces of code disagree about how to
// hash. That is the reason the hash is computed in SQL at all.
//
// A nightly job should call this. An audit log nobody verifies is a log that
// only looks like evidence: the chain would be broken for months and the first
// anyone knew of it would be the day somebody needed it.
func Verify(ctx context.Context, db *pgxpool.Pool) (*Break, error) {
	// LAG gives each row the hash of its predecessor in chain order. Two things
	// are then checked per row: that prev_hash is really what the row before
	// holds, and that hash follows from prev_hash plus this row's own contents.
	const q = `
		WITH chained AS (
		    SELECT id, action, at,
		           row_number() OVER (ORDER BY at, id) AS pos,
		           actor_id, actor_type, target_type, target_id,
		           before, after, reason, prev_hash, hash,
		           LAG(hash) OVER (ORDER BY at, id) AS expected_prev
		    FROM audit_log
		)
		SELECT id, action, pos,
		       CASE
		           WHEN COALESCE(prev_hash, ''::bytea) <> COALESCE(expected_prev, ''::bytea)
		               THEN 'prev_hash does not match the row before it'
		           ELSE 'hash does not match this row''s contents'
		       END
		FROM chained
		WHERE COALESCE(prev_hash, ''::bytea) <> COALESCE(expected_prev, ''::bytea)
		   OR hash <> sha256(
		          COALESCE(prev_hash, ''::bytea) ||
		          convert_to(jsonb_build_object(
		              'actor_id',    actor_id::text,
		              'actor_type',  actor_type::text,
		              'action',      action::text,
		              'target_type', target_type::text,
		              'target_id',   target_id::text,
		              'before',      before,
		              'after',       after,
		              'reason',      reason,
		              'at',          at
		          )::text, 'UTF8')
		      )
		ORDER BY pos
		LIMIT 1`

	var b Break
	err := db.QueryRow(ctx, q).Scan(&b.ID, &b.Action, &b.Position, &b.Reason)

	// errors.Is, not a string comparison. Matching on "no rows in result set"
	// would keep compiling and silently stop matching if pgx ever reworded it —
	// and then a broken chain would be reported as a database error, or worse, an
	// intact one as broken.
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // nothing failed the check; the chain is intact
	}
	if err != nil {
		return nil, fmt.Errorf("verify audit chain: %w", err)
	}
	return &b, nil
}
