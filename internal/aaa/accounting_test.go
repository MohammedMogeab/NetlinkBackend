package aaa

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// These are about one thing: a live session must keep its card.
//
// AcquireLease was called once, at login, and never again. LeaseTTL is ten
// minutes; the interim interval is one. AcquireLease treats an expired lease as
// free. So ten minutes into a session the card became available and the same
// code worked on a second router while the first customer was still connected.
//
// One code, one balance, two people spending it — against the one invariant the
// whole product rests on. There was no test of the accounting path at all.

const (
	acctSession = "81f4a9b2"
	tenMiB      = int64(10) << 20
)

// liveStore is a card in the middle of a session, holding lease grant 4207.
//
// 4207 rather than 1 on purpose: a token that is not the obvious first value
// catches code that passes a constant, or the wrong variable, and still passes.
func liveStore(t *testing.T) *fakeStore {
	t.Helper()

	f := goodStore(t)
	f.sessionKnown = true
	f.renewOK = true
	f.session = Session{
		ID:           uuid.MustParse("dddddddd-0000-0000-0000-000000000004"),
		CardID:       f.rec.CardID,
		FencingToken: 4207,
		Counters:     domain.SessionCounters{},
	}
	return f
}

// interim sends one Interim-Update reporting bytes used so far.
func interim(t *testing.T, s *Service, bytesIn, seconds int64) error {
	t.Helper()
	return s.Account(context.Background(), AcctRequest{
		Type:           AcctInterim,
		Login:          testCode,
		AcctSessionID:  acctSession,
		NASIdentifier:  "R1",
		InputOctets:    uint32(bytesIn),
		SessionSeconds: seconds,
	})
}

// ─── The lease is renewed ────────────────────────────────────────────────

func TestAnInterimUpdateRenewsTheLease(t *testing.T) {
	f := liveStore(t)
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.renewals) != 1 {
		t.Fatalf("expected the lease to be renewed once, got %d renewals.\n"+
			"Without this the lease expires %v into a session and the card "+
			"becomes free while the customer is still online.",
			len(f.renewals), DefaultConfig().LeaseTTL)
	}
}

func TestTheRenewalCarriesTheSessionsOwnToken(t *testing.T) {
	f := liveStore(t)
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	got := f.renewals[0]
	if got.token != 4207 {
		t.Errorf("renewed with token %d, want 4207 — the grant this session "+
			"recorded. A renewal that does not check the token can extend a "+
			"lease that now belongs to another router.", got.token)
	}
	if got.cardID != f.rec.CardID {
		t.Errorf("renewed card %v, want %v", got.cardID, f.rec.CardID)
	}
	if want := svcNow.Add(DefaultConfig().LeaseTTL); !got.now.Add(DefaultConfig().LeaseTTL).Equal(want) {
		t.Errorf("renewal used now=%v, want %v", got.now, svcNow)
	}
}

func TestAnIdleSessionStillKeepsItsCard(t *testing.T) {
	// No new bytes and no new seconds, so there is no usage to apply. The
	// customer is still connected and must not lose the card because of it —
	// this is the path that skips ApplyUsage entirely.
	f := liveStore(t)
	s := newService(t, f)

	if err := interim(t, s, 0, 0); err != nil {
		t.Fatal(err)
	}

	if len(f.usage) != 0 {
		t.Errorf("nothing was used, so nothing should have been charged; got %d", len(f.usage))
	}
	if len(f.renewals) != 1 {
		t.Fatalf("an idle session still holds its card; got %d renewals", len(f.renewals))
	}
}

func TestTheAllowanceIsRecomputedOnEveryRenewal(t *testing.T) {
	// The allowance bounds what one lease may spend before it has to come
	// back. Renewing with a stale or empty one would let a session spend the
	// amount it was granted at login over and over.
	f := liveStore(t)
	// 5 MiB left, which is less than the 250 MiB default grant, so the
	// allowance must be clamped to what the card actually has.
	fiveMiB := int64(5) << 20
	f.balance = &domain.Balance{
		DataEntitled:    ptr(fiveGiB),
		DataUsed:        fiveGiB - fiveMiB,
		ValiditySeconds: 7 * 24 * 3600,
	}
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	got := f.renewals[0].allowance
	if got.Bytes == nil {
		t.Fatal("a limited card must be renewed with a byte allowance, got nil (unlimited)")
	}
	if *got.Bytes != fiveMiB {
		t.Errorf("allowance %d bytes, want %d — it must be clamped to what is "+
			"left, not the full default grant", *got.Bytes, fiveMiB)
	}
	if got.TTL != DefaultConfig().LeaseTTL {
		t.Errorf("allowance TTL %v, want %v", got.TTL, DefaultConfig().LeaseTTL)
	}
}

// ─── A token we cannot prove is ours ─────────────────────────────────────

func TestASessionWithNoTokenNeverTouchesTheLease(t *testing.T) {
	// Zero means the session was opened without a lease visible — the Start
	// packet was lost and it had to be created from an interim. Renewing on
	// the card id alone is exactly the bug the token exists to prevent.
	f := liveStore(t)
	f.session.FencingToken = 0
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.renewals) != 0 {
		t.Errorf("a session with an unknown grant must not renew a lease it "+
			"cannot prove is its own; got %d renewals", len(f.renewals))
	}
	if len(f.usage) != 1 {
		t.Errorf("the usage must still be charged; got %d", len(f.usage))
	}
}

// ─── Losing the card ─────────────────────────────────────────────────────

func TestLosingTheLeaseAsksForADisconnect(t *testing.T) {
	// The token no longer matches, so somebody else holds this card. Two
	// sessions on one code is the thing that must never happen, so this one
	// has to end.
	f := liveStore(t)
	f.renewOK = false
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.disconnes) != 1 {
		t.Fatalf("a session that lost its lease must be marked for disconnect; got %d", len(f.disconnes))
	}
	if got := f.disconnes[0]; got.reason != "lease_lost" {
		t.Errorf("reason %q, want %q", got.reason, "lease_lost")
	}
	if f.disconnes[0].sessionID != f.session.ID {
		t.Errorf("disconnect asked for session %v, want %v",
			f.disconnes[0].sessionID, f.session.ID)
	}
}

func TestADatabaseFailureOnRenewalIsReturnedSoTheRouterRetries(t *testing.T) {
	// Returning the error is safe and deliberate: the router retransmits, and
	// by then the session's absolute counters are stored, so the delta
	// computes as zero and nothing is charged twice. Swallowing it would let
	// the lease lapse silently, which is the original bug.
	boom := errors.New("connection reset")
	f := liveStore(t)
	f.renewErr = boom
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to carry %v so the packet is retried", err, boom)
	}
}

// ─── Nothing left to spend ───────────────────────────────────────────────

func TestAnExhaustedCardIsNotRenewedAndIsDisconnected(t *testing.T) {
	f := liveStore(t)
	f.balance = &domain.Balance{
		DataEntitled:    ptr(fiveGiB),
		DataUsed:        fiveGiB, // every byte spent
		ValiditySeconds: 7 * 24 * 3600,
	}
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.renewals) != 0 {
		t.Errorf("an exhausted card must not have its lease renewed — letting "+
			"it lapse frees the card for a top-up; got %d renewals", len(f.renewals))
	}
	if len(f.disconnes) != 1 {
		t.Fatalf("expected one disconnect request, got %d", len(f.disconnes))
	}
	if got := f.disconnes[0].reason; got != "data_exhausted" {
		t.Errorf("reason %q, want %q", got, "data_exhausted")
	}
}

// The time side, separately. Every test above varies data only, so deleting
// the whole time branch from exhausted() would pass all of them.
func TestACardOutOfTimeIsAlsoDisconnected(t *testing.T) {
	tenHours := int64(10 * 3600)
	f := liveStore(t)
	f.balance = &domain.Balance{
		DataEntitled:    nil, // unlimited data, so only time can run out
		TimeEntitled:    ptr(tenHours),
		TimeUsed:        tenHours,
		ValiditySeconds: 7 * 24 * 3600,
	}
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.renewals) != 0 {
		t.Errorf("a card out of time must not be renewed; got %d", len(f.renewals))
	}
	if len(f.disconnes) != 1 {
		t.Fatalf("expected one disconnect request, got %d", len(f.disconnes))
	}
	if got := f.disconnes[0].reason; got != "time_exhausted" {
		t.Errorf("reason %q, want %q", got, "time_exhausted")
	}
}

func TestAnUnlimitedCardIsNeverExhausted(t *testing.T) {
	// nil means unlimited, and 0 means zero. Reading nil as "nothing left"
	// would cut off every unlimited customer on their first interim.
	f := liveStore(t)
	f.balance = &domain.Balance{
		DataEntitled:    nil,
		TimeEntitled:    nil,
		DataUsed:        500 << 30, // half a terabyte, and still fine
		TimeUsed:        999999,
		ValiditySeconds: 7 * 24 * 3600,
	}
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.disconnes) != 0 {
		t.Errorf("an unlimited card has nothing to run out of; got %d disconnect requests", len(f.disconnes))
	}
	if len(f.renewals) != 1 {
		t.Errorf("and it must keep its card; got %d renewals", len(f.renewals))
	}
}

// ─── Stop ────────────────────────────────────────────────────────────────

func TestAStopClosesTheSessionAndDoesNotRenew(t *testing.T) {
	f := liveStore(t)
	s := newService(t, f)

	err := s.Account(context.Background(), AcctRequest{
		Type:           AcctStop,
		Login:          testCode,
		AcctSessionID:  acctSession,
		NASIdentifier:  "R1",
		InputOctets:    uint32(tenMiB),
		SessionSeconds: 120,
		TerminateCause: "User-Request",
	})
	if err != nil {
		t.Fatal(err)
	}

	if f.closed != 1 {
		t.Errorf("session closed %d times, want 1", f.closed)
	}
	if len(f.renewals) != 0 {
		t.Errorf("a session that just ended must not extend its lease; got %d", len(f.renewals))
	}
	if len(f.disconnes) != 0 {
		t.Errorf("a session that ended normally needs no disconnect; got %d", len(f.disconnes))
	}
}

func TestUsageIsChargedBeforeTheCardIsJudged(t *testing.T) {
	// The order matters. If exhaustion were checked against the balance as it
	// was before this packet, the last interim of a card would be judged on
	// stale numbers and the card would run past its limit by one interval.
	f := liveStore(t)
	f.balance = &domain.Balance{
		DataEntitled:    ptr(fiveGiB),
		DataUsed:        fiveGiB,
		ValiditySeconds: 7 * 24 * 3600,
	}
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.usage) != 1 {
		t.Fatalf("the usage in this packet must be charged even though it "+
			"exhausts the card; got %d", len(f.usage))
	}
	if len(f.disconnes) != 1 {
		t.Fatalf("and then the card is judged on the new balance; got %d disconnects", len(f.disconnes))
	}
}

func TestTheDeltaIsChargedNotTheAbsoluteCounter(t *testing.T) {
	f := liveStore(t)
	// Already reported 10 MiB and 60 seconds.
	f.session.Counters = domain.SessionCounters{
		InputOctets:    uint32(tenMiB),
		SessionSeconds: 60,
	}
	s := newService(t, f)

	// Now reports 25 MiB and 120 seconds in total.
	twentyFive := int64(25) << 20
	if err := interim(t, s, twentyFive, 120); err != nil {
		t.Fatal(err)
	}

	if len(f.usage) != 1 {
		t.Fatalf("expected one usage row, got %d", len(f.usage))
	}
	got := f.usage[0].Delta
	if want := twentyFive - tenMiB; got.TotalBytes() != want {
		t.Errorf("charged %d bytes, want %d — charging the absolute counter "+
			"bills the whole session again on every interim",
			got.TotalBytes(), want)
	}
	if got.Seconds != 60 {
		t.Errorf("charged %d seconds, want 60", got.Seconds)
	}
}

func TestARetransmittedPacketChargesNothingTwice(t *testing.T) {
	// A router repeats a packet when our answer is lost. The second copy
	// reports the same absolute counters, so the delta is zero.
	f := liveStore(t)
	f.session.Counters = domain.SessionCounters{
		InputOctets:    uint32(tenMiB),
		SessionSeconds: 60,
	}
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.usage) != 0 {
		t.Errorf("a repeated packet must charge nothing; got %d usage rows", len(f.usage))
	}
	if len(f.renewals) != 1 {
		t.Errorf("but it still holds the card; got %d renewals", len(f.renewals))
	}
}

// ─── A session we never saw start ────────────────────────────────────────
//
// RADIUS is UDP and the Accounting-Start gets lost. The old code logged
// "usage for an unknown session; charging from zero" and then charged nothing,
// so the customer browsed free until Session-Timeout — up to four hours.
//
// Since we buy bandwidth from operators per GB, every byte we fail to record is
// one we still pay for and never billed. That makes this a money leak, not
// bookkeeping.

// lostStartStore is a card whose Accounting-Start never arrived.
func lostStartStore(t *testing.T) *fakeStore {
	t.Helper()
	f := liveStore(t)
	f.sessionKnown = false // nothing was ever opened
	f.openedToken = 5150   // the lease this session will be found under
	return f
}

func TestASessionWeNeverSawStartIsOpenedAndCharged(t *testing.T) {
	f := lostStartStore(t)
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.opened) != 1 {
		t.Fatalf("the session should have been opened from the interim update; "+
			"got %d OpenSession calls", len(f.opened))
	}
	if len(f.usage) != 1 {
		t.Fatalf("the usage should have been charged; got %d usage rows. "+
			"Dropping it is free internet for the customer and bandwidth we "+
			"still pay the operator for.", len(f.usage))
	}

	// The new row starts at zero, so the counters that arrived are the whole
	// session — which is what the old comment always claimed to do.
	if got := f.usage[0].Delta.TotalBytes(); got != tenMiB {
		t.Errorf("charged %d bytes, want the whole %d reported", got, tenMiB)
	}
	if got := f.usage[0].Delta.Seconds; got != 60 {
		t.Errorf("charged %d seconds, want 60", got)
	}
}

func TestARecoveredSessionIsBackdatedToWhenItReallyStarted(t *testing.T) {
	// The customer has already been connected for Acct-Session-Time seconds.
	// Recording started_at as "now" produces a row whose duration is longer
	// than the gap between its start and its end, which is impossible and
	// makes every report built on it wrong.
	f := lostStartStore(t)
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 900); err != nil { // fifteen minutes in
		t.Fatal(err)
	}

	got := f.opened[0]
	want := svcNow.Add(-15 * time.Minute)
	if !got.StartedAt.Equal(want) {
		t.Errorf("started_at = %v, want %v (now minus the 900 seconds the "+
			"router reported)", got.StartedAt, want)
	}
	if !got.At.Equal(svcNow) {
		t.Errorf("last_seen_at = %v, want now %v", got.At, svcNow)
	}
}

func TestARecoveredSessionAlsoKeepsTheCard(t *testing.T) {
	// Recovery must not skip the lease. A session charged but not holding its
	// card can be logged in again somewhere else on the same code.
	f := lostStartStore(t)
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 60); err != nil {
		t.Fatal(err)
	}

	if len(f.renewals) != 1 {
		t.Fatalf("a recovered session must hold its card; got %d renewals", len(f.renewals))
	}
	if got := f.renewals[0].token; got != 5150 {
		t.Errorf("renewed with token %d, want 5150 — the grant the reopened "+
			"session was found under", got)
	}
}

func TestAStopForASessionWeNeverSawIsStillCharged(t *testing.T) {
	// The last chance to record this usage. Dropping the Stop as well means the
	// whole session is lost.
	f := lostStartStore(t)
	s := newService(t, f)

	err := s.Account(context.Background(), AcctRequest{
		Type:           AcctStop,
		Login:          testCode,
		AcctSessionID:  acctSession,
		NASIdentifier:  "R1",
		InputOctets:    uint32(tenMiB),
		SessionSeconds: 300,
		TerminateCause: "User-Request",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(f.usage) != 1 {
		t.Fatalf("the whole session should have been charged; got %d", len(f.usage))
	}
	if got := f.usage[0].Delta.TotalBytes(); got != tenMiB {
		t.Errorf("charged %d bytes, want %d", got, tenMiB)
	}
	if f.closed != 1 {
		t.Errorf("session closed %d times, want 1", f.closed)
	}
}

func TestAStartStillOpensTheSessionNormally(t *testing.T) {
	f := lostStartStore(t)
	s := newService(t, f)

	err := s.Account(context.Background(), AcctRequest{
		Type:          AcctStart,
		Login:         testCode,
		AcctSessionID: acctSession,
		NASIdentifier: "R1",
		FramedIP:      "10.5.50.37",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(f.opened) != 1 {
		t.Fatalf("Accounting-Start must open a session; got %d", len(f.opened))
	}
	if got := f.opened[0]; got.FramedIP != "10.5.50.37" {
		t.Errorf("framed ip %q was not recorded", got.FramedIP)
	}
	// No session time reported, so there is nothing to backdate.
	if !f.opened[0].StartedAt.Equal(svcNow) {
		t.Errorf("started_at = %v, want now %v", f.opened[0].StartedAt, svcNow)
	}
	if len(f.usage) != 0 {
		t.Errorf("a Start reports no usage; got %d usage rows", len(f.usage))
	}
}

// ─── Usage that belongs to no card ───────────────────────────────────────

func TestAccountingForAnUnknownCardIsRecorded(t *testing.T) {
	// Nobody to bill, and the bytes were still served. The operator invoices us
	// for them either way, so this is money out with nothing written down —
	// unless it is written down.
	f := lostStartStore(t)
	f.noCard = true
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 120); err != nil {
		t.Fatal(err)
	}

	if len(f.unattributed) != 1 {
		t.Fatalf("usage for a card we cannot find must be recorded; got %d rows. "+
			"Logging and dropping it hides bandwidth we pay for.",
			len(f.unattributed))
	}
	got := f.unattributed[0]
	if got.Counters.TotalBytes() != tenMiB {
		t.Errorf("recorded %d bytes, want %d", got.Counters.TotalBytes(), tenMiB)
	}
	if got.Counters.SessionSeconds != 120 {
		t.Errorf("recorded %d seconds, want 120", got.Counters.SessionSeconds)
	}
	if got.RouterID != routerID {
		t.Errorf("router %v, want %v — without it there is no way to tell "+
			"which operator's invoice this lands on", got.RouterID, routerID)
	}
	if got.OperatorID != operator {
		t.Errorf("operator %v, want %v", got.OperatorID, operator)
	}
	if got.AcctSessionID != acctSession {
		t.Errorf("acct session %q, want %q", got.AcctSessionID, acctSession)
	}
}

func TestUnattributedUsageNeverStoresTheCodeItself(t *testing.T) {
	// The code is a working credential. code_lookup and code_mac exist on cards
	// precisely so a copy of the database does not hand over logins, and this
	// table must not be the hole in that.
	f := lostStartStore(t)
	f.noCard = true
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 120); err != nil {
		t.Fatal(err)
	}

	got := f.unattributed[0].CodeLookup
	if len(got) == 0 {
		t.Fatal("nothing was recorded to identify the login at all")
	}
	if string(got) == testCode {
		t.Fatal("the card code was stored in the clear")
	}
	if strings.Contains(string(got), testCode) {
		t.Fatal("the card code appears inside the stored value")
	}

	// It must still be the keyed lookup, so the row joins to a card if one
	// turns up later.
	h, _ := code.NewHasher([]byte("a-test-key-that-is-long-enough-32"))
	if !bytes.Equal(got, h.Lookup(testCode)) {
		t.Error("the stored value is not the keyed lookup hash, so it can never " +
			"be matched against a card")
	}
}

func TestAnUnknownCardIsNeverChargedAndOpensNothing(t *testing.T) {
	f := lostStartStore(t)
	f.noCard = true
	s := newService(t, f)

	if err := interim(t, s, tenMiB, 120); err != nil {
		t.Fatalf("an unknown card must not fail the packet — the router would "+
			"only send it again: %v", err)
	}

	if len(f.opened) != 0 {
		t.Errorf("no session can be opened without a card; got %d", len(f.opened))
	}
	if len(f.usage) != 0 {
		t.Errorf("nothing can be charged without a card; got %d", len(f.usage))
	}
	if len(f.renewals) != 0 {
		t.Errorf("no lease to renew; got %d", len(f.renewals))
	}
}

// A database failure is not the same thing as a card that is not there.
//
// "Card not found" means there is genuinely nobody to bill, so the usage is
// recorded as unattributed and the packet is answered. A connection reset means
// we do not know yet — and treating it as "not found" would write a false
// unattributed row and never charge a customer who was perfectly chargeable.
//
// The packet must fail instead, so the router retransmits and we try again.
func TestADatabaseFailureLookingUpTheCardIsNotTreatedAsAMissingCard(t *testing.T) {
	boom := errors.New("connection reset by peer")
	f := lostStartStore(t)
	f.cardErr = boom
	s := newService(t, f)

	err := interim(t, s, tenMiB, 120)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to carry %v so the router retries", err, boom)
	}

	if len(f.unattributed) != 0 {
		t.Errorf("a database failure must not be written down as usage nobody "+
			"can be charged for; got %d unattributed rows", len(f.unattributed))
	}
	if len(f.opened) != 0 {
		t.Errorf("no session should have been opened; got %d", len(f.opened))
	}
}

func TestAStartForAnUnknownCardIsRecordedToo(t *testing.T) {
	f := lostStartStore(t)
	f.noCard = true
	s := newService(t, f)

	err := s.Account(context.Background(), AcctRequest{
		Type:          AcctStart,
		Login:         testCode,
		AcctSessionID: acctSession,
		NASIdentifier: "R1",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(f.unattributed) != 1 {
		t.Fatalf("a Start for a card we cannot find must be recorded; got %d. "+
			"This is the first sign that a router formats User-Name "+
			"differently in accounting than in authentication.",
			len(f.unattributed))
	}
}
