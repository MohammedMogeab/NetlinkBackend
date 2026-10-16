package store_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// These need a real PostgreSQL, because what is being tested is a transaction.
// IssueCard writes seven things and any subset of them landing is a bug that
// either costs money or gives internet away. A fake store cannot fail halfway.

func ordersStore(t *testing.T, f *fixture) *store.OrdersStore {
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
	return store.NewOrdersStore(f.pg, hasher, vault)
}

// newUser makes a customer. The phone has to be a distinct valid E.164 number:
// users_phone_e164 checks the shape and the column is UNIQUE, so tests sharing
// one database would collide on a fixed value.
func newUser(t *testing.T, f *fixture) uuid.UUID {
	t.Helper()
	u := id()

	// From seededCustomers, the counter seedCustomer already uses, and for the
	// reason written beside it there: a phone derived from the uuid collides.
	//
	// It collided harder here. This read "the first eight characters in 1-9 of
	// the uuid", and id() is uuid.NewV7, which is time-ordered — the leading
	// characters ARE a timestamp. Two users created on consecutive lines share
	// almost all of them, so the pair in
	// TestTheQueryItselfRefusesAnotherUsersOrder was close to a guaranteed
	// duplicate rather than an unlucky one.
	//
	// The same counter as seedCustomer, not a second one: a private counter
	// would start at 1 and hand out phone numbers the other helper had already
	// used, which is the same failure one step further away.
	n := seededCustomers.Add(1)

	// The full uuid in phone_hash, not its first eight characters. That column
	// is unique too, and those eight characters are the same v7 timestamp.
	exec(t, f.pool, `INSERT INTO users
	                 (id, phone_e164, phone_hash, full_name, role, status, password_hash)
	                 VALUES ($1, $2, $3, 'Test Customer', 'customer', 'active', 'x')`,
		u, fmt.Sprintf("+9677%08d", n%100000000), []byte("hash-"+u.String()))
	return u
}

// newStaff is newUser with a different role.
//
// Separate helper rather than a parameter, because every existing caller
// means "a customer" and threading a role through all of them to serve one
// new test would make the common case read worse.
func newStaff(t *testing.T, f *fixture) uuid.UUID {
	t.Helper()
	u := id()
	n := seededCustomers.Add(1)

	exec(t, f.pool, `INSERT INTO users
	                 (id, phone_e164, phone_hash, full_name, role, status, password_hash)
	                 VALUES ($1, $2, $3, 'Test Staff', 'staff', 'active', 'x')`,
		u, fmt.Sprintf("+9677%08d", n%100000000), []byte("hash-"+u.String()))
	return u
}

func paidOrder(t *testing.T, f *fixture, s *store.OrdersStore,
	user uuid.UUID, topUp bool) orders.Order {
	t.Helper()
	ctx := context.Background()

	o := orders.Order{
		ID: id(), UserID: user, Status: "pending", Quantity: 1,
		PackageID: f.pkg, UnitPriceMinor: 150000, TotalMinor: 150000,
		Currency: "YER", PaymentMethod: "jaib", IsTopUp: topUp,
		CreatedAt: time.Now(),
	}
	if err := s.CreateOrder(ctx, o); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPayment(ctx, o.ID, "jaib", "ref-"+o.ID.String()[:8], 150000); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOrderStatus(ctx, o.ID, "paid"); err != nil {
		t.Fatal(err)
	}
	o.Status = "paid"
	return o
}

func oneGB() *int64 { v := int64(1) << 30; return &v }

func issueFor(o orders.Order, pkgID uuid.UUID) orders.Issue {
	return orders.Issue{
		OrderID: o.ID,
		UserID:  o.UserID,

		// A fresh actor per call, so a test asserting on one cannot pass against
		// a value every row happens to share.
		Actor:     audit.Staff(id()),
		PackageID: pkgID,
		Grant: orders.Grant{
			DataBytes:       oneGB(),
			ValiditySeconds: 30 * 86400,
			UploadBps:       2_000_000,
			DownloadBps:     4_000_000,
		},
		Realm:  "nl",
		Status: domain.CardUnused,
		Now:    time.Now(),
	}
}

// All six writes, or none. This checks the five that are easy to forget.
func TestIssueCardWritesEverythingAtOnce(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	o := paidOrder(t, f, s, user, false)
	cardID, err := s.IssueCard(ctx, issueFor(o, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	var (
		status    string
		owner     uuid.UUID
		orderRef  uuid.UUID
		activated *time.Time
		expires   *time.Time
		hasMac    bool
		hasLookup bool
		hasSealed bool
	)
	err = f.pool.QueryRow(ctx, `
		SELECT status, owner_user_id, issued_by_order_id, activated_at, expires_at,
		       code_mac IS NOT NULL, code_lookup IS NOT NULL, code_encrypted IS NOT NULL
		FROM cards WHERE id = $1`, cardID).
		Scan(&status, &owner, &orderRef, &activated, &expires,
			&hasMac, &hasLookup, &hasSealed)
	if err != nil {
		t.Fatal(err)
	}

	if status != "unused" {
		t.Errorf("card status %q, want unused", status)
	}
	if owner != user {
		t.Error("the card belongs to the wrong user")
	}
	if orderRef != o.ID {
		t.Error("the card does not point back at the order that paid for it")
	}
	if activated != nil || expires != nil {
		t.Errorf("an unused card has dates: activated=%v expires=%v", activated, expires)
	}
	if !hasMac || !hasLookup || !hasSealed {
		t.Errorf("code columns missing: mac=%v lookup=%v sealed=%v",
			hasMac, hasLookup, hasSealed)
	}

	// The entitlement: the truth, append only.
	var entitlements int
	var grantedData *int64
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*), max(data_bytes) FROM card_entitlements WHERE card_id = $1`,
		cardID).Scan(&entitlements, &grantedData); err != nil {
		t.Fatal(err)
	}
	if entitlements != 1 {
		t.Errorf("%d entitlement rows, want 1", entitlements)
	}
	if grantedData == nil || *grantedData != int64(1)<<30 {
		t.Errorf("granted %v, want 1 GB", grantedData)
	}

	// The balance: the same, added up, which the login path reads.
	var entitled *int64
	var used int64
	if err := f.pool.QueryRow(ctx,
		`SELECT data_entitled, data_used FROM card_balances WHERE card_id = $1`,
		cardID).Scan(&entitled, &used); err != nil {
		t.Fatal(err)
	}
	if entitled == nil || *entitled != int64(1)<<30 {
		t.Errorf("balance entitled %v, want 1 GB", entitled)
	}
	if used != 0 {
		t.Errorf("a new card has already used %d bytes", used)
	}

	// And the order, in the same transaction.
	var orderStatus string
	if err := f.pool.QueryRow(ctx,
		`SELECT status FROM orders WHERE id = $1`, o.ID).Scan(&orderStatus); err != nil {
		t.Fatal(err)
	}
	if orderStatus != "fulfilled" {
		t.Errorf("order status %q, want fulfilled", orderStatus)
	}
}

// The important one. If the order is not 'paid' the whole transaction must roll
// back: no card, no entitlement, no balance. Anything else is free internet.
func TestNothingIsWrittenIfTheOrderWasNotPaid(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	o := paidOrder(t, f, s, user, false)
	if err := s.SetOrderStatus(ctx, o.ID, "pending"); err != nil { // not paid
		t.Fatal(err)
	}

	before := countRows(t, f)

	if _, err := s.IssueCard(ctx, issueFor(o, f.pkg)); err == nil {
		t.Fatal("issued a card for an order that was not paid")
	}

	after := countRows(t, f)
	if before != after {
		t.Errorf("the transaction did not roll back: %+v then %+v", before, after)
	}
}

type counts struct{ cards, entitlements, balances int }

func countRows(t *testing.T, f *fixture) counts {
	t.Helper()
	var c counts
	err := f.pool.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM cards),
		       (SELECT count(*) FROM card_entitlements),
		       (SELECT count(*) FROM card_balances)`).
		Scan(&c.cards, &c.entitlements, &c.balances)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ─── Who issued it ───────────────────────────────────────────────────────

// Settling an order used to write no audit row at all, so the one action in the
// system that creates something worth money was the one action with no record of
// who did it.
func TestIssuingACardRecordsWhoDidIt(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	o := paidOrder(t, f, s, user, false)
	in := issueFor(o, f.pkg)

	cardID, err := s.IssueCard(ctx, in)
	if err != nil {
		t.Fatal(err)
	}

	if n := countAudit(t, f.pool, o.ID, "order.settled"); n != 1 {
		t.Fatalf("recorded %d rows as order.settled, want exactly 1", n)
	}

	var actorID uuid.UUID
	var actorType string
	var after map[string]any
	err = f.pool.QueryRow(ctx, `
		SELECT actor_id, actor_type, after FROM audit_log
		WHERE target_id = $1 AND action = 'order.settled'`, o.ID).
		Scan(&actorID, &actorType, &after)
	if err != nil {
		t.Fatal(err)
	}

	if actorID != *in.Actor.ID {
		t.Errorf("recorded actor %s, want %s", actorID, *in.Actor.ID)
	}
	if actorType != audit.ActorStaff {
		t.Errorf("recorded actor type %q, want %q", actorType, audit.ActorStaff)
	}

	// The card id, so the row leads to the thing that was created. Without it
	// the record says an order was settled and not what came out of it.
	if got := after["cardId"]; got != cardID.String() {
		t.Errorf("recorded cardId %v, want %s", got, cardID)
	}
	if got := after["isTopUp"]; got != false {
		t.Errorf("recorded isTopUp %v on a first purchase", got)
	}
}

// The row has to be inside the transaction, not after it. Written afterwards it
// is a row that goes missing exactly when the process dies between the two — and
// the card survives, which is the case somebody would later have to explain.
func TestAFailedSettlementRecordsNothing(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	o := paidOrder(t, f, s, user, false)
	if err := s.SetOrderStatus(ctx, o.ID, "pending"); err != nil { // not paid
		t.Fatal(err)
	}

	if _, err := s.IssueCard(ctx, issueFor(o, f.pkg)); err == nil {
		t.Fatal("issued a card for an order that was not paid")
	}

	if n := countAudit(t, f.pool, o.ID, "order.settled"); n != 0 {
		t.Errorf("recorded %d rows for a settlement that did not happen", n)
	}
}

// A top-up says so, and says which card it replaced. "A card was issued" is not
// enough to tell a purchase from a top-up, and only one of those is new money.
func TestATopUpRecordsWhatItReplaced(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	first := paidOrder(t, f, s, user, false)
	oldID, err := s.IssueCard(ctx, issueFor(first, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	second := paidOrder(t, f, s, user, true)
	in := issueFor(second, f.pkg)
	in.Replaces = &oldID
	in.Vanity = ""
	if _, err := s.IssueCard(ctx, in); err != nil {
		t.Fatal(err)
	}

	var after map[string]any
	err = f.pool.QueryRow(ctx, `
		SELECT after FROM audit_log
		WHERE target_id = $1 AND action = 'order.settled'`, second.ID).Scan(&after)
	if err != nil {
		t.Fatal(err)
	}

	if got := after["isTopUp"]; got != true {
		t.Errorf("recorded isTopUp %v on a top-up", got)
	}
	if got := after["replacesCardId"]; got != oldID.String() {
		t.Errorf("recorded replacesCardId %v, want %s", got, oldID)
	}
}

// audit_log is read by reports, exported for disputes, and looked at by more
// people than cards is. A code in there is a code given away.
//
// Its own vault rather than the shared helper's, so the real code can be
// decrypted and looked for by value instead of by guessing at its shape.
func TestTheAuditRowNeverCarriesTheCode(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	var hk, vk [32]byte
	if _, err := io.ReadFull(rand.Reader, hk[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(rand.Reader, vk[:]); err != nil {
		t.Fatal(err)
	}
	hasher, _ := code.NewHasher(hk[:])
	vault, _ := code.NewVault(vk[:])
	s := store.NewOrdersStore(f.pg, hasher, vault)

	user := newUser(t, f)
	o := paidOrder(t, f, s, user, false)
	cardID, err := s.IssueCard(ctx, issueFor(o, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	var sealed []byte
	if err := f.pool.QueryRow(ctx,
		`SELECT code_encrypted FROM cards WHERE id = $1`, cardID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	plain, err := vault.Open(cardID.String(), sealed)
	if err != nil {
		t.Fatal(err)
	}

	// The whole row as text, not just `after`: a secret in any column is a
	// secret in the table.
	var row string
	err = f.pool.QueryRow(ctx, `
		SELECT audit_log::text FROM audit_log
		WHERE target_id = $1 AND action = 'order.settled'`, o.ID).Scan(&row)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(row, plain) {
		t.Error("the audit row contains the card's code")
	}
	// The vanity part on its own is not a secret, but the hashes are: with
	// code_lookup a reader of this table could find any card by code.
	if strings.Contains(row, base64.StdEncoding.EncodeToString(hasher.Lookup(plain))) {
		t.Error("the audit row contains the code's lookup hash")
	}
}

// A top-up must move the old card to 'replaced' and link both directions, in the
// same transaction. cards_replaced_points_forward means a replaced card with no
// forward link cannot exist, so this cannot half-happen.
func TestATopUpReplacesTheOldCardBothWays(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	// A first card to top up.
	first := paidOrder(t, f, s, user, false)
	oldID, err := s.IssueCard(ctx, issueFor(first, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	// Then a top-up of it.
	second := paidOrder(t, f, s, user, true)
	in := issueFor(second, f.pkg)
	in.Replaces = &oldID
	in.Vanity = "AHMED"

	newID, err := s.IssueCard(ctx, in)
	if err != nil {
		t.Fatal(err)
	}

	var oldStatus string
	var replacedBy *uuid.UUID
	if err := f.pool.QueryRow(ctx,
		`SELECT status, replaced_by_card_id FROM cards WHERE id = $1`,
		oldID).Scan(&oldStatus, &replacedBy); err != nil {
		t.Fatal(err)
	}
	if oldStatus != "replaced" {
		t.Errorf("old card is %q, want replaced — it still works alongside the new one", oldStatus)
	}
	if replacedBy == nil || *replacedBy != newID {
		t.Errorf("old card points at %v, want %v", replacedBy, newID)
	}

	var replaces *uuid.UUID
	var vanity *string
	if err := f.pool.QueryRow(ctx,
		`SELECT replaces_card_id, vanity_part FROM cards WHERE id = $1`,
		newID).Scan(&replaces, &vanity); err != nil {
		t.Fatal(err)
	}
	if replaces == nil || *replaces != oldID {
		t.Errorf("new card points back at %v, want %v", replaces, oldID)
	}
	if vanity == nil || *vanity != "AHMED" {
		t.Errorf("vanity %v, want AHMED — the customer lost the code he knows", vanity)
	}
}

// Topping up the same card twice concurrently must not grant the remainder
// twice. The second attempt finds the card no longer top-uppable and writes
// nothing.
func TestTheSameCardCannotBeToppedUpTwice(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	first := paidOrder(t, f, s, user, false)
	oldID, err := s.IssueCard(ctx, issueFor(first, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	a := paidOrder(t, f, s, user, true)
	inA := issueFor(a, f.pkg)
	inA.Replaces = &oldID
	if _, err := s.IssueCard(ctx, inA); err != nil {
		t.Fatal(err)
	}

	b := paidOrder(t, f, s, user, true)
	inB := issueFor(b, f.pkg)
	inB.Replaces = &oldID // the same, already-replaced card

	before := countRows(t, f)
	if _, err := s.IssueCard(ctx, inB); err == nil {
		t.Fatal("topped up a card that had already been replaced")
	}
	if after := countRows(t, f); before != after {
		t.Errorf("the second top-up left rows behind: %+v then %+v", before, after)
	}

	// And the order it belonged to is still paid, so it can be looked at rather
	// than silently lost.
	var status string
	if err := f.pool.QueryRow(ctx,
		`SELECT status FROM orders WHERE id = $1`, b.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "paid" {
		t.Errorf("order status %q, want paid — a failed fulfilment must stay findable", status)
	}
}

// A webhook delivered three times must insert one payment.
func TestTheSamePaymentReferenceIsRecordedOnce(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	o := orders.Order{
		ID: id(), UserID: user, Status: "pending", Quantity: 1,
		PackageID: f.pkg, UnitPriceMinor: 150000, TotalMinor: 150000,
		Currency: "YER", PaymentMethod: "jaib", CreatedAt: time.Now(),
	}
	if err := s.CreateOrder(ctx, o); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 3; i++ {
		if err := s.RecordPayment(ctx, o.ID, "jaib", "same-ref", 150000); err != nil {
			t.Fatalf("delivery %d: %v", i+1, err)
		}
	}

	var n int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*) FROM payments WHERE order_id = $1`, o.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d payments recorded for one reference", n)
	}
}

// The code must be findable and verifiable afterwards, or the card cannot be
// used and the customer cannot read it back.
func TestTheIssuedCodeWorks(t *testing.T) {
	f := seed(t)
	ctx := context.Background()

	var hk, vk [32]byte
	if _, err := io.ReadFull(rand.Reader, hk[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(rand.Reader, vk[:]); err != nil {
		t.Fatal(err)
	}
	hasher, _ := code.NewHasher(hk[:])
	vault, _ := code.NewVault(vk[:])
	s := store.NewOrdersStore(f.pg, hasher, vault)

	user := newUser(t, f)
	o := paidOrder(t, f, s, user, false)
	cardID, err := s.IssueCard(ctx, issueFor(o, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	// Read it back the way the customer's app does: decrypt.
	var sealed []byte
	if err := f.pool.QueryRow(ctx,
		`SELECT code_encrypted FROM cards WHERE id = $1`, cardID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	plain, err := vault.Open(cardID.String(), sealed)
	if err != nil {
		t.Fatalf("the customer cannot read his own code: %v", err)
	}
	if len(plain) < 3 || plain[:2] != "NL" {
		t.Errorf("code %q does not look like one of ours", plain)
	}

	// And the way the login path does: find by lookup, verify by mac.
	var mac []byte
	err = f.pool.QueryRow(ctx,
		`SELECT code_mac FROM cards WHERE code_lookup = $1`,
		hasher.Lookup(plain)).Scan(&mac)
	if err != nil {
		t.Fatalf("the code cannot be found by its lookup hash: %v", err)
	}
	if !hasher.Verify(plain, mac) {
		t.Error("the stored mac does not verify the code that was issued")
	}
}

func TestOrderByIDSaysWhenThereIsNone(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)

	_, err := s.OrderByID(context.Background(), id())
	if !errors.Is(err, orders.ErrNoOrder) {
		t.Errorf("got %v, want ErrNoOrder", err)
	}
}

// CardForTopUp prefers an active card over an unused one: a customer with both
// is mid-session, and topping up the voucher he has not started would leave him
// watching a balance that is not the one being spent.
func TestCardForTopUpPrefersTheActiveCard(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	// An unused card, then an active one.
	unused := paidOrder(t, f, s, user, false)
	unusedID, err := s.IssueCard(ctx, issueFor(unused, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	active := paidOrder(t, f, s, user, false)
	inActive := issueFor(active, f.pkg)
	inActive.Status = domain.CardActive
	future := time.Now().Add(7 * 24 * time.Hour)
	inActive.ExpiresAt = &future
	activeID, err := s.IssueCard(ctx, inActive)
	if err != nil {
		t.Fatal(err)
	}

	got, err := s.CardForTopUp(ctx, user, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != activeID {
		t.Errorf("chose %v, want the active card %v (unused was %v)",
			got.ID, activeID, unusedID)
	}
}

func TestCardForTopUpSaysWhenThereIsNothing(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	user := newUser(t, f)

	_, err := s.CardForTopUp(context.Background(), user, nil)
	if !errors.Is(err, orders.ErrNothingToTopUp) {
		t.Errorf("got %v, want ErrNothingToTopUp", err)
	}
}

// The ownership check that matters is the one in the SQL. The API tests use a
// stub store, so they prove the service passes the user id down; only this
// proves the query refuses somebody else's order.
func TestTheQueryItselfRefusesAnotherUsersOrder(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()

	owner := newUser(t, f)
	stranger := newUser(t, f)

	o := paidOrder(t, f, s, owner, false)

	if _, _, err := s.OrderForUser(ctx, owner, o.ID); err != nil {
		t.Fatalf("the owner cannot read his own order: %v", err)
	}

	_, _, err := s.OrderForUser(ctx, stranger, o.ID)
	if !errors.Is(err, orders.ErrNoOrder) {
		t.Fatalf("the query returned somebody else's order: %v", err)
	}
}

// Once fulfilled, the order must carry the card it produced, or the app has no
// way to get from "I paid" to "here is my code".
func TestAFulfilledOrderPointsAtItsCard(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	o := paidOrder(t, f, s, user, false)

	_, cardID, err := s.OrderForUser(ctx, user, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cardID != nil {
		t.Errorf("an unfulfilled order already names a card: %v", cardID)
	}

	issued, err := s.IssueCard(ctx, issueFor(o, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	_, cardID, err = s.OrderForUser(ctx, user, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cardID == nil || *cardID != issued {
		t.Errorf("order names card %v, want %v", cardID, issued)
	}
}

// The gigabytes a customer already paid for survive the top-up, all the way
// into the row the login path reads.
//
// ─── The gap this fills ──────────────────────────────────────────────────
//
// Three things were each tested and the join between them was not:
//
//	orders.Add / Remaining     unit tested — 2 GB left plus 1 GB is 3 GB
//	writeCardRows              tested, on a FIRST purchase — 1 GB arrives
//	the top-up                 tested for linking only — status, both
//	                           directions, the vanity part surviving
//
// Nothing asserted that the CARRIED total reaches card_balances. That is the
// number the customer sees and the number AAA grants against, and losing it
// would take data somebody paid for while every existing test stayed green.
//
// It is not hypothetical arithmetic either. At the time of writing, zero
// top-ups exist in the production database — the app could not ask for one —
// so this path has never run outside a test.
func TestATopUpCarriesTheRemainderIntoTheNewBalance(t *testing.T) {
	f := seed(t)
	s := ordersStore(t, f)
	ctx := context.Background()
	user := newUser(t, f)

	const GB = int64(1) << 30

	// 1 GiB bought, 700 MiB spent, so 324 MiB should carry. Written as the
	// subtraction rather than as a constant: the first draft of this test
	// said 300 MB, which is what the difference looks like in decimal and is
	// not what it is in binary. The test failed and the code was right.
	first := paidOrder(t, f, s, user, false)
	oldID, err := s.IssueCard(ctx, issueFor(first, f.pkg))
	if err != nil {
		t.Fatal(err)
	}

	const used = 700 * 1024 * 1024
	if _, err := f.pool.Exec(ctx,
		`UPDATE card_balances SET data_used = $2 WHERE card_id = $1`,
		oldID, int64(used)); err != nil {
		t.Fatal(err)
	}

	// What the service would compute, read back from the database rather than
	// assumed, so this test fails if Remaining ever stops subtracting.
	var entitled *int64
	var spent int64
	if err := f.pool.QueryRow(ctx,
		`SELECT data_entitled, data_used FROM card_balances WHERE card_id = $1`,
		oldID).Scan(&entitled, &spent); err != nil {
		t.Fatal(err)
	}
	carried := orders.Remaining(domain.Balance{DataEntitled: entitled, DataUsed: spent})

	second := paidOrder(t, f, s, user, true)
	in := issueFor(second, f.pkg)
	in.Replaces = &oldID
	in.Grant = orders.Add(carried, orders.Grant{
		DataBytes:       oneGB(),
		ValiditySeconds: 30 * 86400,
	})

	newID, err := s.IssueCard(ctx, in)
	if err != nil {
		t.Fatal(err)
	}

	var got *int64
	var gotUsed int64
	if err := f.pool.QueryRow(ctx,
		`SELECT data_entitled, data_used FROM card_balances WHERE card_id = $1`,
		newID).Scan(&got, &gotUsed); err != nil {
		t.Fatal(err)
	}

	carriedBytes := GB - int64(used)
	want := carriedBytes + GB
	if got == nil {
		t.Fatalf("the new card has no data limit at all, want %d bytes", want)
	}
	if *got != want {
		t.Errorf("new balance %d bytes, want %d (%d carried + 1 GiB bought).\n"+
			"The customer paid for those %d carried bytes and they are gone.",
			*got, want, carriedBytes, carriedBytes)
	}

	// The new card starts clean. Carrying `used` across would charge this card
	// for traffic that happened on a different code, and the customer would
	// see 1.3 GB with 700 MB already spent.
	if gotUsed != 0 {
		t.Errorf("new card starts with %d bytes used, want 0", gotUsed)
	}
}
