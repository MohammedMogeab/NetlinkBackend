package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
)

// Querier is a connection pool or a transaction.
//
// The arithmetic below runs in both: inside Issue's transaction, where it has to
// see the same snapshot the insert will write against, and outside one for
// Preview. Taking the narrow interface is what lets one implementation serve both
// — two copies of a billing calculation will disagree eventually, and the day
// they do is the day a preview and an invoice show different numbers.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var (
	ErrNoStatement = errors.New("statement does not exist")

	// ErrAlreadyIssued is a second statement for a month that already has one.
	// Two would mean paying twice, and the second would look as official as the
	// first.
	ErrAlreadyIssued = errors.New("a statement for that month has already been issued")
)

// Statement is what we owe one operator for one month.
//
// Frozen at issue. An invoice already sent must not change because a late
// Accounting-Stop arrived or somebody corrected a rate — the operator is holding
// a number on paper, and a screen that disagrees with it helps nobody.
type Statement struct {
	ID         uuid.UUID
	OperatorID uuid.UUID

	// OperatorName is the operator as they were called when this was issued.
	// Read from operators on the way out, not stored: unlike a router name on a
	// line, the operator is the party to the invoice and cannot be removed
	// while a statement of theirs exists.
	OperatorName string

	// PeriodStart and PeriodEnd are civil dates in Asia/Aden, half-open:
	// [start, end). End is the first day of the next month.
	PeriodStart time.Time
	PeriodEnd   time.Time

	TotalBytes  int64
	AmountMinor int64
	Currency    string

	// UnattributedBytes is traffic in this period we could not charge to any
	// card. Not part of the amount — we owe the operator for it either way —
	// but on the statement because this is the moment somebody can still ask.
	UnattributedBytes int64

	Status   string
	IssuedBy *uuid.UUID
	IssuedAt time.Time
	PaidAt   *time.Time
	Note     string

	// ─── What the operator says ──────────────────────────────────────────
	//
	// nil means they have not invoiced yet, which is not the same as claiming
	// zero: one is waiting, the other is a disagreement.
	ClaimedBytes       *int64
	ClaimedAmountMinor *int64
	ClaimRecordedAt    *time.Time
	ClaimNote          string

	// Lines are the per-day, per-router breakdown. Empty on a list; filled by
	// StatementByID, because a list of twelve months does not need four hundred
	// rows each.
	Lines []StatementLine
}

// ByteDrift is how far the operator's claim is from ours, in bytes.
//
// Positive means they claim more than we recorded, which is the usual direction:
// a router counts its own interface, we count what sessions reported, and traffic
// before login belongs to no session at all.
//
// ok=false means there is no claim to compare against yet.
func (s Statement) ByteDrift() (drift int64, ok bool) {
	if s.ClaimedBytes == nil {
		return 0, false
	}
	return *s.ClaimedBytes - s.TotalBytes, true
}

// DriftPercent is ByteDrift as a share of what we recorded.
//
// The percentage, not the raw bytes, is what says whether a month is unusual: a
// gigabyte apart matters on a small operator and is noise on a large one. An
// alert on absolute bytes fires constantly on the busiest operator and never on
// the one quietly overcharging.
//
// Guarded against a zero denominator, which is a real case: a month where we
// recorded nothing and the operator claims something is the most interesting
// disagreement there is, so it reports 100 rather than dividing by zero.
func (s Statement) DriftPercent() (pct float64, ok bool) {
	drift, ok := s.ByteDrift()
	if !ok {
		return 0, false
	}
	if s.TotalBytes == 0 {
		if drift == 0 {
			return 0, true
		}
		return 100, true
	}
	return float64(drift) / float64(s.TotalBytes) * 100, true
}

// AmountDrift is how far their asking price is from ours, in minor units.
//
// Separate from the byte drift on purpose. Bytes agreeing while amounts do not
// means the rate was applied differently, which is a different conversation from
// the counters disagreeing.
func (s Statement) AmountDrift() (drift int64, ok bool) {
	if s.ClaimedAmountMinor == nil {
		return 0, false
	}
	return *s.ClaimedAmountMinor - s.AmountMinor, true
}

// StatementLine is one day of one router.
type StatementLine struct {
	Day        time.Time
	RouterID   uuid.UUID
	RouterName string

	InBytes  int64
	OutBytes int64

	// MinorPerGB is the rate that applied on this day, copied at issue. Looking
	// it up again would re-price a settled line the moment anyone corrected a
	// rate.
	MinorPerGB  int64
	AmountMinor int64
}

// Bytes is what this line is billed on: everything that crossed the router.
//
// Upload and download together, because that is what the operator's own upstream
// charges them and therefore what they invoice us for. Said in one place so the
// preview, the issue and the reconciliation cannot drift apart.
func (l StatementLine) Bytes() int64 { return l.InBytes + l.OutBytes }

// StatementPeriod is one billing month.
type StatementPeriod struct {
	Start time.Time
	End   time.Time
}

// MonthOf returns the billing month containing t.
func MonthOf(t time.Time) StatementPeriod {
	local := t.In(billingLoc)
	start, end := billing.Month(local.Year(), local.Month(), billingLoc)
	return StatementPeriod{Start: start, End: end}
}

// LastMonth is the month a statement is normally issued for: it is over, late
// packets have arrived, and the numbers have settled.
func LastMonth() StatementPeriod {
	start, end := billing.PreviousMonth(time.Now(), billingLoc)
	return StatementPeriod{Start: start, End: end}
}

// ─── Working out the bill ────────────────────────────────────────────────

// Preview computes a statement without storing it.
//
// Deliberately a different thing from Issue. There is no draft row: a stored
// draft is a number somebody will act on, and an operator who can see one will
// treat it as the invoice. So previewing is a live computation, and issuing is
// the act that freezes it.
//
// The returned Statement has no ID and no IssuedAt.
func (a *Admin) Preview(ctx context.Context, operatorID uuid.UUID,
	p StatementPeriod) (Statement, error) {
	return a.compute(ctx, a.p.db, operatorID, p)
}

// compute does the arithmetic, against a pool or a transaction.
func (a *Admin) compute(ctx context.Context, q Querier, operatorID uuid.UUID,
	p StatementPeriod) (Statement, error) {

	out := Statement{
		OperatorID:  operatorID,
		PeriodStart: p.Start,
		PeriodEnd:   p.End,
		Currency:    "YER",
	}

	const name = `SELECT legal_name FROM operators WHERE id = $1`
	if err := q.QueryRow(ctx, name, operatorID).Scan(&out.OperatorName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Statement{}, fmt.Errorf("%w: %s", ErrNoOperator, operatorID)
		}
		return Statement{}, err
	}

	// ─── The usage, by day and router ────────────────────────────────────
	//
	// From usage_events, not usage_hourly_by_router. The aggregate's refresh
	// policy has end_offset => 1 hour, so its most recent hour is never
	// materialised and a statement built on it is short by the last hour of the
	// month — every month, with nothing to show that it happened.
	//
	// Days are bucketed in Asia/Aden. The zone comes in as a parameter from the
	// billing package rather than being written into this text, so there is
	// still one definition of it.
	//
	// operator_id comes off the usage row itself, which is why a router later
	// moved to a different operator does not rewrite an old month.
	const usage = `
		SELECT (u.time AT TIME ZONE $4)::date AS day,
		       u.router_id,
		       COALESCE(r.name, '(removed router ' || left(u.router_id::text, 8) || ')'),
		       sum(u.delta_in_bytes)::bigint,
		       sum(u.delta_out_bytes)::bigint
		FROM usage_events u
		LEFT JOIN routers r ON r.id = u.router_id
		WHERE u.operator_id = $1 AND u.time >= $2 AND u.time < $3
		GROUP BY 1, 2, 3
		ORDER BY 1, 3`

	rows, err := q.Query(ctx, usage, operatorID, p.Start, p.End, billing.Zone)
	if err != nil {
		return Statement{}, fmt.Errorf("read usage: %w", err)
	}
	defer rows.Close()

	type dayRouter struct {
		day        time.Time
		routerID   uuid.UUID
		routerName string
		in, out    int64
	}
	var raw []dayRouter
	for rows.Next() {
		var d dayRouter
		if err := rows.Scan(&d.day, &d.routerID, &d.routerName, &d.in, &d.out); err != nil {
			return Statement{}, err
		}
		raw = append(raw, d)
	}
	if err := rows.Err(); err != nil {
		return Statement{}, err
	}

	// ─── Price each day at the rate in force that day ────────────────────
	//
	// This is what the effective-dated rate table is for. A rate that changed on
	// the 15th means the month has two prices, and billing it at one of them is
	// wrong by however much the price moved.
	rates, err := a.ratesFor(ctx, q, operatorID, p)
	if err != nil {
		return Statement{}, err
	}

	for _, d := range raw {
		day := dateFromDB(d.day)
		key := dateArg(day)

		rate, ok := rates[key]
		if !ok {
			// Refused rather than billed at zero. An operator with a gap in
			// their rates cannot be invoiced, and a zero line would make the
			// month look settled for nothing.
			return Statement{}, invalid(
				"there is %d bytes of usage on %s but no agreed rate for that "+
					"day, so this month cannot be invoiced; set a rate that "+
					"covers it first",
				d.in+d.out, key)
		}

		line := StatementLine{
			Day:        day,
			RouterID:   d.routerID,
			RouterName: d.routerName,
			InBytes:    d.in,
			OutBytes:   d.out,
			MinorPerGB: rate,
		}
		line.AmountMinor = billing.Amount(line.Bytes(), rate)

		out.Lines = append(out.Lines, line)
		out.TotalBytes += line.Bytes()

		// The total is the sum of the lines, exactly. An operator adding up the
		// breakdown by hand has to reach the number on the invoice; a total
		// computed separately would be a few minor units different and look
		// like an error in ours.
		out.AmountMinor += line.AmountMinor
	}

	// ─── Traffic nobody could be charged for ─────────────────────────────
	const orphan = `
		SELECT COALESCE(sum(input_bytes + output_bytes), 0)::bigint
		FROM unattributed_usage
		WHERE operator_id = $1 AND last_seen_at >= $2 AND last_seen_at < $3`

	if err := q.QueryRow(ctx, orphan, operatorID, p.Start, p.End).
		Scan(&out.UnattributedBytes); err != nil {
		return Statement{}, fmt.Errorf("read unattributed usage: %w", err)
	}

	return out, nil
}

// ratesFor builds day -> rate for every day in the period.
//
// Every day, not every rate: the caller needs "what did the 14th cost" and
// walking a list of rates per line is how an off-by-one becomes a month of
// wrong prices. A month is 31 entries.
//
// The rate in force on a day is the newest one starting on or before it, which
// may well have started before this month.
func (a *Admin) ratesFor(ctx context.Context, q Querier, operatorID uuid.UUID,
	p StatementPeriod) (map[string]int64, error) {

	const rates = `
		SELECT effective_from, minor_per_gb
		FROM operator_rates
		WHERE operator_id = $1 AND effective_from < $2::date
		ORDER BY effective_from`

	rows, err := q.Query(ctx, rates, operatorID, dateArg(p.End))
	if err != nil {
		return nil, fmt.Errorf("read rates: %w", err)
	}
	defer rows.Close()

	type change struct {
		from time.Time
		rate int64
	}
	var changes []change
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.from, &c.rate); err != nil {
			return nil, err
		}
		c.from = dateFromDB(c.from)
		changes = append(changes, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := map[string]int64{}
	for day := p.Start; day.Before(p.End); day = day.AddDate(0, 0, 1) {
		var current int64
		for _, c := range changes {
			// Same-day starts count: a rate effective on the 15th applies on
			// the 15th, not from the 16th.
			if !c.from.After(day) {
				current = c.rate
			}
		}
		if current > 0 {
			out[dateArg(day)] = current
		}
	}
	return out, nil
}

// ─── Issuing ─────────────────────────────────────────────────────────────

// Issue computes a statement and writes it down for good.
//
// Done by a person, not a timer. Money leaving the company should not be
// automatic, and a statement generated at midnight on the 1st is short: late
// Stop packets and the stale-session reaper are still adding usage to the month
// that just ended. The second or third is the right time.
func (a *Admin) Issue(ctx context.Context, actor audit.Actor, operatorID uuid.UUID,
	p StatementPeriod, note string) (Statement, error) {

	if !actor.Valid() {
		return Statement{}, ErrBadActor
	}

	// A month that has not finished cannot be invoiced. The number would be
	// partial and frozen, which is the worst of both.
	if !p.End.Before(time.Now().In(billingLoc)) {
		return Statement{}, invalid(
			"the month starting %s has not finished yet, so it cannot be invoiced",
			p.Start.Format("2006-01-02"))
	}

	var out Statement
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		// Lock the operator for the duration, so two people issuing the same
		// month at once cannot both pass the duplicate check.
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT true FROM operators WHERE id = $1 FOR UPDATE`, operatorID).
			Scan(&exists); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoOperator, operatorID)
			}
			return err
		}

		var already bool
		if err := tx.QueryRow(ctx, `
			SELECT true FROM operator_statements
			WHERE operator_id = $1 AND period_start = $2::date`,
			operatorID, dateArg(p.Start)).Scan(&already); err == nil {
			return fmt.Errorf("%w: %s", ErrAlreadyIssued, p.Start.Format("2006-01"))
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		computed, err := a.compute(ctx, tx, operatorID, p)
		if err != nil {
			return err
		}
		out = computed
		out.ID = uuid.New()
		out.Status = "issued"
		out.IssuedBy = actor.ID
		out.Note = note

		const head = `
			INSERT INTO operator_statements
			    (id, operator_id, period_start, period_end, total_bytes,
			     amount_minor, currency, unattributed_bytes, status,
			     issued_by, note)
			VALUES ($1, $2, $3::date, $4::date, $5, $6, $7, $8, 'issued', $9,
			        NULLIF($10, ''))
			RETURNING issued_at`

		if err := tx.QueryRow(ctx, head, out.ID, operatorID,
			dateArg(p.Start), dateArg(p.End),
			out.TotalBytes, out.AmountMinor, out.Currency, out.UnattributedBytes,
			actor.ID, note).Scan(&out.IssuedAt); err != nil {
			return fmt.Errorf("insert statement: %w", err)
		}

		// CopyFrom rather than a loop: a busy month is a few hundred lines and
		// one round trip each is a slow transaction holding a lock on the
		// operator row.
		if len(out.Lines) > 0 {
			rows := make([][]any, 0, len(out.Lines))
			for _, l := range out.Lines {
				// UTC midnight of the civil date: CopyFrom encodes in binary,
				// where a time.Time carrying a +03:00 offset would be stored as
				// the previous day.
				day := time.Date(l.Day.Year(), l.Day.Month(), l.Day.Day(),
					0, 0, 0, 0, time.UTC)
				rows = append(rows, []any{
					uuid.New(), out.ID, day, l.RouterID, l.RouterName,
					l.InBytes, l.OutBytes, l.MinorPerGB, l.AmountMinor,
				})
			}
			if _, err := tx.CopyFrom(ctx,
				pgx.Identifier{"operator_statement_lines"},
				[]string{"id", "statement_id", "day", "router_id", "router_name",
					"in_bytes", "out_bytes", "minor_per_gb", "amount_minor"},
				pgx.CopyFromRows(rows)); err != nil {
				return fmt.Errorf("insert statement lines: %w", err)
			}
		}

		e := actor.Entry(audit.OperatorStatementIssued)
		e.TargetType = "operator"
		e.TargetID = &operatorID
		e.After = map[string]any{
			"statementId":  out.ID.String(),
			"period":       p.Start.Format("2006-01"),
			"totalBytes":   out.TotalBytes,
			"amountMinor":  out.AmountMinor,
			"currency":     out.Currency,
			"lines":        len(out.Lines),
			"unattributed": out.UnattributedBytes,
		}
		return audit.Log(ctx, tx, e)
	})
	return out, err
}

// SetStatementStatus records that a statement was paid or is disputed.
//
// The amount is never touched. A disagreement is recorded next to the invoice,
// not by editing it — an invoice that changes when somebody complains is not a
// record of anything.
func (a *Admin) SetStatementStatus(ctx context.Context, actor audit.Actor,
	id uuid.UUID, status string) (Statement, error) {

	if !actor.Valid() {
		return Statement{}, ErrBadActor
	}
	if status != "paid" && status != "disputed" && status != "issued" {
		return Statement{}, invalid(
			"%q is not a statement status; use issued, disputed or paid", status)
	}

	var out Statement
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		var before string
		var operatorID uuid.UUID
		if err := tx.QueryRow(ctx, `
			SELECT status, operator_id FROM operator_statements
			WHERE id = $1 FOR UPDATE`, id).Scan(&before, &operatorID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoStatement, id)
			}
			return err
		}
		if before == status {
			return ErrNothingToSet
		}

		// paid_at is set and cleared with the status, because the table's own
		// CHECK requires the two to agree — a row saying 'paid' with no date
		// leaves nobody able to tell whether the money left.
		const q = `
			UPDATE operator_statements
			SET status  = $2,
			    paid_at = CASE WHEN $2 = 'paid' THEN now() ELSE NULL END
			WHERE id = $1`

		if _, err := tx.Exec(ctx, q, id, status); err != nil {
			return fmt.Errorf("update statement: %w", err)
		}

		e := actor.Entry(audit.OperatorStatementStatusChanged)
		e.TargetType = "operator"
		e.TargetID = &operatorID
		e.Before = map[string]any{"statementId": id.String(), "status": before}
		e.After = map[string]any{"statementId": id.String(), "status": status}
		if err := audit.Log(ctx, tx, e); err != nil {
			return err
		}

		got, err := a.statement(ctx, tx, id, false)
		if err != nil {
			return err
		}
		out = got
		return nil
	})
	return out, err
}

// ─── What the operator claims ────────────────────────────────────────────

// RecordOperatorClaim writes down what the operator invoiced us for.
//
// Our numbers are not touched. This sits beside them so that the difference can
// be looked at every month instead of compared in a spreadsheet once — the month
// somebody is busy is the month it does not get done.
//
// Re-recording is allowed and overwrites. An invoice arrives, gets corrected, and
// arrives again; refusing the second one would mean the system holds a number the
// operator has already withdrawn. Every version is in the audit log.
func (a *Admin) RecordOperatorClaim(ctx context.Context, actor audit.Actor,
	id uuid.UUID, claimedBytes, claimedAmountMinor int64, note string) (Statement, error) {

	if !actor.Valid() {
		return Statement{}, ErrBadActor
	}
	if claimedBytes < 0 || claimedAmountMinor < 0 {
		return Statement{}, invalid("a claim cannot be negative")
	}

	var out Statement
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		var operatorID uuid.UUID
		var beforeBytes, beforeAmount *int64
		if err := tx.QueryRow(ctx, `
			SELECT operator_id, claimed_bytes, claimed_amount_minor
			FROM operator_statements WHERE id = $1 FOR UPDATE`, id).
			Scan(&operatorID, &beforeBytes, &beforeAmount); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoStatement, id)
			}
			return err
		}

		const q = `
			UPDATE operator_statements
			SET claimed_bytes        = $2,
			    claimed_amount_minor = $3,
			    claim_recorded_at    = now(),
			    claim_note           = NULLIF($4, '')
			WHERE id = $1`

		if _, err := tx.Exec(ctx, q, id, claimedBytes, claimedAmountMinor, note); err != nil {
			return fmt.Errorf("record claim: %w", err)
		}

		e := actor.Entry(audit.OperatorClaimRecorded)
		e.TargetType = "operator"
		e.TargetID = &operatorID
		if beforeBytes != nil {
			e.Before = map[string]any{
				"statementId":        id.String(),
				"claimedBytes":       *beforeBytes,
				"claimedAmountMinor": beforeAmount,
			}
		}
		e.After = map[string]any{
			"statementId":        id.String(),
			"claimedBytes":       claimedBytes,
			"claimedAmountMinor": claimedAmountMinor,
		}
		if err := audit.Log(ctx, tx, e); err != nil {
			return err
		}

		got, err := a.statement(ctx, tx, id, false)
		if err != nil {
			return err
		}
		out = got
		return nil
	})
	return out, err
}

// WorstClaimDrift is the largest disagreement between our numbers and an
// operator's, as a percentage, across statements that have been invoiced.
//
// A percentage rather than bytes, because a gigabyte apart matters on a small
// operator and is noise on a large one — an alert on absolute bytes fires
// constantly on the busiest operator and never on the one quietly overcharging.
//
// Absolute value, so an operator claiming far less than we recorded is as visible
// as one claiming far more. Under-claiming is rarer and more interesting: it
// usually means we are counting something twice.
//
// since bounds it to recent months, so one bad month two years ago does not hold
// an alert on for ever.
func (a *Admin) WorstClaimDrift(ctx context.Context, since time.Time) (pct float64, statements int, err error) {
	const q = `
		SELECT COALESCE(max(
		           abs(claimed_bytes - total_bytes)::numeric
		           / GREATEST(total_bytes, 1)::numeric * 100
		       ), 0)::float8,
		       count(*)::int
		FROM operator_statements
		WHERE claimed_bytes IS NOT NULL AND period_start >= $1::date`

	err = a.p.db.QueryRow(ctx, q, dateArg(since)).Scan(&pct, &statements)
	return pct, statements, err
}

// StatementsAwaitingClaim is issued months the operator has not invoiced for.
//
// Worth knowing in both directions: an operator who has not invoiced is money we
// have not paid, and an operator who never invoices is usually one who has
// stopped paying attention to their own numbers.
func (a *Admin) StatementsAwaitingClaim(ctx context.Context, before time.Time) (int, error) {
	const q = `
		SELECT count(*)::int FROM operator_statements
		WHERE claimed_bytes IS NULL AND period_start < $1::date`

	var n int
	err := a.p.db.QueryRow(ctx, q, dateArg(before)).Scan(&n)
	return n, err
}

// ─── Reading ─────────────────────────────────────────────────────────────

// StatementByID reads one statement with its full breakdown.
func (a *Admin) StatementByID(ctx context.Context, id uuid.UUID) (Statement, error) {
	return a.statement(ctx, a.p.db, id, true)
}

func (a *Admin) statement(ctx context.Context, q Querier, id uuid.UUID,
	withLines bool) (Statement, error) {

	const head = `
		SELECT s.id, s.operator_id, o.legal_name, s.period_start, s.period_end,
		       s.total_bytes, s.amount_minor, s.currency, s.unattributed_bytes,
		       s.status, s.issued_by, s.issued_at, s.paid_at, COALESCE(s.note, ''),
		       s.claimed_bytes, s.claimed_amount_minor, s.claim_recorded_at,
		       COALESCE(s.claim_note, '')
		FROM operator_statements s
		JOIN operators o ON o.id = s.operator_id
		WHERE s.id = $1`

	var out Statement
	err := q.QueryRow(ctx, head, id).Scan(&out.ID, &out.OperatorID,
		&out.OperatorName, &out.PeriodStart, &out.PeriodEnd, &out.TotalBytes,
		&out.AmountMinor, &out.Currency, &out.UnattributedBytes, &out.Status,
		&out.IssuedBy, &out.IssuedAt, &out.PaidAt, &out.Note,
		&out.ClaimedBytes, &out.ClaimedAmountMinor, &out.ClaimRecordedAt,
		&out.ClaimNote)

	if errors.Is(err, pgx.ErrNoRows) {
		return Statement{}, fmt.Errorf("%w: %s", ErrNoStatement, id)
	}
	if err != nil {
		return Statement{}, err
	}
	out.PeriodStart = dateFromDB(out.PeriodStart)
	out.PeriodEnd = dateFromDB(out.PeriodEnd)

	if !withLines {
		return out, nil
	}

	const lines = `
		SELECT day, router_id, router_name, in_bytes, out_bytes,
		       minor_per_gb, amount_minor
		FROM operator_statement_lines
		WHERE statement_id = $1
		ORDER BY day, router_name`

	rows, err := q.Query(ctx, lines, id)
	if err != nil {
		return Statement{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var l StatementLine
		if err := rows.Scan(&l.Day, &l.RouterID, &l.RouterName, &l.InBytes,
			&l.OutBytes, &l.MinorPerGB, &l.AmountMinor); err != nil {
			return Statement{}, err
		}
		l.Day = dateFromDB(l.Day)
		out.Lines = append(out.Lines, l)
	}
	return out, rows.Err()
}

// ListStatements returns statements newest first, optionally for one operator.
//
// Without lines: twelve months of four hundred lines each is not a list.
func (a *Admin) ListStatements(ctx context.Context, operatorID *uuid.UUID) ([]Statement, error) {
	const q = `
		SELECT s.id, s.operator_id, o.legal_name, s.period_start, s.period_end,
		       s.total_bytes, s.amount_minor, s.currency, s.unattributed_bytes,
		       s.status, s.issued_by, s.issued_at, s.paid_at, COALESCE(s.note, ''),
		       s.claimed_bytes, s.claimed_amount_minor, s.claim_recorded_at,
		       COALESCE(s.claim_note, '')
		FROM operator_statements s
		JOIN operators o ON o.id = s.operator_id
		WHERE $1::uuid IS NULL OR s.operator_id = $1
		ORDER BY s.period_start DESC, o.legal_name`

	rows, err := a.p.db.Query(ctx, q, operatorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Statement{}
	for rows.Next() {
		var s Statement
		if err := rows.Scan(&s.ID, &s.OperatorID, &s.OperatorName,
			&s.PeriodStart, &s.PeriodEnd, &s.TotalBytes, &s.AmountMinor,
			&s.Currency, &s.UnattributedBytes, &s.Status, &s.IssuedBy,
			&s.IssuedAt, &s.PaidAt, &s.Note,
			&s.ClaimedBytes, &s.ClaimedAmountMinor, &s.ClaimRecordedAt,
			&s.ClaimNote); err != nil {
			return nil, err
		}
		s.PeriodStart = dateFromDB(s.PeriodStart)
		s.PeriodEnd = dateFromDB(s.PeriodEnd)
		out = append(out, s)
	}
	return out, rows.Err()
}
