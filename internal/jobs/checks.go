package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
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

// Reconciler is the statement side of the store.
//
// An interface for the same reason Auditor is one: this package needs two methods
// to publish a number, and depending on the whole admin surface to get them makes
// the job harder to test than the thing it is checking.
type Reconciler interface {
	WorstClaimDrift(ctx context.Context, since time.Time) (pct float64, statements int, err error)
	StatementsAwaitingClaim(ctx context.Context, before time.Time) (int, error)
}

// Purger finishes account deletions whose window has closed.
//
// An interface for the reason Auditor and Reconciler are: this package needs
// one method, and depending on the whole account surface to call it makes the
// job harder to test than the thing it does.
type Purger interface {
	PurgeDue(ctx context.Context, now time.Time) (int64, error)
}

// Checks holds what the handlers need.
type Checks struct {
	Q          *store.Jobs
	Audit      Auditor
	Statements Reconciler
	Accounts   Purger
	Log        *slog.Logger
	M          *metrics.Registry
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
	w.Handle(KindClaimReconcile, c.ReconcileOperatorClaims)
	w.Handle(KindAccountPurge, c.PurgeDeletedAccounts)
}

// ─── account.purge ───────────────────────────────────────────────────────

// PurgeDeletedAccounts finishes the deletions whose thirty days have run out.
//
// The request is only half of it. EditProfileScreen opens a window and says
// so — "Signing back in during that window cancels it" — and without this job
// the window never closes and the promise is never kept. Google Play requires
// the path to exist; a path that stops at a timestamp nobody reads is not one.
//
// Safe to run twice, like every other check here: the UPDATE matches only
// rows that still have a scheduled_for, and clears it.
func (c Checks) PurgeDeletedAccounts(ctx context.Context, _ json.RawMessage) error {
	n, err := c.Accounts.PurgeDue(ctx, time.Now())
	if err != nil {
		return err
	}
	if n > 0 {
		// At info and with a count, not a list. The ids belong to people who
		// asked to stop being in our records, and writing them to a log that
		// is kept for months is the opposite of what they asked for.
		c.Log.Info("accounts purged after their deletion window closed",
			slog.Int64("count", n))
	}
	return nil
}

// ─── statement.reconcile ─────────────────────────────────────────────────

// ReconcileOperatorClaims publishes how far operator invoices are from our own
// numbers.
//
// The two are never expected to match. A router counts bytes on its interface,
// RADIUS counts what a session reported, and traffic before a customer logs in
// crosses the router belonging to no session at all. So this does not look for
// zero — it looks for a month that disagrees by more than the others do.
//
// ─── Why it publishes a count as well ────────────────────────────────────
//
// A drift of zero reads as "everything agrees" and can equally mean "no operator
// has invoiced us, so there is nothing to compare". Those need opposite actions,
// and one gauge cannot say which. netlink_operator_claims_recorded is how an
// alert can tell: a drift figure with a count of zero means nothing at all.
func (c Checks) ReconcileOperatorClaims(ctx context.Context, _ json.RawMessage) error {
	// Six months. Long enough to include a month that arrived late, short enough
	// that one bad month two years ago does not hold an alert on for ever.
	since := time.Now().AddDate(0, -6, 0)

	pct, recorded, err := c.Statements.WorstClaimDrift(ctx, since)
	if err != nil {
		return err
	}

	// Rounded to basis points, because the registry stores int64 and whole
	// percents cannot express a threshold of "more than 5%".
	bps := int64(math.Round(pct * 100))
	c.M.Set("netlink_operator_claim_drift_bps", bps)
	c.M.Set("netlink_operator_claims_recorded", int64(recorded))

	// Months we issued and nobody has billed us for. Only up to last month, so
	// the one that just ended is not counted as late the day it closes.
	cutoff := time.Now().AddDate(0, 0, -1)
	awaiting, err := c.Statements.StatementsAwaitingClaim(ctx, cutoff)
	if err != nil {
		return err
	}
	c.M.Set("netlink_operator_claims_awaiting", int64(awaiting))

	c.Log.Info("operator claims reconciled",
		slog.Int64("worstDriftBps", bps),
		slog.Int("claimsCompared", recorded),
		slog.Int("awaitingClaim", awaiting))

	// Deliberately never an error, for the same reason ReconcileBalances is not:
	// the job measured and published, which is all it was asked to do. A
	// disagreement needs a person, and the alert is how a person is told.
	// Returning an error would retry it every few minutes and change nothing.
	return nil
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

		// Daily is often enough: an operator invoice arrives once a month, and
		// the number this publishes only moves when somebody records one.
		{Kind: KindClaimReconcile, Every: 24 * time.Hour},

		// Daily. The window is thirty days, so the only thing a longer gap
		// buys is an account living a few days past the date the customer was
		// given — which is the one number this whole flow promised them.
		{Kind: KindAccountPurge, Every: 24 * time.Hour},
	}
}

// SessionSchedule is the two jobs that cut off a session.
//
// Deliberately NOT part of DefaultSchedule. They need PROVISION_VAULT_KEY to open
// a router's shared secret, and a deployment without it must not schedule them:
// the worker claims whatever is in the queue, so a kind with no registered
// handler fails every minute for ever and buries every real failure in the log.
//
// So the caller adds these only when it has the key, which makes "sessions cannot
// be cut off on this deployment" a visible decision in main rather than a silent
// stream of failures.
//
// ─── Why every minute ────────────────────────────────────────────────────
//
// This is the only thing enforcing an expired or disabled card, and the cost of
// being slow is customer data we decided not to sell and are still delivering. A
// minute is also about the interim interval, so a card that runs out mid-session
// is cut off roughly as fast as the accounting path could have noticed.
func SessionSchedule() []Schedule {
	return []Schedule{
		{Kind: KindSessionSweep, Every: time.Minute},
		{Kind: KindSessionDisconnect, Every: time.Minute},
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
