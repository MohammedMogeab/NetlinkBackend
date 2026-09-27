package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// The checks that several comments in this codebase promised and nobody wrote.
//
// Each one is registered as a job kind and scheduled by Schedule below. They are
// all safe to run twice: none of them writes anything a second run would
// duplicate, which is what makes "the job succeeded but could not be marked
// finished" survivable.

// Auditor is the part of store.Admin these checks need.
//
// An interface rather than *store.Admin so the test can break the chain without
// a database, and so this package does not depend on the whole admin surface to
// call one method.
type Auditor interface {
	VerifyAudit(ctx context.Context) (*audit.Break, error)
}

// Checks holds what the handlers need.
type Checks struct {
	Q     *store.Jobs
	Audit Auditor
	Log   *slog.Logger
	M     *metrics.Registry
}

// Register wires every check into a worker.
//
// One place, so a new check is registered and scheduled together. Registering it
// without scheduling it produces a handler that never runs, which is the same
// nothing we started from.
func (c Checks) Register(w *Worker) {
	w.Handle(KindBalanceReconcile, c.ReconcileBalances)
	w.Handle(KindAuditVerify, c.VerifyAuditChain)
	w.Handle(KindIPAMQuarantine, c.ReleaseQuarantine)
}

// ─── balance.reconcile ───────────────────────────────────────────────────

// ReconcileBalances checks that what a card was sold matches the rows recording
// each sale.
//
// card_balances' own comment in migration 0003 says "A job every night checks
// that this agrees with the rows above, and alerts if it does not." This is that
// job. It did not exist, so netlink_balance_reconciliation_drift was never set,
// so the LedgerDrift alert could never fire — an alert that cannot fire is worse
// than no alert, because it is believed.
//
// Only the grant side is compared. store.Jobs.BalanceDrift explains why
// data_used is left alone: how usage is counted is still undecided here, and a
// check written against an undecided design gets deleted or gets bent to agree
// with the code.
func (c Checks) ReconcileBalances(ctx context.Context, _ json.RawMessage) error {
	drift, err := c.Q.BalanceDrift(ctx)
	if err != nil {
		return err
	}

	orphans, err := c.Q.BalancesWithoutEntitlements(ctx)
	if err != nil {
		return err
	}

	// Both counted as drift, because both mean the same thing to whoever is
	// woken up: a customer's balance is not backed by what we recorded selling
	// them. Separated in the log, because the causes differ.
	total := drift + orphans
	c.M.Set("netlink_balance_reconciliation_drift", int64(total))

	if total == 0 {
		c.Log.Info("balances agree with entitlements")
		return nil
	}

	// Named, not just counted. A number tells somebody there is a problem and
	// nothing about where to look.
	cards, err := c.Q.DriftingCards(ctx, 10)
	if err != nil {
		// The count is already published, which is the part an alert reads. Not
		// worth failing the job and retrying for the sake of the log line.
		c.Log.Error("could not list the drifting cards", slog.Any("err", err))
		cards = nil
	}

	ids := make([]string, 0, len(cards))
	for _, id := range cards {
		ids = append(ids, id.String())
	}

	c.Log.Error("balances do not agree with entitlements",
		slog.Int("cards", drift),
		slog.Int("balancesWithNoGrant", orphans),
		slog.Any("firstFew", ids))

	// Deliberately NOT an error. The job did what it was asked: it measured, it
	// published, it said which cards. Returning an error would retry it every
	// few minutes and log the same thing each time, and the drift would still be
	// there — it needs a person, and the alert is how a person is told.
	return nil
}

// ─── audit.verify ────────────────────────────────────────────────────────

// VerifyAuditChain walks the audit hash chain.
//
// The chain exists so that a row cannot be edited or deleted without it showing.
// That guarantee is worth nothing unless somebody looks, and until now looking
// meant a person remembering to run `netlinkctl audit verify`.
func (c Checks) VerifyAuditChain(ctx context.Context, _ json.RawMessage) error {
	broken, err := c.Audit.VerifyAudit(ctx)
	if err != nil {
		// A real failure: we do not know whether the chain holds. The flag is
		// left alone rather than set to 0, because "could not check" is not
		// "tampered with", and the timestamp going stale is what reports this.
		return fmt.Errorf("verify the audit chain: %w", err)
	}

	c.M.SetTime("netlink_audit_last_verified_timestamp", time.Now())

	if broken == nil {
		c.M.Set("netlink_audit_chain_intact", 1)
		c.Log.Info("audit chain intact")
		return nil
	}

	c.M.Set("netlink_audit_chain_intact", 0)

	// The loudest line this system can produce. Either somebody edited the audit
	// log directly in the database, or something writes rows outside audit.Log.
	c.Log.Error("THE AUDIT CHAIN IS BROKEN",
		slog.String("firstBadRow", broken.ID.String()),
		slog.String("action", broken.Action),
		slog.Int64("position", broken.Position),
		slog.String("reason", broken.Reason))

	// Not an error, for the same reason as the balance check: retrying will
	// re-discover the same broken row every few minutes. It needs a person.
	return nil
}

// ─── ipam.quarantine ─────────────────────────────────────────────────────

// ReleaseQuarantine deletes WireGuard addresses whose quarantine has expired.
//
// internal/provision/ipam.go has written these rows since it was built and
// nothing has ever removed one. The allocator already ignores expired rows, so
// no address is actually lost — this is about the table not growing for ever.
func (c Checks) ReleaseQuarantine(ctx context.Context, _ json.RawMessage) error {
	n, err := c.Q.ReleaseQuarantinedAddresses(ctx, time.Now())
	if err != nil {
		return err
	}
	if n > 0 {
		c.Log.Info("released quarantined addresses back to the pool",
			slog.Int64("addresses", n))
	}
	return nil
}

// ─── Scheduling ──────────────────────────────────────────────────────────

// Schedule is one recurring job.
type Schedule struct {
	Kind  string
	Every time.Duration
}

// DefaultSchedule is when each check runs.
//
// Intervals rather than clock times, because a container restarting is not a
// reason to skip a day and a cron expression here would need a timezone
// decision nobody has made. Nightly work therefore means "every 24 hours from
// whenever this started", which for a check is the same thing.
func DefaultSchedule() []Schedule {
	return []Schedule{
		// The one that protects money. Hourly, not nightly: the schema comment
		// says nightly, but the check is two indexed aggregates over small
		// tables, and finding out at 3am that a top-up has been writing bad
		// balances since 9am is eighteen hours of orders to unpick.
		{Kind: KindBalanceReconcile, Every: time.Hour},

		{Kind: KindAuditVerify, Every: 24 * time.Hour},

		// Cheap and not urgent. Addresses are already excluded once expired.
		{Kind: KindIPAMQuarantine, Every: 6 * time.Hour},
	}
}

// Scheduler enqueues recurring work.
//
// ─── Why EnqueueUnique, and why it is enough ─────────────────────────────
//
// Every worker runs its own scheduler. With two workers, both would queue the
// hourly reconciliation and it would run twice — harmless here, since every
// check is safe to repeat, but it doubles the log and it would not stay harmless
// when somebody adds a check that writes.
//
// EnqueueUnique refuses to add a kind that is already waiting, in one statement,
// so two schedulers racing produce one row. That is cheaper and easier to reason
// about than an advisory lock held across a tick, and it degrades the right way:
// the worst case is one extra row, not a missed run.
func (c Checks) Scheduler(ctx context.Context, schedules []Schedule) {
	// On boot, not after the first interval. A server that restarts every hour
	// would otherwise never run a 24-hour check, and nothing would say so.
	for _, s := range schedules {
		c.enqueue(ctx, s.Kind)
	}

	// One ticker per schedule. Simpler than a single ticker doing arithmetic,
	// and the goroutines cost nothing at this count.
	for _, s := range schedules {
		go func(s Schedule) {
			t := time.NewTicker(s.Every)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					c.enqueue(ctx, s.Kind)
				}
			}
		}(s)
	}

	<-ctx.Done()
}

func (c Checks) enqueue(ctx context.Context, kind string) {
	id, err := c.Q.EnqueueUnique(ctx, kind, nil, time.Now())
	switch {
	case err != nil:
		c.Log.Error("could not schedule a job",
			slog.String("kind", kind), slog.Any("err", err))
	case id == [16]byte{}:
		// Already queued. Ordinary, and at debug because it happens on every
		// tick when a worker is behind.
		c.Log.Debug("already queued", slog.String("kind", kind))
	default:
		c.Log.Info("scheduled", slog.String("kind", kind),
			slog.String("job", id.String()))
	}
}
