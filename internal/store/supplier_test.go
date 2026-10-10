package store_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The supplier's money, against a real database.
//
// These are the first queries in this system that move a balance and create
// something worth money in the same breath, so most of what is checked here is
// not "does it return the row" but "is it still consistent when it fails".
//
// The wallet is the part to be strict about. PRD §5: the supplier wallet is
// prepaid with no credit line, and NetLink never carries reseller debt. That
// is one CHECK constraint and one WHERE clause away from being untrue.

func supplierStore(t *testing.T, f *fixture) *store.Supplier {
	t.Helper()

	var hk, vk [32]byte
	if _, err := io.ReadFull(rand.Reader, hk[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(rand.Reader, vk[:]); err != nil {
		t.Fatal(err)
	}

	hasher, err := code.NewHasher(hk[:])
	if err != nil {
		t.Fatal(err)
	}
	vault, err := code.NewVault(vk[:])
	if err != nil {
		t.Fatal(err)
	}
	return store.NewSupplierStore(f.pg, hasher, vault)
}

// newSupplier makes a user with the supplier role.
//
// Same phone-number care as newUser, and for the reason written there: id() is
// uuid v7, so its leading characters are a timestamp and two users made on
// consecutive lines share almost all of them.
func newSupplier(t *testing.T, f *fixture) uuid.UUID {
	t.Helper()
	u := id()
	n := seededCustomers.Add(1)

	exec(t, f.pool, `INSERT INTO users
	                 (id, phone_e164, phone_hash, full_name, role, status, password_hash)
	                 VALUES ($1, $2, $3, 'Test Supplier', 'supplier', 'active', 'x')`,
		u, fmt.Sprintf("+9677%08d", n%100000000), []byte("hash-"+u.String()))
	return u
}

// resalable gives the fixture package a wholesale price so a supplier can buy
// it. The fixture's package is retail-only, which is itself the correct
// default — see ErrNotForResale.
func resalable(t *testing.T, f *fixture, wholesale int64) {
	t.Helper()
	exec(t, f.pool, `UPDATE packages SET wholesale_price_minor = $2 WHERE id = $1`,
		f.pkg, wholesale)
}

// fund puts money in a supplier's wallet the short way, through a paid top-up
// order, because that is the only path that exists and a test that inserted
// into wallets directly would prove nothing about it.
func fund(t *testing.T, s *store.Supplier, f *fixture, supplier uuid.UUID, amount int64) {
	t.Helper()
	ctx := context.Background()

	o, err := s.TopUp(ctx, supplier, amount, "YER", "manual", time.Now())
	if err != nil {
		t.Fatalf("TopUp: %v", err)
	}
	exec(t, f.pool, `UPDATE orders SET status = 'paid' WHERE id = $1`, o.ID)

	if _, err := s.CreditTopUp(ctx, audit.System("test funding"), o.ID); err != nil {
		t.Fatalf("CreditTopUp: %v", err)
	}
}

// walletBalance reads the balance straight out of the table, so a test can
// disagree with the store rather than ask it the same question twice.
func walletBalance(t *testing.T, f *fixture, supplier uuid.UUID) int64 {
	t.Helper()
	var bal int64
	if err := f.pool.QueryRow(context.Background(),
		`SELECT balance_minor FROM wallets WHERE user_id = $1`, supplier).
		Scan(&bal); err != nil {
		t.Fatalf("read balance: %v", err)
	}
	return bal
}

// ─── The wallet ──────────────────────────────────────────────────────────

func TestAWalletIsCreatedTheFirstTimeASupplierLooksAtIt(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	sup := newSupplier(t, f)

	w, err := s.WalletFor(context.Background(), sup)
	if err != nil {
		t.Fatalf("WalletFor: %v — a promoted account would see a 500 here", err)
	}
	if w.BalanceMinor != 0 {
		t.Errorf("balance = %d, want 0", w.BalanceMinor)
	}
	if w.Currency != "YER" {
		t.Errorf("currency = %q, want YER", w.Currency)
	}
}

// A top-up is a request for money, not money.
//
// If the balance grew when the order was created, a supplier could ask for ten
// million, never pay, and buy stock with it.
func TestATopUpCreditsNothingUntilItIsPaid(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	o, err := s.TopUp(ctx, sup, 500000, "YER", "manual", time.Now())
	if err != nil {
		t.Fatalf("TopUp: %v", err)
	}
	if o.Status != "pending" {
		t.Errorf("status = %q, want pending", o.Status)
	}

	if got := walletBalance(t, f, sup); got != 0 {
		t.Fatalf("balance = %d after an unpaid top-up, want 0 — "+
			"this is a supplier spending money they never sent", got)
	}

	// And it shows as pending, so the app can say "waiting for your payment"
	// rather than silently showing nothing.
	w, err := s.WalletFor(ctx, sup)
	if err != nil {
		t.Fatal(err)
	}
	if w.PendingMinor != 500000 {
		t.Errorf("pending = %d, want 500000", w.PendingMinor)
	}
	if w.BalanceMinor != 0 {
		t.Errorf("balance = %d, want 0 — pending must never be added in", w.BalanceMinor)
	}
}

// The webhook retry test.
//
// Payment providers deliver the same notification two or three times. Crediting
// per delivery is the single most expensive bug available in this file.
func TestCreditingOneTopUpTwiceCreditsItOnce(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	o, err := s.TopUp(ctx, sup, 300000, "YER", "manual", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	exec(t, f.pool, `UPDATE orders SET status = 'paid' WHERE id = $1`, o.ID)

	actor := audit.System("provider webhook")

	first, err := s.CreditTopUp(ctx, actor, o.ID)
	if err != nil {
		t.Fatalf("first CreditTopUp: %v", err)
	}
	if first != 300000 {
		t.Errorf("balance after first = %d, want 300000", first)
	}

	// The same webhook again. Must not be an error — an error makes a provider
	// retry harder — and must not credit again.
	if _, err := s.CreditTopUp(ctx, actor, o.ID); err != nil {
		t.Fatalf("second CreditTopUp returned %v; a retried webhook is "+
			"correct behaviour and must be accepted quietly", err)
	}

	if got := walletBalance(t, f, sup); got != 300000 {
		t.Fatalf("balance = %d after two deliveries of one payment, want 300000", got)
	}

	// And exactly one ledger row, because the ledger is what a dispute is
	// settled from.
	var entries int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM wallet_entries e
		 JOIN wallets w ON w.id = e.wallet_id WHERE w.user_id = $1`, sup).
		Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if entries != 1 {
		t.Errorf("%d ledger rows for one payment, want 1", entries)
	}
}

// PRD §5: "no credit line in v1". This is that sentence as a test.
func TestTheWalletCannotBeOverdrawn(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, sup, 150000) // enough for one card, not two

	_, err := s.BuyStock(ctx, store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 2,
		Actor: audit.Supplier(sup), Now: time.Now(),
	})
	if !errors.Is(err, store.ErrInsufficientWallet) {
		t.Fatalf("BuyStock with too little money returned %v, "+
			"want ErrInsufficientWallet", err)
	}

	if got := walletBalance(t, f, sup); got != 150000 {
		t.Errorf("balance = %d after a refused purchase, want 150000", got)
	}
}

// The atomicity test, and the reason every function in supplier_stock.go opens
// its own transaction.
//
// A refused purchase must leave nothing behind: no order, no payment row, no
// cards. An order at 'paid' with no cards is exactly what orders_pending_idx
// exists to hunt for, and manufacturing one in a failure path would have the
// stuck-order alert firing for purchases that never happened.
func TestARefusedPurchaseLeavesNothingBehind(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, sup, 50000)

	if _, err := s.BuyStock(ctx, store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 1,
		Actor: audit.Supplier(sup), Now: time.Now(),
	}); !errors.Is(err, store.ErrInsufficientWallet) {
		t.Fatalf("want ErrInsufficientWallet, got %v", err)
	}

	for _, c := range []struct {
		what string
		q    string
	}{
		{"stock orders", `SELECT count(*)::int FROM orders
		                  WHERE user_id = $1 AND payment_method = 'wallet'`},
		{"cards", `SELECT count(*)::int FROM cards WHERE owner_user_id = $1`},
		{"wallet payments", `SELECT count(*)::int FROM payments p
		                     JOIN orders o ON o.id = p.order_id
		                     WHERE o.user_id = $1 AND p.provider = 'wallet'`},
	} {
		var n int
		if err := f.pool.QueryRow(ctx, c.q, sup).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%d %s survived a refused purchase, want 0", n, c.what)
		}
	}
}

// ─── Buying stock ────────────────────────────────────────────────────────

func TestBuyingStockDebitsTheWalletAndIssuesThatManyCards(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, sup, 1000000)

	res, err := s.BuyStock(ctx, store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 3,
		Actor: audit.Supplier(sup), Now: time.Now(),
	})
	if err != nil {
		t.Fatalf("BuyStock: %v", err)
	}

	if len(res.CardIDs) != 3 {
		t.Fatalf("%d cards, want 3", len(res.CardIDs))
	}
	if res.SpentMinor != 300000 {
		t.Errorf("spent %d, want 300000 (3 × wholesale)", res.SpentMinor)
	}
	if res.BalanceAfter != 700000 {
		t.Errorf("balance after = %d, want 700000", res.BalanceAfter)
	}

	// Every card has to have all three of its rows, because the nightly
	// reconciliation compares the entitlement to the balance and a card
	// missing either is drift nobody can trace to a purchase.
	for _, cardID := range res.CardIDs {
		var owner uuid.UUID
		var status string
		var ents, bals int
		if err := f.pool.QueryRow(ctx, `
			SELECT c.owner_user_id, c.status,
			       (SELECT count(*)::int FROM card_entitlements WHERE card_id = c.id),
			       (SELECT count(*)::int FROM card_balances     WHERE card_id = c.id)
			FROM cards c WHERE c.id = $1`, cardID).
			Scan(&owner, &status, &ents, &bals); err != nil {
			t.Fatal(err)
		}
		if owner != sup {
			t.Errorf("card %s is owned by %s, want the supplier %s", cardID, owner, sup)
		}
		if status != "unused" {
			t.Errorf("card %s is %q, want unused — stock has never been logged in", cardID, status)
		}
		if ents != 1 || bals != 1 {
			t.Errorf("card %s has %d entitlements and %d balances, want 1 and 1",
				cardID, ents, bals)
		}
	}
}

// A package with no wholesale price is not for sale to suppliers.
//
// NULL is the default, so this is also the test that a package nobody has
// priced for resale cannot be bought by accident at retail — or worse, at zero.
func TestAPackageWithNoWholesalePriceCannotBeBoughtAsStock(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	sup := newSupplier(t, f)

	fund(t, s, f, sup, 1000000)

	_, err := s.BuyStock(context.Background(), store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 1,
		Actor: audit.Supplier(sup), Now: time.Now(),
	})
	if !errors.Is(err, store.ErrNotForResale) {
		t.Fatalf("got %v, want ErrNotForResale — an unpriced package must not "+
			"be sellable to a supplier at all", err)
	}
}

// The ledger has to add up to the balance. A nightly job asserts this in
// production; this asserts it after every movement a supplier can cause.
func TestTheLedgerAlwaysAddsUpToTheBalance(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)

	fund(t, s, f, sup, 1000000)
	if _, err := s.BuyStock(ctx, store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 2,
		Actor: audit.Supplier(sup), Now: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	fund(t, s, f, sup, 50000)

	var sum, balance, lastAfter int64
	if err := f.pool.QueryRow(ctx, `
		SELECT COALESCE(sum(e.delta_minor), 0), w.balance_minor,
		       (SELECT e2.balance_after_minor FROM wallet_entries e2
		        WHERE e2.wallet_id = w.id
		        ORDER BY e2.created_at DESC, e2.id DESC LIMIT 1)
		FROM wallets w
		LEFT JOIN wallet_entries e ON e.wallet_id = w.id
		WHERE w.user_id = $1
		GROUP BY w.id, w.balance_minor`, sup).
		Scan(&sum, &balance, &lastAfter); err != nil {
		t.Fatal(err)
	}

	want := int64(1000000 - 200000 + 50000)
	if balance != want {
		t.Errorf("balance = %d, want %d", balance, want)
	}
	if sum != balance {
		t.Errorf("ledger sums to %d but the wallet says %d — this is the drift "+
			"the nightly reconciliation exists to find", sum, balance)
	}
	if lastAfter != balance {
		t.Errorf("last balance_after = %d but the wallet says %d", lastAfter, balance)
	}
}

// ─── Buy-on-demand ───────────────────────────────────────────────────────

// PRD §4: "A supplier can sell a package they do not hold in stock: the sale
// purchases it from the wallet in the same action."
//
// The number that matters is how much was bought. Buying the whole batch when
// some was already in stock charges the supplier twice for cards he owns.
func TestBuyOnDemandBuysOnlyTheShortfall(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, sup, 1000000)

	// Two in stock.
	if _, err := s.BuyStock(ctx, store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 2,
		Actor: audit.Supplier(sup), Now: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	before := walletBalance(t, f, sup)

	// Send to three people. One card short.
	res, err := s.Distribute(ctx, store.DistributeRequest{
		SupplierID: sup, PackageID: f.pkg, Channel: "sms",
		Recipients: []store.Recipient{
			{Phone: "+967700000001", Name: "A"},
			{Phone: "+967700000002", Name: "B"},
			{Phone: "+967700000003"},
		},
		Actor: audit.Supplier(sup), Now: time.Now(),
	})
	if err != nil {
		t.Fatalf("Distribute: %v", err)
	}

	if len(res.Distributions) != 3 {
		t.Fatalf("%d distributions, want 3", len(res.Distributions))
	}
	if res.BoughtOrderID == nil {
		t.Fatal("nothing was bought, but stock was one short")
	}

	spent := before - walletBalance(t, f, sup)
	if spent != 100000 {
		t.Errorf("spent %d on the shortfall, want 100000 — one card, not three",
			spent)
	}
}

// Existing stock gets used. The same guarantee from the other side: a supplier
// with enough stock must not be charged anything to send it.
func TestADistributionWithEnoughStockCostsNothingMore(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, sup, 1000000)

	if _, err := s.BuyStock(ctx, store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 2,
		Actor: audit.Supplier(sup), Now: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	before := walletBalance(t, f, sup)

	res, err := s.Distribute(ctx, store.DistributeRequest{
		SupplierID: sup, PackageID: f.pkg, Channel: "sms",
		Recipients: []store.Recipient{{Phone: "+967700000011"}},
		Actor:      audit.Supplier(sup), Now: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.BoughtOrderID != nil {
		t.Error("stock was bought when there was plenty")
	}
	if got := walletBalance(t, f, sup); got != before {
		t.Errorf("balance moved from %d to %d sending stock already owned",
			before, got)
	}
}

// Sent stock is not stock.
func TestInventoryStopsCountingACardOnceItIsSent(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, sup, 1000000)

	if _, err := s.BuyStock(ctx, store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 3,
		Actor: audit.Supplier(sup), Now: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	inv, err := s.Inventory(ctx, sup)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv) != 1 || inv[0].Count != 3 {
		t.Fatalf("inventory = %+v, want one group of 3", inv)
	}
	if inv[0].WholesaleMinor != 100000 || inv[0].RetailMinor != 150000 {
		t.Errorf("prices = %d/%d, want 100000 wholesale and 150000 retail",
			inv[0].WholesaleMinor, inv[0].RetailMinor)
	}

	if _, err := s.Distribute(ctx, store.DistributeRequest{
		SupplierID: sup, PackageID: f.pkg, Channel: "sms",
		Recipients: []store.Recipient{{Phone: "+967700000021"}},
		Actor:      audit.Supplier(sup), Now: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	inv, err = s.Inventory(ctx, sup)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv) != 1 || inv[0].Count != 2 {
		t.Fatalf("inventory = %+v after sending one, want one group of 2", inv)
	}
}

// ─── Deliveries ──────────────────────────────────────────────────────────

func TestAStrangerCannotReadYourDistribution(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	mine := newSupplier(t, f)
	theirs := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, mine, 1000000)

	res, err := s.Distribute(ctx, store.DistributeRequest{
		SupplierID: mine, PackageID: f.pkg, Channel: "sms",
		Recipients: []store.Recipient{{Phone: "+967700000031"}},
		Actor:      audit.Supplier(mine), Now: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	distID := res.Distributions[0].ID

	// A delivery carries a customer's phone number and points at a working
	// access code. Reading someone else's is reading their customer list.
	if _, err := s.DistributionFor(ctx, theirs, distID); !errors.Is(err, store.ErrNoSuchRow) {
		t.Errorf("another supplier read the delivery: %v", err)
	}
	if _, err := s.ResendDistribution(ctx, theirs, distID); !errors.Is(err, store.ErrNoSuchRow) {
		t.Errorf("another supplier resent the delivery: %v", err)
	}
}

// Resending is free, and only from failed.
//
// Free because the card was already bought and what failed was a text message.
// Charging for a gateway outage makes suppliers stop retrying, and then
// customers who paid never get their code.
func TestResendingIsFreeAndOnlyFromFailed(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, sup, 1000000)

	res, err := s.Distribute(ctx, store.DistributeRequest{
		SupplierID: sup, PackageID: f.pkg, Channel: "sms",
		Recipients: []store.Recipient{{Phone: "+967700000041"}},
		Actor:      audit.Supplier(sup), Now: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	distID := res.Distributions[0].ID

	// Queued, not failed. Resending now would duplicate a message already on
	// its way.
	if _, err := s.ResendDistribution(ctx, sup, distID); err == nil {
		t.Error("resent a queued delivery; only a failed one may be retried")
	}

	if err := s.MarkFailed(ctx, distID, "no_signal"); err != nil {
		t.Fatal(err)
	}

	before := walletBalance(t, f, sup)

	got, err := s.ResendDistribution(ctx, sup, distID)
	if err != nil {
		t.Fatalf("ResendDistribution: %v", err)
	}
	if got.Status != "queued" {
		t.Errorf("status = %q, want queued", got.Status)
	}
	if got.FailureReason != "" {
		t.Errorf("failure reason = %q, want it cleared on requeue", got.FailureReason)
	}
	if after := walletBalance(t, f, sup); after != before {
		t.Errorf("a resend cost %d; it must be free", before-after)
	}
}

// One card, one person. distributions_one_card says so; this proves the code
// above never tries to break it.
func TestTwoBatchesNeverSendTheSameCardTwice(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()
	sup := newSupplier(t, f)

	resalable(t, f, 100000)
	fund(t, s, f, sup, 1000000)

	if _, err := s.BuyStock(ctx, store.StockPurchase{
		SupplierID: sup, PackageID: f.pkg, Quantity: 2,
		Actor: audit.Supplier(sup), Now: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	seen := map[uuid.UUID]bool{}
	for i := 0; i < 2; i++ {
		res, err := s.Distribute(ctx, store.DistributeRequest{
			SupplierID: sup, PackageID: f.pkg, Channel: "sms",
			Recipients: []store.Recipient{
				{Phone: fmt.Sprintf("+9677000005%02d", i)},
			},
			Actor: audit.Supplier(sup), Now: time.Now(),
		})
		if err != nil {
			t.Fatalf("batch %d: %v", i, err)
		}
		card := res.Distributions[0].CardID
		if seen[card] {
			t.Fatalf("card %s was sent to two different people", card)
		}
		seen[card] = true
	}
}

func TestADistributionToNobodyIsRefused(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	sup := newSupplier(t, f)

	resalable(t, f, 100000)

	_, err := s.Distribute(context.Background(), store.DistributeRequest{
		SupplierID: sup, PackageID: f.pkg, Channel: "sms",
		Recipients: nil,
		Actor:      audit.Supplier(sup), Now: time.Now(),
	})
	if !errors.Is(err, store.ErrNoRecipients) {
		t.Errorf("got %v, want ErrNoRecipients", err)
	}
}

// The gateway is one Android phone. A batch of five hundred would hold it for
// hours and queue every OTP behind it, so nobody could register.
func TestABatchIsBounded(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	sup := newSupplier(t, f)

	resalable(t, f, 100000)

	many := make([]store.Recipient, store.MaxBatchRecipients+1)
	for i := range many {
		many[i] = store.Recipient{Phone: fmt.Sprintf("+96770%06d", i)}
	}

	_, err := s.Distribute(context.Background(), store.DistributeRequest{
		SupplierID: sup, PackageID: f.pkg, Channel: "sms",
		Recipients: many,
		Actor:      audit.Supplier(sup), Now: time.Now(),
	})
	if !errors.Is(err, store.ErrTooManyRecipients) {
		t.Errorf("got %v, want ErrTooManyRecipients", err)
	}
}

// ─── Contact matching ────────────────────────────────────────────────────

// Raw numbers never leave the device, and a match must not become a way to
// turn any phone number into a person's name.
func TestContactMatchingAnswersEveryHashAndNamesOnlyDiscoverableUsers(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)
	ctx := context.Background()

	// Two real users: one discoverable, one not. phone_hash is SHA-256 of the
	// E.164 number, computed here exactly as registration computes it.
	hidden := newSupplier(t, f)
	shown := newSupplier(t, f)

	var hiddenPhone, shownPhone string
	for u, dst := range map[uuid.UUID]*string{hidden: &hiddenPhone, shown: &shownPhone} {
		if err := f.pool.QueryRow(ctx,
			`SELECT phone_e164 FROM users WHERE id = $1`, u).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}

	hashOf := func(phone string) string {
		sum := sha256.Sum256([]byte(phone))
		return hex.EncodeToString(sum[:])
	}

	exec(t, f.pool, `UPDATE users SET phone_hash = $2, full_name = 'Hidden Person'
	                 WHERE id = $1`, hidden, sha256sum(hiddenPhone))
	exec(t, f.pool, `UPDATE users SET phone_hash = $2, full_name = 'Shown Person',
	                 discoverable = true WHERE id = $1`, shown, sha256sum(shownPhone))

	stranger := hashOf("+967999999999")

	got, err := s.MatchContacts(ctx, []string{
		hashOf(hiddenPhone), hashOf(shownPhone), stranger,
	})
	if err != nil {
		t.Fatalf("MatchContacts: %v", err)
	}

	// Every hash asked about gets an answer. Dropping the misses would make
	// "not a user" and "the request lost some entries" indistinguishable.
	if len(got) != 3 {
		t.Fatalf("%d answers for 3 hashes, want 3", len(got))
	}

	byHash := map[string]store.ContactMatch{}
	for _, m := range got {
		byHash[m.PhoneHash] = m
	}

	if m := byHash[hashOf(hiddenPhone)]; !m.IsUser || m.DisplayName != "" {
		t.Errorf("hidden user: isUser=%v name=%q — want true and no name",
			m.IsUser, m.DisplayName)
	}
	if m := byHash[hashOf(shownPhone)]; !m.IsUser || m.DisplayName != "Shown Person" {
		t.Errorf("discoverable user: isUser=%v name=%q", m.IsUser, m.DisplayName)
	}
	if m := byHash[stranger]; m.IsUser {
		t.Error("a number nobody has registered came back as a user")
	}
}

func TestAMalformedContactHashIsRefused(t *testing.T) {
	f := seed(t)
	s := supplierStore(t, f)

	for _, bad := range []string{"not-hex", "abcd", ""} {
		if _, err := s.MatchContacts(context.Background(), []string{bad}); err == nil {
			t.Errorf("%q was accepted as a sha-256 digest", bad)
		}
	}
}

func sha256sum(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}
