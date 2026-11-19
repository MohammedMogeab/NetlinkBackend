package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/audit"
	"github.com/MohammedMogeab/NetlinkBackend/internal/billing"
)

// What we charge, and the floor nothing may be priced under.
//
// ─── Why a price can now be changed at all ───────────────────────────────
//
// It could not be. packages had create and retire and nothing between, so
// the "1 GB" package sat on sale at 1,500 YER for a gigabyte next to one
// selling the same gigabyte for 200 — and correcting it meant retiring it
// and making a new one, which loses the history every card on it points to.
//
// Two sold. Seventeen sold of the other. A price nobody can correct becomes
// a price nobody looks at.
//
// ─── Why changing one is safe ────────────────────────────────────────────
//
// Because nothing reads a package's price after the sale. orders stores
// unit_price_minor and total_minor at the moment of purchase, so a customer
// who paid 200 yesterday still paid 200 after the price moves to 300 today.
// The price on packages is the shop window, not the receipt.

// CustomPricing is what a build-your-own package sells for.
type CustomPricing struct {
	// MinorPerGB is nil when custom packages are not on sale, which is the
	// honest state until somebody decides a price.
	MinorPerGB *int64
	Currency   string

	// Validity is days to factor in basis points, ascending by days.
	Validity []ValidityFactor
}

// ValidityFactor is how much more a longer card costs.
type ValidityFactor struct {
	Days      int
	FactorBps int
}

// OnSale reports whether a custom package can be quoted at all.
func (c CustomPricing) OnSale() bool { return c.MinorPerGB != nil }

// Quote prices one custom package, or says why it cannot.
//
// ─── Why the server prices on bytes and not on the app's "GB" ────────────
//
// CustomPackageScreen computes gb = dataMb / 1024 — binary megabytes. Every
// amount in this system is reckoned against 10^9, because that is what the
// operator agreements say. The app's "1 GB" is therefore 1,073,741,824 bytes,
// which is 1.074 of the gigabytes we are charged for.
//
// Pricing on the label would hand out 7.4% more data than was paid for, every
// time, in the customer's favour — the same mismatch already sitting inside
// the "1 GB" package. So the price is computed from the real byte count.
func (c CustomPricing) Quote(bytes int64, days int) (int64, error) {
	if !c.OnSale() {
		return 0, invalid("custom packages are not on sale: no price per " +
			"gigabyte has been set")
	}
	if bytes <= 0 {
		return 0, invalid("a custom package needs an amount of data")
	}

	factor, err := c.FactorFor(days)
	if err != nil {
		return 0, err
	}

	// bytes/10^9 * rate * factor/10000, with the multiplications first so a
	// package under a gigabyte is not rounded to nothing before the rate is
	// applied.
	gross := billing.Amount(bytes, *c.MinorPerGB)
	return roundTo50(gross * int64(factor) / WeightUnit), nil
}

// FactorFor is how much more a card lasting this many days costs.
//
// ─── Why a duration between two priced ones is interpolated ──────────────
//
// It used to be refused, and that was right while the app offered four fixed
// durations: a silent fallback to the nearest factor would have sold a
// 14-day card at the 7-day price with nothing saying so.
//
// The app now offers a slider, so a customer can ask for 14 days, and the
// four factors are no longer a menu — they are anchors on a curve. Between
// two of them the factor is the straight line joining them, which is a rule
// that can be stated, checked and explained to the customer:
//
//	14 days -> 1.15 + (14-7)/(30-7) x (1.35-1.15) = 1.211
//
// That is not a fallback. Nothing is guessed and nothing rounds to a
// neighbour; the admin still sets every anchor, and everything between is
// derived from what was set.
//
// Outside the anchors it is still refused. Extrapolating past 90 days would
// invent a price from a curve that stops there, and a card lasting longer
// than anything priced is exactly the case worth refusing rather than
// guessing at.
func (c CustomPricing) FactorFor(days int) (int, error) {
	if len(c.Validity) == 0 {
		return 0, invalid("no validity has a price, so nothing can be quoted")
	}
	if days < 1 {
		return 0, invalid("a card has to last at least a day")
	}

	lo, hi := c.Validity[0], c.Validity[len(c.Validity)-1]
	if days < lo.Days {
		return 0, invalid(
			"%d days is shorter than the %d we price", days, lo.Days)
	}
	if days > hi.Days {
		return 0, invalid(
			"%d days is longer than the %d we price", days, hi.Days)
	}

	for i, v := range c.Validity {
		if v.Days == days {
			return v.FactorBps, nil
		}
		if v.Days > days {
			// Strictly between c.Validity[i-1] and v. The ascending order the
			// query guarantees is what makes i-1 the one below.
			a := c.Validity[i-1]

			span := v.Days - a.Days
			rise := v.FactorBps - a.FactorBps
			along := days - a.Days

			// Integer arithmetic throughout: basis points are the unit the
			// admin sets and the unit stored, so a float here would only add
			// a rounding step nobody asked for.
			return a.FactorBps + rise*along/span, nil
		}
	}

	// days <= hi.Days and no anchor was above it, so it equalled the last.
	return hi.FactorBps, nil
}

// roundTo50 rounds to the nearest fifty minor units.
//
// Half a riyal, matching what CustomPackageScreen already shows and matching
// how people actually buy: 2,012.50 is a price nobody quotes out loud.
func roundTo50(minor int64) int64 {
	const step = 50
	return (minor + step/2) / step * step
}

// CustomPricing reads what a custom package sells for.
func (a *Admin) CustomPricing(ctx context.Context) (CustomPricing, error) {
	out := CustomPricing{Currency: "YER"}

	const policy = `SELECT custom_minor_per_gb, currency FROM billing_policy WHERE id`
	switch err := a.p.db.QueryRow(ctx, policy).Scan(&out.MinorPerGB, &out.Currency); {
	case errors.Is(err, pgx.ErrNoRows):
		// Treated as not on sale, the same reading readPolicy takes.
	case err != nil:
		return CustomPricing{}, fmt.Errorf("read custom pricing: %w", err)
	}

	const factors = `
		SELECT days, factor_bps FROM custom_validity_pricing ORDER BY days`
	rows, err := a.p.db.Query(ctx, factors)
	if err != nil {
		return CustomPricing{}, fmt.Errorf("read validity factors: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var v ValidityFactor
		if err := rows.Scan(&v.Days, &v.FactorBps); err != nil {
			return CustomPricing{}, err
		}
		out.Validity = append(out.Validity, v)
	}
	return out, rows.Err()
}

// SetCustomPricing changes what a custom gigabyte sells for.
//
// minorPerGB may be nil, which takes custom packages off sale. That is the
// undo and it has to work: a price set by mistake must be removable without
// a database console.
func (a *Admin) SetCustomPricing(ctx context.Context, actor audit.Actor,
	minorPerGB *int64, validity []ValidityFactor) (CustomPricing, error) {

	if !actor.Valid() {
		return CustomPricing{}, ErrBadActor
	}
	if minorPerGB != nil && *minorPerGB <= 0 {
		return CustomPricing{}, invalid(
			"a price of %d is not a price; it must be more than zero or "+
				"absent to take custom packages off sale", *minorPerGB)
	}

	err := a.inTx(ctx, func(tx pgx.Tx) error {
		policy, err := readPolicy(ctx, tx)
		if err != nil {
			return err
		}

		// The floor, and the whole reason this is not a plain UPDATE.
		//
		// Selling a gigabyte for less than it costs to serve is the mistake
		// that ran for weeks on the "1 giga" package before anything could
		// see it. Here it is refused at the write, naming both numbers.
		if minorPerGB != nil && policy.Enabled() &&
			*minorPerGB <= *policy.StandardMinorPerGB {
			return invalid(
				"a custom gigabyte at %d would sell for no more than it "+
					"costs to serve, which is %d; every gigabyte sold that "+
					"way loses money",
				*minorPerGB, *policy.StandardMinorPerGB)
		}

		var before *int64
		const read = `SELECT custom_minor_per_gb FROM billing_policy WHERE id FOR UPDATE`
		if err := tx.QueryRow(ctx, read).Scan(&before); err != nil &&
			!errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		const upd = `
			UPDATE billing_policy
			   SET custom_minor_per_gb = $1, updated_by = $2, updated_at = now()
			 WHERE id`
		if _, err := tx.Exec(ctx, upd, minorPerGB, actor.ID); err != nil {
			return fmt.Errorf("set custom price: %w", err)
		}

		for _, v := range validity {
			if v.Days < 1 || v.Days > 365 {
				return invalid("%d is not a validity in days", v.Days)
			}
			if v.FactorBps < 1000 || v.FactorBps > 100000 {
				return invalid(
					"a factor of %d is outside what a price may be multiplied "+
						"by; 10000 is 1.0", v.FactorBps)
			}

			const up = `
				INSERT INTO custom_validity_pricing
				    (days, factor_bps, updated_by, updated_at)
				VALUES ($1, $2, $3, now())
				ON CONFLICT (days) DO UPDATE SET
				    factor_bps = EXCLUDED.factor_bps,
				    updated_by = EXCLUDED.updated_by,
				    updated_at = now()`
			if _, err := tx.Exec(ctx, up, v.Days, v.FactorBps, actor.ID); err != nil {
				return fmt.Errorf("set validity factor: %w", err)
			}
		}

		e := actor.Entry(audit.CustomPricingSet)
		e.TargetType = "billing_policy"
		e.Before = map[string]any{"customMinorPerGb": before}
		e.After = map[string]any{
			"customMinorPerGb": minorPerGB,
			"validityChanged":  len(validity),
		}
		return audit.Log(ctx, tx, e)
	})
	if err != nil {
		return CustomPricing{}, err
	}
	return a.CustomPricing(ctx)
}

// ─── Correcting a package price ──────────────────────────────────────────

// SetPackagePrice changes what a package sells for from now on.
//
// Past orders are untouched: they carry the price paid on the order row, so
// a customer who paid 200 yesterday still paid 200 after this runs.
func (a *Admin) SetPackagePrice(ctx context.Context, actor audit.Actor,
	packageID uuid.UUID, priceMinor int64, acknowledged bool) error {

	if !actor.Valid() {
		return ErrBadActor
	}
	if priceMinor <= 0 {
		return invalid("a price of %d is not a price", priceMinor)
	}

	return a.inTx(ctx, func(tx pgx.Tx) error {
		var before int64
		var dataLimit *int64
		const read = `
			SELECT price_minor, data_limit_bytes FROM packages
			 WHERE id = $1 FOR UPDATE`
		switch err := tx.QueryRow(ctx, read, packageID).
			Scan(&before, &dataLimit); {
		case errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("%w: %s", ErrNoPackage, packageID)
		case err != nil:
			return err
		}

		// The same floor the custom price has, for the same reason — and only
		// where there is a per-gigabyte price to compare. An unlimited package
		// has none, and dividing by its NULL limit would invent one.
		policy, err := readPolicy(ctx, tx)
		if err != nil {
			return err
		}
		if !acknowledged && policy.Enabled() && dataLimit != nil && *dataLimit > 0 {
			perGB := priceMinor * billing.BytesPerGB / *dataLimit
			if perGB <= *policy.StandardMinorPerGB {
				return invalid(
					"at %d this package sells a gigabyte for %d, which is no "+
						"more than the %d it costs to serve one; every "+
						"gigabyte used loses money",
					priceMinor, perGB, *policy.StandardMinorPerGB)
			}
		}

		const upd = `UPDATE packages SET price_minor = $2 WHERE id = $1`
		if _, err := tx.Exec(ctx, upd, packageID, priceMinor); err != nil {
			return fmt.Errorf("set package price: %w", err)
		}

		e := actor.Entry(audit.PackagePriceSet)
		e.TargetType = "package"
		e.TargetID = &packageID
		e.Before = map[string]any{"priceMinor": before}
		after := map[string]any{"priceMinor": priceMinor}
		if acknowledged {
			after["acknowledgedBelowCost"] = true
		}
		e.After = after
		return audit.Log(ctx, tx, e)
	})
}
