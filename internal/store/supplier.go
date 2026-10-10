package store

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
)

// Supplier is the reseller's side of the system.
//
// The tables these queries read have existed since migration 0005 and until
// now nothing in Go had ever touched them. The app, meanwhile, has ten
// supplier screens calling twelve endpoints — so this is not new design, it is
// the missing half of something already specified on both sides.
//
// Same rule as me.go and portal.go: the supplier's user id comes from the
// token and every query is scoped by it. No function here takes "whose?" as a
// parameter, because a route that does is a route somebody eventually passes a
// stranger's id to.
//
// ─── Inventory is not a table ────────────────────────────────────────────
//
// A supplier's stock is "cards I own that I have not sent to anybody":
// cards.owner_user_id is the supplier, status is unused, and no distributions
// row points at the card. There is deliberately no stock counter. A count in
// one place and the cards in another are two truths about the same thing, and
// the day they disagree a supplier has either sold stock he does not own or is
// sitting on stock he cannot see.
type Supplier struct {
	p *Postgres

	// The same hasher and vault OrdersStore holds, because a supplier buying
	// stock issues real cards and a card's code has to be derived exactly the
	// way the login path expects to find it. Two key sources would mean stock
	// that cannot authenticate.
	hasher *code.Hasher
	vault  *code.Vault
}

func NewSupplierStore(p *Postgres, hasher *code.Hasher, vault *code.Vault) *Supplier {
	return &Supplier{p: p, hasher: hasher, vault: vault}
}

var (
	// ErrInsufficientWallet is a debit larger than the balance.
	//
	// wallets_never_negative would also refuse it, but as a constraint
	// violation that reads like a bug. This is not a bug: a supplier running
	// out of float is ordinary, happens daily, and the app has a screen for
	// it. So it is checked in the UPDATE and returned as its own error.
	ErrInsufficientWallet = errors.New("wallet balance is not enough")

	// ErrCurrencyMismatch is a debit in a currency the wallet does not hold.
	//
	// Refused rather than converted. A rate belongs in a pricing decision made
	// by a person, not implied by a subtraction — and the Sana'a/Aden split
	// means there is no single right rate to imply.
	ErrCurrencyMismatch = errors.New("wallet and price are in different currencies")

	// ErrNotForResale is a package with no wholesale price.
	//
	// NULL wholesale_price_minor means the package is not sold to suppliers at
	// all, which is a real state — a promotional or diaspora-only package
	// should not appear in a supplier's stock list.
	ErrNotForResale = errors.New("package is not sold to suppliers")
)

// ─── The wallet ──────────────────────────────────────────────────────────

// Wallet is a supplier's float.
type Wallet struct {
	BalanceMinor int64
	Currency     string
	UpdatedAt    time.Time

	// PendingMinor is top-ups that have been asked for and not yet confirmed.
	//
	// Shown separately and never added to the balance. A supplier who could
	// spend money a provider has not confirmed would be spending ours.
	PendingMinor int64
}

// WalletFor reads a supplier's wallet, creating an empty one if this is the
// first time they have looked.
//
// Created on read rather than at registration, because a customer promoted to
// supplier months later would otherwise have no row, and "the wallet screen
// 500s for exactly the accounts that were promoted" is a bug that waits a long
// time to be found.
func (s *Supplier) WalletFor(ctx context.Context, userID uuid.UUID) (Wallet, error) {
	// ON CONFLICT DO NOTHING rather than an existence check, so two devices
	// opening the screen at once cannot both decide to create it.
	const ensure = `
		INSERT INTO wallets (id, user_id, balance_minor, currency)
		VALUES ($1, $2, 0, 'YER')
		ON CONFLICT (user_id) DO NOTHING`

	id, err := uuid.NewV7()
	if err != nil {
		return Wallet{}, err
	}
	if _, err := s.p.db.Exec(ctx, ensure, id, userID); err != nil {
		return Wallet{}, fmt.Errorf("ensure wallet: %w", err)
	}

	// The pending sum comes from orders, not from a column, so it cannot drift
	// from the orders it describes. 'paid' is excluded deliberately: money has
	// arrived but the wallet has not been credited yet, which is a stuck order
	// for the jobs worker to finish, not a number to show a supplier as
	// "pending" when it is really "ours already".
	const q = `
		SELECT w.balance_minor, w.currency, w.updated_at,
		       COALESCE((
		           SELECT sum(o.total_minor)
		           FROM orders o
		           WHERE o.user_id = $1
		             AND o.kind = 'wallet_topup'
		             AND o.status IN ('pending', 'awaitingPayment')
		       ), 0)
		FROM wallets w
		WHERE w.user_id = $1`

	var out Wallet
	err = s.p.db.QueryRow(ctx, q, userID).Scan(
		&out.BalanceMinor, &out.Currency, &out.UpdatedAt, &out.PendingMinor)
	if err != nil {
		return Wallet{}, fmt.Errorf("read wallet: %w", err)
	}
	return out, nil
}

// creditWallet adds money and writes the ledger row, inside a caller's
// transaction.
//
// Unexported and tx-only on purpose. Every movement of a wallet has to be
// accompanied by the thing that caused it — an order reaching paid, a stock
// purchase, a refunded delivery — and a public Credit() would let a caller
// move money with no counterpart.
//
// wallet_entries is append only and carries balance_after_minor, so the ledger
// is self-checking: its last row must equal the wallet, and a nightly job says
// so. Writing one without the other is what that job exists to catch.
func creditWallet(ctx context.Context, tx pgx.Tx, userID uuid.UUID,
	amountMinor int64, currency, reason string, refType string, refID uuid.UUID) (int64, error) {

	if amountMinor <= 0 {
		return 0, fmt.Errorf("credit must be positive, got %d", amountMinor)
	}

	const upd = `
		UPDATE wallets
		SET balance_minor = balance_minor + $2,
		    version       = version + 1,
		    updated_at    = now()
		WHERE user_id = $1 AND currency = $3
		RETURNING balance_minor`

	var after int64
	err := tx.QueryRow(ctx, upd, userID, amountMinor, currency).Scan(&after)
	if errors.Is(err, pgx.ErrNoRows) {
		// Either no wallet or the wrong currency. The caller has already read
		// the wallet by this point in every path, so a missing row here means
		// a currency disagreement.
		return 0, ErrCurrencyMismatch
	}
	if err != nil {
		return 0, fmt.Errorf("credit wallet: %w", err)
	}

	if err := walletEntry(ctx, tx, userID, amountMinor, after, reason, refType, refID); err != nil {
		return 0, err
	}
	return after, nil
}

// debitWallet takes money out, refusing rather than going negative.
//
// The balance check is in the WHERE clause, not read first and compared in Go.
// Two sales arriving together would both pass a read-then-check and the second
// would overdraw — and an overdrawn supplier wallet is NetLink lending money,
// which PRD §5 says we never do: "no credit line in v1".
func debitWallet(ctx context.Context, tx pgx.Tx, userID uuid.UUID,
	amountMinor int64, currency, reason string, refType string, refID uuid.UUID) (int64, error) {

	if amountMinor <= 0 {
		return 0, fmt.Errorf("debit must be positive, got %d", amountMinor)
	}

	const upd = `
		UPDATE wallets
		SET balance_minor = balance_minor - $2,
		    version       = version + 1,
		    updated_at    = now()
		WHERE user_id = $1 AND currency = $3 AND balance_minor >= $2
		RETURNING balance_minor`

	var after int64
	err := tx.QueryRow(ctx, upd, userID, amountMinor, currency).Scan(&after)
	if errors.Is(err, pgx.ErrNoRows) {
		// Three causes, and they need telling apart for the supplier: no
		// wallet, wrong currency, or not enough money. The first two are our
		// problem and the third is theirs, so the row is read again to say
		// which. Only on the failing path, so the common case stays one query.
		var cur string
		var bal int64
		qerr := tx.QueryRow(ctx,
			`SELECT currency, balance_minor FROM wallets WHERE user_id = $1`,
			userID).Scan(&cur, &bal)
		if qerr != nil {
			return 0, ErrInsufficientWallet
		}
		if cur != currency {
			return 0, ErrCurrencyMismatch
		}
		return 0, ErrInsufficientWallet
	}
	if err != nil {
		return 0, fmt.Errorf("debit wallet: %w", err)
	}

	if err := walletEntry(ctx, tx, userID, -amountMinor, after, reason, refType, refID); err != nil {
		return 0, err
	}
	return after, nil
}

// walletEntry appends one ledger row.
func walletEntry(ctx context.Context, tx pgx.Tx, userID uuid.UUID,
	delta, after int64, reason, refType string, refID uuid.UUID) error {

	const ins = `
		INSERT INTO wallet_entries
			(id, wallet_id, delta_minor, balance_after_minor, reason, ref_type, ref_id)
		SELECT $1, w.id, $2, $3, $4, NULLIF($5, ''), $6
		FROM wallets w WHERE w.user_id = $7`

	id, err := uuid.NewV7()
	if err != nil {
		return err
	}

	var ref *uuid.UUID
	if refID != uuid.Nil {
		ref = &refID
	}

	tag, err := tx.Exec(ctx, ins, id, delta, after, reason, refType, ref, userID)
	if err != nil {
		return fmt.Errorf("write wallet entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// The wallet moved in the statement before this one, so this cannot
		// happen without something being badly wrong. Refusing rolls the
		// movement back rather than leaving money with no ledger row.
		return fmt.Errorf("wallet entry for %s matched no wallet", userID)
	}
	return nil
}

// WalletEntry is one movement, as the supplier's wallet history shows it.
type WalletEntry struct {
	ID         uuid.UUID
	DeltaMinor int64
	AfterMinor int64
	Reason     string
	RefType    string
	RefID      *uuid.UUID
	CreatedAt  time.Time
}

// WalletHistory is the ledger, newest first, keyset paged.
func (s *Supplier) WalletHistory(ctx context.Context, userID uuid.UUID,
	cursor string, limit int) ([]WalletEntry, string, error) {

	limit = clampPageSize(limit)

	after, afterID, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}

	const q = `
		SELECT e.id, e.delta_minor, e.balance_after_minor, e.reason,
		       COALESCE(e.ref_type, ''), e.ref_id, e.created_at
		FROM wallet_entries e
		JOIN wallets w ON w.id = e.wallet_id
		WHERE w.user_id = $1
		  AND ($2::timestamptz IS NULL OR (e.created_at, e.id) < ($2, $3))
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT $4`

	cur, cid := cursorArgs(after, afterID)

	rows, err := s.p.db.Query(ctx, q, userID, cur, cid, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("read wallet history: %w", err)
	}
	defer rows.Close()

	out := []WalletEntry{}
	for rows.Next() {
		var e WalletEntry
		if err := rows.Scan(&e.ID, &e.DeltaMinor, &e.AfterMinor, &e.Reason,
			&e.RefType, &e.RefID, &e.CreatedAt); err != nil {
			return nil, "", err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = encodeCursor(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

// ─── Stock ───────────────────────────────────────────────────────────────

// InventoryGroup is one package a supplier holds stock of.
//
// Shaped to the app's ApiInventoryGroup. RetailMinor is on it because the
// supplier quotes that number to the customer standing in front of them, and
// WholesaleMinor because the margin is the reason they are in business.
type InventoryGroup struct {
	PackageID       uuid.UUID
	Name            map[string]string
	DataLimitBytes  *int64
	ValiditySeconds int64
	Count           int
	WholesaleMinor  int64
	RetailMinor     int64
	Currency        string
	LowStock        bool
}

// Inventory is what this supplier has in stock, grouped by package.
//
// A package with no stock left does not appear. The supplier's own screen
// offers buy-on-demand, so an empty row would be an invitation to a purchase
// the Buy screen already handles better.
func (s *Supplier) Inventory(ctx context.Context, userID uuid.UUID) ([]InventoryGroup, error) {
	const q = `
		SELECT p.id, p.name, p.data_limit_bytes, p.validity_seconds,
		       count(c.id)::int,
		       COALESCE(p.wholesale_price_minor, 0), p.price_minor, p.currency,
		       (p.reorder_threshold IS NOT NULL
		        AND count(c.id) < p.reorder_threshold) AS low
		FROM cards c
		JOIN packages p ON p.id = c.package_id
		LEFT JOIN distributions d ON d.card_id = c.id
		WHERE c.owner_user_id = $1
		  AND c.status = 'unused'
		  AND d.id IS NULL
		GROUP BY p.id, p.name, p.data_limit_bytes, p.validity_seconds,
		         p.wholesale_price_minor, p.price_minor, p.currency,
		         p.reorder_threshold, p.sort_order
		ORDER BY p.sort_order, p.id`

	rows, err := s.p.db.Query(ctx, q, userID)
	if err != nil {
		return nil, fmt.Errorf("read inventory: %w", err)
	}
	defer rows.Close()

	out := make([]InventoryGroup, 0, 8)
	for rows.Next() {
		var g InventoryGroup
		if err := rows.Scan(&g.PackageID, &g.Name, &g.DataLimitBytes,
			&g.ValiditySeconds, &g.Count, &g.WholesaleMinor, &g.RetailMinor,
			&g.Currency, &g.LowStock); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// StockCount is how many unsent cards of one package a supplier holds.
//
// Read inside the purchase transaction to decide how much buy-on-demand has to
// cover, which is why it takes a Querier rather than using the pool.
func stockCount(ctx context.Context, q Querier, userID, packageID uuid.UUID) (int, error) {
	const sql = `
		SELECT count(c.id)::int
		FROM cards c
		LEFT JOIN distributions d ON d.card_id = c.id
		WHERE c.owner_user_id = $1
		  AND c.package_id = $2
		  AND c.status = 'unused'
		  AND d.id IS NULL`

	var n int
	err := q.QueryRow(ctx, sql, userID, packageID).Scan(&n)
	return n, err
}

// ─── The dashboard ───────────────────────────────────────────────────────

// SupplierSummary is the supplier's home screen, shaped to ApiSupplierSummary.
type SupplierSummary struct {
	WalletMinor    int64
	Currency       string
	InventoryCount int
	SalesTodayMinor,
	SalesMonthMinor,
	MarginMonthMinor int64
	CustomerCount      int
	LowStockPackageIDs []uuid.UUID
}

// Summary is every number on the supplier dashboard, in one round trip.
//
// One query rather than seven, because this is the first screen after sign-in
// and PRD §3 says a supplier interaction has to complete "in well under a
// minute" with a customer waiting. Seven sequential queries over a Yemeni
// mobile link is the difference between a screen that opens and one that is
// abandoned.
//
// "Today" and "this month" are computed in the database from now(), not from a
// time the phone sent. A phone with a wrong clock would otherwise report
// yesterday's takings as today's.
func (s *Supplier) Summary(ctx context.Context, userID uuid.UUID) (SupplierSummary, error) {
	const q = `
		WITH stock AS (
		    SELECT c.package_id, count(*)::int AS n
		    FROM cards c
		    LEFT JOIN distributions d ON d.card_id = c.id
		    WHERE c.owner_user_id = $1 AND c.status = 'unused' AND d.id IS NULL
		    GROUP BY c.package_id
		),
		sales AS (
		    SELECT
		        COALESCE(sum(retail_minor) FILTER (
		            WHERE created_at >= date_trunc('day', now())), 0)   AS today,
		        COALESCE(sum(retail_minor) FILTER (
		            WHERE created_at >= date_trunc('month', now())), 0) AS month,
		        COALESCE(sum(retail_minor - cost_minor) FILTER (
		            WHERE created_at >= date_trunc('month', now())), 0) AS margin,
		        count(DISTINCT recipient_phone)::int                    AS customers
		    FROM distributions
		    WHERE supplier_user_id = $1
		      AND status <> 'failed'
		)
		SELECT
		    w.balance_minor, w.currency,
		    COALESCE((SELECT sum(n)::int FROM stock), 0),
		    sales.today, sales.month, sales.margin, sales.customers,
		    COALESCE((
		        SELECT array_agg(p.id)
		        FROM packages p
		        JOIN stock ON stock.package_id = p.id
		        WHERE p.reorder_threshold IS NOT NULL
		          AND stock.n < p.reorder_threshold
		    ), '{}')
		FROM wallets w, sales
		WHERE w.user_id = $1`

	var out SupplierSummary
	err := s.p.db.QueryRow(ctx, q, userID).Scan(
		&out.WalletMinor, &out.Currency, &out.InventoryCount,
		&out.SalesTodayMinor, &out.SalesMonthMinor, &out.MarginMonthMinor,
		&out.CustomerCount, &out.LowStockPackageIDs)

	if errors.Is(err, pgx.ErrNoRows) {
		// No wallet row yet, so this supplier has never opened the wallet
		// screen. Everything else is genuinely zero, and an empty dashboard is
		// the right answer rather than an error.
		return SupplierSummary{Currency: "YER", LowStockPackageIDs: []uuid.UUID{}}, nil
	}
	if err != nil {
		return SupplierSummary{}, fmt.Errorf("read supplier summary: %w", err)
	}
	return out, nil
}

// ─── Deliveries ──────────────────────────────────────────────────────────

// Distribution is one voucher sent to one person.
type Distribution struct {
	ID             uuid.UUID
	BatchID        uuid.UUID
	RecipientName  string
	RecipientPhone string
	PackageID      uuid.UUID
	PackageName    map[string]string
	Channel        string
	CostMinor      int64
	RetailMinor    int64
	Currency       string
	CardID         uuid.UUID
	CardLoginID    string
	Status         string
	FailureReason  string
	CreatedAt      time.Time
	SentAt         *time.Time
	RedeemedAt     *time.Time
}

// Distributions lists what this supplier has sent, newest first.
func (s *Supplier) Distributions(ctx context.Context, userID uuid.UUID,
	status, cursor string, limit int) ([]Distribution, string, error) {

	limit = clampPageSize(limit)

	after, afterID, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}

	const q = `
		SELECT d.id, d.batch_id, COALESCE(d.recipient_name, ''), d.recipient_phone,
		       c.package_id, COALESCE(p.name, '{}'::jsonb), d.channel,
		       d.cost_minor, d.retail_minor, COALESCE(p.currency, 'YER'),
		       d.card_id, COALESCE(c.vanity_part, ''), d.status,
		       COALESCE(d.failure_reason, ''),
		       d.created_at, d.sent_at, d.redeemed_at
		FROM distributions d
		JOIN cards c         ON c.id = d.card_id
		LEFT JOIN packages p ON p.id = c.package_id
		WHERE d.supplier_user_id = $1
		  AND ($2::text = '' OR d.status = $2::text)
		  AND ($3::timestamptz IS NULL OR (d.created_at, d.id) < ($3, $4))
		ORDER BY d.created_at DESC, d.id DESC
		LIMIT $5`

	cur, cid := cursorArgs(after, afterID)

	rows, err := s.p.db.Query(ctx, q, userID, status, cur, cid, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("read distributions: %w", err)
	}
	defer rows.Close()

	out := []Distribution{}
	for rows.Next() {
		d, err := scanDistribution(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = encodeCursor(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

// DistributionFor returns one delivery, only if it belongs to this supplier.
//
// The ownership check is in the WHERE clause. A delivery carries a customer's
// phone number and a working access code, so "belongs to somebody else" and
// "does not exist" both answer ErrNoSuchRow — telling them apart would let a
// supplier walk uuids and learn which ones are real.
func (s *Supplier) DistributionFor(ctx context.Context, userID, id uuid.UUID) (Distribution, error) {
	const q = `
		SELECT d.id, d.batch_id, COALESCE(d.recipient_name, ''), d.recipient_phone,
		       c.package_id, COALESCE(p.name, '{}'::jsonb), d.channel,
		       d.cost_minor, d.retail_minor, COALESCE(p.currency, 'YER'),
		       d.card_id, COALESCE(c.vanity_part, ''), d.status,
		       COALESCE(d.failure_reason, ''),
		       d.created_at, d.sent_at, d.redeemed_at
		FROM distributions d
		JOIN cards c         ON c.id = d.card_id
		LEFT JOIN packages p ON p.id = c.package_id
		WHERE d.id = $1 AND d.supplier_user_id = $2`

	row := s.p.db.QueryRow(ctx, q, id, userID)
	d, err := scanDistribution(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Distribution{}, ErrNoSuchRow
	}
	if err != nil {
		return Distribution{}, fmt.Errorf("read distribution: %w", err)
	}
	return d, nil
}

type scanner interface{ Scan(dest ...any) error }

func scanDistribution(r scanner) (Distribution, error) {
	var d Distribution
	err := r.Scan(&d.ID, &d.BatchID, &d.RecipientName, &d.RecipientPhone,
		&d.PackageID, &d.PackageName, &d.Channel,
		&d.CostMinor, &d.RetailMinor, &d.Currency,
		&d.CardID, &d.CardLoginID, &d.Status, &d.FailureReason,
		&d.CreatedAt, &d.SentAt, &d.RedeemedAt)
	return d, err
}

// ─── The supplier's customers ────────────────────────────────────────────

// SupplierCustomer is one person this supplier has sold to.
//
// There is no customers table and there should not be: these are derived from
// deliveries. A separate table would be a second list of people to keep in
// step with the deliveries that created them, and the only thing it could add
// is a name the supplier typed once.
type SupplierCustomer struct {
	// ID is a stable opaque handle, not a row id. It is the SHA-256 of the
	// phone number, so the app has something to use as a React key and a
	// detail-screen parameter without a phone number travelling in a URL
	// where it would end up in access logs.
	ID              string
	Name            string
	Phone           string
	PurchaseCount   int
	TotalSpentMinor int64
	Currency        string
	LastPurchaseAt  time.Time
	IsNetLinkUser   bool
}

// Customers lists who this supplier has sold to, by total spend.
//
// Ordered by spend rather than recency because the screen's purpose is "who
// should I look after", and keyset paged on (total, phone) so the order is
// total and two customers with the same spend cannot swap places between
// pages.
func (s *Supplier) Customers(ctx context.Context, userID uuid.UUID,
	search, cursor string, limit int) ([]SupplierCustomer, string, error) {

	limit = clampPageSize(limit)

	// The cursor here is (total_spent, phone) rather than (created_at, id),
	// because that is the sort order. Encoded the same way so there is one
	// cursor format in this package and not two.
	afterTotal, afterPhone, err := decodeSpendCursor(cursor)
	if err != nil {
		return nil, "", err
	}

	const q = `
		WITH sold AS (
		    SELECT d.recipient_phone AS phone,
		           max(COALESCE(d.recipient_name, '')) AS name,
		           count(*)::int                       AS purchases,
		           sum(d.retail_minor)                 AS total,
		           max(d.created_at)                   AS last_at
		    FROM distributions d
		    WHERE d.supplier_user_id = $1 AND d.status <> 'failed'
		    GROUP BY d.recipient_phone
		)
		SELECT encode(sha256(sold.phone::bytea), 'hex'),
		       sold.name, sold.phone, sold.purchases, sold.total, sold.last_at,
		       (u.id IS NOT NULL)
		FROM sold
		LEFT JOIN users u ON u.phone_e164 = sold.phone AND u.status = 'active'
		WHERE ($2::text = '' OR sold.phone ILIKE '%' || $2::text || '%'
		       OR sold.name ILIKE '%' || $2::text || '%')
		  AND ($3::bigint IS NULL OR (sold.total, sold.phone) < ($3, $4))
		ORDER BY sold.total DESC, sold.phone DESC
		LIMIT $5`

	rows, err := s.p.db.Query(ctx, q, userID, search, afterTotal, afterPhone, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("read supplier customers: %w", err)
	}
	defer rows.Close()

	var out []SupplierCustomer
	for rows.Next() {
		var c SupplierCustomer
		if err := rows.Scan(&c.ID, &c.Name, &c.Phone, &c.PurchaseCount,
			&c.TotalSpentMinor, &c.LastPurchaseAt, &c.IsNetLinkUser); err != nil {
			return nil, "", err
		}
		c.Currency = "YER"
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	if len(out) > limit {
		last := out[limit-1]
		return out[:limit], encodeSpendCursor(last.TotalSpentMinor, last.Phone), nil
	}
	return out, "", nil
}

// ─── Contact matching ────────────────────────────────────────────────────

// ContactMatch says whether one hashed number belongs to a NetLink user.
type ContactMatch struct {
	PhoneHash   string
	IsUser      bool
	DisplayName string
}

// MatchContacts answers "which of these numbers are NetLink users".
//
// ─── Why hashes and not numbers ──────────────────────────────────────────
//
// users.phone_hash has existed since migration 0002 with a comment naming this
// exact use: "Suppliers match their contacts against this, so a raw address
// book never reaches the server." The supplier's phone hashes each number and
// uploads only the digest, so an entire address book never crosses the network
// and nothing we store could reconstruct one.
//
// This is also the PRD's contact-sync risk: a store reviewer who sees raw
// numbers uploaded can reject the whole release, not just this feature.
//
// The name is returned only for a user who set discoverable. Otherwise this
// endpoint would turn any phone number into a person's name, for anybody with
// a supplier account.
//
// A hash that matches nothing is still returned, with IsUser false. The app
// needs an answer for every number it asked about, and leaving the misses out
// would make "not a user" and "the request lost some entries" the same thing.
func (s *Supplier) MatchContacts(ctx context.Context, hexHashes []string) ([]ContactMatch, error) {
	if len(hexHashes) == 0 {
		return []ContactMatch{}, nil
	}

	// Decoded here rather than in the query, so a malformed digest is a clear
	// 400 instead of a Postgres error about invalid hex.
	raw := make([][]byte, 0, len(hexHashes))
	keep := make([]string, 0, len(hexHashes))
	for _, h := range hexHashes {
		h = strings.ToLower(strings.TrimSpace(h))
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != 32 {
			return nil, fmt.Errorf("%w: %q is not a sha-256 digest", ErrInvalid, h)
		}
		raw = append(raw, b)
		keep = append(keep, h)
	}

	const q = `
		SELECT encode(u.phone_hash, 'hex'),
		       CASE WHEN u.discoverable THEN u.full_name ELSE '' END
		FROM users u
		WHERE u.phone_hash = ANY($1::bytea[]) AND u.status = 'active'`

	rows, err := s.p.db.Query(ctx, q, raw)
	if err != nil {
		return nil, fmt.Errorf("match contacts: %w", err)
	}
	defer rows.Close()

	found := make(map[string]string, len(raw))
	for rows.Next() {
		var h, name string
		if err := rows.Scan(&h, &name); err != nil {
			return nil, err
		}
		found[h] = name
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]ContactMatch, 0, len(keep))
	for _, h := range keep {
		name, ok := found[h]
		out = append(out, ContactMatch{PhoneHash: h, IsUser: ok, DisplayName: name})
	}
	return out, nil
}

// ─── Reporting ───────────────────────────────────────────────────────────

// ReportPoint is one bucket of a supplier's sales report.
type ReportPoint struct {
	At          time.Time
	SalesMinor  int64
	MarginMinor int64
	CardsSold   int
}

// TopPackage is one row of the best-selling list.
type TopPackage struct {
	PackageID  uuid.UUID
	Name       map[string]string
	CardsSold  int
	SalesMinor int64
}

// SupplierReport is the sales report, shaped to ApiSupplierReport.
type SupplierReport struct {
	From, To      time.Time
	Granularity   string
	SalesMinor    int64
	CostMinor     int64
	MarginMinor   int64
	CardsSold     int
	CardsRedeemed int
	Currency      string
	Series        []ReportPoint
	TopPackages   []TopPackage
}

// Report is sales over a period, bucketed.
//
// granularity is checked against a fixed set by the caller and interpolated
// into date_trunc, which cannot be parameterised. Anything not in that set
// must never reach here.
func (s *Supplier) Report(ctx context.Context, userID uuid.UUID,
	from, to time.Time, granularity string) (SupplierReport, error) {

	unit, ok := truncUnit(granularity)
	if !ok {
		return SupplierReport{}, fmt.Errorf("%w: granularity %q", ErrInvalid, granularity)
	}

	out := SupplierReport{
		From: from, To: to, Granularity: granularity, Currency: "YER",
		Series: []ReportPoint{}, TopPackages: []TopPackage{},
	}

	// Totals. 'failed' is excluded from money but redeemed is counted from its
	// own column, because a delivery can be redeemed and that is the number
	// that proves the customer actually got online.
	const totals = `
		SELECT COALESCE(sum(retail_minor), 0),
		       COALESCE(sum(cost_minor), 0),
		       COALESCE(sum(retail_minor - cost_minor), 0),
		       count(*)::int,
		       count(*) FILTER (WHERE redeemed_at IS NOT NULL)::int
		FROM distributions
		WHERE supplier_user_id = $1
		  AND status <> 'failed'
		  AND created_at >= $2 AND created_at < $3`

	if err := s.p.db.QueryRow(ctx, totals, userID, from, to).Scan(
		&out.SalesMinor, &out.CostMinor, &out.MarginMinor,
		&out.CardsSold, &out.CardsRedeemed); err != nil {
		return SupplierReport{}, fmt.Errorf("read report totals: %w", err)
	}

	series := fmt.Sprintf(`
		SELECT date_trunc('%s', created_at) AS bucket,
		       COALESCE(sum(retail_minor), 0),
		       COALESCE(sum(retail_minor - cost_minor), 0),
		       count(*)::int
		FROM distributions
		WHERE supplier_user_id = $1
		  AND status <> 'failed'
		  AND created_at >= $2 AND created_at < $3
		GROUP BY bucket
		ORDER BY bucket`, unit)

	rows, err := s.p.db.Query(ctx, series, userID, from, to)
	if err != nil {
		return SupplierReport{}, fmt.Errorf("read report series: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var p ReportPoint
		if err := rows.Scan(&p.At, &p.SalesMinor, &p.MarginMinor, &p.CardsSold); err != nil {
			return SupplierReport{}, err
		}
		out.Series = append(out.Series, p)
	}
	if err := rows.Err(); err != nil {
		return SupplierReport{}, err
	}

	const top = `
		SELECT c.package_id, COALESCE(p.name, '{}'::jsonb),
		       count(*)::int, COALESCE(sum(d.retail_minor), 0)
		FROM distributions d
		JOIN cards c         ON c.id = d.card_id
		LEFT JOIN packages p ON p.id = c.package_id
		WHERE d.supplier_user_id = $1
		  AND d.status <> 'failed'
		  AND d.created_at >= $2 AND d.created_at < $3
		  AND c.package_id IS NOT NULL
		GROUP BY c.package_id, p.name
		ORDER BY count(*) DESC, c.package_id
		LIMIT 10`

	trows, err := s.p.db.Query(ctx, top, userID, from, to)
	if err != nil {
		return SupplierReport{}, fmt.Errorf("read top packages: %w", err)
	}
	defer trows.Close()

	for trows.Next() {
		var t TopPackage
		if err := trows.Scan(&t.PackageID, &t.Name, &t.CardsSold, &t.SalesMinor); err != nil {
			return SupplierReport{}, err
		}
		out.TopPackages = append(out.TopPackages, t)
	}
	return out, trows.Err()
}

// cursorArgs turns the zero time that decodeCursor returns for an absent
// cursor into the NULLs the queries test for.
//
// Every paged query in this package tests `$n::timestamptz IS NULL` to mean
// "start at the beginning". A zero time.Time is not NULL — it is the year 1,
// which no row is older than, so passing it directly returns nothing at all
// and the first page of every list comes back empty.
func cursorArgs(at time.Time, id uuid.UUID) (*time.Time, *uuid.UUID) {
	if at.IsZero() {
		return nil, nil
	}
	return &at, &id
}

// The supplier customer list is sorted by spend, not by time, so it needs a
// cursor over (total_spent, phone) rather than (created_at, id). Same opaque
// base64 shape as encodeCursor, so there is one format in this package.
//
// The phone number is the tiebreaker because the totals collide constantly —
// every customer who bought one 5 GB card has the same total — and a sort key
// with no unique tail drops or repeats rows at every page boundary.
func encodeSpendCursor(total int64, phone string) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(strconv.FormatInt(total, 10) + "|" + phone))
}

func decodeSpendCursor(s string) (*int64, *string, error) {
	if s == "" {
		return nil, nil, nil
	}

	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, nil, fmt.Errorf("cursor is not valid: %w", err)
	}

	totalStr, phone, ok := strings.Cut(string(raw), "|")
	if !ok {
		return nil, nil, errors.New("cursor is not valid")
	}

	total, err := strconv.ParseInt(totalStr, 10, 64)
	if err != nil {
		return nil, nil, fmt.Errorf("cursor is not valid: %w", err)
	}
	return &total, &phone, nil
}

// truncUnit maps the API's granularity onto a date_trunc unit.
//
// An allow-list, returning false for anything else, because the result is
// interpolated into SQL. date_trunc's unit cannot be a bind parameter, so this
// function is the only thing standing between a query string and a caller.
func truncUnit(granularity string) (string, bool) {
	switch granularity {
	case "day":
		return "day", true
	case "week":
		return "week", true
	case "month":
		return "month", true
	default:
		return "", false
	}
}
