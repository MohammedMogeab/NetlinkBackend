package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/push"
	"github.com/MohammedMogeab/NetlinkBackend/internal/sms"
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

// Noticer writes the notifications that have to be gone looking for.
//
// An interface for the reason the others are: one method, and depending on the
// whole account surface to call it makes the job harder to test than the thing
// it does.
type Noticer interface {
	SweepNotices(ctx context.Context, now time.Time) (store.NoticeCounts, error)
}

// Purger finishes account deletions whose window has closed.
//
// An interface for the reason Auditor and Reconciler are: this package needs
// one method, and depending on the whole account surface to call it makes the
// job harder to test than the thing it does.
type Purger interface {
	PurgeDue(ctx context.Context, now time.Time) (int64, error)
}

// PushQueue is the notification side of the account store.
type PushQueue interface {
	PendingPushes(ctx context.Context, locale string, limit int) ([]store.Pushable, error)
	MarkPushed(ctx context.Context, id uuid.UUID, at time.Time, reason string) error
	RetirePushToken(ctx context.Context, token string, at time.Time) error
}

// Pusher hands a batch to the push service.
//
// Satisfied by *push.Client. Narrow on purpose, like VoucherSender: this
// package has no business knowing about Expo, access tokens or HTTP.
type Pusher interface {
	Send(ctx context.Context, msgs []push.Message) ([]push.Receipt, error)
}

// VoucherQueue is the distribution side of the supplier store.
//
// An interface for the reason the three above are: three methods, and
// depending on the whole supplier surface to call them makes the job harder to
// test than the thing it does.
type VoucherQueue interface {
	PendingSends(ctx context.Context, limit int) ([]store.PendingSend, error)
	MarkSent(ctx context.Context, distID uuid.UUID, at time.Time) error
	MarkFailed(ctx context.Context, distID uuid.UUID, reason string) error
}

// VoucherSender puts one voucher message on the wire.
//
// Satisfied by *sms.HTTPSMS. Narrow on purpose: this package has no business
// knowing about heartbeats, metrics or API keys, and a narrow interface is
// what lets the test count sends without a gateway.
type VoucherSender interface {
	SendVoucher(ctx context.Context, phone, code, ref string) error
}

// Checks holds what the handlers need.
type Checks struct {
	Q          *store.Jobs
	Audit      Auditor
	Statements Reconciler
	Accounts   Purger
	Notices    Noticer
	Log        *slog.Logger
	M          *metrics.Registry

	// Vouchers and Sender are both needed for voucher.send, and both nil on a
	// deployment with no SMS provider. DistributionSchedule is what keeps that
	// from becoming a job kind with no handler failing every minute for ever.
	Vouchers VoucherQueue
	Sender   VoucherSender

	// Both needed for notification.push, and both nil when no push service is
	// configured. DistributionSchedule's reasoning applies here too: a kind
	// with no handler fails every minute for ever.
	Pushes PushQueue
	Push   Pusher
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
	w.Handle(KindNoticeSweep, c.SweepNotices)

	// Only when there is something to send with. Registering a handler that
	// would nil-panic is worse than not having the kind at all.
	if c.Vouchers != nil && c.Sender != nil {
		w.Handle(KindVoucherSend, c.SendVouchers)
	}
	if c.Pushes != nil && c.Push != nil {
		w.Handle(KindNotificationPush, c.PushNotifications)
	}
}

// --- notification.push ---------------------------------------------------

// pushBatch is how many notifications one run will attempt.
//
// Expo accepts 100 MESSAGES per request and a notification can go to more
// than one device, so this is deliberately well under that: fifty
// notifications across a customer base averaging one device each leaves room
// before the batch has to be trimmed.
const pushBatch = 50

// PushNotifications taps customers on the shoulder about what is already in
// their bell.
//
// --- Why it never fails the job for one bad token ---
//
// Same reasoning as SendVouchers. A dead token on one phone must not stop the
// other forty-nine notifications; the job returns an error only for something
// that makes the whole run pointless, like being unable to read the queue.
//
// --- Why a notification with nowhere to go is still marked pushed ---
//
// A customer who has never installed the app still gets notification ROWS --
// the bell is correct for them the day they do install it. If those stayed
// unpushed they would be re-read on every run for ever, and the queue would
// grow by every notification for every customer without a phone attached.
//
// So they are marked with a reason, which also means "they say they never got
// it" has an answer.
func (c Checks) PushNotifications(ctx context.Context, _ json.RawMessage) error {
	// Arabic, because it is the default and the overwhelming majority. The
	// locale is the ONE guess in here: notification rows carry both languages
	// and nothing on the server knows which one this phone is set to.
	//
	// Fixing it properly means storing the device's language when it
	// registers. Worth doing; not worth blocking push on, because the bell
	// shows the right language the moment they open the app.
	pending, err := c.Pushes.PendingPushes(ctx, "ar", pushBatch)
	if err != nil {
		return fmt.Errorf("read the push queue: %w", err)
	}
	if len(pending) == 0 {
		return nil
	}

	// Flattened to one message per device, keeping which notification each
	// came from so a receipt can be attributed back to it.
	type addressed struct {
		notification uuid.UUID
		token        string
	}

	var (
		msgs     []push.Message
		where    []addressed
		noDevice int
	)

	for _, p := range pending {
		if len(p.Tokens) == 0 {
			if err := c.Pushes.MarkPushed(ctx, p.ID, time.Now(),
				"no_registered_device"); err != nil {
				c.Log.Error("could not close a notification with no device",
					slog.String("notification", p.ID.String()),
					slog.Any("err", err))
			}
			noDevice++
			continue
		}

		for _, token := range p.Tokens {
			msgs = append(msgs, push.Message{
				To:    token,
				Title: p.Title,
				Body:  p.Body,
				Data:  map[string]string{"deepLink": p.DeepLink, "id": p.ID.String()},
			})
			where = append(where, addressed{notification: p.ID, token: token})
		}
	}

	if len(msgs) == 0 {
		if noDevice > 0 {
			c.Log.Info("push queue drained", slog.Int("no_device", noDevice))
		}
		return nil
	}

	// Checked rather than assumed. Over the limit is a 400 for the WHOLE
	// batch, so one customer with many devices would mean nobody is pushed.
	if len(msgs) > push.MaxBatch {
		msgs = msgs[:push.MaxBatch]
		where = where[:push.MaxBatch]
	}

	receipts, err := c.Push.Send(ctx, msgs)
	if err != nil {
		// Nothing was sent, and nothing was marked. Returned so the worker
		// retries the whole batch, which is safe for exactly that reason.
		return fmt.Errorf("push: %w", err)
	}

	// A notification counts as pushed if ANY of its devices accepted it. A
	// customer with a working phone and a dead tablet has been reached.
	accepted := map[uuid.UUID]bool{}
	failure := map[uuid.UUID]string{}

	for i, r := range receipts {
		at := where[i]
		if r.OK {
			accepted[at.notification] = true
			continue
		}
		if _, seen := failure[at.notification]; !seen {
			failure[at.notification] = r.Error
		}

		// The one error worth acting on automatically. The app was uninstalled
		// or its data cleared; the token will never work again, and leaving it
		// means a failure on every notification for this customer for ever.
		if r.Error == push.DeviceNotRegistered {
			if err := c.Pushes.RetirePushToken(ctx, at.token, time.Now()); err != nil {
				c.Log.Error("could not retire a dead push token", slog.Any("err", err))
			}
		}
	}

	var sent, failed int
	for _, p := range pending {
		if len(p.Tokens) == 0 {
			continue
		}

		reason := ""
		if accepted[p.ID] {
			sent++
		} else {
			reason = failure[p.ID]
			if reason == "" {
				reason = "no_device_accepted"
			}
			failed++
		}

		if err := c.Pushes.MarkPushed(ctx, p.ID, time.Now(), reason); err != nil {
			// Already handed to the service. Logged loudly because it will go
			// again -- a customer seeing it twice is the right way round for
			// this to be wrong.
			c.Log.Error("a notification was pushed and could not be marked; "+
				"it will be pushed again",
				slog.String("notification", p.ID.String()),
				slog.Any("err", err))
		}
	}

	c.M.Add("netlink_push_notifications_total", int64(sent))

	c.Log.Info("push queue drained",
		slog.Int("sent", sent),
		slog.Int("failed", failed),
		slog.Int("no_device", noDevice))

	return nil
}

// ─── notice.sweep ────────────────────────────────────────────────────────

// SweepNotices tells customers whose card is nearly out of data or days.
//
// Safe to run as often as you like, which is the whole design: the queries
// find every card that currently qualifies and the unique index on
// (card_id, type) throws away what has already been said. There is no state
// here to drift from the thing it describes.
//
// So the counts logged are notifications WRITTEN, not cards that qualified.
// On a steady system they are zero most of the time, and a spike means
// something changed — a batch of cards crossing a threshold together, or
// somebody lowering a package's low_balance_bytes.
func (c Checks) SweepNotices(ctx context.Context, _ json.RawMessage) error {
	n, err := c.Notices.SweepNotices(ctx, time.Now())
	if err != nil {
		return err
	}

	c.M.Add("netlink_notices_written_total", int64(n.LowBalance+n.Expiring))

	if n.LowBalance > 0 || n.Expiring > 0 {
		c.Log.Info("notices written",
			slog.Int("low_balance", n.LowBalance),
			slog.Int("expiring", n.Expiring))
	}
	return nil
}

// ─── voucher.send ────────────────────────────────────────────────────────

// voucherBatch is how many messages one run of the job will attempt.
//
// The gateway is a single Android handset sending serially, so this is not a
// throughput knob — it is how long the job holds its lock. Twenty messages at
// a second or two each stays well inside StuckAfter, and the next run picks up
// where this one stopped.
const voucherBatch = 20

// SendVouchers sends the queued supplier distributions.
//
// ─── Why a failure here does not fail the job ────────────────────────────
//
// One bad phone number must not stop the other nineteen messages. So each
// send is recorded against its own distribution row — 'sent' or 'failed' with
// a reason the supplier can read — and the job itself only returns an error
// for something that makes the whole batch pointless, like being unable to
// read the queue at all.
//
// A job that returned an error on the first bad number would be retried by the
// worker, re-read the same queue, and fail on the same number for ever, while
// every good message behind it waited.
//
// ─── Why it is safe to run twice ─────────────────────────────────────────
//
// PendingSends only returns rows in 'queued', and a successful send moves the
// row out of it in the same loop iteration. A second run therefore sees a
// shorter queue, not the same one. The gap that remains is a send that
// succeeded and whose MarkSent failed: that row stays queued and is sent
// again. A customer receiving their code twice is the right way round for this
// to be wrong — the alternative is marking it sent before it was.
func (c Checks) SendVouchers(ctx context.Context, _ json.RawMessage) error {
	pending, err := c.Vouchers.PendingSends(ctx, voucherBatch)
	if err != nil {
		return fmt.Errorf("read the voucher queue: %w", err)
	}
	if len(pending) == 0 {
		return nil
	}

	var sent, failed int

	for _, p := range pending {
		// WhatsApp is in the schema's channel CHECK and there is no WhatsApp
		// integration. Marked failed with a reason rather than left queued, so
		// the supplier sees "we cannot send this" instead of a row that sits
		// at 'queued' for ever looking like it is about to go.
		if p.Channel != "sms" {
			if err := c.Vouchers.MarkFailed(ctx, p.ID,
				"channel_unavailable"); err != nil {
				c.Log.Error("could not record an unsendable voucher",
					slog.String("distribution", p.ID.String()),
					slog.Any("err", err))
			}
			failed++
			continue
		}

		// A row with no code is a card whose encrypted code could not be
		// opened, or one issued before migration 0008 added the column. Either
		// way there is nothing to send and a message saying "your code is "
		// would be worse than none.
		if p.Code == "" {
			if err := c.Vouchers.MarkFailed(ctx, p.ID, "code_unavailable"); err != nil {
				c.Log.Error("could not record a voucher with no code",
					slog.String("distribution", p.ID.String()),
					slog.Any("err", err))
			}
			failed++
			continue
		}

		if err := c.Sender.SendVoucher(ctx, p.Phone, p.Code, p.ID.String()); err != nil {
			// Never the code, and never the phone number in full. This line is
			// read by more people than can read an SMS.
			c.Log.Warn("a voucher could not be sent",
				slog.String("distribution", p.ID.String()),
				slog.Any("err", err))

			if merr := c.Vouchers.MarkFailed(ctx, p.ID,
				reasonFor(err)); merr != nil {
				c.Log.Error("could not record a failed voucher",
					slog.String("distribution", p.ID.String()),
					slog.Any("err", merr))
			}
			failed++
			continue
		}

		// 'sent', not 'delivered'. A 200 from the gateway means queued on a
		// phone — internal/sms says so in its first paragraph — and claiming
		// delivery is how a supplier ends up telling a customer their code
		// arrived when it did not.
		if err := c.Vouchers.MarkSent(ctx, p.ID, time.Now()); err != nil {
			// The message is gone and we could not write that down. Logged
			// loudly because the row stays queued and will be sent again.
			c.Log.Error("a voucher was sent and could not be marked sent; "+
				"it will be sent again",
				slog.String("distribution", p.ID.String()),
				slog.Any("err", err))
		}
		sent++
	}

	c.M.Add("netlink_voucher_sends_total", int64(sent))
	c.M.Add("netlink_voucher_send_failures_total", int64(failed))

	c.Log.Info("voucher queue drained",
		slog.Int("sent", sent),
		slog.Int("failed", failed),
		slog.Int("attempted", len(pending)))

	return nil
}

// reasonFor turns a send error into something a supplier can act on.
//
// The supplier's next move depends entirely on which of these it is: a number
// they typed wrong needs correcting, and a gateway that is down needs waiting
// for. "failed" on its own leaves them retrying something that cannot succeed.
//
// Deliberately a short token rather than the error text. The error can carry
// the gateway's own prose, and that goes in the log — not into a column the
// app renders.
func reasonFor(err error) string {
	switch {
	case errors.Is(err, sms.ErrRejected):
		return "number_rejected"
	case errors.Is(err, sms.ErrGatewayAuth):
		return "gateway_unauthorised"
	case errors.Is(err, sms.ErrNoHeartbeat):
		return "gateway_offline"
	default:
		return "send_failed"
	}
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

		// Every fifteen minutes, not nightly. A customer who runs out of data
		// at 9am and is told at 3am tomorrow was told after it stopped
		// mattering — the point of the warning is to top up BEFORE being cut
		// off. It is cheap to repeat because the unique index discards
		// anything already said.
		{Kind: KindNoticeSweep, Every: 15 * time.Minute},
	}
}

// PushSchedule is the shoulder tap.
//
// NOT part of DefaultSchedule, for the reason SessionSchedule and
// DistributionSchedule are not: it needs a push service, and a deployment
// without one must not schedule a kind with no handler.
//
// --- Why every minute ---
//
// The two notifications worth pushing are "your data is nearly finished" and
// "your plan ends soon", and both are only useful BEFORE the customer is cut
// off. notice.sweep already runs every fifteen minutes, so a slower cadence
// here would stack its own delay on top of that one -- and the work is a
// single read of a partial index that is usually empty.
func PushSchedule() []Schedule {
	return []Schedule{
		{Kind: KindNotificationPush, Every: time.Minute},
	}
}

// DistributionSchedule is the voucher sender.
//
// Deliberately NOT part of DefaultSchedule, for the same reason as
// SessionSchedule: it needs an SMS provider, and a deployment without one must
// not schedule it. The worker claims whatever is in the queue, so a kind with
// no registered handler fails every minute for ever and buries every real
// failure in the log.
//
// ─── Why every minute ────────────────────────────────────────────────────
//
// A supplier sells a code to somebody standing in front of them. PRD §3 puts
// the whole interaction at "well under a minute" and §8 targets a median
// delivery under 45 seconds, so the queue has to be drained continuously
// rather than on a tidy interval.
//
// It will not hit 45 seconds through one handset under load, and that is a
// property of the gateway rather than of this schedule — see internal/sms on
// what one phone and one SIM mean.
func DistributionSchedule() []Schedule {
	return []Schedule{
		{Kind: KindVoucherSend, Every: time.Minute},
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
