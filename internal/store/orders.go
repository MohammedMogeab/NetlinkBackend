package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
)

// The PostgreSQL side of buying.
//
// IssueCard below is the most dangerous statement in the system. It writes seven
// things, and any subset of them being written is a bug that costs money or
// gives internet away:
//
//	the card            with its code
//	the entitlement     what was granted, append only
//	the balance         the same, added up, for the login path
//	the old card        marked replaced, on a top-up
//	the forward link    old -> new, so a refused login can explain itself
//	the order           marked fulfilled
//	the audit row       who caused a thing worth money to exist
//
// So it is one transaction, and the order is marked fulfilled inside it. If
// that last part were a separate statement, a crash between them would leave a
// paid order looking unfulfilled, and the next Fulfil would issue a second card
// from one payment.

// OrdersStore adds the buying queries to Postgres.
//
// It holds the code hasher and vault because issuing a card means generating a
// code, and a code has to be hashed twice and encrypted once before it can be
// stored. See internal/code: code_lookup finds the row, code_mac verifies what
// was typed, code_encrypted shows the owner his own code. Three columns, three
// jobs, two keys.
type OrdersStore struct {
	*Postgres
	hasher *code.Hasher
	vault  *code.Vault
}

func NewOrdersStore(p *Postgres, hasher *code.Hasher, vault *code.Vault) *OrdersStore {
	return &OrdersStore{Postgres: p, hasher: hasher, vault: vault}
}

func (s *OrdersStore) CreateOrder(ctx context.Context, o orders.Order) error {
	const q = `
		INSERT INTO orders
			(id, user_id, status, package_id, quantity,
			 unit_price_minor, total_minor, currency,
			 payment_method, is_top_up, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`

	_, err := s.db.Exec(ctx, q,
		o.ID, o.UserID, o.Status, o.PackageID, o.Quantity,
		o.UnitPriceMinor, o.TotalMinor, o.Currency,
		o.PaymentMethod, o.IsTopUp, o.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert order: %w", err)
	}
	return nil
}

func (s *OrdersStore) OrderByID(ctx context.Context, id uuid.UUID) (orders.Order, error) {
	const q = `
		SELECT id, user_id, status, package_id, quantity,
		       unit_price_minor, total_minor, currency,
		       payment_method, is_top_up, created_at
		FROM orders WHERE id = $1`

	var o orders.Order
	err := s.db.QueryRow(ctx, q, id).Scan(
		&o.ID, &o.UserID, &o.Status, &o.PackageID, &o.Quantity,
		&o.UnitPriceMinor, &o.TotalMinor, &o.Currency,
		&o.PaymentMethod, &o.IsTopUp, &o.CreatedAt)

	if errors.Is(err, pgx.ErrNoRows) {
		return orders.Order{}, orders.ErrNoOrder
	}
	if err != nil {
		return orders.Order{}, fmt.Errorf("read order: %w", err)
	}
	return o, nil
}

func (s *OrdersStore) SetOrderStatus(ctx context.Context, id uuid.UUID, status string) error {
	const q = `UPDATE orders SET status = $2, updated_at = now() WHERE id = $1`
	if _, err := s.db.Exec(ctx, q, id, status); err != nil {
		return fmt.Errorf("set order status: %w", err)
	}
	return nil
}

// RecordPayment writes the payment, ignoring one already recorded.
//
// payments has a unique index on (provider, provider_ref), so a webhook
// delivered three times — which they are — inserts once. ON CONFLICT DO NOTHING
// rather than an error, because the second delivery is not a problem to report.
func (s *OrdersStore) RecordPayment(ctx context.Context, orderID uuid.UUID,
	provider, ref string, amountMinor int64) error {

	const q = `
		INSERT INTO payments (id, order_id, provider, provider_ref, status, amount_minor)
		VALUES ($1, $2, $3, NULLIF($4, ''), 'succeeded', $5)
		ON CONFLICT (provider, provider_ref) WHERE provider_ref IS NOT NULL
		DO NOTHING`

	if _, err := s.db.Exec(ctx, q, uuid.New(), orderID, provider, ref, amountMinor); err != nil {
		return fmt.Errorf("insert payment: %w", err)
	}
	return nil
}

// CardForTopUp finds the card a top-up should extend.
//
// Named explicitly, or the customer's active one. Without an id it prefers an
// active card over an unused one: a customer with both is mid-session, and
// topping up the voucher he has not started would leave him watching a balance
// that is not the one being used.
func (s *OrdersStore) CardForTopUp(ctx context.Context, userID uuid.UUID,
	cardID *uuid.UUID) (orders.CardRecord, error) {

	// A card that is expired, replaced or disabled cannot be topped up: the
	// first would resurrect something the customer was told had ended, and the
	// other two have already been superseded.
	const byID = `
		SELECT c.id, c.owner_user_id, c.status, COALESCE(c.vanity_part, ''), c.realm,
		       c.expires_at,
		       b.data_entitled, b.data_used, b.time_entitled, b.time_used,
		       b.upload_bps, b.download_bps,
		       COALESCE(b.session_timeout_seconds, 0), COALESCE(b.idle_timeout_seconds, 0)
		FROM cards c
		JOIN card_balances b ON b.card_id = c.id
		WHERE c.id = $1 AND c.owner_user_id = $2
		  AND c.status IN ('unused','active')`

	const newest = `
		SELECT c.id, c.owner_user_id, c.status, COALESCE(c.vanity_part, ''), c.realm,
		       c.expires_at,
		       b.data_entitled, b.data_used, b.time_entitled, b.time_used,
		       b.upload_bps, b.download_bps,
		       COALESCE(b.session_timeout_seconds, 0), COALESCE(b.idle_timeout_seconds, 0)
		FROM cards c
		JOIN card_balances b ON b.card_id = c.id
		WHERE c.owner_user_id = $1 AND c.status IN ('unused','active')
		ORDER BY (c.status = 'active') DESC, c.created_at DESC
		LIMIT 1`

	var (
		row pgx.Row
		rec orders.CardRecord
	)
	if cardID != nil {
		row = s.db.QueryRow(ctx, byID, *cardID, userID)
	} else {
		row = s.db.QueryRow(ctx, newest, userID)
	}

	var status string
	err := row.Scan(
		&rec.ID, &rec.OwnerID, &status, &rec.Vanity, &rec.Realm, &rec.ExpiresAt,
		&rec.Balance.DataEntitled, &rec.Balance.DataUsed,
		&rec.Balance.TimeEntitled, &rec.Balance.TimeUsed,
		&rec.Balance.UploadBps, &rec.Balance.DownloadBps,
		&rec.Balance.SessionTimeoutSeconds, &rec.Balance.IdleTimeoutSeconds)

	if errors.Is(err, pgx.ErrNoRows) {
		return orders.CardRecord{}, orders.ErrNothingToTopUp
	}
	if err != nil {
		return orders.CardRecord{}, fmt.Errorf("read card for top-up: %w", err)
	}

	rec.Status = domain.CardStatus(status)
	return rec, nil
}

// IssueCard writes everything in one transaction. See the note at the top.
func (s *OrdersStore) IssueCard(ctx context.Context, in orders.Issue) (uuid.UUID, error) {
	// The code is generated before the transaction opens. Generating inside it
	// would hold the transaction open across a CSPRNG read for no reason, and
	// the only failure mode here is the random source itself.
	plain, err := code.Generate(in.Vanity)
	if err != nil {
		return uuid.Nil, fmt.Errorf("generate code: %w", err)
	}

	cardID := uuid.New()

	sealed, err := s.vault.Seal(cardID.String(), plain)
	if err != nil {
		return uuid.Nil, fmt.Errorf("seal code: %w", err)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer tx.Rollback(ctx)

	// ─── The card ────────────────────────────────────────────────────────
	//
	// expires_at and activated_at are both NULL for an unused card, which the
	// cards_unused_has_no_dates constraint enforces. A top-up of an active card
	// carries the activation forward from the old one, because the validity
	// clock started then and must not restart.
	const insertCard = `
		INSERT INTO cards
			(id, owner_user_id, code_mac, code_lookup, code_encrypted,
			 vanity_part, realm, status, package_id,
			 replaces_card_id, issued_by_order_id,
			 activated_at, expires_at)
		VALUES ($1, $2, $3, $4, $5,
		        NULLIF($6, ''), $7, $8, $9,
		        $10, $11,
		        CASE WHEN $8 = 'active'
		             THEN (SELECT activated_at FROM cards WHERE id = $10)
		             ELSE NULL END,
		        $12)`

	_, err = tx.Exec(ctx, insertCard,
		cardID, in.UserID,
		s.hasher.Mac(plain), s.hasher.Lookup(plain), sealed,
		in.Vanity, in.Realm, string(in.Status), in.PackageID,
		in.Replaces, in.OrderID,
		in.ExpiresAt)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert card: %w", err)
	}

	// ─── What was granted, append only ───────────────────────────────────
	//
	// This is the truth; card_balances below is the same thing added up. A
	// nightly job compares them, so writing one without the other turns into an
	// alert rather than a silent drift.
	const insertEntitlement = `
		INSERT INTO card_entitlements
			(id, card_id, source_order_id, granted_at,
			 data_bytes, time_seconds, validity_seconds, note)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`

	note := "purchase"
	if in.Replaces != nil {
		note = fmt.Sprintf("top-up, carried from card %s", *in.Replaces)
	}

	if err := checkGrant(in.Grant); err != nil {
		return uuid.Nil, err
	}

	_, err = tx.Exec(ctx, insertEntitlement,
		uuid.New(), cardID, in.OrderID, in.Now,
		in.Grant.DataBytes, in.Grant.TimeSeconds, in.Grant.ValiditySeconds, note)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert entitlement: %w", err)
	}

	// ─── The same, ready to read ─────────────────────────────────────────
	const insertBalance = `
		INSERT INTO card_balances
			(card_id, data_entitled, data_used, time_entitled, time_used,
			 expires_at, upload_bps, download_bps,
			 session_timeout_seconds, idle_timeout_seconds, updated_at)
		VALUES ($1, $2, 0, $3, 0, $4, $5, $6, NULLIF($7, 0::bigint), NULLIF($8, 0::bigint), $9)`

	_, err = tx.Exec(ctx, insertBalance,
		cardID, in.Grant.DataBytes, in.Grant.TimeSeconds, in.ExpiresAt,
		in.Grant.UploadBps, in.Grant.DownloadBps,
		in.Grant.SessionTimeoutSeconds, in.Grant.IdleTimeoutSeconds, in.Now)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert balance: %w", err)
	}

	// ─── The old card, on a top-up ───────────────────────────────────────
	//
	// Both directions in one statement. cards_replaced_points_forward refuses a
	// replaced card with no forward link, so this cannot half-happen.
	if in.Replaces != nil {
		const replace = `
			UPDATE cards
			SET status = 'replaced', replaced_by_card_id = $2
			WHERE id = $1 AND status IN ('unused','active')`

		tag, err := tx.Exec(ctx, replace, *in.Replaces, cardID)
		if err != nil {
			return uuid.Nil, fmt.Errorf("replace old card: %w", err)
		}
		if tag.RowsAffected() == 0 {
			// Somebody else topped up the same card between the check and here,
			// or it expired. Refusing is right: the remainder we carried was
			// read from a card that is no longer the one to carry from, so
			// committing would grant it twice.
			return uuid.Nil, fmt.Errorf(
				"card %s was no longer top-uppable; nothing was issued", *in.Replaces)
		}
	}

	// ─── The order ───────────────────────────────────────────────────────
	//
	// Inside the same transaction, and only from 'paid'. If this were a
	// separate statement, a crash between it and the card would leave a paid
	// order looking unfulfilled and the next attempt would issue a second card
	// from one payment.
	const finish = `
		UPDATE orders SET status = 'fulfilled', updated_at = now()
		WHERE id = $1 AND status = 'paid'`

	tag, err := tx.Exec(ctx, finish, in.OrderID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("finish order: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return uuid.Nil, fmt.Errorf(
			"order %s was not in 'paid' when the card was written; nothing was issued",
			in.OrderID)
	}

	// ─── Who did this ────────────────────────────────────────────────────
	//
	// The seventh thing, and in the same transaction for the same reason as the
	// other six. A card is the only object here that is worth money the instant
	// it exists, so "who caused this one to exist" must not be a row that can go
	// missing while the card stays.
	//
	// The target is the order, not the card: the order is what somebody acts on
	// and what a complaint arrives about. The card id is in `after`.
	//
	// Never the code, sealed or otherwise. This table is read by more people
	// than cards is, which is the whole point of it.
	//
	// Last in the transaction, like every other audit.Log call in this codebase.
	// It takes an advisory lock, so acquiring it last everywhere is what keeps
	// two transactions from taking the same two locks in opposite orders. It also
	// means purchases serialise on that lock — see the note in internal/audit
	// about when that stops being free.
	after := map[string]any{
		"cardId":    cardID.String(),
		"packageId": in.PackageID.String(),
		"isTopUp":   in.Replaces != nil,
		"status":    string(in.Status),
	}
	if in.Replaces != nil {
		after["replacesCardId"] = in.Replaces.String()
	}

	e := in.Actor.Entry(audit.OrderSettled)
	e.TargetType = "order"
	e.TargetID = &in.OrderID
	e.After = after
	if err := audit.Log(ctx, tx, e); err != nil {
		return uuid.Nil, fmt.Errorf("record who settled the order: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit: %w", err)
	}
	return cardID, nil
}

// checkGrant refuses a grant of exactly nothing, loudly.
//
// entitlement_data_positive says "IS NULL OR > 0", so zero cannot be stored,
// and it must not be turned into NULL either — NULL means unlimited, which is
// the opposite of nothing.
//
// It should be unreachable. A package's limit is NULL or greater than zero
// (packages_data_positive), and a carried remainder is never negative, so
// remainder + package is always either NULL or positive. This exists because
// the first version of this file quietly wrote 1 byte instead, to get past the
// constraint — which would have put a number nobody chose into the one table
// that is supposed to be the truth, and made a nightly reconciliation disagree
// with itself.
//
// If this ever fires, something upstream is wrong and inventing a value would
// hide it.
func checkGrant(g orders.Grant) error {
	if g.DataBytes != nil && *g.DataBytes <= 0 {
		return fmt.Errorf("refusing to store a data grant of %d bytes: "+
			"zero is not unlimited and cannot be written as NULL", *g.DataBytes)
	}
	if g.TimeSeconds != nil && *g.TimeSeconds <= 0 {
		return fmt.Errorf("refusing to store a time grant of %d seconds: "+
			"zero is not unlimited and cannot be written as NULL", *g.TimeSeconds)
	}
	if g.ValiditySeconds <= 0 {
		return fmt.Errorf("refusing to store a validity of %d seconds: "+
			"a card must expire eventually", g.ValiditySeconds)
	}
	return nil
}

// OrderForUser reads one order, only if it belongs to this user.
//
// The ownership condition is in the WHERE clause rather than checked after the
// row comes back. Checked afterwards it is a line somebody can delete while
// refactoring and nothing fails; in the query, deleting it changes the query
// visibly.
//
// The card is found through issued_by_order_id, which IssueCard sets in the same
// transaction as the card itself, so a fulfilled order always has one.
func (s *OrdersStore) OrderForUser(ctx context.Context, userID, orderID uuid.UUID) (
	orders.Order, *uuid.UUID, error) {

	const q = `
		SELECT o.id, o.user_id, o.status, o.package_id, o.quantity,
		       o.unit_price_minor, o.total_minor, o.currency,
		       o.payment_method, o.is_top_up, o.created_at,
		       c.id
		FROM orders o
		LEFT JOIN cards c ON c.issued_by_order_id = o.id
		WHERE o.id = $1 AND o.user_id = $2`

	var o orders.Order
	var cardID *uuid.UUID

	err := s.db.QueryRow(ctx, q, orderID, userID).Scan(
		&o.ID, &o.UserID, &o.Status, &o.PackageID, &o.Quantity,
		&o.UnitPriceMinor, &o.TotalMinor, &o.Currency,
		&o.PaymentMethod, &o.IsTopUp, &o.CreatedAt,
		&cardID)

	if errors.Is(err, pgx.ErrNoRows) {
		// Also what somebody else's order returns. Telling the caller it exists
		// but is not theirs confirms which ids are real.
		return orders.Order{}, nil, orders.ErrNoOrder
	}
	if err != nil {
		return orders.Order{}, nil, fmt.Errorf("read order: %w", err)
	}
	return o, cardID, nil
}
