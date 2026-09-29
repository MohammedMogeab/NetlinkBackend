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

// billingLoc is the timezone every billing date is in.
//
// Resolved once at package init. It panics if the timezone is unavailable, and
// that is the right moment to fail: the alternative is a binary that starts
// happily and computes every date three hours out at month end.
//
// Deliberately Go's and not SQL's. PostgreSQL knows 'Asia/Aden' too, and using
// both would put the rule in two places that can disagree about a month
// boundary — which is the one thing a boundary must not do. Every date reaching
// a query below is computed here and passed as a parameter.
var billingLoc = billing.MustLocation()

// Rate is what we pay one operator per GB, from one date onwards.
//
// Append-only. A past invoice has to keep the rate it was billed at, so nothing
// here is ever edited once the date it applies to has passed.
type Rate struct {
	ID         uuid.UUID
	OperatorID uuid.UUID

	// MinorPerGB is minor units per 10^9 bytes. 15000 is 150.00 YER per GB.
	MinorPerGB int64
	Currency   string

	// EffectiveFrom is a civil date in Asia/Aden. Only the date part means
	// anything; the time of day is not part of the agreement.
	EffectiveFrom time.Time

	Note      string
	CreatedAt time.Time
}

// Today is the current civil date in the billing timezone.
func Today() time.Time {
	return dateIn(time.Now())
}

// ─── Dates across the SQL boundary ───────────────────────────────────────
//
// A `date` column holds a civil date — no time, no zone. Go's time.Time always
// has both, so every crossing needs a deliberate conversion, and the two
// directions fail differently:
//
//	writing   pgx encodes a time.Time to a date using its components, so a
//	          time.Time in Aden and the "same" instant in UTC are different days
//	          for three hours out of every twenty-four
//
//	reading   PostgreSQL hands back midnight UTC. Calling .In(billingLoc) on it
//	          gives 03:00 on that day, which then compares as later than the
//	          start of the day — silently moving a rate change forwards
//
// The second one was a real bug: every rate was treated as starting on the day
// after its effective date, so the first day of any month with usage had "no
// agreed rate" and refused to invoice.
//
// So: dateArg on the way in, civilOf on the way out, and nothing else.

// dateArg formats a civil date for a `date` parameter.
//
// Text rather than a time.Time, so no timezone arithmetic happens at the
// boundary at all — what Go calls the 14th is what PostgreSQL stores.
// Every query below pairs it with an explicit ::date cast.
func dateArg(t time.Time) string { return t.Format("2006-01-02") }

// dateIn is the civil date of a real instant, in the billing zone.
//
// For anything that is a moment in time: now, or a timestamp a caller sent. At
// 01:00 on the 28th in Aden it is still the 27th in UTC, so the components have
// to be read in Aden or the answer is yesterday for three hours of every day.
func dateIn(t time.Time) time.Time {
	local := t.In(billingLoc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, billingLoc)
}

// dateFromDB re-anchors a `date` read back from PostgreSQL.
//
// The opposite direction, and deliberately NOT the same function. PostgreSQL
// hands a date back as midnight UTC, so its components are already the civil
// date and must be read in UTC — passing such a value through dateIn would
// convert 00:00 UTC to 03:00 Aden on the same day, which then compares as later
// than the start of that day.
//
// Two names because using one for both is the bug: it shifts a rate change
// forward by a day, or a real timestamp backward by one, depending which way
// round you get it.
func dateFromDB(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, billingLoc)
}

// SetOperatorRate records what we have agreed to pay an operator per GB.
//
// This decides every invoice we ever pay them, so it is admin-only at the HTTP
// layer and always audited — the same reasoning that made revenue share
// admin-only rather than staff.
//
// ─── Changing a rate that is already in the past ─────────────────────────
//
// Refused. A rate that has already applied to real traffic may have been billed
// at, and rewriting it changes what we owed for days that are settled. Adding a
// new rate from a later date is always allowed, which is how a renegotiation is
// recorded.
//
// Replacing today's or a future rate is allowed, because nothing has been billed
// with it yet — that is how a typo gets corrected without waiting a day.
func (a *Admin) SetOperatorRate(ctx context.Context, actor audit.Actor,
	operatorID uuid.UUID, minorPerGB int64, effectiveFrom time.Time,
	note string) (Rate, error) {

	if !actor.Valid() {
		return Rate{}, ErrBadActor
	}
	if minorPerGB <= 0 {
		return Rate{}, invalid(
			"a rate of %d is not a price; what we pay per GB must be more than zero",
			minorPerGB)
	}

	// Normalised to a date in the billing timezone, so "the 1st" means the 1st
	// in Aden no matter what the caller sent.
	from := dateIn(effectiveFrom)

	var out Rate
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		// Lock the operator, so two admins setting a rate at the same time
		// cannot both read "no existing rate" and both insert.
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT true FROM operators WHERE id = $1 FOR UPDATE`, operatorID).
			Scan(&exists); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrNoOperator, operatorID)
			}
			return err
		}

		var before *int64
		const prior = `
			SELECT minor_per_gb FROM operator_rates
			WHERE operator_id = $1 AND effective_from = $2::date`

		var priorRate int64
		switch err := tx.QueryRow(ctx, prior, operatorID, dateArg(from)).Scan(&priorRate); {
		case err == nil:
			if from.Before(Today()) {
				return invalid(
					"a rate from %s is already in the past and may have been "+
						"billed at; add a new rate from a later date instead",
					from.Format("2006-01-02"))
			}
			before = &priorRate
		case errors.Is(err, pgx.ErrNoRows):
			// Nothing for that date yet.
		default:
			return err
		}

		const q = `
			INSERT INTO operator_rates
			    (id, operator_id, minor_per_gb, effective_from, note, created_by)
			VALUES ($1, $2, $3, $4::date, NULLIF($5, ''), $6)
			ON CONFLICT (operator_id, effective_from) DO UPDATE SET
			    minor_per_gb = EXCLUDED.minor_per_gb,
			    note         = EXCLUDED.note,
			    created_by   = EXCLUDED.created_by,
			    created_at   = now()
			RETURNING id, operator_id, minor_per_gb, currency, effective_from,
			          COALESCE(note, ''), created_at`

		if err := tx.QueryRow(ctx, q, uuid.New(), operatorID, minorPerGB,
			dateArg(from), note, actor.ID).
			Scan(&out.ID, &out.OperatorID, &out.MinorPerGB, &out.Currency,
				&out.EffectiveFrom, &out.Note, &out.CreatedAt); err != nil {
			return fmt.Errorf("set operator rate: %w", err)
		}
		out.EffectiveFrom = dateFromDB(out.EffectiveFrom)

		e := actor.Entry(audit.OperatorRateSet)
		e.TargetType = "operator"
		e.TargetID = &operatorID
		if before != nil {
			e.Before = map[string]any{
				"minorPerGb":    *before,
				"effectiveFrom": from.Format("2006-01-02"),
			}
		}
		e.After = map[string]any{
			"minorPerGb":    out.MinorPerGB,
			"currency":      out.Currency,
			"effectiveFrom": out.EffectiveFrom.Format("2006-01-02"),
		}
		return audit.Log(ctx, tx, e)
	})
	return out, err
}

// OperatorRates is the full history for one operator, newest first.
//
// The history is the answer to a dispute, so it is returned whole rather than
// just the current number.
func (a *Admin) OperatorRates(ctx context.Context, operatorID uuid.UUID) ([]Rate, error) {
	const q = `
		SELECT id, operator_id, minor_per_gb, currency, effective_from,
		       COALESCE(note, ''), created_at
		FROM operator_rates
		WHERE operator_id = $1
		ORDER BY effective_from DESC`

	rows, err := a.p.db.Query(ctx, q, operatorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Rate{}
	for rows.Next() {
		var r Rate
		if err := rows.Scan(&r.ID, &r.OperatorID, &r.MinorPerGB, &r.Currency,
			&r.EffectiveFrom, &r.Note, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.EffectiveFrom = dateFromDB(r.EffectiveFrom)
		out = append(out, r)
	}
	return out, rows.Err()
}

// RateOn is the rate in force for one operator on one date.
//
// ok=false means no rate had been agreed by then, which is not an error and must
// not be treated as zero: an operator with no rate cannot be invoiced, and a
// zero invoice would look like a settled month.
func (a *Admin) RateOn(ctx context.Context, operatorID uuid.UUID,
	on time.Time) (Rate, bool, error) {

	const q = `
		SELECT id, operator_id, minor_per_gb, currency, effective_from,
		       COALESCE(note, ''), created_at
		FROM operator_rates
		WHERE operator_id = $1 AND effective_from <= $2::date
		ORDER BY effective_from DESC
		LIMIT 1`

	var r Rate
	err := a.p.db.QueryRow(ctx, q, operatorID, dateArg(on.In(billingLoc))).
		Scan(&r.ID, &r.OperatorID, &r.MinorPerGB, &r.Currency,
			&r.EffectiveFrom, &r.Note, &r.CreatedAt)

	if errors.Is(err, pgx.ErrNoRows) {
		return Rate{}, false, nil
	}
	if err != nil {
		return Rate{}, false, err
	}
	r.EffectiveFrom = dateFromDB(r.EffectiveFrom)
	return r, true, nil
}
