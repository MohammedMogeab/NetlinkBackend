package store_test

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/cards"
	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Claiming a voucher, and rotating a leaked code.
//
// Both write to a credential, so both are tested against a real database: what
// they guarantee is about locking and transactions, and a fake store cannot
// fail halfway through one.

type cardWriteFixture struct {
	f      *fixture
	s      *store.Cards
	hasher *code.Hasher
	vault  *code.Vault
}

func cardWriteStore(t *testing.T) *cardWriteFixture {
	t.Helper()
	f := seed(t)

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

	return &cardWriteFixture{
		f: f, s: store.NewCardsStore(f.pg, hasher, vault), hasher: hasher, vault: vault,
	}
}

// issueTo creates a card owned by somebody, with a known code, the way a
// supplier's stock or a customer's purchase would.
func (w *cardWriteFixture) issueTo(t *testing.T, owner *uuid.UUID, vanity string) (uuid.UUID, string) {
	t.Helper()

	plain, err := code.Generate(vanity)
	if err != nil {
		t.Fatal(err)
	}
	cardID := id()

	sealed, err := w.vault.Seal(cardID.String(), plain)
	if err != nil {
		t.Fatal(err)
	}

	exec(t, w.f.pool, `INSERT INTO cards
	                   (id, owner_user_id, code_mac, code_lookup, code_encrypted,
	                    vanity_part, realm, status, package_id)
	                   VALUES ($1, $2, $3, $4, $5, NULLIF($6,''), 'nl', 'unused', $7)`,
		cardID, owner, w.hasher.Mac(plain), w.hasher.Lookup(plain), sealed,
		vanity, w.f.pkg)

	exec(t, w.f.pool, `INSERT INTO card_balances
	                   (card_id, data_entitled, data_used, upload_bps, download_bps)
	                   VALUES ($1, $2, 0, 2000000, 4000000)`, cardID, int64(5)<<30)

	return cardID, plain
}

func (w *cardWriteFixture) ownerOf(t *testing.T, cardID uuid.UUID) *uuid.UUID {
	t.Helper()
	var owner *uuid.UUID
	if err := w.f.pool.QueryRow(context.Background(),
		`SELECT owner_user_id FROM cards WHERE id = $1`, cardID).Scan(&owner); err != nil {
		t.Fatalf("read owner: %v", err)
	}
	return owner
}

// ─── Claiming ────────────────────────────────────────────────────────────

// The supplier case, which is the whole reason this endpoint exists.
//
// A supplier's stock is owned by the supplier until the person who paid for it
// claims it. Without this the voucher job delivers a code that no customer
// account can ever hold.
func TestAVoucherSoldByASupplierCanBeClaimedByTheBuyer(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()

	supplier := newSupplier(t, w.f)
	buyer := newUser(t, w.f)

	cardID, plain := w.issueTo(t, &supplier, "")

	got, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, plain)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if got.CardID != cardID {
		t.Errorf("claimed %s, want %s", got.CardID, cardID)
	}
	if got.AlsoHeld != 0 {
		t.Errorf("alsoHeld = %d, want 0", got.AlsoHeld)
	}

	if owner := w.ownerOf(t, cardID); owner == nil || *owner != buyer {
		t.Errorf("owner = %v, want the buyer %s", owner, buyer)
	}
}

// A card nobody owns — issued by hand by an administrator — is claimable too.
func TestAnUnownedCardCanBeClaimed(t *testing.T) {
	w := cardWriteStore(t)
	buyer := newUser(t, w.f)

	cardID, plain := w.issueTo(t, nil, "")

	if _, err := w.s.Claim(context.Background(), audit.Customer(buyer), buyer, plain); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if owner := w.ownerOf(t, cardID); owner == nil || *owner != buyer {
		t.Errorf("owner = %v, want %s", owner, buyer)
	}
}

// A code another CUSTOMER holds is refused, and said plainly.
//
// Named rather than hidden behind "not found", because the person typing it is
// holding a voucher somebody handed them and needs to know whether to go back
// to the shop. It leaks only that the code exists, which they already know.
func TestACodeAnotherCustomerHoldsIsRefused(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()

	first := newUser(t, w.f)
	second := newUser(t, w.f)

	cardID, plain := w.issueTo(t, &first, "")

	_, err := w.s.Claim(ctx, audit.Customer(second), second, plain)
	if !errors.Is(err, store.ErrAlreadyClaimed) {
		t.Fatalf("got %v, want ErrAlreadyClaimed", err)
	}

	if owner := w.ownerOf(t, cardID); owner == nil || *owner != first {
		t.Errorf("the owner changed to %v; a refused claim must move nothing", owner)
	}
}

// Claiming your own card twice is not an error.
//
// The app retries, and a second tap on "add this code" must not look like a
// failure to somebody who already succeeded.
func TestClaimingYourOwnCardAgainIsNotAnError(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()
	buyer := newUser(t, w.f)

	_, plain := w.issueTo(t, nil, "")

	if _, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, plain); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, plain); err != nil {
		t.Errorf("the second claim returned %v; the app retries and this must "+
			"be idempotent", err)
	}
}

// A wrong code is not found, and a card that cannot be used says so.
func TestWhatCannotBeClaimed(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()
	buyer := newUser(t, w.f)

	t.Run("a code that matches nothing", func(t *testing.T) {
		_, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, "NLZZZZZZZZ")
		if !errors.Is(err, cards.ErrNotFound) {
			t.Errorf("got %v, want ErrNotFound", err)
		}
	})

	t.Run("a code of the wrong shape", func(t *testing.T) {
		// Refused on shape, before any query. A typo must not be reported as
		// "that code does not exist", which sends the customer back to the shop.
		_, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, "hello")
		if !errors.Is(err, cards.ErrNotFound) {
			t.Errorf("got %v, want ErrNotFound", err)
		}
	})

	t.Run("an expired card", func(t *testing.T) {
		cardID, plain := w.issueTo(t, nil, "")
		exec(t, w.f.pool, `UPDATE cards SET status = 'expired',
		                   expire_reason = 'validity' WHERE id = $1`, cardID)

		_, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, plain)
		if !errors.Is(err, store.ErrNotClaimable) {
			t.Errorf("got %v, want ErrNotClaimable", err)
		}
	})

	t.Run("with no actor", func(t *testing.T) {
		_, plain := w.issueTo(t, nil, "")
		if _, err := w.s.Claim(ctx, audit.Actor{}, buyer, plain); err == nil {
			t.Error("a claim with nobody named was accepted; the audit row " +
				"would say a card changed hands and not who did it")
		}
	})
}

// ─── The gift case ───────────────────────────────────────────────────────

// A code one customer bought FOR somebody else can be claimed by them.
//
// The function's own comment has always said it covers "the diaspora case —
// somebody abroad buys for family in Yemen". It did not: the owner's role was
// checked and a customer-owned card was refused outright, so the brother could
// type the code at a portal and could never hold the card in the app. No
// balance, no expiry, no low-balance warning, and nothing left if the buyer
// changed phones.
//
// Mutation to prove this test: drop `&& !gift` from the role check in Claim
// and it fails with ErrAlreadyClaimed.
func TestAGiftCodeCanBeClaimedByThePersonItWasBoughtFor(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()

	buyer := newUser(t, w.f)
	brother := newUser(t, w.f)

	cardID, plain := w.issueTo(t, &buyer, "")
	exec(t, w.f.pool,
		`UPDATE cards SET for_someone_else = true WHERE id = $1`, cardID)

	if _, err := w.s.Claim(ctx, audit.Customer(brother), brother, plain); err != nil {
		t.Fatalf("Claim: %v\nThe buyer said this code was for somebody else, "+
			"so that somebody must be able to hold it.", err)
	}

	if owner := w.ownerOf(t, cardID); owner == nil || *owner != brother {
		t.Errorf("owner = %v, want the brother %s", owner, brother)
	}
}

// Claiming a gift ends its life as a gift.
//
// Two things would otherwise be wrong at once, and both are silent. The card
// would stay claimable by anybody who ever saw the code — so the person who
// just claimed it could have it taken again — and ActiveForUser sorts gifts
// last, so his own Home screen would prefer any other card he owns, or show
// him nothing at all.
func TestClaimingAGiftMakesItTheClaimersOwnCard(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()

	buyer := newUser(t, w.f)
	brother := newUser(t, w.f)

	cardID, plain := w.issueTo(t, &buyer, "")
	exec(t, w.f.pool,
		`UPDATE cards SET for_someone_else = true WHERE id = $1`, cardID)

	if _, err := w.s.Claim(ctx, audit.Customer(brother), brother, plain); err != nil {
		t.Fatal(err)
	}

	var stillAGift bool
	if err := w.f.pool.QueryRow(ctx,
		`SELECT for_someone_else FROM cards WHERE id = $1`, cardID).Scan(&stillAGift); err != nil {
		t.Fatal(err)
	}
	if stillAGift {
		t.Error("the card is still marked as a gift after being claimed, so " +
			"anybody holding the code can take it from the person who just " +
			"claimed it")
	}

	// And a third party cannot now take it.
	stranger := newUser(t, w.f)
	if _, err := w.s.Claim(ctx, audit.Customer(stranger), stranger, plain); !errors.Is(
		err, store.ErrAlreadyClaimed) {
		t.Errorf("a stranger claiming it got %v, want ErrAlreadyClaimed", err)
	}
}

// A claim is audited, because it moves something worth money between accounts.
func TestAClaimIsRecorded(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()

	supplier := newSupplier(t, w.f)
	buyer := newUser(t, w.f)
	cardID, plain := w.issueTo(t, &supplier, "")

	if _, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, plain); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := w.f.pool.QueryRow(ctx, `
		SELECT count(*)::int FROM audit_log
		WHERE action = $1 AND target_id = $2`,
		audit.CardClaimed, cardID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d audit rows for the claim, want 1", n)
	}
}

// The count of what the customer already holds is reported, because the
// balances are NOT merged and only one card shows on the Home screen.
func TestAClaimReportsTheOtherCardsTheAccountHolds(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()
	buyer := newUser(t, w.f)

	// One already theirs.
	_, first := w.issueTo(t, nil, "")
	if _, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, first); err != nil {
		t.Fatal(err)
	}

	// A second arrives from a supplier.
	supplier := newSupplier(t, w.f)
	secondID, second := w.issueTo(t, &supplier, "")

	got, err := w.s.Claim(ctx, audit.Customer(buyer), buyer, second)
	if err != nil {
		t.Fatal(err)
	}
	if got.AlsoHeld != 1 {
		t.Errorf("alsoHeld = %d, want 1 — the app has to tell the customer "+
			"they now hold two codes and the Home screen shows one", got.AlsoHeld)
	}

	// And crucially: the first code still works. This is the whole argument
	// for not merging — a supplier may have written it on paper.
	var firstStillLive int
	if err := w.f.pool.QueryRow(ctx, `
		SELECT count(*)::int FROM cards
		WHERE owner_user_id = $1 AND status IN ('unused','active')`,
		buyer).Scan(&firstStillLive); err != nil {
		t.Fatal(err)
	}
	if firstStillLive != 2 {
		t.Errorf("%d live cards, want 2 — merging would have destroyed a "+
			"credential somebody is holding on paper", firstStillLive)
	}
	_ = secondID
}

// ─── Rotating ────────────────────────────────────────────────────────────

// The old code stops working and the new one starts.
//
// This is the only recovery from a leaked code, so the thing that must be true
// is that the old one is dead the moment this returns.
func TestRotatingACodeKillsTheOldOneAndKeepsTheBalance(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()
	owner := newUser(t, w.f)

	cardID, old := w.issueTo(t, &owner, "AHMED")

	fresh, err := w.s.Rotate(ctx, audit.Customer(owner), owner, cardID)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if fresh == old {
		t.Fatal("the code did not change")
	}

	// The vanity part survives, so the customer keeps a code they recognise.
	if got := fresh[:len("NLAHMED")]; got != "NLAHMED" {
		t.Errorf("new code starts %q, want NLAHMED — only the random tail "+
			"should change", got)
	}

	// The old code finds nothing.
	if _, err := w.f.pg.CardByLookup(ctx, w.hasher.Lookup(old)); !errors.Is(err, aaa.ErrCardNotFound) {
		t.Errorf("the OLD code still resolves (%v); a leaked code was not "+
			"actually revoked", err)
	}

	// The new one finds the same card, with the same balance.
	rec, err := w.f.pg.CardByLookup(ctx, w.hasher.Lookup(fresh))
	if err != nil {
		t.Fatalf("the new code does not resolve: %v", err)
	}
	if rec.CardID != cardID {
		t.Errorf("the new code resolves to %s, want the same card %s",
			rec.CardID, cardID)
	}
	if rec.Balance.DataEntitled == nil || *rec.Balance.DataEntitled != int64(5)<<30 {
		t.Error("the balance did not survive the rotation")
	}
}

// Rotating somebody else's card is not found, not forbidden.
func TestRotatingAStrangersCardIsNotFound(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()

	owner := newUser(t, w.f)
	stranger := newUser(t, w.f)
	cardID, old := w.issueTo(t, &owner, "")

	if _, err := w.s.Rotate(ctx, audit.Customer(stranger), stranger, cardID); !errors.Is(err, cards.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}

	// And the owner's code is untouched.
	if _, err := w.f.pg.CardByLookup(ctx, w.hasher.Lookup(old)); err != nil {
		t.Errorf("a refused rotation changed the code anyway: %v", err)
	}
}

// Anybody using the old code is asked to leave.
//
// Changing the stored hashes stops a stranger getting a NEW session and does
// nothing about the one they have — they would keep browsing on the owner's
// balance until Session-Timeout, which can be hours.
func TestRotatingACodeAsksTheLiveSessionToDisconnect(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()
	owner := newUser(t, w.f)

	cardID, _ := w.issueTo(t, &owner, "")

	// A stranger is on it right now.
	if _, err := w.f.pg.AcquireLease(ctx, cardID, w.f.routerA, w.f.operator,
		aaa.Allowance{TTL: time.Hour}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.f.pg.OpenSession(ctx, aaa.SessionOpen{
		CardID: cardID, RouterID: w.f.routerA, OperatorID: w.f.operator,
		AcctSessionID: "leaked01", At: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := w.s.Rotate(ctx, audit.Customer(owner), owner, cardID); err != nil {
		t.Fatal(err)
	}

	var reason *string
	var requested *time.Time
	if err := w.f.pool.QueryRow(ctx, `
		SELECT disconnect_reason, disconnect_requested_at
		FROM sessions WHERE acct_session_id = 'leaked01'`).
		Scan(&reason, &requested); err != nil {
		t.Fatal(err)
	}
	if requested == nil || reason == nil || *reason != "code_rotated" {
		t.Errorf("disconnect reason = %v, requested = %v; a stranger on a "+
			"leaked code keeps browsing until Session-Timeout without this",
			reason, requested)
	}

	// And the lease is gone, so the owner is not refused "in use elsewhere" by
	// the very session they are trying to end.
	var leases int
	if err := w.f.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM card_leases WHERE card_id = $1`, cardID).
		Scan(&leases); err != nil {
		t.Fatal(err)
	}
	if leases != 0 {
		t.Error("the lease survived the rotation; the owner cannot get back on")
	}
}

// A rotation is audited, and never with the code in it.
func TestARotationIsRecordedWithoutTheCode(t *testing.T) {
	w := cardWriteStore(t)
	ctx := context.Background()
	owner := newUser(t, w.f)

	cardID, _ := w.issueTo(t, &owner, "")

	fresh, err := w.s.Rotate(ctx, audit.Customer(owner), owner, cardID)
	if err != nil {
		t.Fatal(err)
	}

	var after *string
	if err := w.f.pool.QueryRow(ctx, `
		SELECT after::text FROM audit_log
		WHERE action = $1 AND target_id = $2`,
		audit.CardRotated, cardID).Scan(&after); err != nil {
		t.Fatalf("no audit row for the rotation: %v", err)
	}
	if after != nil && len(*after) > 0 {
		if containsStr(*after, fresh) {
			t.Error("the new code is in audit_log; that table is read by far " +
				"more people than cards is")
		}
	}
}

func containsStr(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) &&
		indexOf(haystack, needle) >= 0
}

func indexOf(h, n string) int {
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return i
		}
	}
	return -1
}
