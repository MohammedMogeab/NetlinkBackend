package aaa

import (
	"sync"
	"time"
)

// Rate limiting is load-bearing here, not defence in depth.
//
// There is no password. The code is the whole credential, and the format is
// public: NL plus a vanity part plus six characters. What stops someone
// working through that space is this file.
//
// API.md section 12.1 names three limits, and the third is the one that
// matters most. An attacker does not care whose code they find, so limiting
// each code on its own is not enough. Trying many different codes from one
// place is the real attack, and only the per-router and global counters see
// it.
//
// With one AAA server, keeping these counts in memory is not a compromise —
// it is the correct answer. There is exactly one process, so the count is
// exact. The day a second AAA server is added, this moves to Redis behind
// the same interface.

// Limits are the three counters from API.md section 12.1.
type Limits struct {
	// PerCode is failures for one code before it is locked out.
	PerCode int
	// PerCodeWindow is how long that lockout lasts.
	PerCodeWindow time.Duration

	// PerRouter is failures from one router across all codes.
	// One hostile or compromised site must not be able to spray.
	PerRouter       int
	PerRouterWindow time.Duration

	// Global is failures across the whole system in the window. Passing it
	// does not block anything by itself — it raises an alarm, because it
	// means something is happening that nobody planned.
	Global       int
	GlobalWindow time.Duration
}

// DefaultLimits follows API.md section 12.1.
func DefaultLimits() Limits {
	return Limits{
		PerCode:         5,
		PerCodeWindow:   time.Hour,
		PerRouter:       300,
		PerRouterWindow: time.Hour,
		Global:          5000,
		GlobalWindow:    time.Hour,
	}
}

// Outcome says which limit stopped a request, so the log and the dashboard
// can tell a customer mistyping their code apart from an attack.
type Outcome int

const (
	Allowed Outcome = iota
	BlockedCode
	BlockedRouter
)

func (o Outcome) String() string {
	switch o {
	case BlockedCode:
		return "code_locked"
	case BlockedRouter:
		return "router_throttled"
	default:
		return "allowed"
	}
}

// Limiter counts failed attempts.
//
// Only failures count. A customer connecting successfully forty times in an
// hour is normal and must never be throttled.
type Limiter struct {
	limits Limits

	mu      sync.Mutex
	codes   map[string]*window
	routers map[string]*window
	global  window

	// alarm is called once when the global rate is passed. The platform
	// wires it to an alert.
	alarm       func(count int)
	alarmRaised bool
}

// window is a list of failure times inside the limit's period.
type window struct {
	at []time.Time
}

func (w *window) trim(now time.Time, period time.Duration) {
	cut := now.Add(-period)
	i := 0
	for i < len(w.at) && w.at[i].Before(cut) {
		i++
	}
	if i > 0 {
		w.at = append(w.at[:0], w.at[i:]...)
	}
}

func (w *window) count(now time.Time, period time.Duration) int {
	w.trim(now, period)
	return len(w.at)
}

func (w *window) add(now time.Time) {
	w.at = append(w.at, now)
}

// NewLimiter builds a limiter. alarm may be nil.
func NewLimiter(l Limits, alarm func(count int)) *Limiter {
	return &Limiter{
		limits:  l,
		codes:   make(map[string]*window),
		routers: make(map[string]*window),
		alarm:   alarm,
	}
}

// Check asks whether this attempt may proceed. It does not record anything;
// only a failure is recorded, through Fail.
func (l *Limiter) Check(code, nasID string, now time.Time) Outcome {
	l.mu.Lock()
	defer l.mu.Unlock()

	if w, ok := l.codes[code]; ok {
		if w.count(now, l.limits.PerCodeWindow) >= l.limits.PerCode {
			return BlockedCode
		}
	}
	if w, ok := l.routers[nasID]; ok {
		if w.count(now, l.limits.PerRouterWindow) >= l.limits.PerRouter {
			return BlockedRouter
		}
	}
	return Allowed
}

// Fail records a failed attempt against all three counters.
func (l *Limiter) Fail(code, nasID string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.bump(l.codes, code, now)
	l.bump(l.routers, nasID, now)

	l.global.add(now)
	n := l.global.count(now, l.limits.GlobalWindow)

	switch {
	case n >= l.limits.Global && !l.alarmRaised:
		l.alarmRaised = true
		if l.alarm != nil {
			l.alarm(n)
		}
	case n < l.limits.Global:
		l.alarmRaised = false
	}
}

// Succeed clears the failure count for a code.
//
// Someone who mistyped four times and then got it right should start from
// zero, not stay one mistake away from a lockout.
func (l *Limiter) Succeed(code string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.codes, code)
}

func (l *Limiter) bump(m map[string]*window, key string, now time.Time) {
	w, ok := m[key]
	if !ok {
		w = &window{}
		m[key] = w
	}
	w.add(now)
}

// GlobalFailures is the current count, for the metrics endpoint.
func (l *Limiter) GlobalFailures(now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.global.count(now, l.limits.GlobalWindow)
}

// Sweep drops entries that have aged out.
//
// Without it, every code ever tried stays in memory. A spray attack against
// millions of codes would otherwise be a way to exhaust the server's memory —
// turning the defence into the vulnerability.
func (l *Limiter) Sweep(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for k, w := range l.codes {
		if w.count(now, l.limits.PerCodeWindow) == 0 {
			delete(l.codes, k)
		}
	}
	for k, w := range l.routers {
		if w.count(now, l.limits.PerRouterWindow) == 0 {
			delete(l.routers, k)
		}
	}
	l.global.trim(now, l.limits.GlobalWindow)
}

// Size reports how many entries are held, for metrics and for the sweep test.
func (l *Limiter) Size() (codes, routers int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.codes), len(l.routers)
}
