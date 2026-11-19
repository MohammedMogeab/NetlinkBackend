package api

import "testing"

// What the Connect tab is told about coverage that costs more.
//
// ─── Why this is worth a test of its own ─────────────────────────────────
//
// A card holds a balance reckoned at the standard rate. At an operator
// charging more, one byte of real traffic spends more than one byte of that
// balance — so the figure on the phone has to be the balance DIVIDED by the
// weight, not the balance itself.
//
// The division is the dangerous part. internal/aaa does the same division
// when it tells the router how many bytes to serve, and if these two ever
// disagree the phone promises data the router will not honour: the customer
// is cut off mid-page with a screen still showing data left, having done
// nothing wrong and with nothing to tell him why.
//
// internal/aaa/service.go allowanceFor:
//
//	left = left * weightUnit / int64(weightBps)
//
// Integer division, truncating, which rounds DOWN. Everything below exists
// to keep dataLeftHere doing exactly that.

const gb = 1_000_000_000

func ptr(v int64) *int64 { return &v }

// The real fleet: منصور at 340 against a standard of 150.
func TestTheConnectTabShowsWhatTheBalanceIsWorthWhereTheCustomerIsStanding(t *testing.T) {
	for _, c := range []struct {
		name      string
		remaining *int64
		weightBps int
		want      *int64
	}{
		{
			// 340/150 = 2.2666, so a gigabyte of balance buys 441 MB there.
			// The figure the banner shows, and the figure the router serves.
			name:      "منصور, where a gigabyte costs 340",
			remaining: ptr(gb),
			weightBps: 22666,
			want:      ptr(441_189_446),
		},
		{
			// 200/150 = 1.3333.
			name:      "الشائف, where a gigabyte costs 200",
			remaining: ptr(gb),
			weightBps: 13333,
			want:      ptr(750_018_750),
		},
		{
			// The ordinary case, and the one most customers are in: the
			// operator charges the standard rate, so the balance is worth
			// its face value and the banner does not appear at all.
			name:      "an operator charging the standard rate",
			remaining: ptr(gb),
			weightBps: 10000,
			want:      ptr(gb),
		},
		{
			// Weighting switched off. Every deployment starts here, and the
			// app must behave exactly as it did before any of this existed.
			name:      "weighting off",
			remaining: ptr(gb),
			weightBps: 0,
			want:      ptr(gb),
		},
		{
			// Cheaper than standard. The balance stretches FURTHER, which is
			// true and is not something to interrupt anybody about — the app
			// shows no banner, but the arithmetic still has to be right.
			name:      "coverage cheaper than standard",
			remaining: ptr(gb),
			weightBps: 5000,
			want:      ptr(2 * gb),
		},
		{
			// Nothing to divide. Inventing a figure here would be the only
			// untrue thing on the screen.
			name:      "an unlimited card",
			remaining: nil,
			weightBps: 22666,
			want:      nil,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := dataLeftHere(c.remaining, c.weightBps)

			switch {
			case c.want == nil && got != nil:
				t.Fatalf("got %d for a card with no limit; want nothing", *got)
			case c.want == nil:
				return
			case got == nil:
				t.Fatalf("got nothing; want %d", *c.want)
			case *got != *c.want:
				t.Errorf("got %d bytes, want %d", *got, *c.want)
			}
		})
	}
}

// The phone is never told more than the router will serve.
//
// This is the failure the whole feature has to avoid, stated directly: for
// every weight, what the banner promises must be no more than what
// allowanceFor would hand the router out of the same balance.
//
// Rounding is the way it would break. Rounding the division UP by even one
// byte, or doing it in floating point and rounding to nearest, passes every
// example above and fails here at the weights where the division is not
// exact — which is most of them.
func TestTheBannerNeverPromisesMoreThanTheRouterWillServe(t *testing.T) {
	const weightUnit = 10000

	// Every tenth of a percent from half price to five times it, which spans
	// anything an operator agreement is likely to produce.
	for weightBps := 5000; weightBps <= 50000; weightBps += 10 {
		for _, balance := range []int64{1, 999, gb, 7 * gb, 123_456_789} {
			shown := dataLeftHere(&balance, weightBps)
			if shown == nil {
				t.Fatalf("weight %d: got nothing for a limited card", weightBps)
			}

			// allowanceFor's line, verbatim.
			served := balance * weightUnit / int64(weightBps)

			if *shown > served {
				t.Fatalf("at weight %d with %d bytes of balance, the phone "+
					"shows %d but the router is handed %d — the customer is "+
					"cut off with data still on screen",
					weightBps, balance, *shown, served)
			}
		}
	}
}
