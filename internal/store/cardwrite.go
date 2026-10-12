package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
)

// Writing a card, in one place, because two places would drift.
//
// A card is three rows that have to agree: the card itself, the append-only
// entitlement that says what was granted, and the balance that is the same
// information added up ready to read. A nightly job compares the second and
// the third, so a path that writes two of the three does not fail — it drifts,
// and the drift is found by an alert weeks later with no way to tell which
// purchase caused it.
//
// There are now two callers: a customer buying one card, and a supplier buying
// stock in bulk. The SQL is identical and only the values differ, so it lives
// here rather than being copied into the supplier path where the copy would
// slowly stop matching this one.

// cardWrite is everything the three rows need.
//
// The code is not in here as plaintext. Hashing and sealing happen before the
// transaction opens — see the note in IssueCard about not holding a transaction
// open across a CSPRNG read — so this takes the derived values and never sees
// the code itself.
type cardWrite struct {
	CardID    uuid.UUID
	OwnerID   uuid.UUID
	PackageID uuid.UUID

	Mac    []byte // HMAC used to verify what was typed
	Lookup []byte // HMAC used to find the row
	Sealed []byte // AES-GCM, read only to show the owner their own code

	Vanity string
	Realm  string
	Status domain.CardStatus

	// Replaces is set on a top-up: the old card this one takes over from.
	Replaces *uuid.UUID

	// ForSomeoneElse marks a card the buyer said is a gift.
	//
	// Supplier stock leaves this false even though that stock is also "for
	// somebody else". It is already claimable — Claim has always allowed a
	// supplier-owned card to be taken — and the column is what gives a
	// CUSTOMER-owned card the same property. Setting it on stock would be
	// true in English and redundant in code.
	ForSomeoneElse bool

	// OrderID is nullable because a card can exist without one. Supplier stock
	// does have an order, but a card issued by an administrator by hand does
	// not, and inventing an order id for it would put a row in the orders table
	// that nobody bought.
	OrderID *uuid.UUID

	ExpiresAt *time.Time

	Grant orders.Grant

	// Note goes on the entitlement row, so a human reading the ledger can see
	// why the grant exists without joining anything.
	Note string

	Now time.Time
}

// writeCardRows inserts the card, its entitlement and its balance.
//
// Inside the caller's transaction, always. Every caller has other work that has
// to succeed or fail with this — a wallet debit, an order moving to fulfilled —
// and a card that exists without its payment is the one outcome nobody can
// recover from by hand.
func writeCardRows(ctx context.Context, tx pgx.Tx, c cardWrite) error {
	if err := checkGrant(c.Grant); err != nil {
		return err
	}

	// activated_at is copied forward from the replaced card when this one is
	// already active, because the validity clock started then and restarting it
	// would quietly give away days. cards_unused_has_no_dates enforces the other
	// direction: an unused card has neither date.
	const insertCard = `
		INSERT INTO cards
			(id, owner_user_id, code_mac, code_lookup, code_encrypted,
			 vanity_part, realm, status, package_id,
			 replaces_card_id, issued_by_order_id,
			 activated_at, expires_at, for_someone_else)
		VALUES ($1, $2, $3, $4, $5,
		        NULLIF($6, ''), $7, $8, $9,
		        $10, $11,
		        CASE WHEN $8 = 'active'
		             THEN (SELECT activated_at FROM cards WHERE id = $10)
		             ELSE NULL END,
		        $12, $13)`

	if _, err := tx.Exec(ctx, insertCard,
		c.CardID, c.OwnerID, c.Mac, c.Lookup, c.Sealed,
		c.Vanity, c.Realm, string(c.Status), c.PackageID,
		c.Replaces, c.OrderID,
		c.ExpiresAt, c.ForSomeoneElse); err != nil {
		return fmt.Errorf("insert card: %w", err)
	}

	// The truth. card_balances below is this added up.
	const insertEntitlement = `
		INSERT INTO card_entitlements
			(id, card_id, source_order_id, granted_at,
			 data_bytes, time_seconds, validity_seconds, note)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`

	entID, err := uuid.NewV7()
	if err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, insertEntitlement,
		entID, c.CardID, c.OrderID, c.Now,
		c.Grant.DataBytes, c.Grant.TimeSeconds, c.Grant.ValiditySeconds,
		c.Note); err != nil {
		return fmt.Errorf("insert entitlement: %w", err)
	}

	// The same, ready to read. NULLIF on the two timeouts because zero means
	// "use the server default" in Go and NULL means it in the database.
	const insertBalance = `
		INSERT INTO card_balances
			(card_id, data_entitled, data_used, time_entitled, time_used,
			 expires_at, upload_bps, download_bps,
			 session_timeout_seconds, idle_timeout_seconds, updated_at)
		VALUES ($1, $2, 0, $3, 0, $4, $5, $6,
		        NULLIF($7, 0::bigint), NULLIF($8, 0::bigint), $9)`

	if _, err := tx.Exec(ctx, insertBalance,
		c.CardID, c.Grant.DataBytes, c.Grant.TimeSeconds, c.ExpiresAt,
		c.Grant.UploadBps, c.Grant.DownloadBps,
		c.Grant.SessionTimeoutSeconds, c.Grant.IdleTimeoutSeconds,
		c.Now); err != nil {
		return fmt.Errorf("insert balance: %w", err)
	}

	return nil
}
