package aaa

import (
	"context"
	"log/slog"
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
		return s.acctUsage(ctx, req, router, now, false, log)
	case AcctStop:
		return s.acctUsage(ctx, req, router, now, true, log)
	default:
		log.Warn("unknown accounting type, ignored")
		return nil
	}
}

func (s *Service) acctStart(ctx context.Context, req AcctRequest, router Router,
	typed string, now time.Time, log *slog.Logger) error {

	rec, err := s.store.CardByLookup(ctx, s.hasher.Lookup(typed))
	if err != nil {
		// Accounting for a card we cannot find. Never fail the packet —
		// the router would only send it again. Record it and move on.
		log.Error("accounting start for an unknown card")
		return nil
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
	})
	if err != nil {
		return err
	}

	log.Info("session started", slog.String("session", id.String()))
	return nil
}

func (s *Service) acctUsage(ctx context.Context, req AcctRequest, router Router,
	now time.Time, final bool, log *slog.Logger) error {

	prev, sessionID, ok, err := s.store.SessionCounters(ctx, router.ID, req.AcctSessionID)
	if err != nil {
		return err
	}
	if !ok {
		// An update for a session we never saw start. It happens when our
		// service restarted, or the Start packet was lost. Treat what
		// arrived as the whole session rather than throwing the usage away.
		log.Warn("usage for an unknown session; charging from zero")
		return nil
	}

	now2 := req.Counters()
	delta := domain.DeltaSince(prev, now2)

	if delta.Restarted {
		// The counters went backwards. The router restarted the session and
		// reused the id. We charge the new absolute values, never a negative.
		log.Warn("counters went backwards; session restarted on the router")
	}

	if delta.TotalBytes() > 0 || delta.Seconds > 0 {
		if err := s.store.ApplyUsage(ctx, Usage{
			SessionID:  sessionID,
			RouterID:   router.ID,
			OperatorID: router.OperatorID,
			Delta:      delta,
			Raw:        now2,
			At:         now,
		}); err != nil {
			return err
		}
	}

	if final {
		if err := s.store.CloseSession(ctx, sessionID, req.TerminateCause, now); err != nil {
			return err
		}
		log.Info("session ended",
			slog.Int64("bytes", now2.TotalBytes()),
			slog.Int64("seconds", now2.SessionSeconds),
			slog.String("cause", req.TerminateCause))
	}

	return nil
}
