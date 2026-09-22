package aaa

import (
	"fmt"
	"testing"
	"time"
)

var t0 = time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)

func testLimits() Limits {
	return Limits{
		PerCode:         5,
		PerCodeWindow:   time.Hour,
		PerRouter:       20,
		PerRouterWindow: time.Hour,
		Global:          100,
		GlobalWindow:    time.Hour,
	}
}

func TestPerCodeLockout(t *testing.T) {
	l := NewLimiter(testLimits(), nil)

	for i := 0; i < 5; i++ {
		if got := l.Check("NLAHMED", "R1", t0); got != Allowed {
			t.Fatalf("attempt %d was blocked too early: %v", i+1, got)
		}
		l.Fail("NLAHMED", "R1", t0)
	}

	if got := l.Check("NLAHMED", "R1", t0); got != BlockedCode {
		t.Errorf("after 5 failures: %v, want BlockedCode", got)
	}

	// Another code from the same router is still fine.
	if got := l.Check("NLFATIMA", "R1", t0); got != Allowed {
		t.Errorf("a different code was blocked: %v", got)
	}
}

func TestLockoutEndsWhenTheWindowPasses(t *testing.T) {
	l := NewLimiter(testLimits(), nil)

	for i := 0; i < 5; i++ {
		l.Fail("NLAHMED", "R1", t0)
	}
	if l.Check("NLAHMED", "R1", t0) != BlockedCode {
		t.Fatal("should be locked out")
	}

	later := t0.Add(61 * time.Minute)
	if got := l.Check("NLAHMED", "R1", later); got != Allowed {
		t.Errorf("still blocked an hour later: %v", got)
	}
}

// A customer who mistypes four times and then gets it right should not be
// left one mistake away from a lockout.
func TestSuccessClearsTheCount(t *testing.T) {
	l := NewLimiter(testLimits(), nil)

	for i := 0; i < 4; i++ {
		l.Fail("NLAHMED", "R1", t0)
	}
	l.Succeed("NLAHMED", t0)

	for i := 0; i < 5; i++ {
		if got := l.Check("NLAHMED", "R1", t0); got != Allowed {
			t.Fatalf("attempt %d blocked after a success cleared the count", i+1)
		}
		l.Fail("NLAHMED", "R1", t0)
	}
}

// The attack that matters: many different codes from one place. Per-code
// limits never see it, because no single code is tried twice.
func TestSprayFromOneRouterIsStopped(t *testing.T) {
	l := NewLimiter(testLimits(), nil)

	for i := 0; i < 20; i++ {
		code := fmt.Sprintf("NLGUESS%03d", i)
		if got := l.Check(code, "R1", t0); got != Allowed {
			t.Fatalf("blocked too early at attempt %d: %v", i, got)
		}
		l.Fail(code, "R1", t0)
	}

	// Every code was tried once, so no per-code limit was reached. The
	// per-router counter is what catches this.
	if got := l.Check("NLGUESS999", "R1", t0); got != BlockedRouter {
		t.Errorf("spray from one router: %v, want BlockedRouter", got)
	}

	// A different router is unaffected. One bad site must not stop the country.
	if got := l.Check("NLGUESS999", "R2", t0); got != Allowed {
		t.Errorf("a different router was blocked: %v", got)
	}
}

func TestGlobalAlarm(t *testing.T) {
	var raised int
	var at int

	l := NewLimiter(testLimits(), func(n int) {
		raised++
		at = n
	})

	for i := 0; i < 99; i++ {
		l.Fail(fmt.Sprintf("NL%04d", i), fmt.Sprintf("R%d", i%50), t0)
	}
	if raised != 0 {
		t.Fatalf("alarm raised early, at %d failures", at)
	}

	l.Fail("NLLAST", "R99", t0)
	if raised != 1 {
		t.Fatalf("alarm raised %d times, want 1", raised)
	}

	// It must not fire again on every further failure.
	for i := 0; i < 50; i++ {
		l.Fail(fmt.Sprintf("NLX%04d", i), "R99", t0)
	}
	if raised != 1 {
		t.Errorf("alarm raised %d times, want 1 — an alarm that repeats is ignored", raised)
	}
}

// Without a sweep, every code ever tried stays in memory. A spray against
// millions of codes would turn the defence into a way to exhaust the server.
func TestSweepFreesMemory(t *testing.T) {
	l := NewLimiter(testLimits(), nil)

	for i := 0; i < 10000; i++ {
		l.Fail(fmt.Sprintf("NLSPRAY%06d", i), "R1", t0)
	}

	codes, _ := l.Size()
	if codes != 10000 {
		t.Fatalf("holding %d codes, expected 10000", codes)
	}

	l.Sweep(t0.Add(2 * time.Hour))

	codes, routers := l.Size()
	if codes != 0 {
		t.Errorf("after the sweep, still holding %d codes", codes)
	}
	if routers != 0 {
		t.Errorf("after the sweep, still holding %d routers", routers)
	}
}

func TestSweepKeepsEntriesStillInTheWindow(t *testing.T) {
	l := NewLimiter(testLimits(), nil)

	l.Fail("NLOLD", "R1", t0)
	l.Fail("NLNEW", "R1", t0.Add(50*time.Minute))

	l.Sweep(t0.Add(70 * time.Minute))

	codes, _ := l.Size()
	if codes != 1 {
		t.Errorf("holding %d codes, want 1 — the recent one must survive", codes)
	}
}

// The limiter is touched by every request. If it can race, it will.
func TestLimiterUnderConcurrency(t *testing.T) {
	l := NewLimiter(DefaultLimits(), nil)
	done := make(chan struct{})

	for w := 0; w < 8; w++ {
		go func(w int) {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 500; i++ {
				code := fmt.Sprintf("NL%d-%d", w, i)
				l.Check(code, "R1", t0)
				l.Fail(code, "R1", t0)
				l.Succeed(code, t0)
			}
		}(w)
	}
	for w := 0; w < 8; w++ {
		<-done
	}

	l.Sweep(t0.Add(2 * time.Hour))
}
