package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
)

// The supplier's money, moving.
//
// Three operations, and every one of them is a wallet movement and a set of
// cards in the same transaction:
//
//	TopUp        asks for money to come in. Credits nothing yet.
//	CreditTopUp  the payment arrived, so the wallet grows.
//	BuyStock     the wallet shrinks and cards appear.
//	Distribute   cards are assigned to people, buying any shortfall first.
//
// None of them is safe to split. A debited wallet with no cards is a supplier
// who paid for nothing; cards with no debit is stock we gave away. Both are
// recoverable only by a person reading a ledger and guessing, which is why
// every function here opens one transaction and commits once.

// ErrNoRecipients is a distribution to nobody.
var ErrNoRecipients = errors.New("a distribution needs at least one recipient")

// ErrTooManyRecipients bounds one batch.
//
// The limit exists because every recipient is an SMS through a single Android
// handset — see internal/sms. A supplier sending five hundred at once would
// occupy the country's only gateway for hours, and OTP messages queue behind
// them, so nobody can register while one batch drains.
var ErrTooManyRecipients = errors.New("too many recipients in one batch")

// MaxBatchRecipients is that bound.
const MaxBatchRecipients = 50

// ─── Topping up ──────────────────────────────────────────────────────────

// TopUp records a supplier's intention to add money to their wallet.
//
// It creates an order and credits nothing. The wallet grows in CreditTopUp,
// when a payment has actually arrived — because a wallet that grew on the
// intention would let a supplier buy stock with money they have not sent.
//
// Returns the order, which the app follows exactly like a package purchase:
// same statuses, same payment provider, same idempotency. That is the whole
// reason a top-up is an order rather than a second table with its own
// parallel payment path that would need its own webhook and its own bugs.
func (s *Supplier) TopUp(ctx context.Context, userID uuid.UUID,
	amountMinor int64, currency, paymentMethod string, now time.Time) (orders.Order, error) {

	if amountMinor <= 0 {
		return orders.Order{}, fmt.Errorf("%w: a top-up must be positive", ErrInvalid)
	}
	if paymentMethod == "" {
		return orders.Order{}, fmt.Errorf("%w: no payment method", ErrInvalid)
	}

	// The wallet is read first so a top-up in the wrong currency is refused
	// before an order exists, rather than at fulfilment when the money has
	// already moved and the only options left are a refund or a bad rate.
	w, err := s.WalletFor(ctx, userID)
	if err != nil {
		return orders.Order{}, err
	}
	if currency == "" {
		currency = w.Currency
	}
	if currency != w.Currency {
		return orders.Order{}, ErrCurrencyMismatch
	}

	id, err := uuid.NewV7()
	if err != nil {
		return orders.Order{}, err
	}

	const q = `
		INSERT INTO orders
			(id, user_id, status, kind, quantity,
			 unit_price_minor, total_minor, currency, payment_method, is_top_up)
		VALUES ($1, $2, 'pending', 'wallet_topup', 1, $3, $3, $4, $5, false)`

	if _, err := s.p.db.Exec(ctx, q, id, userID, amountMinor, currency, paymentMethod); err != nil {
		return orders.Order{}, fmt.Errorf("create top-up order: %w", err)
	}

	return orders.Order{
		ID:             id,
		UserID:         userID,
		Status:         "pending",
		Quantity:       1,
		UnitPriceMinor: amountMinor,
		TotalMinor:     amountMinor,
		Currency:       currency,
		PaymentMethod:  paymentMethod,
		CreatedAt:      now,
	}, nil
}

// CreditTopUp turns a paid top-up order into wallet balance.
//
// Safe to call again. An order already fulfilled credits nothing and returns
// no error, because the caller is a payment webhook and a provider that
// retries is behaving correctly — treating the retry as a failure makes it
// retry harder, and treating it as new credits the supplier twice.
//
// The order moving to 'fulfilled' is what makes that true: it happens in this
// transaction with a WHERE on 'paid', so two concurrent webhooks cannot both
// find it payable.
func (s *Supplier) CreditTopUp(ctx context.Context, actor audit.Actor,
	orderID uuid.UUID) (int64, error) {

	if !actor.Valid() {
		return 0, orders.ErrBadActor
	}

	tx, err := s.p.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	// Claimed first. Moving the order out of 'paid' in the same statement that
	// reads it is what stops a second webhook from crediting the same money —
	// a read-then-check would let both pass.
	const claim = `
		UPDATE orders
		SET status = 'fulfilled', updated_at = now()
		WHERE id = $1 AND kind = 'wallet_topup' AND status = 'paid'
		RETURNING user_id, total_minor, currency`

	var (
		userID   uuid.UUID
		amount   int64
		currency string
	)
	err = tx.QueryRow(ctx, claim, orderID).Scan(&userID, &amount, &currency)
	if errors.Is(err, pgx.ErrNoRows) {
		// Either already fulfilled, not paid yet, or not a top-up. Checked
		// rather than guessed, so a genuinely stuck order is distinguishable
		// from a duplicate webhook.
		var status, kind string
		if qerr := tx.QueryRow(ctx,
			`SELECT status, kind FROM orders WHERE id = $1`, orderID,
		).Scan(&status, &kind); qerr != nil {
			return 0, orders.ErrNoOrder
		}
		if kind != "wallet_topup" {
			return 0, fmt.Errorf("%w: order %s is a %s", ErrInvalid, orderID, kind)
		}
		if status == "fulfilled" {
			return 0, nil // already credited; the retry is harmless
		}
		return 0, fmt.Errorf("%w: order %s is %s", orders.ErrNotPaid, orderID, status)
	}
	if err != nil {
		return 0, fmt.Errorf("claim top-up order: %w", err)
	}

	after, err := creditWallet(ctx, tx, userID, amount, currency,
		"wallet top-up", "order", orderID)
	if err != nil {
		return 0, err
	}

	// Last in the transaction, like every audit.Log in this codebase: it takes
	// an advisory lock, and taking it last everywhere is what stops two
	// transactions acquiring the same two locks in opposite orders.
	e := actor.Entry(audit.WalletCredited)
	e.TargetType = "order"
	e.TargetID = &orderID
	e.After = map[string]any{
		"userId":       userID.String(),
		"amountMinor":  amount,
		"currency":     currency,
		"balanceAfter": after,
	}
	if err := audit.Log(ctx, tx, e); err != nil {
		return 0, fmt.Errorf("record the wallet credit: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return after, nil
}

// ─── Buying stock ────────────────────────────────────────────────────────

// StockPurchase is a supplier buying cards to hold.
type StockPurchase struct {
	SupplierID uuid.UUID
	PackageID  uuid.UUID
	Quantity   int
	Actor      audit.Actor
	Now        time.Time
}

// StockResult is what the purchase produced.
type StockResult struct {
	OrderID      uuid.UUID
	CardIDs      []uuid.UUID
	SpentMinor   int64
	BalanceAfter int64
	Currency     string
}

// BuyStock debits the wallet and issues that many cards to the supplier.
//
// One transaction: the order, the payment row, the wallet debit, every card
// with its entitlement and balance, and the audit entry. A crash anywhere
// rolls all of it back, which is the only acceptable outcome — a supplier
// whose wallet shrank and whose stock did not is a complaint nobody can
// resolve from the database.
//
// The cards are owned by the SUPPLIER, not by any customer. They move to a
// customer when that customer claims the code, which is what POST /cards/claim
// is for. Until then the code works at any portal and belongs to the supplier's
// inventory, which is exactly how a paper voucher behaves.
func (s *Supplier) BuyStock(ctx context.Context, in StockPurchase) (StockResult, error) {
	if in.Quantity <= 0 {
		return StockResult{}, fmt.Errorf("%w: quantity must be positive", ErrInvalid)
	}
	if in.Quantity > MaxBatchRecipients {
		return StockResult{}, fmt.Errorf("%w: at most %d cards in one purchase",
			ErrInvalid, MaxBatchRecipients)
	}
	if !in.Actor.Valid() {
		return StockResult{}, orders.ErrBadActor
	}

	tx, err := s.p.db.Begin(ctx)
	if err != nil {
		return StockResult{}, err
	}
	defer tx.Rollback(ctx)

	pkg, err := readResalePackage(ctx, tx, in.PackageID)
	if err != nil {
		return StockResult{}, err
	}

	res, err := s.buyInto(ctx, tx, in.SupplierID, pkg, in.Quantity, in.Actor, in.Now)
	if err != nil {
		return StockResult{}, err
	}

	e := in.Actor.Entry(audit.StockPurchased)
	e.TargetType = "order"
	e.TargetID = &res.OrderID
	e.After = map[string]any{
		"packageId":  in.PackageID.String(),
		"quantity":   in.Quantity,
		"spentMinor": res.SpentMinor,
		"currency":   res.Currency,
		"cardCount":  len(res.CardIDs),
	}
	if err := audit.Log(ctx, tx, e); err != nil {
		return StockResult{}, fmt.Errorf("record the stock purchase: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return StockResult{}, fmt.Errorf("commit: %w", err)
	}
	return res, nil
}

// resalePackage is the little of a package that a supplier purchase needs.
type resalePackage struct {
	ID             uuid.UUID
	WholesaleMinor int64
	RetailMinor    int64
	Currency       string
	Grant          orders.Grant
}

// readResalePackage reads a package and refuses one that is not for resale.
func readResalePackage(ctx context.Context, q Querier, id uuid.UUID) (resalePackage, error) {
	const sql = `
		SELECT p.wholesale_price_minor, p.price_minor, p.currency,
		       p.data_limit_bytes, p.time_limit_seconds, p.validity_seconds,
		       p.upload_bps, p.download_bps,
		       COALESCE(p.session_timeout_seconds, 0),
		       COALESCE(p.idle_timeout_seconds, 0),
		       p.is_active
		FROM packages p WHERE p.id = $1`

	var (
		out       resalePackage
		wholesale *int64
		active    bool
	)
	err := q.QueryRow(ctx, sql, id).Scan(
		&wholesale, &out.RetailMinor, &out.Currency,
		&out.Grant.DataBytes, &out.Grant.TimeSeconds, &out.Grant.ValiditySeconds,
		&out.Grant.UploadBps, &out.Grant.DownloadBps,
		&out.Grant.SessionTimeoutSeconds, &out.Grant.IdleTimeoutSeconds,
		&active)

	if errors.Is(err, pgx.ErrNoRows) {
		return resalePackage{}, orders.ErrNoPackage
	}
	if err != nil {
		return resalePackage{}, fmt.Errorf("read package: %w", err)
	}
	if !active {
		return resalePackage{}, orders.ErrPackageRetired
	}
	if wholesale == nil {
		return resalePackage{}, ErrNotForResale
	}

	out.ID = id
	out.WholesaleMinor = *wholesale
	return out, nil
}

// buyInto is the shared core of BuyStock and the buy-on-demand inside
// Distribute: an order, a wallet debit, and n cards owned by the supplier.
//
// Inside the caller's transaction so Distribute can buy a shortfall and assign
// the cards it bought without a window in between where another request could
// take them.
func (s *Supplier) buyInto(ctx context.Context, tx pgx.Tx, supplierID uuid.UUID,
	pkg resalePackage, quantity int, actor audit.Actor, now time.Time) (StockResult, error) {

	total := pkg.WholesaleMinor * int64(quantity)

	orderID, err := uuid.NewV7()
	if err != nil {
		return StockResult{}, err
	}

	// The order first, so the wallet entry and the cards both have something
	// real to point at. payment_method is 'wallet' because that is literally
	// what paid for it, and it must stay distinguishable from a customer's
	// provider payment for ever.
	const mkOrder = `
		INSERT INTO orders
			(id, user_id, status, kind, package_id, quantity,
			 unit_price_minor, total_minor, currency, payment_method, is_top_up)
		VALUES ($1, $2, 'paid', 'package', $3, $4, $5, $6, $7, 'wallet', false)`

	if _, err := tx.Exec(ctx, mkOrder, orderID, supplierID, pkg.ID,
		quantity, pkg.WholesaleMinor, total, pkg.Currency); err != nil {
		return StockResult{}, fmt.Errorf("create stock order: %w", err)
	}

	// Recorded as a payment, because it is one. payments has a unique index on
	// (provider, provider_ref), so the order id as the reference makes a repeat
	// impossible rather than merely unlikely.
	const mkPayment = `
		INSERT INTO payments
			(id, order_id, provider, provider_ref, status, amount_minor)
		VALUES ($1, $2, 'wallet', $3, 'succeeded', $4)`

	payID, err := uuid.NewV7()
	if err != nil {
		return StockResult{}, err
	}
	if _, err := tx.Exec(ctx, mkPayment, payID, orderID,
		orderID.String(), total); err != nil {
		return StockResult{}, fmt.Errorf("record wallet payment: %w", err)
	}

	after, err := debitWallet(ctx, tx, supplierID, total, pkg.Currency,
		fmt.Sprintf("bought %d card(s)", quantity), "order", orderID)
	if err != nil {
		return StockResult{}, err
	}

	cardIDs := make([]uuid.UUID, 0, quantity)
	for i := 0; i < quantity; i++ {
		// Generated and sealed per card, outside no transaction this time —
		// we are already inside one, and there is no way to issue n cards
		// without n reads of the random source. The cost is a few microseconds
		// each and the alternative is n separate transactions, which is how a
		// supplier ends up with four of the five cards he paid for.
		plain, err := code.Generate("")
		if err != nil {
			return StockResult{}, fmt.Errorf("generate code: %w", err)
		}

		cardID, err := uuid.NewV7()
		if err != nil {
			return StockResult{}, err
		}

		sealed, err := s.vault.Seal(cardID.String(), plain)
		if err != nil {
			return StockResult{}, fmt.Errorf("seal code: %w", err)
		}

		if err := writeCardRows(ctx, tx, cardWrite{
			CardID:    cardID,
			OwnerID:   supplierID,
			PackageID: pkg.ID,
			Mac:       s.hasher.Mac(plain),
			Lookup:    s.hasher.Lookup(plain),
			Sealed:    sealed,
			Realm:     "nl",
			Status:    domain.CardUnused,
			OrderID:   &orderID,
			Grant:     pkg.Grant,
			Note:      "supplier stock",
			Now:       now,
		}); err != nil {
			return StockResult{}, err
		}

		cardIDs = append(cardIDs, cardID)
	}

	// The order is finished here rather than by a separate Fulfil call, because
	// the cards exist in this transaction and an order left at 'paid' with its
	// cards already written is exactly the stuck state orders_pending_idx
	// exists to hunt for.
	const finish = `
		UPDATE orders SET status = 'fulfilled', updated_at = now()
		WHERE id = $1 AND status = 'paid'`

	tag, err := tx.Exec(ctx, finish, orderID)
	if err != nil {
		return StockResult{}, fmt.Errorf("finish stock order: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return StockResult{}, fmt.Errorf(
			"stock order %s was not 'paid' when its cards were written", orderID)
	}

	return StockResult{
		OrderID:      orderID,
		CardIDs:      cardIDs,
		SpentMinor:   total,
		BalanceAfter: after,
		Currency:     pkg.Currency,
	}, nil
}

// ─── Sending vouchers ────────────────────────────────────────────────────

// Recipient is one person a voucher is going to.
type Recipient struct {
	Phone string
	Name  string
}

// DistributeRequest is one batch.
type DistributeRequest struct {
	SupplierID uuid.UUID
	PackageID  uuid.UUID
	Recipients []Recipient
	Channel    string
	Actor      audit.Actor
	Now        time.Time
}

// DistributeResult is the batch as created, before anything has been sent.
type DistributeResult struct {
	BatchID uuid.UUID

	// BoughtOrderID is set when stock was short and the shortfall was bought
	// in the same transaction. Nil when existing stock covered the batch.
	BoughtOrderID *uuid.UUID

	TotalCostMinor   int64
	TotalRetailMinor int64
	Currency         string

	Distributions []Distribution
}

// Distribute assigns one card per recipient, buying any shortfall first.
//
// ─── Buy-on-demand ───────────────────────────────────────────────────────
//
// PRD §4: "A supplier can sell a package they do not hold in stock: the sale
// purchases it from the wallet in the same action. Without this, a supplier
// facing a customer who wants something unusual has to say no."
//
// So this counts the stock it has, buys only the difference, and assigns the
// whole batch — in one transaction, so a supplier is never charged for a
// shortfall whose batch then failed to create.
//
// Nothing is sent here. Every row lands as 'queued' and a job does the
// sending, because the supplier's phone must never be the thing that sends:
// PRD §4 again, "the send is unverifiable, uses the supplier's own credit,
// cannot be retried, produces no audit trail, and silently fails when they
// have no signal."
func (s *Supplier) Distribute(ctx context.Context, in DistributeRequest) (DistributeResult, error) {
	switch {
	case len(in.Recipients) == 0:
		return DistributeResult{}, ErrNoRecipients
	case len(in.Recipients) > MaxBatchRecipients:
		return DistributeResult{}, fmt.Errorf("%w: at most %d",
			ErrTooManyRecipients, MaxBatchRecipients)
	case in.Channel != "sms" && in.Channel != "whatsapp":
		return DistributeResult{}, fmt.Errorf("%w: channel %q", ErrInvalid, in.Channel)
	case !in.Actor.Valid():
		return DistributeResult{}, orders.ErrBadActor
	}

	tx, err := s.p.db.Begin(ctx)
	if err != nil {
		return DistributeResult{}, err
	}
	defer tx.Rollback(ctx)

	pkg, err := readResalePackage(ctx, tx, in.PackageID)
	if err != nil {
		return DistributeResult{}, err
	}

	want := len(in.Recipients)

	// Locked before counting. Two batches from the same supplier arriving
	// together would otherwise both count the same stock, both decide no
	// shortfall, and the second would find the cards gone.
	held, err := lockFreeStock(ctx, tx, in.SupplierID, in.PackageID, want)
	if err != nil {
		return DistributeResult{}, err
	}

	out := DistributeResult{Currency: pkg.Currency}

	if short := want - len(held); short > 0 {
		bought, err := s.buyInto(ctx, tx, in.SupplierID, pkg, short, in.Actor, in.Now)
		if err != nil {
			return DistributeResult{}, err
		}
		out.BoughtOrderID = &bought.OrderID
		held = append(held, bought.CardIDs...)
	}

	batchID, err := uuid.NewV7()
	if err != nil {
		return DistributeResult{}, err
	}
	out.BatchID = batchID

	const mkDist = `
		INSERT INTO distributions
			(id, batch_id, supplier_user_id, card_id,
			 recipient_phone, recipient_name, channel, status,
			 cost_minor, retail_minor)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, 'queued', $8, $9)`

	for i, r := range in.Recipients {
		distID, err := uuid.NewV7()
		if err != nil {
			return DistributeResult{}, err
		}

		if _, err := tx.Exec(ctx, mkDist, distID, batchID, in.SupplierID,
			held[i], r.Phone, r.Name, in.Channel,
			pkg.WholesaleMinor, pkg.RetailMinor); err != nil {
			return DistributeResult{}, fmt.Errorf("create distribution: %w", err)
		}

		// If the recipient already has a NetLink account, tell them a code is
		// on its way. In the same transaction as the distribution, so a
		// notification cannot exist for a delivery that rolled back.
		//
		// Matched on the phone number rather than asked for, because the
		// supplier types a number and does not know whether it belongs to an
		// account. A number with no account gets nothing here and the SMS is
		// the whole delivery — which is the common case and is fine.
		//
		// The card id is NOT set, so this is not deduplicated: a customer who
		// buys from the same supplier twice should hear about both.
		if err := s.notifyRecipient(ctx, tx, r.Phone, held[i]); err != nil {
			return DistributeResult{}, err
		}

		out.TotalCostMinor += pkg.WholesaleMinor
		out.TotalRetailMinor += pkg.RetailMinor
		out.Distributions = append(out.Distributions, Distribution{
			ID:             distID,
			BatchID:        batchID,
			RecipientPhone: r.Phone,
			RecipientName:  r.Name,
			PackageID:      pkg.ID,
			Channel:        in.Channel,
			CostMinor:      pkg.WholesaleMinor,
			RetailMinor:    pkg.RetailMinor,
			Currency:       pkg.Currency,
			CardID:         held[i],
			Status:         "queued",
			CreatedAt:      in.Now,
		})
	}

	e := in.Actor.Entry(audit.VouchersDistributed)
	e.TargetType = "distribution_batch"
	e.TargetID = &batchID
	e.After = map[string]any{
		"packageId":   pkg.ID.String(),
		"recipients":  want,
		"channel":     in.Channel,
		"costMinor":   out.TotalCostMinor,
		"retailMinor": out.TotalRetailMinor,
	}
	if err := audit.Log(ctx, tx, e); err != nil {
		return DistributeResult{}, fmt.Errorf("record the distribution: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return DistributeResult{}, fmt.Errorf("commit: %w", err)
	}
	return out, nil
}

// notifyRecipient tells a registered buyer that a code is on its way.
//
// Does nothing when the number belongs to no account, which is the common case
// — most people a supplier sells to have never installed the app, and the SMS
// is the whole delivery for them.
//
// 'voucherReceived' rather than 'purchase': they did not buy it here, somebody
// handed it to them, and the app renders the two differently. The deep link
// points at the claim screen, because the card is still the supplier's until
// they claim it — see store.Cards.Claim.
func (s *Supplier) notifyRecipient(ctx context.Context, tx pgx.Tx,
	phone string, cardID uuid.UUID) error {

	const find = `
		SELECT id FROM users
		WHERE phone_e164 = $1 AND status = 'active' AND role IN ('customer', 'supplier')`

	var userID uuid.UUID
	err := tx.QueryRow(ctx, find, phone).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look up the recipient: %w", err)
	}

	return s.p.Me().Notify(ctx, tx, NewNotification{
		UserID:  userID,
		Type:    "voucherReceived",
		TitleAr: "وصلك رمز نت لينك",
		TitleEn: "A NetLink code is waiting for you",
		BodyAr:  "أرسل لك أحد الموزعين رمزًا. أضفه إلى حسابك لتستخدمه في أي شبكة نت لينك.",
		BodyEn:  "A supplier sent you a code. Add it to your account to use it on any NetLink network.",

		DeepLink: "netlink://cards/claim",
	})
}

// lockFreeStock takes up to n of a supplier's unsent cards and locks them.
//
// FOR UPDATE on cards, not SKIP LOCKED. Skipping would quietly send a smaller
// batch than asked for and then buy the difference — charging the supplier for
// stock he already owned. Waiting is right: the other transaction either
// commits, and these cards are genuinely taken, or rolls back and they are
// free.
func lockFreeStock(ctx context.Context, tx pgx.Tx, supplierID, packageID uuid.UUID,
	n int) ([]uuid.UUID, error) {

	const sql = `
		SELECT c.id
		FROM cards c
		LEFT JOIN distributions d ON d.card_id = c.id
		WHERE c.owner_user_id = $1
		  AND c.package_id = $2
		  AND c.status = 'unused'
		  AND d.id IS NULL
		ORDER BY c.created_at
		LIMIT $3
		FOR UPDATE OF c`

	rows, err := tx.Query(ctx, sql, supplierID, packageID, n)
	if err != nil {
		return nil, fmt.Errorf("lock stock: %w", err)
	}
	defer rows.Close()

	out := make([]uuid.UUID, 0, n)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ─── Delivery outcomes ───────────────────────────────────────────────────

// MarkSent records that the gateway accepted a voucher message.
//
// "Accepted", not "delivered". internal/sms is explicit that a 200 from the
// gateway means queued on an Android handset, so 'sent' is the strongest thing
// this can honestly claim.
func (s *Supplier) MarkSent(ctx context.Context, distID uuid.UUID, at time.Time) error {
	const q = `
		UPDATE distributions
		SET status = 'sent', sent_at = $2, failure_reason = NULL
		WHERE id = $1 AND status IN ('queued', 'failed')`

	tag, err := s.p.db.Exec(ctx, q, distID, at)
	if err != nil {
		return fmt.Errorf("mark distribution sent: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNoSuchRow
	}
	return nil
}

// MarkFailed records why a voucher could not be sent.
//
// The supplier is NOT refunded here. The card still exists, still works, and
// is still theirs — only the message failed. A resend uses the same card,
// which is why ResendDistribution charges nothing.
func (s *Supplier) MarkFailed(ctx context.Context, distID uuid.UUID, reason string) error {
	const q = `
		UPDATE distributions
		SET status = 'failed', failure_reason = $2
		WHERE id = $1 AND status IN ('queued', 'sent')`

	tag, err := s.p.db.Exec(ctx, q, distID, reason)
	if err != nil {
		return fmt.Errorf("mark distribution failed: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNoSuchRow
	}
	return nil
}

// ResendDistribution puts a failed delivery back in the queue.
//
// Free, deliberately. The card was bought and still exists; what failed was a
// text message. Charging again would make a gateway outage cost the supplier
// money, and they would stop retrying — which means customers who paid never
// get their code.
func (s *Supplier) ResendDistribution(ctx context.Context, userID, distID uuid.UUID) (Distribution, error) {
	const q = `
		UPDATE distributions
		SET status = 'queued', failure_reason = NULL
		WHERE id = $1 AND supplier_user_id = $2 AND status = 'failed'`

	tag, err := s.p.db.Exec(ctx, q, distID, userID)
	if err != nil {
		return Distribution{}, fmt.Errorf("requeue distribution: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Not theirs, not there, or not failed. The first two answer
		// ErrNoSuchRow for the usual reason; the third is a real distinction
		// the supplier needs, so it is read back to say which.
		d, derr := s.DistributionFor(ctx, userID, distID)
		if derr != nil {
			return Distribution{}, derr
		}
		return Distribution{}, fmt.Errorf("%w: that delivery is %s, not failed",
			ErrInvalid, d.Status)
	}

	return s.DistributionFor(ctx, userID, distID)
}

// PendingSends returns queued deliveries for the sender job to work through.
//
// Ordered oldest first so a backlog drains fairly, and limited because the
// gateway is one phone: handing the job five hundred rows would have it hold
// them all in memory and still send them one at a time.
func (s *Supplier) PendingSends(ctx context.Context, limit int) ([]PendingSend, error) {
	if limit <= 0 {
		limit = 20
	}

	const q = `
		SELECT d.id, d.recipient_phone, d.channel, d.card_id,
		       c.code_encrypted, COALESCE(p.name, '{}'::jsonb),
		       u.locale
		FROM distributions d
		JOIN cards c         ON c.id = d.card_id
		JOIN users u         ON u.id = d.supplier_user_id
		LEFT JOIN packages p ON p.id = c.package_id
		WHERE d.status = 'queued'
		ORDER BY d.created_at
		LIMIT $1`

	rows, err := s.p.db.Query(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("read pending sends: %w", err)
	}
	defer rows.Close()

	out := []PendingSend{}
	for rows.Next() {
		var (
			p      PendingSend
			sealed []byte
		)
		if err := rows.Scan(&p.ID, &p.Phone, &p.Channel, &p.CardID,
			&sealed, &p.PackageName, &p.Locale); err != nil {
			return nil, err
		}

		// Opened here rather than in the job, so the encryption key stays
		// inside the store and the only thing that crosses the boundary is the
		// message the customer is about to receive anyway.
		if len(sealed) > 0 {
			plain, err := s.vault.Open(p.CardID.String(), sealed)
			if err != nil {
				return nil, fmt.Errorf("open code for distribution %s: %w", p.ID, err)
			}
			p.Code = plain
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PendingSend is one voucher message waiting to go out.
type PendingSend struct {
	ID          uuid.UUID
	Phone       string
	Channel     string
	CardID      uuid.UUID
	Code        string
	PackageName map[string]string
	Locale      string
}
