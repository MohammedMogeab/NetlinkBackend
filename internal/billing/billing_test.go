package billing

import (
	"math"
	"testing"
	"time"
)

func TestAGigabyteIsTenToTheNine(t *testing.T) {
	// Not 2^30. The two differ by 7.4%, which on a bandwidth bill is the
	// difference between a margin and no margin, and it is agreed in writing
	// with the operator.
	if BytesPerGB != 1_000_000_000 {
		t.Fatalf("BytesPerGB = %d, want 1000000000", BytesPerGB)
	}
	if BytesPerGB == 1<<30 {
		t.Fatal("BytesPerGB is 2^30")
	}
}

func TestAmount(t *testing.T) {
	// 150 YER per GB is 15000 minor units per GB.
	const yer150 = 15000

	for _, tc := range []struct {
		name       string
		bytes      int64
		minorPerGB int64
		want       int64
	}{
		{"exactly one GB", BytesPerGB, yer150, 15000},
		{"ten GB", 10 * BytesPerGB, yer150, 150000},
		{"half a GB", BytesPerGB / 2, yer150, 7500},
		{"nothing", 0, yer150, 0},
		{"one byte, rounded to nothing", 1, yer150, 0},
		{"a different operator at 300 YER", BytesPerGB, 30000, 30000},

		// A fraction of a GB is real money at these rates and must not be
		// dropped: 2.5 GB at 150 is 375 YER, not 300.
		{"two and a half GB", 5 * BytesPerGB / 2, yer150, 37500},

		// Exactly half a minor unit rounds away from zero.
		// 25000 bytes at 20000/GB is 0.5 minor units precisely.
		{"exactly half a minor unit rounds up", 25_000, 20_000, 1},

		// And just under half rounds down. 33333 * 15000 / 1e9 = 0.499995.
		{"just under half rounds down", 33_333, 15_000, 0},

		// Just over half rounds up too, so the boundary is not a special case
		// that only works at exactly one value.
		{"just over half rounds up", 25_001, 20_000, 1},

		{"negative bytes cannot bill", -BytesPerGB, yer150, 0},
		{"no rate cannot bill", BytesPerGB, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Amount(tc.bytes, tc.minorPerGB); got != tc.want {
				t.Errorf("Amount(%d, %d) = %d, want %d",
					tc.bytes, tc.minorPerGB, got, tc.want)
			}
		})
	}
}

// The reason this uses big.Int. `bytes * minorPerGB` overflows int64 at volumes
// this system will really reach, and an overflow does not error — it wraps, and
// produces a negative invoice.
func TestAmountDoesNotOverflowAtRealVolumes(t *testing.T) {
	const yer300 = 30000 // the expensive operator

	for _, tc := range []struct {
		name  string
		bytes int64
	}{
		{"100 TB", 100 * 1000 * BytesPerGB},
		{"400 TB", 400 * 1000 * BytesPerGB},
		{"1 PB", 1000 * 1000 * BytesPerGB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Amount(tc.bytes, yer300)

			if got <= 0 {
				t.Fatalf("Amount(%d, %d) = %d. A non-positive amount for real "+
					"usage is an int64 overflow, and it would be paid out as a "+
					"negative invoice.", tc.bytes, yer300, got)
			}

			// gb * rate, computed in float64 only to have an independent check.
			gb := float64(tc.bytes) / float64(BytesPerGB)
			want := gb * float64(yer300)
			if math.Abs(float64(got)-want) > want*1e-9 {
				t.Errorf("Amount = %d, want about %.0f", got, want)
			}
		})
	}
}

// Rounding once at the end, not per row. A month has thousands of rows and
// rounding each of them drifts by up to half a unit each time.
func TestRoundingOncePerTotalNotPerRow(t *testing.T) {
	const rate = 15000

	// One thousand rows, each just under half a minor unit on its own.
	perRow := int64(33_000) // 33 KB
	rows := int64(1000)

	// 33,000 bytes at 15000/GB is 0.000495 minor units — nothing on its own.
	// A thousand of them is 495, which is real money.
	sumThenRound := Amount(perRow*rows, rate)

	var roundThenSum int64
	for i := int64(0); i < rows; i++ {
		roundThenSum += Amount(perRow, rate)
	}

	if sumThenRound != 495 {
		t.Errorf("total = %d, want 495 — the amount must be computed on the "+
			"summed bytes", sumThenRound)
	}
	if roundThenSum != 0 {
		t.Errorf("rounding each row first gave %d; this test is built on each "+
			"row rounding to zero", roundThenSum)
	}
	if sumThenRound == roundThenSum {
		t.Error("rounding per row and rounding once cannot agree here, so the " +
			"caller must be made to sum bytes before calling Amount")
	}
}

// ─── Billing periods ─────────────────────────────────────────────────────

func TestTheBillingMonthIsInAsiaAden(t *testing.T) {
	loc := MustLocation()

	start, end := Month(2026, time.September, loc)

	// Yemen is UTC+3, so a September that starts at midnight locally starts at
	// 21:00 on 31 August in UTC. Computing the boundary in UTC instead would
	// put those three hours in the wrong month, every month.
	wantStart := time.Date(2026, time.August, 31, 21, 0, 0, 0, time.UTC)
	if !start.UTC().Equal(wantStart) {
		t.Errorf("September starts at %v UTC, want %v", start.UTC(), wantStart)
	}

	wantEnd := time.Date(2026, time.September, 30, 21, 0, 0, 0, time.UTC)
	if !end.UTC().Equal(wantEnd) {
		t.Errorf("September ends at %v UTC, want %v", end.UTC(), wantEnd)
	}
}

func TestTheMonthRangeIsHalfOpen(t *testing.T) {
	// Half-open has no gap and no overlap. A closed range needs an end of
	// 23:59:59.999... and then usage in the gap belongs to no month at all.
	loc := MustLocation()

	_, septEnd := Month(2026, time.September, loc)
	octStart, _ := Month(2026, time.October, loc)

	if !septEnd.Equal(octStart) {
		t.Errorf("September ends at %v and October starts at %v; a gap or an "+
			"overlap between months loses or double-bills usage",
			septEnd, octStart)
	}
}

func TestMonthLengthsAreRight(t *testing.T) {
	loc := MustLocation()

	for _, tc := range []struct {
		year  int
		month time.Month
		days  int
	}{
		{2026, time.January, 31},
		{2026, time.February, 28},
		{2028, time.February, 29}, // a leap year
		{2026, time.April, 30},
		{2026, time.December, 31},
	} {
		start, end := Month(tc.year, tc.month, loc)
		if got := int(end.Sub(start).Hours() / 24); got != tc.days {
			t.Errorf("%v %d is %d days, want %d", tc.month, tc.year, got, tc.days)
		}
	}
}

func TestPreviousMonthCrossesTheYear(t *testing.T) {
	loc := MustLocation()

	// The 1st of January, just after midnight local time. The month to bill is
	// December of the year before.
	now := time.Date(2027, time.January, 1, 0, 30, 0, 0, loc)
	start, end := PreviousMonth(now, loc)

	if start.Year() != 2026 || start.Month() != time.December {
		t.Errorf("previous month is %v %d, want December 2026",
			start.Month(), start.Year())
	}
	if end.Year() != 2027 || end.Month() != time.January {
		t.Errorf("it ends in %v %d, want January 2027", end.Month(), end.Year())
	}
}

// The trap in stepping back a month. AddDate normalises rather than refuses, so
// from the 31st of March it produces the 31st of February, which Go turns into
// the 3rd of March — the same month you started in. That is wrong on the 29th,
// 30th and 31st of any month following a shorter one.
func TestPreviousMonthFromADayTheMonthBeforeDoesNotHave(t *testing.T) {
	loc := MustLocation()

	for _, tc := range []struct {
		name  string
		now   time.Time
		month time.Month
		year  int
	}{
		{"31 March -> February", time.Date(2026, time.March, 31, 12, 0, 0, 0, loc), time.February, 2026},
		{"30 March -> February", time.Date(2026, time.March, 30, 12, 0, 0, 0, loc), time.February, 2026},
		{"29 March -> February", time.Date(2026, time.March, 29, 12, 0, 0, 0, loc), time.February, 2026},
		{"31 May -> April", time.Date(2026, time.May, 31, 12, 0, 0, 0, loc), time.April, 2026},
		{"31 July -> June", time.Date(2026, time.July, 31, 12, 0, 0, 0, loc), time.June, 2026},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, _ := PreviousMonth(tc.now, loc)
			if start.Month() != tc.month || start.Year() != tc.year {
				t.Errorf("from %v the previous month is %v %d, want %v %d",
					tc.now.Format("2 Jan 2006"), start.Month(), start.Year(),
					tc.month, tc.year)
			}
		})
	}
}

// The case the timezone exists for. At 01:00 on the 1st in Aden it is still
// 22:00 on the last day of the previous month in UTC — so a statement run then
// must bill the month that just ended locally, not the one before it.
func TestPreviousMonthUsesLocalTimeNotUTC(t *testing.T) {
	loc := MustLocation()

	now := time.Date(2026, time.October, 1, 1, 0, 0, 0, loc)
	if now.UTC().Month() != time.September {
		t.Fatal("this test needs a moment that is October locally and September in UTC")
	}

	start, _ := PreviousMonth(now, loc)
	if start.Month() != time.September {
		t.Errorf("billing September from 01:00 on 1 October gave %v. Using UTC "+
			"here would bill August and leave September unbilled.", start.Month())
	}
}
