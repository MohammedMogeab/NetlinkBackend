// Package jobs runs the work that happens on a timer rather than in a request.
//
// ─── Why this exists ─────────────────────────────────────────────────────
//
// The jobs table has existed since migration 0006, with two partial indexes
// written for the exact queries in store/jobs.go, and a comment explaining the
// SKIP LOCKED design. Nothing ever read it. Several comments elsewhere in the
// codebase say "a job every night checks this" about checks that were never
// built — card_balances' own comment is one of them.
//
// ─── What it does not do ─────────────────────────────────────────────────
//
// Nothing here compares data_used or time_used against anything. How usage is
// counted is still an open question on this project, and a check written against
// an undecided design is worse than no check: it either reports drift that is
// not drift until somebody deletes it, or gets quietly adjusted to agree with
// whatever the code happens to do.
//
// So the reconciliation here covers the grant side only — what was sold, against
// the rows recording each sale. That question has one right answer today.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/MohammedMogeab/NetlinkBackend/internal/metrics"
	"github.com/MohammedMogeab/NetlinkBackend/internal/store"
)

// Handler does one job. payload is whatever Enqueue was given.
//
// Returning an error means try again later, up to max_attempts. A handler that
// cannot ever succeed — bad payload, deleted target — should log and return nil,
// because ten retries of an impossible job is ten copies of the same log line
// and a row that ends up dead anyway.
type Handler func(ctx context.Context, payload json.RawMessage) error

// Kinds of scheduled work. Strings, because they are also rows in a table and
// appear in logs.
const (
	KindBalanceReconcile = "balance.reconcile"
	KindAuditVerify      = "audit.verify"
	KindIPAMQuarantine   = "ipam.quarantine"
	KindClaimReconcile   = "statement.reconcile"

	// The second half of deleting an account. The first is the request, which
	// opens a window the customer can still close by signing in; this is what
	// happens when the window runs out and nobody did.
	KindAccountPurge = "account.purge"

	// Two halves of ending a session: decide, then deliver. Separate because
	// a switched-off router must not stop the rest of the sweep.
	KindSessionSweep      = "session.sweep"
	KindSessionDisconnect = "session.disconnect"

	// KindNoticeSweep writes the notifications that are a condition rather
	// than an event: a card nearly out of data, and one nearly out of days.
	//
	// Nothing else can produce these. A purchase notification is written by
	// the transaction that issues the card; running low is simply true of a
	// card from some point onwards, so something has to go looking.
	KindNoticeSweep = "notice.sweep"

	// KindNotificationPush taps the customer on the shoulder about a
	// notification already written to the bell.
	//
	// Separate from notice.sweep, which decides WHAT to say. This decides
	// whether a phone that is closed hears about it, and the two fail
	// differently: the sweep failing is a customer not being told at all, and
	// this failing is a customer being told late, when they next open the app.
	KindNotificationPush = "notification.push"

	// KindVoucherSend drains the queued supplier distributions.
	//
	// The sending has to happen here and not in the request that created the
	// batch. PRD §4 is explicit that a supplier's own handset must never be
	// what sends — "the send is unverifiable, uses the supplier's own credit,
	// cannot be retried, produces no audit trail, and silently fails when they
	// have no signal" — and a batch of fifty messages through one Android
	// phone is not something to hold an HTTP request open for either.
	KindVoucherSend = "voucher.send"
)

// Config is how the worker behaves. The zero value is not useful; New fills in
// sensible values for anything left empty.
type Config struct {
	// Name identifies this process in jobs.locked_by. Defaults to the hostname,
	// which is what makes a stuck lock traceable to a container.
	Name string

	// Poll is how long to wait after finding an empty queue.
	//
	// Not a LISTEN/NOTIFY design. At the volume here — a handful of jobs a day —
	// polling every few seconds costs one indexed query against a small table,
	// and NOTIFY adds a connection that must be held open and re-established,
	// plus a missed-notification path that has to be a poll anyway.
	Poll time.Duration

	// StuckAfter is how long a claimed job may be held before the lock is
	// assumed dead. Must be comfortably longer than the slowest handler.
	StuckAfter time.Duration

	// Retention is how long finished jobs are kept.
	Retention time.Duration
}

// Worker claims jobs and runs them.
type Worker struct {
	q        *store.Jobs
	handlers map[string]Handler
	cfg      Config
	log      *slog.Logger
	m        *metrics.Registry
}

func New(q *store.Jobs, log *slog.Logger, m *metrics.Registry, cfg Config) *Worker {
	if cfg.Name == "" {
		if h, err := os.Hostname(); err == nil {
			cfg.Name = h
		} else {
			cfg.Name = "worker-" + uuid.New().String()[:8]
		}
	}
	if cfg.Poll <= 0 {
		cfg.Poll = 5 * time.Second
	}
	if cfg.StuckAfter <= 0 {
		cfg.StuckAfter = 15 * time.Minute
	}
	if cfg.Retention <= 0 {
		cfg.Retention = 14 * 24 * time.Hour
	}

	return &Worker{
		q:        q,
		handlers: map[string]Handler{},
		cfg:      cfg,
		log:      log,
		m:        m,
	}
}

// Handle registers a handler for a kind. Registering twice is a programming
// error and panics at startup rather than silently replacing one.
func (w *Worker) Handle(kind string, h Handler) {
	if _, dup := w.handlers[kind]; dup {
		panic("jobs: two handlers registered for " + kind)
	}
	w.handlers[kind] = h
}

// Name is which worker this is, as recorded in locked_by.
func (w *Worker) Name() string { return w.cfg.Name }

// Run works until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	w.log.Info("jobs worker started",
		slog.String("worker", w.cfg.Name),
		slog.Int("kinds", len(w.handlers)),
		slog.Duration("poll", w.cfg.Poll))

	for {
		// Checked before claiming as well as after sleeping, so a cancelled
		// context cannot start one more job.
		if ctx.Err() != nil {
			w.log.Info("jobs worker stopping", slog.String("worker", w.cfg.Name))
			return
		}

		worked, err := w.once(ctx)
		switch {
		case err != nil:
			// A claim that failed is usually the database being unreachable.
			// Backing off matters: a tight loop against a struggling database
			// is how a brief problem becomes an outage.
			w.log.Error("could not claim a job", slog.Any("err", err))
			if !sleep(ctx, w.cfg.Poll) {
				return
			}
		case !worked:
			if !sleep(ctx, w.cfg.Poll) {
				return
			}
		default:
			// Straight back round. A busy queue should drain, not wait.
		}
	}
}

// once claims and runs at most one job. It reports whether it did any work.
func (w *Worker) once(ctx context.Context) (bool, error) {
	job, err := w.q.Claim(ctx, w.cfg.Name, time.Now())
	if errors.Is(err, store.ErrNoJob) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	w.run(ctx, job)
	return true, nil
}

// run executes one claimed job and records how it went.
func (w *Worker) run(ctx context.Context, job store.Job) {
	log := w.log.With(
		slog.String("job", job.ID.String()),
		slog.String("kind", job.Kind),
		slog.Int("attempt", job.Attempts))

	h, ok := w.handlers[job.Kind]
	if !ok {
		// Not retried. An unknown kind means either a deployment mid-upgrade or
		// a row somebody inserted by hand, and neither gets better by trying
		// again ten times.
		log.Error("no handler for this kind of job; giving up on it")
		w.finishFailed(ctx, job, "no handler registered for "+job.Kind, true)
		return
	}

	started := time.Now()
	err := runSafely(ctx, h, job.Payload)
	took := time.Since(started)

	if err == nil {
		if err := w.q.Finish(ctx, job.ID, time.Now()); err != nil {
			// The work is done and the row still says otherwise, so it will run
			// again. Every handler here is safe to repeat, which is why this is
			// an error and not a crash.
			log.Error("the job succeeded but could not be marked finished",
				slog.Any("err", err))
			return
		}
		w.m.Inc("netlink_jobs_completed_total")
		log.Info("job done", slog.Duration("took", took))
		return
	}

	w.m.Inc("netlink_jobs_failed_total")
	w.finishFailed(ctx, job, err.Error(), job.LastTry())

	if job.LastTry() {
		// Loud, because this is work that was supposed to happen and now never
		// will. Nothing else will mention it again.
		log.Error("job failed for the last time; giving up",
			slog.Int("maxAttempts", job.MaxAttempts),
			slog.Any("err", err))
		w.m.Inc("netlink_jobs_gave_up_total")
		return
	}

	log.Warn("job failed; will retry",
		slog.Duration("in", backoff(job.Attempts)),
		slog.Any("err", err))
}

func (w *Worker) finishFailed(ctx context.Context, job store.Job, cause string, giveUp bool) {
	retryAt := time.Now().Add(backoff(job.Attempts))
	if err := w.q.Fail(ctx, job.ID, cause, retryAt, giveUp); err != nil {
		w.log.Error("could not record a job failure",
			slog.String("job", job.ID.String()), slog.Any("err", err))
	}
}

// runSafely turns a panicking handler into a failed job.
//
// Without this, one bad handler takes the whole worker down and every other kind
// of work stops with it — including the reconciliation that would have noticed.
func runSafely(ctx context.Context, h Handler, payload json.RawMessage) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the handler panicked: %v", r)
		}
	}()
	return h(ctx, payload)
}

// backoff is exponential, capped.
//
// Capped at an hour rather than growing without limit: these are jobs that must
// eventually happen, and a nightly check whose next attempt is in nine hours has
// effectively been skipped for the day.
func backoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	// 1 -> 30s, 2 -> 1m, 3 -> 2m ... doubling.
	const base = 30 * time.Second
	const most = time.Hour

	// Guarded, because 1<<attempts overflows well before attempts gets large and
	// max_attempts defaults to 10 but nothing stops a row saying 64.
	if attempts > 12 {
		return most
	}
	d := time.Duration(math.Pow(2, float64(attempts-1))) * base
	if d > most {
		return most
	}
	return d
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// ─── Housekeeping ────────────────────────────────────────────────────────

// Maintain releases stuck locks, purges old rows and publishes the queue depth.
//
// Separate from Run so it can be a goroutine of its own: if the claim loop is
// blocked on a slow handler, the locks of a worker that died still need
// releasing, and the queue depth still needs reporting.
func (w *Worker) Maintain(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = time.Minute
	}

	// Immediately: a process starting up is very often a process that just
	// crashed, and the jobs it was holding are locked right now.
	w.maintainOnce(ctx)

	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.maintainOnce(ctx)
		}
	}
}

func (w *Worker) maintainOnce(ctx context.Context) {
	now := time.Now()

	if n, err := w.q.ReleaseStuck(ctx, now.Add(-w.cfg.StuckAfter)); err != nil {
		w.log.Error("could not release stuck jobs", slog.Any("err", err))
	} else if n > 0 {
		// Warn, not info. Every one of these is a worker that died mid-job, and
		// a steady trickle means something is killing them.
		w.log.Warn("released jobs whose worker went away", slog.Int64("jobs", n))
	}

	if n, err := w.q.Purge(ctx, now.Add(-w.cfg.Retention)); err != nil {
		w.log.Error("could not purge finished jobs", slog.Any("err", err))
	} else if n > 0 {
		w.log.Info("purged finished jobs", slog.Int64("rows", n))
	}

	d, err := w.q.Depth(ctx, now)
	if err != nil {
		w.log.Error("could not measure the queue", slog.Any("err", err))
		return
	}
	w.m.Set("netlink_jobs_ready", int64(d.Ready))
	w.m.Set("netlink_jobs_running", int64(d.Running))
	w.m.Set("netlink_jobs_dead", int64(d.Dead))
}
