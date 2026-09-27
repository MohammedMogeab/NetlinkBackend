package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Jobs is the work that happens on a timer rather than in a request.
//
// ─── Why a table and not a queue ─────────────────────────────────────────
//
// The comment above the jobs table in 0006 already argued this: "No Kafka, no
// NATS, no Redis. At a few dozen jobs a second this is enough." The table has
// existed since that migration, with two partial indexes written for the exact
// queries below, and no worker ever read it.
//
// The reason to keep it in PostgreSQL is that a job and the rows it changes
// commit together. A separate queue means a job can be acknowledged while the
// work it did rolled back, or the reverse — and neither is visible afterwards.
//
// ─── What SKIP LOCKED does ───────────────────────────────────────────────
//
// SELECT ... FOR UPDATE SKIP LOCKED makes two workers claiming at the same
// moment take different rows instead of one waiting for the other. Without it
// this would be a queue that serialises, which is the usual reason people
// conclude a database cannot be a queue.
type Jobs struct{ p *Postgres }

func (p *Postgres) Jobs() *Jobs { return &Jobs{p: p} }

// ErrNoJob means the queue is empty right now. Not a failure.
var ErrNoJob = errors.New("no job is ready")

// Job is one claimed piece of work.
type Job struct {
	ID      uuid.UUID
	Kind    string
	Payload json.RawMessage

	// Attempts already includes this one. A handler can use it to decide
	// whether to log loudly.
	Attempts    int
	MaxAttempts int
}

// LastTry reports whether failing now means giving up.
func (j Job) LastTry() bool { return j.Attempts >= j.MaxAttempts }

// Enqueue adds work.
//
// runAfter in the past means "as soon as a worker looks", which is the common
// case. payload may be nil; it is stored as {} because the column is NOT NULL.
func (s *Jobs) Enqueue(ctx context.Context, kind string, payload any,
	runAfter time.Time) (uuid.UUID, error) {

	if kind == "" {
		return uuid.Nil, errors.New("a job needs a kind")
	}

	body := []byte("{}")
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return uuid.Nil, fmt.Errorf("marshal the payload: %w", err)
		}
	}

	id := uuid.New()
	const q = `INSERT INTO jobs (id, kind, payload, run_after)
	           VALUES ($1, $2, $3, $4)`
	if _, err := s.p.db.Exec(ctx, q, id, kind, body, runAfter); err != nil {
		return uuid.Nil, fmt.Errorf("enqueue %s: %w", kind, err)
	}
	return id, nil
}

// EnqueueUnique adds work only if the same kind is not already waiting.
//
// For scheduled work. Without it, a worker restarting in a loop — or two
// workers whose schedulers tick at the same second — would queue the same
// nightly reconciliation many times over, and every copy would run.
//
// Returns uuid.Nil and no error when one was already queued. That is the
// ordinary outcome, not a problem, so it is not an error.
func (s *Jobs) EnqueueUnique(ctx context.Context, kind string, payload any,
	runAfter time.Time) (uuid.UUID, error) {

	body := []byte("{}")
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return uuid.Nil, fmt.Errorf("marshal the payload: %w", err)
		}
	}

	// The SELECT and the INSERT are one statement, so two workers cannot both
	// see "nothing queued" and both insert. There is no unique index to lean
	// on here, and adding one would need a migration plus a decision about
	// what uniqueness means for a job with a payload.
	const q = `
		INSERT INTO jobs (id, kind, payload, run_after)
		SELECT $1, $2, $3, $4
		WHERE NOT EXISTS (
			SELECT 1 FROM jobs
			WHERE kind = $2 AND finished_at IS NULL
		)
		RETURNING id`

	var id uuid.UUID
	err := s.p.db.QueryRow(ctx, q, uuid.New(), kind, body, runAfter).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("enqueue %s: %w", kind, err)
	}
	return id, nil
}

// Claim takes one ready job and marks it as being worked on.
//
// worker is recorded in locked_by so a stuck job can be traced to the process
// that had it. ErrNoJob when there is nothing to do.
func (s *Jobs) Claim(ctx context.Context, worker string, now time.Time) (Job, error) {
	// One statement, so the claim is atomic without an explicit transaction.
	// The sub-select does the SKIP LOCKED; the UPDATE writes the lock.
	const q = `
		UPDATE jobs SET
			locked_by = $1,
			locked_at = $2,
			attempts  = attempts + 1
		WHERE id = (
			SELECT id FROM jobs
			WHERE finished_at IS NULL
			  AND locked_by IS NULL
			  AND run_after <= $2
			ORDER BY run_after
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING id, kind, payload, attempts, max_attempts`

	var j Job
	err := s.p.db.QueryRow(ctx, q, worker, now).
		Scan(&j.ID, &j.Kind, &j.Payload, &j.Attempts, &j.MaxAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNoJob
	}
	if err != nil {
		return Job{}, fmt.Errorf("claim a job: %w", err)
	}
	return j, nil
}

// Finish marks a job done. The row is kept, not deleted: a finished job is the
// record that the work happened, and Purge removes the old ones.
func (s *Jobs) Finish(ctx context.Context, id uuid.UUID, now time.Time) error {
	const q = `UPDATE jobs
	           SET finished_at = $2, locked_by = NULL, locked_at = NULL, error = NULL
	           WHERE id = $1`
	if _, err := s.p.db.Exec(ctx, q, id, now); err != nil {
		return fmt.Errorf("finish job %s: %w", id, err)
	}
	return nil
}

// Fail releases a job to be tried again, or gives up on it.
//
// retryAt decides when. Giving up sets finished_at as well as the error, because
// a row that is neither finished nor retryable is a row that sits in the table
// looking claimable for ever — and the two partial indexes would never exclude
// it.
func (s *Jobs) Fail(ctx context.Context, id uuid.UUID, cause string,
	retryAt time.Time, giveUp bool) error {

	// Truncated. A driver error can be enormous and this column is read by a
	// human looking for the first line of it.
	if len(cause) > 2000 {
		cause = cause[:2000] + "…"
	}

	// $3 is cast explicitly, and it has to be.
	//
	// Without ::timestamptz, PostgreSQL sees $3 used once as run_after and once
	// inside a CASE whose other branch is NULL, cannot deduce one type for both,
	// and refuses the whole statement:
	//
	//	ERROR: inconsistent types deduced for parameter $3 (SQLSTATE 42P08)
	//
	// Which meant Fail never worked at all. Every failing job would keep its
	// lock — Fail is what releases it — so the worker would log "could not record
	// a job failure" and that kind of work would stop, while ReleaseStuck freed
	// it every minute for the same thing to happen again. Found by the test
	// below, not by reading it.
	const q = `UPDATE jobs SET
	               locked_by   = NULL,
	               locked_at   = NULL,
	               error       = $2,
	               run_after   = $3::timestamptz,
	               finished_at = CASE WHEN $4 THEN $3::timestamptz ELSE NULL END
	           WHERE id = $1`
	if _, err := s.p.db.Exec(ctx, q, id, cause, retryAt, giveUp); err != nil {
		return fmt.Errorf("record the failure of job %s: %w", id, err)
	}
	return nil
}

// ReleaseStuck unlocks jobs whose worker died holding them.
//
// A process killed between Claim and Finish leaves locked_by set for ever, and
// jobs_ready_idx excludes locked rows — so the job is invisible to every worker
// and the queue quietly stops making progress on that kind of work. Nothing
// else notices, which is why this runs on a timer rather than on demand.
//
// attempts is NOT decremented. The attempt did happen; we just do not know how
// far it got. Counting it means a job that reliably kills its worker eventually
// gives up instead of restarting for ever.
func (s *Jobs) ReleaseStuck(ctx context.Context, olderThan time.Time) (int64, error) {
	const q = `UPDATE jobs
	           SET locked_by = NULL, locked_at = NULL,
	               error = coalesce(error || ' | ', '') || 'lock released: worker went away'
	           WHERE finished_at IS NULL
	             AND locked_by IS NOT NULL
	             AND locked_at < $1`

	tag, err := s.p.db.Exec(ctx, q, olderThan)
	if err != nil {
		return 0, fmt.Errorf("release stuck jobs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// Purge removes finished jobs past their retention.
//
// Same reasoning as Idempotency.Purge: the table exists to be read while the
// work is recent. Nothing reads a successful reconciliation from March.
func (s *Jobs) Purge(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.p.db.Exec(ctx,
		`DELETE FROM jobs WHERE finished_at IS NOT NULL AND finished_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("purge jobs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// QueueDepth is how much work is waiting and how much was abandoned.
type QueueDepth struct {
	// Ready is claimable right now.
	Ready int

	// Running is claimed by some worker.
	Running int

	// Dead gave up before succeeding. Every one of these is work that was
	// supposed to happen and did not.
	Dead int
}

func (s *Jobs) Depth(ctx context.Context, now time.Time) (QueueDepth, error) {
	const q = `
		SELECT
			count(*) FILTER (WHERE finished_at IS NULL AND locked_by IS NULL
			                   AND run_after <= $1),
			count(*) FILTER (WHERE finished_at IS NULL AND locked_by IS NOT NULL),
			count(*) FILTER (WHERE finished_at IS NOT NULL AND error IS NOT NULL)
		FROM jobs`

	var d QueueDepth
	if err := s.p.db.QueryRow(ctx, q, now).Scan(&d.Ready, &d.Running, &d.Dead); err != nil {
		return QueueDepth{}, fmt.Errorf("measure the queue: %w", err)
	}
	return d, nil
}

// ─── What the scheduled jobs actually check ──────────────────────────────

// BalanceDrift counts cards whose stored balance disagrees with the grants
// behind it.
//
// ─── What is compared, and what deliberately is not ──────────────────────
//
// card_balances.data_entitled against SUM(card_entitlements.data_bytes), and
// the same for time. That is the GRANT side only — what was sold.
//
// data_used and time_used are NOT compared against anything here, on purpose.
// Those come from RADIUS accounting, and how usage is counted is still an open
// question on this project. A check written against an undecided design would
// either report drift that is not drift, or be quietly rewritten to agree with
// whatever the code does — which is the same as not having it.
//
// So this answers one narrow question completely: does the snapshot of what a
// customer was sold match the rows recording each sale? A mismatch means either
// a top-up wrote an entitlement without updating the balance, or updated the
// balance without writing an entitlement. Both are money.
//
// ─── NULL is unlimited, and that is why this is not a plain SUM ───────────
//
// A NULL entitlement means unlimited, and unlimited plus anything is still
// unlimited — card_entitlements' own comment says so. SUM() ignores NULLs, so a
// naive SUM would add an unlimited grant to a 1 GB grant and get 1 GB: it would
// report drift on a correct unlimited card, every night, until somebody deleted
// the check.
//
// bool_or(x IS NULL) is what carries "unlimited" through the aggregate.
func (s *Jobs) BalanceDrift(ctx context.Context) (int, error) {
	const q = `
		WITH granted AS (
			SELECT card_id,
			       bool_or(data_bytes   IS NULL) AS data_unlimited,
			       sum(data_bytes)               AS data_total,
			       bool_or(time_seconds IS NULL) AS time_unlimited,
			       sum(time_seconds)             AS time_total
			FROM card_entitlements
			GROUP BY card_id
		)
		SELECT count(*)
		FROM card_balances b
		JOIN granted g ON g.card_id = b.card_id
		WHERE
		  -- data: unlimited must be NULL on both sides, otherwise the numbers
		  -- must match. IS DISTINCT FROM so NULL = NULL counts as equal.
		  (CASE WHEN g.data_unlimited THEN b.data_entitled IS NOT NULL
		        ELSE b.data_entitled IS DISTINCT FROM g.data_total END)
		  OR
		  (CASE WHEN g.time_unlimited THEN b.time_entitled IS NOT NULL
		        ELSE b.time_entitled IS DISTINCT FROM g.time_total END)`

	var n int
	if err := s.p.db.QueryRow(ctx, q).Scan(&n); err != nil {
		return 0, fmt.Errorf("compare balances with entitlements: %w", err)
	}
	return n, nil
}

// DriftingCards names the first few, so the log says which to look at.
//
// A count alone tells somebody there is a problem and nothing about where. The
// limit is there because the useful case is a handful; if it is thousands, the
// count is the story and the list would only fill the log.
func (s *Jobs) DriftingCards(ctx context.Context, limit int) ([]uuid.UUID, error) {
	if limit <= 0 {
		limit = 10
	}
	const q = `
		WITH granted AS (
			SELECT card_id,
			       bool_or(data_bytes   IS NULL) AS data_unlimited,
			       sum(data_bytes)               AS data_total,
			       bool_or(time_seconds IS NULL) AS time_unlimited,
			       sum(time_seconds)             AS time_total
			FROM card_entitlements
			GROUP BY card_id
		)
		SELECT b.card_id
		FROM card_balances b
		JOIN granted g ON g.card_id = b.card_id
		WHERE
		  (CASE WHEN g.data_unlimited THEN b.data_entitled IS NOT NULL
		        ELSE b.data_entitled IS DISTINCT FROM g.data_total END)
		  OR
		  (CASE WHEN g.time_unlimited THEN b.time_entitled IS NOT NULL
		        ELSE b.time_entitled IS DISTINCT FROM g.time_total END)
		ORDER BY b.card_id
		LIMIT $1`

	rows, err := s.p.db.Query(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list drifting cards: %w", err)
	}
	defer rows.Close()

	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// BalancesWithoutEntitlements counts balance rows with no grant behind them at
// all.
//
// Separate from BalanceDrift because the JOIN there cannot see them: a card
// with a balance and zero entitlement rows does not appear in `granted`, so it
// would be silently excluded from the comparison. A balance that was never
// granted is the most serious version of this problem and it was the easiest
// one to miss.
func (s *Jobs) BalancesWithoutEntitlements(ctx context.Context) (int, error) {
	const q = `
		SELECT count(*) FROM card_balances b
		WHERE NOT EXISTS (
			SELECT 1 FROM card_entitlements e WHERE e.card_id = b.card_id
		)`
	var n int
	if err := s.p.db.QueryRow(ctx, q).Scan(&n); err != nil {
		return 0, fmt.Errorf("look for balances with no grant: %w", err)
	}
	return n, nil
}

// ReleaseQuarantinedAddresses deletes WireGuard addresses whose quarantine has
// expired, so the pool can reuse them.
//
// internal/provision/ipam.go writes these rows and nothing has ever removed
// them. Its allocator excludes any address with reusable_at > now(), so an
// expired row is already ignored and this is not urgent — but the table grows
// for ever, and "nothing ever cleans this up" is how a small table becomes a
// slow one.
func (s *Jobs) ReleaseQuarantinedAddresses(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.p.db.Exec(ctx,
		`DELETE FROM wg_address_quarantine WHERE reusable_at <= $1`, now)
	if err != nil {
		return 0, fmt.Errorf("release quarantined addresses: %w", err)
	}
	return tag.RowsAffected(), nil
}
