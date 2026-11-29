package aaa

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/code"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// Config is what the service needs to know.
type Config struct {
	// LeaseTTL is how long a lease lasts before it must be renewed.
	//
	// It must be comfortably longer than the accounting interim interval, so
	// a normal session renews before expiring, but short enough that a card
	// left behind by a dead router becomes usable again quickly.
	LeaseTTL time.Duration

	// AllowanceBytes bounds how much one lease may spend before renewing.
	AllowanceBytes int64

	// MaxSession caps Session-Timeout, so the router always comes back to us
	// even on an unlimited package.
	MaxSession time.Duration

	// InterimInterval is what we tell the router in Acct-Interim-Interval,
	// and what the reaper assumes when deciding a session has gone quiet.
	//
	// It must match what the router is actually provisioned to do. RouterOS
	// takes radius-interim-update from its hotspot profile and ignores the
	// Acct-Interim-Interval we send, so the two are set in different places
	// by different code and cannot be reconciled at runtime. See
	// DefaultInterimInterval.
	InterimInterval time.Duration
}

// DefaultInterimInterval is how often a router reports a live session.
//
// ─── Why this constant exists ────────────────────────────────────────────
//
// It has to equal the value the provisioner writes into every router's
// hotspot profile, and for two months it did not. Routers were provisioned
// with radius-interim-update=5m. This was a minute. The reaper closes a
// session after three intervals, so it waited three minutes for a report
// that could not arrive before five — and killed every session on every
// router, between every pair of reports.
//
// The damage was not in the money: usage is flushed to usage_events before
// the row is closed, and operator statements are built from those. It was in
// everything that reads a session. 123 sessions, none still open, 91 of them
// recorded as lasting about one second. An operator's dashboard counts
// sessions with no ended_at and shows zero, always, however busy the shop is.
//
// Five rather than one because changing the server fixes every router that
// already exists, where changing the provisioner fixes only routers
// provisioned after it and leaves the rest broken until each is visited.
//
// A test in provision asserts this equals the provisioner's default. There
// is no shared constant: the two packages have no common dependency that a
// RADIUS timing belongs in, and inventing one to hold a single number is
// worse than a test that fails loudly the day they diverge.
const DefaultInterimInterval = 5 * time.Minute

func DefaultConfig() Config {
	return Config{
		LeaseTTL:        10 * time.Minute,
		AllowanceBytes:  250 << 20, // 250 MiB
		MaxSession:      4 * time.Hour,
		InterimInterval: DefaultInterimInterval,
	}
}

// Service answers FreeRADIUS.
type Service struct {
	store   Store
	hasher  *code.Hasher
	limiter *Limiter
	cfg     Config
	log     *slog.Logger

	// now is time.Now in production, and a fixed clock in tests.
	now func() time.Time
}

func New(store Store, hasher *code.Hasher, limiter *Limiter, cfg Config, log *slog.Logger) *Service {
	return &Service{
		store:   store,
		hasher:  hasher,
		limiter: limiter,
		cfg:     cfg,
		log:     log,
		now:     time.Now,
	}
}

// AuthRequest is what FreeRADIUS passes on from the Access-Request.
type AuthRequest struct {
	// Login is User-Name as typed, which may carry a realm.
	Login string
	// Password is the code again, from PAP. There is no separate password.
	Password string

	NASIdentifier string
	NASIPAddress  string
	CallingStatID string // the customer's MAC
	CalledStatID  string
}

// AuthResponse is the answer. Accept carries everything needed to build the
// Access-Accept.
type AuthResponse struct {
	Accept bool
	Reason domain.RejectReason

	SessionTimeout  time.Duration
	IdleTimeout     time.Duration // zero means do not send the attribute
	InterimInterval time.Duration
	RateLimit       string // "2M/4M" for Mikrotik-Rate-Limit

	// DataLimitLow and DataLimitGigawords are Mikrotik-Total-Limit and
	// Mikrotik-Total-Limit-Gigawords. Both are sent, or neither.
	//
	// SendDataLimit is false for an unlimited package. Sending zero would
	// cut the customer off the moment they connect.
	SendDataLimit      bool
	DataLimitLow       uint32
	DataLimitGigawords uint32

	CardID   uuid.UUID
	RouterID uuid.UUID
}

// Authorize decides whether this login may connect.
//
// The order is deliberate: everything that can reject without touching the
// database comes first, so a code-guessing attack is thrown away cheaply.
func (s *Service) Authorize(ctx context.Context, req AuthRequest) (AuthResponse, error) {
	now := s.now()
	typed, realm := code.SplitLogin(req.Login)

	log := s.log.With(
		slog.String("code", typed),
		slog.String("nas", req.NASIdentifier),
		slog.String("realm", realm),
	)

	// 1. Shape. Free, and it throws away most nonsense.
	if err := code.Validate(typed); err != nil {
		s.limiter.Fail(typed, req.NASIdentifier, now)
		log.Info("rejected", "reason", "malformed_code")
		return reject(domain.ReasonUnknownCode), nil
	}

	// 2. Rate limits, before any query.
	if out := s.limiter.Check(typed, req.NASIdentifier, now); out != Allowed {
		log.Warn("rejected", "reason", out.String())
		return reject(domain.ReasonUnknownCode), nil
	}

	// 3. Which router is this?
	router, err := s.store.RouterByNAS(ctx, req.NASIdentifier)
	if err != nil {
		if errors.Is(err, ErrRouterNotFound) {
			// FreeRADIUS already checked the shared secret, so this means
			// our records and the RADIUS client list disagree. Worth an
			// alarm rather than a quiet rejection.
			log.Error("packet from a router we do not know")
			return reject(domain.ReasonUnknownCode), nil
		}
		return AuthResponse{}, err
	}
	if !router.Live {
		log.Warn("rejected", "reason", "router_not_live")
		return reject(domain.ReasonUnknownCode), nil
	}

	// 4. Find the card. The realm is not used: one code works everywhere.
	rec, err := s.store.CardByLookup(ctx, s.hasher.Lookup(typed))
	if err != nil && !errors.Is(err, ErrCardNotFound) {
		return AuthResponse{}, err
	}
	found := err == nil

	// 5. Check the code itself, in constant time.
	//
	// Verify runs even when no card was found, against a dummy value, so an
	// attacker cannot tell "no such code" from "wrong code" by timing.
	if found {
		if !s.hasher.Verify(codeOrPassword(req), rec.CodeMac) {
			found = false
		}
	} else {
		s.hasher.Verify(codeOrPassword(req), make([]byte, 32))
	}

	// 6. The rules. No database, no network — see internal/domain.
	decision := domain.Evaluate(domain.Input{
		CardFound:  found,
		Card:       rec.Card,
		Balance:    rec.Balance,
		Lease:      rec.Lease,
		RouterID:   router.ID,
		Now:        now,
		MaxSession: s.cfg.MaxSession,
	})

	// 7. A limit ran out. Record it so the customer and support can see why.
	if decision.Expire {
		if err := s.store.ExpireCard(ctx, rec.CardID, decision.ExpireReason, now); err != nil {
			log.Error("could not expire card", "err", err)
		}
	}

	if !decision.Allow {
		// Only a wrong or unknown code counts towards the limits. A card
		// that is simply out of data is a paying customer, not an attacker,
		// and must never be locked out.
		if decision.Reason == domain.ReasonUnknownCode {
			s.limiter.Fail(typed, req.NASIdentifier, now)
		}
		log.Info("rejected", "reason", string(decision.Reason))
		return reject(decision.Reason), nil
	}

	// 8. Take the lease. This is what makes one session per card true.
	lease, err := s.store.AcquireLease(ctx, rec.CardID, router.ID, router.OperatorID,
		s.allowanceFor(rec.Balance, router.CostWeightBps), now)
	if err != nil {
		return AuthResponse{}, err
	}
	if !lease.Granted {
		log.Info("rejected", "reason", "in_use_elsewhere",
			slog.String("held_by", lease.HeldBy.String()))
		return reject(domain.ReasonInUseElsewhere), nil
	}

	// 9. First successful login of an unused card starts its validity.
	if decision.Activate {
		validity := time.Duration(rec.Balance.ValiditySeconds) * time.Second
		if err := s.store.ActivateCard(ctx, rec.CardID, now, validity); err != nil {
			// The customer is already allowed on. Losing the activation
			// would be worse than logging it and carrying on, because the
			// next login will activate it anyway.
			log.Error("could not activate card", "err", err)
		} else {
			log.Info("card activated", "validity", validity)
		}
	}

	s.limiter.Succeed(typed, now)

	resp := AuthResponse{
		Accept:          true,
		SessionTimeout:  decision.SessionTimeout,
		IdleTimeout:     decision.IdleTimeout,
		InterimInterval: s.cfg.InterimInterval,
		RateLimit:       rateLimit(decision.UploadBps, decision.DownloadBps),
		CardID:          rec.CardID,
		RouterID:        router.ID,
	}

	// Mikrotik-Total-Limit is 32 bit. A 5 GB quota does not fit in it, so it
	// is split across two attributes. For an unlimited package neither is
	// sent at all.
	if decision.DataLimit != nil {
		resp.SendDataLimit = true
		resp.DataLimitLow, resp.DataLimitGigawords = domain.SplitCounter(*decision.DataLimit)
	}

	log.Info("accepted",
		"session_timeout", resp.SessionTimeout,
		"rate", resp.RateLimit,
		"unlimited_data", !resp.SendDataLimit)

	return resp, nil
}

// codeOrPassword returns what the customer actually typed.
//
// With PAP the code arrives in User-Password. Some portals put it in the
// username only. Either works, because there is no separate password.
func codeOrPassword(req AuthRequest) string {
	if req.Password != "" {
		return req.Password
	}
	c, _ := code.SplitLogin(req.Login)
	return c
}

// allowanceFor is what the router may serve before asking us again.
//
// ─── Why the data allowance is divided by the weight ─────────────────────
//
// A card's balance is measured at the standard rate. The router enforces
// REAL bytes — it counts what goes down the wire and knows nothing about what
// that coverage costs us.
//
// So at an operator weighing 2.27, a balance of 1000 MB covers 441 MB of real
// traffic, and that is the number Mikrotik-Total-Limit has to carry. Handing
// the router the unweighted figure would let the customer use 1000 MB at an
// operator their balance only paid for 441 MB of — which is the whole problem
// this was built to fix, arriving through the one door left open.
//
// Rounded DOWN, the opposite of the deduction. Both round in the same
// direction in the end: never hand out more than the balance covers, never
// deduct less than was served.
func (s *Service) allowanceFor(b domain.Balance, weightBps int) Allowance {
	a := Allowance{TTL: s.cfg.LeaseTTL}

	if left, limited := b.DataRemaining(); limited {
		// Weighting off, or a router whose operator we could not read, both
		// arrive here as 1.0 and behave exactly as before this existed.
		if weightBps > 0 && weightBps != weightUnit {
			left = left * weightUnit / int64(weightBps)
		}

		grant := s.cfg.AllowanceBytes
		if left < grant {
			grant = left
		}
		a.Bytes = &grant
	}
	if left, limited := b.TimeRemaining(); limited {
		grant := int64(s.cfg.LeaseTTL / time.Second)
		if left < grant {
			grant = left
		}
		a.Seconds = &grant
	}
	return a
}

// weightUnit is 1.0 in basis points, mirroring store.WeightUnit.
//
// Duplicated rather than imported: internal/aaa does not depend on
// internal/store and should not start to for a constant. The pair is held
// together by TestTheAllowanceAndTheDeductionAgree.
const weightUnit = 10000

func reject(r domain.RejectReason) AuthResponse {
	return AuthResponse{Accept: false, Reason: r}
}

// rateLimit formats Mikrotik-Rate-Limit as "upload/download".
func rateLimit(up, down int64) string {
	return formatBps(up) + "/" + formatBps(down)
}

func formatBps(bps int64) string {
	switch {
	case bps >= 1_000_000 && bps%1_000_000 == 0:
		return itoa(bps/1_000_000) + "M"
	case bps >= 1_000 && bps%1_000 == 0:
		return itoa(bps/1_000) + "k"
	default:
		return itoa(bps)
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
