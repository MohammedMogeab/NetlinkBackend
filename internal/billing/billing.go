// Package billing holds the money rules that are not SQL.
//
// Three decisions live here because each one is worth 7% or a month of usage if
// it is wrong, and because a rule that exists in four query strings is a rule
// that will disagree with itself eventually.
package billing

import (
	"math/big"
	"time"

	// Embeds the IANA timezone database in the binary.
	//
	// Without it, LoadLocation reads the host's zoneinfo files — which a
	// distroless or scratch container does not have. The failure is not at
	// build time and not at start-up: it is the first time a statement is
	// generated, in production, at month end, on the one path where being
	// three hours out moves usage into the wrong month.
	//
	// About 450 KB of binary for a whole class of failure that cannot then
	// happen. Worth it.
	_ "time/tzdata"
)

// BytesPerGB is 10^9, not 2^30.
//
// Decided explicitly with the operators in mind: 10^9 is what their own upstream
// contracts say. The difference between the two is 7.4% of the entire bandwidth
// bill, so it is agreed in writing and not left to whichever one a programmer
// assumed.
const BytesPerGB = 1_000_000_000

// Zone is Asia/Aden. Yemen is UTC+3 and has never used daylight saving.
//
// It matters because billing months are civil months here. A month boundary
// computed in UTC puts the last three hours of every month into the next one —
// quietly, every month, on both sides of an invoice.
//
// Exported because one query genuinely needs it: grouping usage into days for a
// statement has to happen in SQL, since the alternative is fetching millions of
// rows to bucket them in Go. That query takes this as a parameter rather than
// writing 'Asia/Aden' into its own text, so there is still exactly one place the
// billing timezone is defined.
const Zone = "Asia/Aden"

// Location is the timezone every billing date and month boundary is in.
func Location() (*time.Location, error) { return time.LoadLocation(Zone) }

// MustLocation is Location for start-up paths that cannot continue without it.
//
// Panicking is right here: tzdata is embedded above, so a failure means the
// binary was built in a way that removed it, and every amount this package
// computes afterwards would be silently shifted by three hours.
func MustLocation() *time.Location {
	loc, err := Location()
	if err != nil {
		panic("billing: " + Zone + " is unavailable, so no billing period can " +
			"be trusted: " + err.Error())
	}
	return loc
}

// Month returns the half-open range [start, end) covering one civil month.
//
// Half-open on purpose. A closed range needs an end of 23:59:59.999999 and then
// somebody has to decide how many nines, and usage in the gap belongs to no
// month at all. `time >= start AND time < end` has no gap and no overlap, and it
// is the same shape TimescaleDB's own bucketing uses.
func Month(year int, month time.Month, loc *time.Location) (start, end time.Time) {
	start = time.Date(year, month, 1, 0, 0, 0, 0, loc)
	end = start.AddDate(0, 1, 0)
	return start, end
}

// PreviousMonth is the month before the one containing now.
//
// This is the month a statement is normally issued for: it is over, late Stop
// packets have arrived, and the numbers have settled.
// It steps back from the first of the current month rather than from today,
// because AddDate normalises impossible dates instead of refusing them: on the
// 31st of March, AddDate(0, -1, 0) is the 31st of February, which Go turns into
// the 3rd of March — the wrong month, silently, on seven days of the year.
func PreviousMonth(now time.Time, loc *time.Location) (start, end time.Time) {
	local := now.In(loc)
	firstOfThisMonth := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, loc)
	prev := firstOfThisMonth.AddDate(0, -1, 0)
	return Month(prev.Year(), prev.Month(), loc)
}

// Amount converts bytes to minor currency units at a rate per GB.
//
// ─── Why big.Int ─────────────────────────────────────────────────────────
//
// The obvious `bytes * minorPerGB / BytesPerGB` overflows int64 on numbers this
// system will really see. At 300 YER/GB the rate is 30000 minor units, so:
//
//	100 TB  ->  1e14 * 3e4  =  3e18      fits, barely
//	400 TB  ->  4e14 * 3e4  =  1.2e19    overflows (int64 max is ~9.2e18)
//
// 400 TB in a month is one operator with a few thousand customers. The overflow
// would not error — it would wrap, and produce a negative invoice.
//
// Dividing first instead loses every fraction of a GB, which at these rates is
// real money and always in our favour, which is the wrong direction to be
// quietly wrong in.
//
// This runs once per operator per month. Exact arithmetic costs nothing.
//
// ─── Rounding ────────────────────────────────────────────────────────────
//
// Half away from zero, once per call. How coarsely to call it is the caller's
// decision, and it is a real trade-off:
//
//   - once on the whole month is the most accurate
//   - once per statement line drifts by up to half a minor unit per line, but
//     leaves an invoice whose breakdown adds up to its own total
//
// Statements take the second, because an operator checking the breakdown by hand
// has to reach the number on the invoice. At a few hundred lines that is worth a
// handful of minor units, and round-half-up is unbiased so it does not drift in
// either party's favour over time. What must never happen is calling this per
// tiny row and summing — at 33 KB a row the amount rounds to nothing and the
// whole total disappears.
func Amount(bytes int64, minorPerGB int64) int64 {
	if bytes <= 0 || minorPerGB <= 0 {
		return 0
	}

	// amount = bytes * minorPerGB / BytesPerGB, rounded half up.
	num := new(big.Int).Mul(big.NewInt(bytes), big.NewInt(minorPerGB))
	den := big.NewInt(BytesPerGB)

	quo, rem := new(big.Int).QuoRem(num, den, new(big.Int))

	// Round up when the remainder is at least half the denominator.
	rem.Lsh(rem, 1) // rem * 2
	if rem.Cmp(den) >= 0 {
		quo.Add(quo, big.NewInt(1))
	}

	return quo.Int64()
}
