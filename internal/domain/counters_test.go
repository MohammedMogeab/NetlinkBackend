package domain

import "testing"

// The bug these tests exist for: reading only the octets field undercounts
// every session above 4 GiB. That is money.

func TestCombineCounter(t *testing.T) {
	const fourGiB = int64(1) << 32

	cases := []struct {
		name      string
		octets    uint32
		gigawords uint32
		want      int64
	}{
		{"nothing used", 0, 0, 0},
		{"under 4 GiB, no wrap", 1_000_000_000, 0, 1_000_000_000},
		{"exactly 4 GiB is one full wrap", 0, 1, fourGiB},
		{"5 GiB", 1 << 30, 1, fourGiB + (1 << 30)},
		{"just under the first wrap", 4_294_967_295, 0, 4_294_967_295},
		{"100 GiB", 0, 25, 25 * fourGiB},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CombineCounter(tc.octets, tc.gigawords); got != tc.want {
				t.Errorf("CombineCounter(%d, %d) = %d, want %d",
					tc.octets, tc.gigawords, got, tc.want)
			}
		})
	}
}

// This is the exact shape of the bug, written as a test so it can never come
// back: a 5 GiB session read without gigawords looks like 1 GiB.
func TestIgnoringGigawordsLosesMoney(t *testing.T) {
	c := SessionCounters{
		InputOctets:    1 << 30, // the wrapped remainder
		InputGigawords: 1,       // one full 4 GiB turn
	}

	const want = int64(5) << 30
	if got := c.InputBytes(); got != want {
		t.Fatalf("InputBytes() = %d, want %d", got, want)
	}

	// What the old way would have recorded.
	wrong := int64(c.InputOctets)
	if lost := want - wrong; lost != int64(4)<<30 {
		t.Fatalf("expected the naive read to lose exactly 4 GiB, lost %d", lost)
	}
}

func TestSplitCounter(t *testing.T) {
	// Mikrotik-Total-Limit is 32-bit. A 5 GiB quota must be split, or the
	// router gets a wrapped, much smaller number and cuts the customer off.
	cases := []struct {
		name         string
		bytes        int64
		wantLow      uint32
		wantGigaword uint32
	}{
		{"zero", 0, 0, 0},
		{"1 GiB fits in the low field", 1 << 30, 1 << 30, 0},
		{"exactly 4 GiB", int64(1) << 32, 0, 1},
		{"5 GiB needs both fields", int64(5) << 30, 1 << 30, 1},
		{"10 GiB", int64(10) << 30, 2 << 30, 2},
		{"negative is clamped", -5, 0, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			low, giga := SplitCounter(tc.bytes)
			if low != tc.wantLow || giga != tc.wantGigaword {
				t.Errorf("SplitCounter(%d) = (%d, %d), want (%d, %d)",
					tc.bytes, low, giga, tc.wantLow, tc.wantGigaword)
			}
		})
	}
}

func TestSplitAndCombineAgree(t *testing.T) {
	for _, b := range []int64{
		0, 1, 1 << 20, 1 << 30,
		int64(1) << 32,
		int64(5) << 30,
		int64(500) << 30,
	} {
		low, giga := SplitCounter(b)
		if got := CombineCounter(low, giga); got != b {
			t.Errorf("split then combine %d gave %d", b, got)
		}
	}
}

func TestDeltaSince(t *testing.T) {
	t.Run("normal growth", func(t *testing.T) {
		prev := SessionCounters{InputOctets: 1000, OutputOctets: 500, SessionSeconds: 60}
		now := SessionCounters{InputOctets: 3000, OutputOctets: 1500, SessionSeconds: 120}

		d := DeltaSince(prev, now)
		if d.InputBytes != 2000 || d.OutputBytes != 1000 || d.Seconds != 60 {
			t.Errorf("got %+v", d)
		}
		if d.Restarted {
			t.Error("Restarted should be false")
		}
	})

	t.Run("a repeated packet charges nothing", func(t *testing.T) {
		c := SessionCounters{InputOctets: 3000, OutputOctets: 1500, SessionSeconds: 120}

		// Routers repeat accounting packets. This must be free.
		if d := DeltaSince(c, c); d.TotalBytes() != 0 || d.Seconds != 0 {
			t.Errorf("a repeated packet charged %+v, want zero", d)
		}
	})

	t.Run("a lost packet is caught up by the next one", func(t *testing.T) {
		// Counters are absolute, so a missed update costs nothing.
		prev := SessionCounters{InputOctets: 1000}
		now := SessionCounters{InputOctets: 9000} // two updates worth

		if d := DeltaSince(prev, now); d.InputBytes != 8000 {
			t.Errorf("InputBytes = %d, want 8000", d.InputBytes)
		}
	})

	t.Run("crossing 4 GiB is counted correctly", func(t *testing.T) {
		prev := SessionCounters{InputOctets: 4_294_000_000, InputGigawords: 0}
		now := SessionCounters{InputOctets: 100_000, InputGigawords: 1}

		// Real movement: (4 GiB + 100000) - 4294000000
		want := CombineCounter(100_000, 1) - CombineCounter(4_294_000_000, 0)
		d := DeltaSince(prev, now)

		if d.InputBytes != want {
			t.Errorf("InputBytes = %d, want %d", d.InputBytes, want)
		}
		if d.Restarted {
			t.Error("crossing a wrap is not a restart")
		}
		if d.InputBytes < 0 {
			t.Error("a delta must never be negative")
		}
	})

	t.Run("a session restart is detected, never negative", func(t *testing.T) {
		// The router rebooted and reused the session id.
		prev := SessionCounters{InputOctets: 5000, OutputOctets: 2000, SessionSeconds: 300}
		now := SessionCounters{InputOctets: 100, OutputOctets: 50, SessionSeconds: 10}

		d := DeltaSince(prev, now)
		if !d.Restarted {
			t.Error("Restarted should be true")
		}
		if d.InputBytes != 100 || d.OutputBytes != 50 || d.Seconds != 10 {
			t.Errorf("got %+v, want the new absolute values", d)
		}
		if d.TotalBytes() < 0 {
			t.Error("a delta must never be negative")
		}
	})
}
