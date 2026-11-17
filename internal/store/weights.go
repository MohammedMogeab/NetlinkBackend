package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
)

// How much of a card's balance one byte spends, and where that is decided.
//
// ─── The idea in one line ────────────────────────────────────────────────
//
// A card holds a balance measured at the STANDARD rate. A gigabyte served
// somewhere twice as expensive spends twice as much of it.
//
// ─── Why a stored weight and not a lookup ────────────────────────────────
//
// The two places this is read are the hottest in the system: every accounting
// packet deducts a balance, and every login computes an allowance. Answering
// "what does this operator cost relative to standard" from operator_rates on
// each of those is a join per packet, to answer a question whose answer
// changes a few times a year.
//
// So it is a column, recomputed in the same transaction as the rate that
// determines it. The two cannot disagree, because nothing can change one
// without the other.
//
// ─── Why off by default ──────────────────────────────────────────────────
//
// A NULL standard rate means every weight is 10000 — one byte spends one
// byte, exactly as before any of this existed. A release that silently made
// everyone's data drain faster would be the worst possible way to introduce
// this, so turning it on is a deliberate act by an admin and is audited.

// WeightUnit is 1.0. Basis points, so the arithmetic stays in integers: a
// float multiplier applied to a byte count is a rounding argument waiting to
// happen on the one path that spends a customer's money.
const WeightUnit = 10000

// maxWeight mirrors the CHECK in migration 0031. A hundred times standard is
// not a price, it is a typo, and the honest outcome is a refusal rather than
// cards that empty in seconds.
const maxWeight = 1000000

// BillingPolicy is the single row that decides what a gigabyte of balance is
// worth.
type BillingPolicy struct {
	// StandardMinorPerGB is nil when weighting is off.
	StandardMinorPerGB *int64
	Currency           string
	UpdatedAt          time.Time
}

// Enabled reports whether balances are weighted by what coverage costs.
func (p BillingPolicy) Enabled() bool { return p.StandardMinorPerGB != nil }

// Policy reads the one row.
func (a *Admin) Policy(ctx context.Context) (BillingPolicy, error) {
	return readPolicy(ctx, a.p.db)
}

func readPolicy(ctx context.Context, q Querier) (BillingPolicy, error) {
	const sel = `
		SELECT standard_minor_per_gb, currency, updated_at
		  FROM billing_policy WHERE id`

	var p BillingPolicy
	err := q.QueryRow(ctx, sel).Scan(&p.StandardMinorPerGB, &p.Currency, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// The migration inserts it, so this means somebody deleted the row.
		// Treated as "off" rather than as an error: the safe reading of a
		// missing policy is the behaviour that existed before there was one.
		return BillingPolicy{Currency: "YER"}, nil
	}
	if err != nil {
		return BillingPolicy{}, fmt.Errorf("read billing policy: %w", err)
	}
	return p, nil
}

// weightFor is the relative cost of one operator, in basis points.
//
// Clamped rather than allowed to be zero. A rate below a hundredth of
// standard would round to nothing, and a weight of zero is a card that never
// empties — free internet, served silently, for as long as nobody notices.
func weightFor(rateMinorPerGB int64, policy BillingPolicy) int {
	if !policy.Enabled() || rateMinorPerGB <= 0 {
		return WeightUnit
	}

	w := rateMinorPerGB * WeightUnit / *policy.StandardMinorPerGB
	if w < 1 {
		return 1
	}
	if w > maxWeight {
		return maxWeight
	}
	return int(w)
}

// execer is a Querier that may also write.
//
// Querier deliberately cannot: most readers in this package must not be able
// to, and widening it would hand every one of them an Exec. recomputeWeight
// always runs inside the transaction that wrote the rate, which satisfies
// this.
type execer interface {
	Querier
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// recomputeWeight updates one operator's weight from the rate in force today.
//
// Called inside the transaction that writes a rate, so a rate and the weight
// derived from it are committed together or not at all.
func recomputeWeight(ctx context.Context, q execer, operatorID uuid.UUID) error {
	policy, err := readPolicy(ctx, q)
	if err != nil {
		return err
	}

	// The rate in force TODAY, not the newest row: a rate agreed now but
	// effective next month must not change what a byte costs this afternoon.
	const rate = `
		SELECT minor_per_gb FROM operator_rates
		 WHERE operator_id = $1 AND effective_from <= $2::date
		 ORDER BY effective_from DESC LIMIT 1`

	var minorPerGB int64
	switch err := q.QueryRow(ctx, rate, operatorID, dateArg(Today())).
		Scan(&minorPerGB); {
	case errors.Is(err, pgx.ErrNoRows):
		// No rate covers today. Weight 1.0, because the alternative is
		// guessing — and an operator we have not agreed a price with must not
		// have their traffic cost a customer more than anybody else's.
		minorPerGB = 0
	case err != nil:
		return fmt.Errorf("read rate for weight: %w", err)
	}

	const set = `UPDATE operators SET cost_weight_bps = $2 WHERE id = $1`
	if _, err := q.Exec(ctx, set, operatorID, weightFor(minorPerGB, policy)); err != nil {
		return fmt.Errorf("set operator weight: %w", err)
	}
	return nil
}

// SetPolicy changes what a gigabyte of balance is worth.
//
// ─── Why this recomputes every operator ──────────────────────────────────
//
// Because the weight is relative. Changing the standard changes what every
// operator's byte costs, and leaving the old weights in place would mean the
// number on the screen and the number being charged were measured against
// different standards — with nothing anywhere saying which.
//
// standard may be nil, which turns weighting off and returns every operator
// to 1.0. That is the undo, and it has to work: this is the one setting that
// changes what every customer in the country receives for their money.
func (a *Admin) SetPolicy(ctx context.Context, actor audit.Actor,
	standard *int64) (BillingPolicy, error) {

	if !actor.Valid() {
		return BillingPolicy{}, ErrBadActor
	}
	if standard != nil && *standard <= 0 {
		return BillingPolicy{}, invalid(
			"a standard rate of %d is not a price; it must be more than zero "+
				"or absent to turn weighting off", *standard)
	}

	var out BillingPolicy
	err := a.inTx(ctx, func(tx pgx.Tx) error {
		before, err := readPolicy(ctx, tx)
		if err != nil {
			return err
		}

		const upd = `
			UPDATE billing_policy
			   SET standard_minor_per_gb = $1,
			       updated_by            = $2,
			       updated_at            = now()
			 WHERE id
			RETURNING standard_minor_per_gb, currency, updated_at`

		if err := tx.QueryRow(ctx, upd, standard, actor.ID).
			Scan(&out.StandardMinorPerGB, &out.Currency, &out.UpdatedAt); err != nil {
			return fmt.Errorf("set billing policy: %w", err)
		}

		// Every operator, not only the ones with a rate: an operator whose
		// weight was set while the policy was on must be returned to 1.0 when
		// it is turned off, and a loop over "operators with rates" would miss
		// exactly the ones whose rate was removed.
		const ids = `SELECT id FROM operators`
		rows, err := tx.Query(ctx, ids)
		if err != nil {
			return fmt.Errorf("list operators: %w", err)
		}
		var all []uuid.UUID
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			all = append(all, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, id := range all {
			if err := recomputeWeight(ctx, tx, id); err != nil {
				return err
			}
		}

		e := actor.Entry(audit.BillingPolicySet)
		e.TargetType = "billing_policy"
		e.Before = map[string]any{"standardMinorPerGb": before.StandardMinorPerGB}
		e.After = map[string]any{
			"standardMinorPerGb":  out.StandardMinorPerGB,
			"operatorsReweighted": len(all),
		}
		return audit.Log(ctx, tx, e)
	})
	return out, err
}

// OperatorWeight is one operator's weight, for the screens that show it.
type OperatorWeight struct {
	OperatorID uuid.UUID
	Name       string
	WeightBps  int

	// RateMinorPerGB is nil when no rate covers today.
	RateMinorPerGB *int64
}

// Weights lists every operator's weight, heaviest first.
//
// Heaviest first because the question this answers is "where is a customer's
// balance disappearing fastest", and that is the top of the list.
func (a *Admin) Weights(ctx context.Context) ([]OperatorWeight, error) {
	const q = `
		SELECT o.id, o.legal_name, o.cost_weight_bps,
		       (SELECT r.minor_per_gb FROM operator_rates r
		         WHERE r.operator_id = o.id AND r.effective_from <= $1::date
		         ORDER BY r.effective_from DESC LIMIT 1)
		  FROM operators o
		 ORDER BY o.cost_weight_bps DESC, o.legal_name`

	rows, err := a.p.db.Query(ctx, q, dateArg(Today()))
	if err != nil {
		return nil, fmt.Errorf("read operator weights: %w", err)
	}
	defer rows.Close()

	out := []OperatorWeight{}
	for rows.Next() {
		var w OperatorWeight
		if err := rows.Scan(&w.OperatorID, &w.Name, &w.WeightBps,
			&w.RateMinorPerGB); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// weighDelta converts bytes served at one operator into balance spent.
//
// ─── Why it rounds up ────────────────────────────────────────────────────
//
// A packet of a few hundred bytes at a weight of 1.5 rounds down to the same
// few hundred. Fifteen packets a minute, per session, across a fleet, all in
// the customer's favour, is a real amount of bandwidth nobody pays for.
//
// Rounding up costs at most one byte per packet, in our favour, which is the
// error worth having on a number this small and this frequent.
//
// ─── Why a missing operator weighs 1.0 ───────────────────────────────────
//
// An operator row that cannot be read is a database problem, not a pricing
// decision. Charging a customer double because a SELECT failed would be the
// wrong way to find out, so the fallback is the unweighted behaviour and the
// error is returned to the caller to deal with.
func weighDelta(ctx context.Context, q Querier, operatorID uuid.UUID,
	bytes int64) (int64, error) {

	if bytes <= 0 || operatorID == uuid.Nil {
		return bytes, nil
	}

	const sel = `SELECT cost_weight_bps FROM operators WHERE id = $1`

	var weight int
	switch err := q.QueryRow(ctx, sel, operatorID).Scan(&weight); {
	case errors.Is(err, pgx.ErrNoRows):
		return bytes, nil
	case err != nil:
		return 0, fmt.Errorf("read operator weight: %w", err)
	}

	if weight == WeightUnit || weight <= 0 {
		return bytes, nil
	}

	// Integer arithmetic, rounded up. bytes is at most a session's worth and
	// weight at most 1,000,000, so the product stays far inside int64.
	return (bytes*int64(weight) + WeightUnit - 1) / WeightUnit, nil
}

// WeightOf is weighDelta's lookup on its own, for the login path.
//
// Returns 10000 when there is no operator or no row, which is 1.0 — the same
// fallback and for the same reason.
func (p *Postgres) WeightOf(ctx context.Context, operatorID uuid.UUID) (int, error) {
	if operatorID == uuid.Nil {
		return WeightUnit, nil
	}

	const sel = `SELECT cost_weight_bps FROM operators WHERE id = $1`

	var weight int
	switch err := p.db.QueryRow(ctx, sel, operatorID).Scan(&weight); {
	case errors.Is(err, pgx.ErrNoRows):
		return WeightUnit, nil
	case err != nil:
		return 0, fmt.Errorf("read operator weight: %w", err)
	}
	if weight <= 0 {
		return WeightUnit, nil
	}
	return weight, nil
}
