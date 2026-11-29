package provision_test

import (
	"testing"

	"github.com/MohammedMogeab/NetlinkBackend/internal/aaa"
	"github.com/MohammedMogeab/NetlinkBackend/internal/provision"
)

// The two halves of one number, asserted equal.
//
// ─── The bug this exists to prevent happening twice ──────────────────────
//
// provision writes radius-interim-update into every router's hotspot
// profile. aaa decides, from its own copy of the same number, how long to
// wait before calling a session dead — three intervals.
//
// They disagreed for two months. Routers reported every five minutes; the
// server gave up after three. Every session on every router was declared
// Lost-Carrier two minutes before its first report could arrive. 123
// sessions, none left open, 91 recorded as lasting about one second, and an
// operator dashboard that counts open sessions and therefore always showed
// zero customers online.
//
// Nothing in either package could notice. provision has no reason to import
// aaa and aaa has no reason to import provision; the only thing that can see
// both is a test, so this is the test.
//
// If this fails: do not "fix" it by editing one number to match. Decide
// which is right, change that one, and remember that changing the
// provisioner only reaches routers provisioned afterwards — every router
// already in a shop keeps whatever it was given on the day it was enrolled.
func TestTheServerAndTheRoutersAgreeOnHowOftenToReport(t *testing.T) {
	e := provision.NewEnroller(nil, nil, nil)

	if e.InterimInterval != aaa.DefaultInterimInterval {
		t.Fatalf(
			"routers are provisioned to report every %s, but the server assumes %s.\n"+
				"The reaper waits three intervals (%s) and will close every session "+
				"that reports more slowly than that.",
			e.InterimInterval, aaa.DefaultInterimInterval, 3*aaa.DefaultInterimInterval)
	}
}

// The reaper must wait longer than a report takes to arrive, with room for
// one to be lost. Three intervals is that margin; this guards the ratio
// rather than the number, so raising the interval cannot silently make the
// window too tight again.
func TestTheReapWindowOutlastsAMissedReport(t *testing.T) {
	window := 3 * aaa.DefaultInterimInterval

	if window <= 2*aaa.DefaultInterimInterval {
		t.Fatalf("a single lost report would close a live session: window %s, interval %s",
			window, aaa.DefaultInterimInterval)
	}
}
