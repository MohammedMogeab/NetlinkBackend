package aaa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// Accounting is the money path. Everything here has to survive routers that
// repeat packets, lose packets, reboot mid-session and reuse session ids.

// AcctType is Acct-Status-Type.
type AcctType string

const (
	AcctStart   AcctType = "Start"
	AcctInterim AcctType = "Interim-Update"
	AcctStop    AcctType = "Stop"
)

// AcctRequest is one accounting packet.
type AcctRequest struct {
	Type          AcctType
	Login         string
	AcctSessionID string
	NASIdentifier string
	FramedIP      string
	NASPortID     string

	// The raw RADIUS counters. Both halves of each pair, always.
	InputOctets     uint32
	InputGigawords  uint32
	OutputOctets    uint32
	OutputGigawords uint32
	SessionSeconds  int64

	TerminateCause string
}

// Counters turns the request into the pair-aware form.
func (r AcctRequest) Counters() domain.SessionCounters {
	return domain.SessionCounters{
		InputOctets:     r.InputOctets,
		InputGigawords:  r.InputGigawords,
		OutputOctets:    r.OutputOctets,
		OutputGigawords: r.OutputGigawords,
		SessionSeconds:  r.SessionSeconds,
	}
}

// Account handles one accounting packet.
//
// It must be safe to call twice with the same packet. Routers retransmit
// when our answer is lost, and charging that twice is charging the customer
// twice.
func (s *Service) Account(ctx context.Context, req AcctRequest) error {
	now := s.now()
	typed, _ := code.SplitLogin(req.Login)

	log := s.log.With(
		slog.String("acct_session", req.AcctSessionID),
		slog.String("nas", req.NASIdentifier),
		slog.String("type", string(req.Type)),
	)

	router, err := s.store.RouterByNAS(ctx, req.NASIdentifier)
	if err != nil {
		return err
	}

	switch req.Type {
	case AcctStart:
		return s.acctStart(ctx, req, router, typed, now, log)
	case AcctInterim:
		return s.acctUsage(ctx, req, router, typed, now, false, log)
	case AcctStop:
		return s.acctUsage(ctx, req, router, typed, now, true, log)
	default:
		log.Warn("unknown accounting type, ignored")
		return nil
	}
}

func (s *Service) acctStart(ctx context.Context, req AcctRequest, router Router,
	typed string, now time.Time, log *slog.Logger) error {

	_, ok, err := s.openSession(ctx, req, router, typed, now, log)
	if err != nil {
		return err
	}
	if !ok {
		return nil // no card to charge; already recorded as unattributed
	}
	return nil
}

// openSession creates the session row for a card we can find.
//
// Shared by Accounting-Start and by an interim update for a session we never
// saw start, because the two need exactly the same thing and the second used to
// do nothing at all.
//
// ok=false means there is no card to charge. The usage is recorded as
// unattributed and the packet is answered normally — never with an error,
// because the router would only send it again and the answer would not change.
func (s *Service) openSession(ctx context.Context, req AcctRequest, router Router,
	typed string, now time.Time, log *slog.Logger) (Session, bool, error) {

	rec, err := s.store.CardByLookup(ctx, s.hasher.Lookup(typed))
	if err != nil {
		if !errors.Is(err, ErrCardNotFound) {
			return Session{}, false, err
		}

		// Nobody to bill, and the bytes were still served. We buy bandwidth
		// per GB, so this lands on an operator invoice whether or not we could
		// attribute it — which makes writing it down the whole point.
		if err := s.store.RecordUnattributed(ctx, UnattributedUsage{
			RouterID:      router.ID,
			OperatorID:    router.OperatorID,
			AcctSessionID: req.AcctSessionID,
			CodeLookup:    s.hasher.Lookup(typed),
			Counters:      req.Counters(),
			At:            now,
		}); err != nil {
			return Session{}, false, err
		}

		// Deliberately not the code itself. The login as sent would identify
		// the router's User-Name format, which is the useful part, and it is
		// also a working credential — so the hash prefix stands in for it.
		log.Error("accounting for a card we cannot find; recorded as unattributed",
			slog.Int64("bytes", req.Counters().TotalBytes()),
			slog.Int64("seconds", req.SessionSeconds),
			slog.Int("login_length", len(req.Login)),
			slog.Bool("login_had_realm", strings.Contains(req.Login, "@")))
		return Session{}, false, nil
	}

	// A session recovered from an interim update has already been running for
	// Acct-Session-Time seconds. Backdating started_at keeps the row honest;
	// "now" would make its duration longer than its own lifetime.
	started := now
	if req.SessionSeconds > 0 {
		started = now.Add(-time.Duration(req.SessionSeconds) * time.Second)
	}

	// Idempotent on (router, acct_session_id), so a repeat is free.
	id, err := s.store.OpenSession(ctx, SessionOpen{
		CardID:        rec.CardID,
		RouterID:      router.ID,
		OperatorID:    router.OperatorID,
		AcctSessionID: req.AcctSessionID,
		FramedIP:      req.FramedIP,
		NASPortID:     req.NASPortID,
		At:            now,
		StartedAt:     started,
	})
	if err != nil {
		return Session{}, false, err
	}

	// Read it back rather than assuming, because the fencing token is written
	// by OpenSession from whatever lease exists and is not knowable here.
	// One extra query, on the path that runs once per session.
	sess, ok, err := s.store.LiveSession(ctx, router.ID, req.AcctSessionID)
	if err != nil {
		return Session{}, false, err
	}
	if !ok {
		// The row was just written in the same connection pool. Missing it
		// means something is wrong enough to be worth an error rather than a
		// silent zero-value session.
		return Session{}, false, fmt.Errorf(
			"session %s was opened and then not found", id)
	}

	log.Info("session started", slog.String("session", id.String()))
	return sess, true, nil
}

func (s *Service) acctUsage(ctx context.Context, req AcctRequest, router Router,
	typed string, now time.Time, final bool, log *slog.Logger) error {

	sess, ok, err := s.store.LiveSession(ctx, router.ID, req.AcctSessionID)
	if err != nil {
		return err
	}
	if !ok {
		// An update for a session we never saw start: our service restarted,
		// or the Accounting-Start was lost, which is ordinary on UDP over
		// these links.
		//
		// This used to log "charging from zero" and then charge nothing, so the
		// customer browsed for free until Session-Timeout. Opening the session
		// here makes the counters that arrived the whole session, because the
		// new row starts at zero and the delta is the full amount — which is
		// what the old comment always claimed to do.
		log.Warn("usage for a session we never saw start; opening it now")

		sess, ok, err = s.openSession(ctx, req, router, typed, now, log)
		if err != nil {
			return err
		}
		if !ok {
			return nil // no card to charge; recorded as unattributed
		}
	}

	raw := req.Counters()
	delta := domain.DeltaSince(sess.Counters, raw)

	if delta.Restarted {
		// The counters went backwards. The router restarted the session and
		// reused the id. We charge the new absolute values, never a negative.
		log.Warn("counters went backwards; session restarted on the router")
	}

	// The balance as it stands after this packet, which is what decides
	// whether the card may keep going.
	//
	// ApplyUsage returns it, because the row is already locked inside its
	// transaction. When nothing was used there is no ApplyUsage call, so it is
	// read on its own — the rarer path, and the cheaper of the two queries.
	var balance domain.Balance
	if delta.TotalBytes() > 0 || delta.Seconds > 0 {
		balance, err = s.store.ApplyUsage(ctx, Usage{
			SessionID:  sess.ID,
			CardID:     sess.CardID,
			RouterID:   router.ID,
			OperatorID: router.OperatorID,
			Delta:      delta,
			Raw:        raw,
			At:         now,
		})
	} else {
		balance, err = s.store.BalanceByCard(ctx, sess.CardID)
	}
	if err != nil {
		return err
	}

	if final {
		if err := s.store.CloseSession(ctx, sess.ID, req.TerminateCause, now); err != nil {
			return err
		}
		log.Info("session ended",
			slog.Int64("bytes", raw.TotalBytes()),
			slog.Int64("seconds", raw.SessionSeconds),
			slog.String("cause", req.TerminateCause))
		return nil
	}

	// Still online, so the card must stay held. This is the part that was
	// missing, and without it the lease expired ten minutes in.
	return s.holdCard(ctx, sess, balance, router.CostWeightBps, now, log)
}

// holdCard keeps this session's claim on the card, or decides it should end.
//
// Called on every interim update. Three outcomes:
//
//   - nothing left to spend → do not renew, ask for a disconnect
//   - the lease now belongs to another router → ask for a disconnect
//   - otherwise → renew, with a fresh allowance from the current balance
//
// Returning an error is safe here and deliberate. A failed accounting packet is
// retransmitted by the router, and by then the session's absolute counters are
// already stored, so the delta computes as zero and nothing is charged twice.
// A transient database failure therefore retries the renewal instead of
// silently letting the lease lapse.
// holdCard renews the lease so the card stays this session's.
//
// weightBps comes from the router whose packet this is, for the same reason
// the login path needs it: the allowance handed back is REAL bytes, and a
// balance measured at the standard rate covers fewer of them at an operator
// that costs more. Renewing with the unweighted figure would quietly restore
// the unweighted allowance a few minutes after every login set it correctly.
func (s *Service) holdCard(ctx context.Context, sess Session,
	b domain.Balance, weightBps int, now time.Time, log *slog.Logger) error {

	if reason, spent := exhausted(b); spent {
		// Deliberately not renewed. Letting the lease lapse frees the card,
		// so a customer who tops up can get straight back on — and there is
		// nothing left for a second session to spend anyway.
		log.Info("card has nothing left", "reason", reason)
		return s.store.RequestDisconnect(ctx, sess.ID, reason, now)
	}

	if sess.FencingToken == 0 {
		// We cannot prove this lease is ours, so we do not touch it. It will
		// expire on its own. Renewing on the card id alone is the bug the
		// token exists to prevent.
		log.Warn("session has no fencing token; its lease will not be renewed")
		return nil
	}

	ok, err := s.store.RenewLease(ctx, sess.CardID, sess.FencingToken,
		s.allowanceFor(b, weightBps), now)
	if err != nil {
		return err
	}
	if !ok {
		// Somebody else holds the card. One code on two routers at once is
		// the one thing that must never happen, so this session is the one
		// that ends.
		log.Warn("lease lost to another router; asking for a disconnect")
		return s.store.RequestDisconnect(ctx, sess.ID, "lease_lost", now)
	}

	return nil
}

// exhausted says whether a card has anything left to spend, and what ran out.
//
// Only data and time. Validity expiring mid-session is not checked here: it is
// not caused by this packet and would need checking for every idle session too,
// which is a job that walks live sessions rather than something the accounting
// path can see.
func exhausted(b domain.Balance) (reason string, yes bool) {
	if left, limited := b.DataRemaining(); limited && left <= 0 {
		return "data_exhausted", true
	}
	if left, limited := b.TimeRemaining(); limited && left <= 0 {
		return "time_exhausted", true
	}
	return "", false
}
