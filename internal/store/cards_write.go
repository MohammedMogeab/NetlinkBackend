package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/cards"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
)

// The two things a customer can do TO a card, rather than read about one.
//
// Both are writes against a credential, so both do the same two awkward things
// in the same transaction: change the card, and make sure anybody currently
// using it stops.

var (
	// ErrAlreadyClaimed is a code that belongs to a customer already.
	//
	// Told apart from "no such code" on purpose, unlike almost everywhere else
	// in this codebase. The person typing it is holding a voucher somebody
	// handed them, and "this code is already in use" is the difference between
	// them going back to the shop and them deciding the app is broken. It leaks
	// only that a code exists, which the holder of the code already knows.
	ErrAlreadyClaimed = errors.New("that code already belongs to an account")

	// ErrNotClaimable is a code that exists and cannot be taken: expired,
	// replaced by a top-up, or disabled.
	ErrNotClaimable = errors.New("that code cannot be added to an account")

	// ErrNoCodeStored is a card whose code cannot be re-read.
	//
	// Either it predates migration 0008 or the encryption key was rotated
	// without re-wrapping. Rotation is the recovery path and it needs the OLD
	// code for nothing, so this only blocks reading one back.
	ErrNoCodeStored = errors.New("that card's code cannot be read")
)

// ─── Claiming a voucher somebody else bought ────────────────────────────

// Claim moves an unclaimed card to this customer.
//
// ─── Who holds a card before it is claimed ───────────────────────────────
//
// Three kinds of card arrive here:
//
//	owner is NULL          issued by an administrator by hand
//	owner is a supplier    sold in a shop and sent by SMS — the common case
//	owner is a customer    already claimed; refused
//
// A supplier's stock is owned by the supplier until the person who paid for it
// claims it. That is deliberate and it is how a paper voucher behaves: the code
// works at any portal the moment it is sold, and claiming it is what makes it
// appear in an app and survive a new handset.
//
// ─── Why this does not merge balances ────────────────────────────────────
//
// contract.ts says "If the customer already has a code, the voucher's balance
// is added to it rather than leaving them juggling two." This does not do that,
// and the reason is worth writing down rather than discovering later.
//
// Merging means one of the two codes stops working. A supplier who sold this
// code may have written it on paper for the customer, read it out over the
// phone, or sent it to a second handset — and the merge would silently kill
// whichever code lost. It also has no answer for validity: two cards with
// different expiry dates become one card with which date?
//
// So both codes keep working and both appear in GET /cards. The cost is that
// the Home screen shows one of them, which the handler tells the app about via
// AlsoHeld. That is a smaller problem than destroying a credential somebody is
// holding on a piece of paper, and merging can be added later without taking
// anything away.
func (c *Cards) Claim(ctx context.Context, actor audit.Actor, userID uuid.UUID,
	typed string) (cards.ClaimResult, error) {

	if !actor.Valid() {
		return cards.ClaimResult{}, fmt.Errorf("claim: no actor for the audit record")
	}
	if err := code.Validate(typed); err != nil {
		// Shape first, and free. It also means a typo is not reported as
		// "that code does not exist", which would send the customer back to
		// the shop over a missing character.
		return cards.ClaimResult{}, fmt.Errorf("%w: %v", cards.ErrNotFound, err)
	}

	tx, err := c.p.db.Begin(ctx)
	if err != nil {
		return cards.ClaimResult{}, err
	}
	defer tx.Rollback(ctx)

	// Locked while we decide, so two phones typing the same code cannot both
	// be told it is theirs.
	const find = `
		SELECT id, owner_user_id, status, for_someone_else
		FROM cards
		WHERE code_lookup = $1
		FOR UPDATE`

	var (
		cardID uuid.UUID
		owner  *uuid.UUID
		status string
		gift   bool
	)
	err = tx.QueryRow(ctx, find, c.hasher.Lookup(typed)).Scan(
		&cardID, &owner, &status, &gift)
	if errors.Is(err, pgx.ErrNoRows) {
		return cards.ClaimResult{}, cards.ErrNotFound
	}
	if err != nil {
		return cards.ClaimResult{}, fmt.Errorf("find the card: %w", err)
	}

	// The lookup hash found a row; the mac is what proves the code. Both are
	// keyed, so this is not a second guess at the same thing — code_lookup is
	// shorter and only has to be unique.
	var storedMac []byte
	if err := tx.QueryRow(ctx,
		`SELECT code_mac FROM cards WHERE id = $1`, cardID).Scan(&storedMac); err != nil {
		return cards.ClaimResult{}, fmt.Errorf("read the card mac: %w", err)
	}
	if !c.hasher.Verify(typed, storedMac) {
		// A lookup collision, or a crafted code. Either way it is not this one.
		return cards.ClaimResult{}, cards.ErrNotFound
	}

	switch status {
	case "unused", "active":
		// claimable
	default:
		// expired, replaced or disabled. Named, because the customer needs to
		// know whether to go back to the shop or stop trying.
		return cards.ClaimResult{}, fmt.Errorf("%w: it is %s", ErrNotClaimable, status)
	}

	if owner != nil {
		if *owner == userID {
			// Already theirs. Not an error: the app retries, and a second tap
			// on "add this code" should not look like a failure.
			return cards.ClaimResult{CardID: cardID}, nil
		}

		// Somebody else holds it. Whether that somebody is a supplier or a
		// customer decides the answer, and a supplier still owning it is the
		// normal unclaimed state.
		var ownerRole string
		if err := tx.QueryRow(ctx,
			`SELECT role FROM users WHERE id = $1`, *owner).Scan(&ownerRole); err != nil {
			return cards.ClaimResult{}, fmt.Errorf("read the current owner: %w", err)
		}

		// ─── The gift case ───────────────────────────────────────────────
		//
		// This used to be `ownerRole != "supplier"` alone, and the comment at
		// the top of this function claimed it covered "the diaspora case —
		// somebody abroad buys for family in Yemen". It did not. A card owned
		// by a customer was refused outright, so a brother handed a code could
		// use it at a portal and could never hold it in the app: no balance, no
		// expiry date, no warning when it ran low, and nothing left if the
		// buyer's phone was lost.
		//
		// for_someone_else is the buyer saying, at the moment he paid, that
		// this code is not his. That makes it exactly a voucher, and a voucher
		// has always been claimable by whoever holds the code.
		//
		// What it costs: anyone who learns a gift code can move it out of the
		// buyer's account, and the buyer cannot take it back. That is the same
		// exposure a paper voucher has had since the supplier path was built —
		// the code is a keyed HMAC with a random tail, so it cannot be guessed,
		// only told. And it is the point of a gift: the card is supposed to
		// stop being the buyer's.
		//
		// What it does NOT allow is taking somebody's own card. A purchase for
		// the buyer's own use leaves this false, which is why orders.Create
		// refuses to set it alongside a top-up.
		if ownerRole != "supplier" && !gift {
			return cards.ClaimResult{}, ErrAlreadyClaimed
		}
	}

	// How many live cards this account already has, read before the transfer so
	// the claimed one is not counted.
	var alsoHeld int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)::int FROM cards
		WHERE owner_user_id = $1 AND status IN ('unused', 'active')`,
		userID).Scan(&alsoHeld); err != nil {
		return cards.ClaimResult{}, fmt.Errorf("count existing cards: %w", err)
	}

	// for_someone_else is cleared in the same statement that moves the card.
	//
	// It described the buyer's relationship to the code, and that relationship
	// has just ended. Leaving it set would mean the claimer's own card stayed
	// permanently claimable by anyone who ever saw the code, and would sort it
	// last in ActiveForUser — so the person who just claimed a card would be
	// shown somebody else's, or nothing.
	const take = `
		UPDATE cards SET owner_user_id = $2, for_someone_else = false
		WHERE id = $1 AND status IN ('unused', 'active')`

	tag, err := tx.Exec(ctx, take, cardID, userID)
	if err != nil {
		return cards.ClaimResult{}, fmt.Errorf("claim the card: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// The status moved between the SELECT ... FOR UPDATE and here, which
		// should be impossible. Refusing beats claiming a card that expired.
		return cards.ClaimResult{}, ErrNotClaimable
	}

	// Audited, because this moves something worth money between accounts and
	// "why does this customer have a card the supplier says they sold to
	// somebody else" needs an answer. Last in the transaction, like every
	// audit.Log in this codebase.
	e := actor.Entry(audit.CardClaimed)
	e.TargetType = "card"
	e.TargetID = &cardID
	e.After = map[string]any{
		"ownerUserId": userID.String(),
		"alsoHeld":    alsoHeld,
	}
	if owner != nil {
		e.Before = map[string]any{"ownerUserId": owner.String()}
	}
	if err := audit.Log(ctx, tx, e); err != nil {
		return cards.ClaimResult{}, fmt.Errorf("record the claim: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return cards.ClaimResult{}, fmt.Errorf("commit: %w", err)
	}
	return cards.ClaimResult{CardID: cardID, AlsoHeld: alsoHeld}, nil
}

// ─── Rotating a leaked code ──────────────────────────────────────────────

// Rotate replaces a card's code, keeping its balance and its history.
//
// ─── Why in place and not a new card ─────────────────────────────────────
//
// A top-up issues a new card and marks the old one replaced, because the grant
// changed. Nothing changes here except the credential, so the card id stays
// the same and so do its entitlements, its usage rows and its order. A new card
// would fork the history of one purchase across two rows for no reason, and
// every report that joins usage to a card would have to know to follow the
// chain.
//
// ─── Why the session has to end ──────────────────────────────────────────
//
// This is the only recovery from a leaked code, and one code means one session.
// If a stranger is using it right now, changing the stored hashes stops them
// getting a NEW session and does nothing about the one they have — they keep
// browsing on the owner's balance until Session-Timeout, which can be hours.
//
// So the lease is released and a disconnect is requested in the same
// transaction. The disconnect is best effort by nature: internal/coa reaches
// the router over the tunnel and a router that is unreachable cannot be told.
// Releasing the lease is what matters for the owner — it lets them get back on
// immediately with the new code instead of being refused "in use elsewhere" by
// the stranger they are trying to lock out.
func (c *Cards) Rotate(ctx context.Context, actor audit.Actor, userID,
	cardID uuid.UUID) (string, error) {

	if !actor.Valid() {
		return "", fmt.Errorf("rotate: no actor for the audit record")
	}

	tx, err := c.p.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	// Ownership and status in the WHERE clause, and locked. A card belonging to
	// somebody else answers the same as one that does not exist.
	const find = `
		SELECT COALESCE(vanity_part, ''), status
		FROM cards
		WHERE id = $1 AND owner_user_id = $2
		FOR UPDATE`

	var vanity, status string
	err = tx.QueryRow(ctx, find, cardID, userID).Scan(&vanity, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", cards.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("find the card: %w", err)
	}

	switch status {
	case "unused", "active":
		// rotatable
	default:
		return "", fmt.Errorf("%w: it is %s", ErrNotClaimable, status)
	}

	// The vanity part survives. The customer chose it, it is public by design,
	// and keeping it is what makes the new code recognisable as theirs — only
	// the random tail is secret and only the random tail changes.
	plain, err := code.Generate(vanity)
	if err != nil {
		return "", fmt.Errorf("generate the new code: %w", err)
	}

	sealed, err := c.vault.Seal(cardID.String(), plain)
	if err != nil {
		return "", fmt.Errorf("seal the new code: %w", err)
	}

	const swap = `
		UPDATE cards
		SET code_mac = $2, code_lookup = $3, code_encrypted = $4
		WHERE id = $1`

	if _, err := tx.Exec(ctx, swap, cardID,
		c.hasher.Mac(plain), c.hasher.Lookup(plain), sealed); err != nil {
		// code_lookup is UNIQUE. A collision here is a one-in-astronomical
		// event with eight random characters, and the honest answer is to fail
		// so the customer taps again rather than to retry silently.
		return "", fmt.Errorf("replace the code: %w", err)
	}

	// Anybody on it right now is asked to leave.
	//
	// The request is two columns on the session, the same ones
	// Postgres.RequestDisconnect writes — there is no separate table. The
	// session.disconnect job in internal/jobs reads them and reaches the router
	// over the tunnel. A card with no open session matches nothing, which is
	// the common case and is fine.
	//
	// COALESCE for the same reason RequestDisconnect uses it: if a disconnect
	// was already pending, the question worth answering later is when the
	// session SHOULD have been cut off, not when we last noticed again.
	const kick = `
		UPDATE sessions
		SET disconnect_requested_at = COALESCE(disconnect_requested_at, now()),
		    disconnect_reason       = COALESCE(disconnect_reason, 'code_rotated')
		WHERE card_id = $1 AND ended_at IS NULL`

	if _, err := tx.Exec(ctx, kick, cardID); err != nil {
		return "", fmt.Errorf("ask for a disconnect: %w", err)
	}

	// And the lease goes, so the owner is not refused "in use elsewhere" by the
	// very session they are trying to end.
	if _, err := tx.Exec(ctx,
		`DELETE FROM card_leases WHERE card_id = $1`, cardID); err != nil {
		return "", fmt.Errorf("release the lease: %w", err)
	}

	// Never the code, sealed or otherwise. audit_log is read by more people
	// than cards is, which is the whole point of it.
	e := actor.Entry(audit.CardRotated)
	e.TargetType = "card"
	e.TargetID = &cardID
	e.After = map[string]any{"vanityKept": vanity != ""}
	if err := audit.Log(ctx, tx, e); err != nil {
		return "", fmt.Errorf("record the rotation: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return plain, nil
}
