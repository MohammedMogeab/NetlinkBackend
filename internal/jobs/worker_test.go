package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

func quiet() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{
		Level: slog.LevelError + 1, // nothing
	}))
}

// ─── Backoff ─────────────────────────────────────────────────────────────

// The retry delay decides whether a transient failure is a blip or an outage. A
// backoff that did not grow would hammer a struggling database; one that grew
// without limit would silently skip a day of a daily check.
func TestBackoffGrowsAndThenStops(t *testing.T) {
	prev := time.Duration(0)

	for attempt := 1; attempt <= 20; attempt++ {
		d := backoff(attempt)

		if d <= 0 {
			t.Fatalf("attempt %d: backoff %v, must be positive — zero is a tight retry loop",
				attempt, d)
		}
		if d > time.Hour {
			t.Fatalf("attempt %d: backoff %v is over the hour cap. A daily check whose "+
				"next attempt is tomorrow has been skipped, not retried", attempt, d)
		}
		if attempt > 1 && d < prev {
			t.Errorf("attempt %d: backoff went down, %v after %v", attempt, d, prev)
		}
		prev = d
	}

	// The specific worry: 1<<attempts overflows long before max_attempts has to
	// be large, and nothing stops a row saying max_attempts = 64.
	if got := backoff(64); got != time.Hour {
		t.Errorf("backoff(64) = %v, want the hour cap — this is the overflow case", got)
	}
	if got := backoff(0); got <= 0 || got > time.Hour {
		t.Errorf("backoff(0) = %v; a zero attempt count must still give a sane delay", got)
	}
}

// ─── A panicking handler ─────────────────────────────────────────────────

// One bad handler must not take the worker down.
//
// Without this, a panic in any job stops every other kind of work with it —
// including the reconciliation that would have noticed the problem.
func TestAPanickingHandlerBecomesAFailedJob(t *testing.T) {
	err := runSafely(context.Background(),
		func(context.Context, json.RawMessage) error {
			panic("a nil map, probably")
		}, nil)

	if err == nil {
		t.Fatal("a panicking handler returned nil; the worker would treat it as done")
	}
	if !contains(err.Error(), "panicked") {
		t.Errorf("error should say the handler panicked, got: %v", err)
	}
	if !contains(err.Error(), "nil map") {
		t.Errorf("the panic value should survive into the error, got: %v", err)
	}
}

func TestASucceedingHandlerReturnsNil(t *testing.T) {
	if err := runSafely(context.Background(),
		func(context.Context, json.RawMessage) error { return nil }, nil); err != nil {
		t.Fatalf("want nil, got %v", err)
	}
}

func TestAFailingHandlerErrorIsPassedThrough(t *testing.T) {
	want := errors.New("the database said no")
	got := runSafely(context.Background(),
		func(context.Context, json.RawMessage) error { return want }, nil)

	if !errors.Is(got, want) {
		t.Fatalf("the handler's error did not survive: %v", got)
	}
}

// ─── Registration ────────────────────────────────────────────────────────

// Two handlers for one kind is a wiring mistake, and the failure mode without a
// panic is that one of them silently never runs.
func TestRegisteringAKindTwicePanics(t *testing.T) {
	w := New(nil, quiet(), nil, Config{})
	w.Handle("x", func(context.Context, json.RawMessage) error { return nil })

	defer func() {
		if recover() == nil {
			t.Fatal("registering twice was accepted; one of the two handlers would " +
				"never run and nothing would say which")
		}
	}()
	w.Handle("x", func(context.Context, json.RawMessage) error { return nil })
}

// ─── Defaults ────────────────────────────────────────────────────────────

// The zero Config must produce a usable worker. A zero Poll would be a tight
// loop against the database; a zero StuckAfter would release a job the instant
// it was claimed, so two workers would run the same job at once.
func TestTheZeroConfigIsMadeSafe(t *testing.T) {
	w := New(nil, quiet(), nil, Config{})

	if w.cfg.Poll <= 0 {
		t.Errorf("Poll = %v; zero is a tight polling loop", w.cfg.Poll)
	}
	if w.cfg.StuckAfter <= time.Minute {
		t.Errorf("StuckAfter = %v; too short means a running job is treated as "+
			"abandoned and claimed by a second worker", w.cfg.StuckAfter)
	}
	if w.cfg.Retention <= 0 {
		t.Errorf("Retention = %v; zero would purge jobs as they finish", w.cfg.Retention)
	}
	if w.cfg.Name == "" {
		t.Error("Name is empty; locked_by would not say which process holds a job")
	}
}

// ─── The schedule ────────────────────────────────────────────────────────

// Every scheduled kind must have a handler.
//
// This is the failure the comment in checks.go warns about: a kind that is
// scheduled but not registered gets claimed, finds no handler, and is abandoned
// — for ever, on every tick. The queue fills with dead rows and the check never
// runs, which is indistinguishable from the nothing we started with.
func TestEveryScheduledKindHasAHandler(t *testing.T) {
	w := New(nil, quiet(), nil, Config{})
	Checks{}.Register(w)

	sched := DefaultSchedule()
	if len(sched) == 0 {
		t.Fatal("DefaultSchedule is empty, so no check would ever run")
	}

	for _, s := range sched {
		if _, ok := w.handlers[s.Kind]; !ok {
			t.Errorf("%q is scheduled but has no handler. Every tick would queue a "+
				"job that is claimed, found unhandled, and abandoned.", s.Kind)
		}
		if s.Every <= 0 {
			t.Errorf("%q has interval %v; a non-positive ticker interval panics",
				s.Kind, s.Every)
		}
	}
}

// And the other direction: a handler nobody schedules is dead code that looks
// like a working check.
func TestEveryHandlerIsScheduled(t *testing.T) {
	w := New(nil, quiet(), nil, Config{})
	Checks{}.Register(w)

	scheduled := map[string]bool{}
	for _, s := range DefaultSchedule() {
		scheduled[s.Kind] = true
	}

	for kind := range w.handlers {
		if !scheduled[kind] {
			t.Errorf("%q has a handler but is never scheduled, so it never runs. "+
				"Either add it to DefaultSchedule or delete it.", kind)
		}
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
