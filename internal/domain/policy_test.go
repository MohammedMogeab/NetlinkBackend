package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// These tests are the test matrix from the architecture report §51, written
// once so the computer runs it on every change instead of a person running it
// by hand before a release.

var (
	now      = time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	routerA  = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	routerB  = uuid.MustParse("22222222-2222-2222-2222-222222222222")
	oneGiB   = int64(1 << 30)
	fiveGiB  = int64(5) << 30
	tenHours = int64(10 * 3600)
)

func ptr[T any](v T) *T { return &v }

// base is a card that should be allowed. Each test changes one thing, so the
// test name always says exactly what is being checked.
func base() Input {
	return Input{
		CardFound: true,
		Card: Card{
			ID:            uuid.New(),
			Status:        CardActive,
			ActivatedAt:   ptr(now.Add(-48 * time.Hour)),
			ExpiresAt:     ptr(now.Add(120 * time.Hour)),
			PackageActive: true,
		},
		Balance: Balance{
			DataEntitled:    ptr(fiveGiB),
			DataUsed:        oneGiB,
			TimeEntitled:    nil, // unlimited connected time
			TimeUsed:        3600,
			ValiditySeconds: 7 * 24 * 3600,
			UploadBps:       2_000_000,
			DownloadBps:     4_000_000,
		},
		RouterID:   routerA,
		Now:        now,
		MaxSession: 24 * time.Hour,
	}
}

func TestEvaluate(t *testing.T) {
	cases := []struct {
		name       string
		in         func() Input
		wantAllow  bool
		wantReason RejectReason
		wantExpire ExpireReason
	}{
		// ─── The happy path ──────────────────────────────────────
		{
			name:      "active card with data left is allowed",
			in:        base,
			wantAllow: true,
		},
		{
			name: "unused card is allowed and activates",
			in: func() Input {
				in := base()
				in.Card.Status = CardUnused
				in.Card.ActivatedAt = nil
				in.Card.ExpiresAt = nil // validity has not started
				return in
			},
			wantAllow: true,
		},

		// ─── Card states ─────────────────────────────────────────
		{
			name: "unknown code is rejected",
			in: func() Input {
				in := base()
				in.CardFound = false
				return in
			},
			wantReason: ReasonUnknownCode,
		},
		{
			name: "disabled card is rejected",
			in: func() Input {
				in := base()
				in.Card.Status = CardDisabled
				return in
			},
			wantReason: ReasonCardDisabled,
		},
		{
			name: "expired card is rejected",
			in: func() Input {
				in := base()
				in.Card.Status = CardExpired
				return in
			},
			wantReason: ReasonCardExpired,
		},
		{
			name: "replaced card is rejected after a top-up",
			in: func() Input {
				in := base()
				in.Card.Status = CardReplaced
				return in
			},
			wantReason: ReasonCardReplaced,
		},
		{
			name: "card is rejected when its package was withdrawn",
			in: func() Input {
				in := base()
				in.Card.PackageActive = false
				return in
			},
			wantReason: ReasonPackageStopped,
		},

		// ─── The three limits ────────────────────────────────────
		{
			name: "no data left is rejected and expires the card",
			in: func() Input {
				in := base()
				in.Balance.DataUsed = fiveGiB
				return in
			},
			wantReason: ReasonNoData,
			wantExpire: ExpiredByData,
		},
		{
			name: "used more than entitled is still rejected, never negative",
			in: func() Input {
				in := base()
				in.Balance.DataUsed = fiveGiB + oneGiB
				return in
			},
			wantReason: ReasonNoData,
			wantExpire: ExpiredByData,
		},
		{
			name: "no connected time left is rejected",
			in: func() Input {
				in := base()
				in.Balance.TimeEntitled = ptr(tenHours)
				in.Balance.TimeUsed = tenHours
				return in
			},
			wantReason: ReasonNoTime,
			wantExpire: ExpiredByTime,
		},
		{
			name: "validity over is rejected",
			in: func() Input {
				in := base()
				in.Card.ExpiresAt = ptr(now.Add(-time.Minute))
				return in
			},
			wantReason: ReasonValidityOver,
			wantExpire: ExpiredByValidity,
		},
		{
			name: "validity exactly now is over",
			in: func() Input {
				in := base()
				in.Card.ExpiresAt = ptr(now)
				return in
			},
			wantReason: ReasonValidityOver,
			wantExpire: ExpiredByValidity,
		},

		// ─── Unlimited — broken in the current system ────────────
		{
			name: "unlimited data is allowed even with heavy use",
			in: func() Input {
				in := base()
				in.Balance.DataEntitled = nil // unlimited
				in.Balance.DataUsed = 500 * oneGiB
				return in
			},
			wantAllow: true,
		},
		{
			name: "zero data entitled really means zero, not unlimited",
			in: func() Input {
				in := base()
				in.Balance.DataEntitled = ptr(int64(0))
				in.Balance.DataUsed = 0
				return in
			},
			wantReason: ReasonNoData,
			wantExpire: ExpiredByData,
		},

		// ─── One session at a time ───────────────────────────────
		{
			name: "card in use at another router is rejected",
			in: func() Input {
				in := base()
				in.Lease = Lease{
					Held:      true,
					RouterID:  routerB,
					ExpiresAt: now.Add(5 * time.Minute),
				}
				return in
			},
			wantReason: ReasonInUseElsewhere,
		},
		{
			name: "reconnecting at the same router is allowed",
			in: func() Input {
				in := base()
				in.Lease = Lease{
					Held:      true,
					RouterID:  routerA,
					ExpiresAt: now.Add(5 * time.Minute),
				}
				return in
			},
			wantAllow: true,
		},
		{
			// The fix for the customer locked out of a card they paid for
			// after a router lost power. The lease expires by itself.
			name: "stale lease from a dead router does not block the customer",
			in: func() Input {
				in := base()
				in.Lease = Lease{
					Held:      true,
					RouterID:  routerB,
					ExpiresAt: now.Add(-time.Second), // already expired
				}
				return in
			},
			wantAllow: true,
		},

		// ─── Order of checks ─────────────────────────────────────
		{
			name: "a disabled card with no data says disabled, not no data",
			in: func() Input {
				in := base()
				in.Card.Status = CardDisabled
				in.Balance.DataUsed = fiveGiB
				return in
			},
			wantReason: ReasonCardDisabled,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Evaluate(tc.in())

			if got.Allow != tc.wantAllow {
				t.Fatalf("Allow = %v, want %v (reason %q)",
					got.Allow, tc.wantAllow, got.Reason)
			}
			if !tc.wantAllow && got.Reason != tc.wantReason {
				t.Errorf("Reason = %q, want %q", got.Reason, tc.wantReason)
			}
			if tc.wantExpire != "" {
				if !got.Expire {
					t.Errorf("Expire = false, want true")
				}
				if got.ExpireReason != tc.wantExpire {
					t.Errorf("ExpireReason = %q, want %q",
						got.ExpireReason, tc.wantExpire)
				}
			}
		})
	}
}

func TestActivateOnlyOnFirstLogin(t *testing.T) {
	in := base()
	in.Card.Status = CardUnused
	in.Card.ActivatedAt = nil
	in.Card.ExpiresAt = nil

	if d := Evaluate(in); !d.Activate {
		t.Error("an unused card must activate on first successful login")
	}

	in = base() // already active
	if d := Evaluate(in); d.Activate {
		t.Error("an already active card must not activate again")
	}
}

func TestDataLimitAttribute(t *testing.T) {
	t.Run("limited package sends what is left", func(t *testing.T) {
		in := base() // 5 GiB entitled, 1 GiB used
		d := Evaluate(in)
		if d.DataLimit == nil {
			t.Fatal("DataLimit is nil, want 4 GiB")
		}
		if want := fiveGiB - oneGiB; *d.DataLimit != want {
			t.Errorf("DataLimit = %d, want %d", *d.DataLimit, want)
		}
	})

	t.Run("unlimited package sends no attribute at all", func(t *testing.T) {
		in := base()
		in.Balance.DataEntitled = nil
		d := Evaluate(in)
		if d.DataLimit != nil {
			t.Errorf("DataLimit = %d, want nil. "+
				"Sending zero would cut the customer off immediately.",
				*d.DataLimit)
		}
	})
}

func TestSessionTimeoutIsTheSmallestLimit(t *testing.T) {
	t.Run("connected time is the smallest", func(t *testing.T) {
		in := base()
		in.Balance.TimeEntitled = ptr(int64(3600))
		in.Balance.TimeUsed = 3000 // 600 seconds left
		in.Card.ExpiresAt = ptr(now.Add(100 * time.Hour))

		if got := Evaluate(in).SessionTimeout; got != 600*time.Second {
			t.Errorf("SessionTimeout = %v, want 10m", got)
		}
	})

	t.Run("validity is the smallest", func(t *testing.T) {
		in := base()
		in.Balance.TimeEntitled = ptr(int64(100 * 3600))
		in.Balance.TimeUsed = 0
		in.Card.ExpiresAt = ptr(now.Add(30 * time.Minute))

		if got := Evaluate(in).SessionTimeout; got != 30*time.Minute {
			t.Errorf("SessionTimeout = %v, want 30m", got)
		}
	})

	t.Run("unlimited package still gets a cap", func(t *testing.T) {
		in := base()
		in.Balance.DataEntitled = nil
		in.Balance.TimeEntitled = nil
		in.Card.ExpiresAt = ptr(now.Add(365 * 24 * time.Hour))
		in.MaxSession = 4 * time.Hour

		if got := Evaluate(in).SessionTimeout; got != 4*time.Hour {
			t.Errorf("SessionTimeout = %v, want 4h. "+
				"The router must always come back to us.", got)
		}
	})

	// Every package decides its own. The right value depends on what the
	// router can enforce by itself.
	t.Run("the package's own setting is used", func(t *testing.T) {
		in := base()
		in.Balance.SessionTimeoutSeconds = 12 * 3600 // a 12-hour package
		in.Card.ExpiresAt = ptr(now.Add(30 * 24 * time.Hour))
		in.MaxSession = 24 * time.Hour

		if got := Evaluate(in).SessionTimeout; got != 12*time.Hour {
			t.Errorf("SessionTimeout = %v, want 12h from the package", got)
		}
	})

	t.Run("two packages get different timeouts", func(t *testing.T) {
		// A limited package: the router holds Mikrotik-Total-Limit and
		// enforces it itself, so a long timeout costs nothing.
		limited := base()
		limited.Balance.SessionTimeoutSeconds = 12 * 3600
		limited.Card.ExpiresAt = ptr(now.Add(30 * 24 * time.Hour))

		// An unlimited package: the router has nothing to enforce, so this
		// is the only control left.
		unlimited := base()
		unlimited.Balance.DataEntitled = nil
		unlimited.Balance.SessionTimeoutSeconds = 2 * 3600
		unlimited.Card.ExpiresAt = ptr(now.Add(30 * 24 * time.Hour))

		if got := Evaluate(limited).SessionTimeout; got != 12*time.Hour {
			t.Errorf("limited package: %v, want 12h", got)
		}
		if got := Evaluate(unlimited).SessionTimeout; got != 2*time.Hour {
			t.Errorf("unlimited package: %v, want 2h", got)
		}
	})

	t.Run("no package setting falls back to the server default", func(t *testing.T) {
		in := base()
		in.Balance.SessionTimeoutSeconds = 0 // not set
		in.Card.ExpiresAt = ptr(now.Add(30 * 24 * time.Hour))
		in.MaxSession = 6 * time.Hour

		if got := Evaluate(in).SessionTimeout; got != 6*time.Hour {
			t.Errorf("SessionTimeout = %v, want the 6h default", got)
		}
	})

	// A package configured with a week-long timeout would let a router stay
	// away for a week. The server ceiling stops that.
	t.Run("a package cannot exceed the server ceiling", func(t *testing.T) {
		in := base()
		in.Balance.SessionTimeoutSeconds = 7 * 24 * 3600 // a week
		in.Card.ExpiresAt = ptr(now.Add(365 * 24 * time.Hour))
		in.MaxSession = 24 * time.Hour

		if got := Evaluate(in).SessionTimeout; got != 24*time.Hour {
			t.Errorf("SessionTimeout = %v, want the 24h ceiling", got)
		}
	})

	// A real limit still wins over the package setting. The router must come
	// back before the customer passes anything.
	t.Run("a real limit beats the package setting", func(t *testing.T) {
		in := base()
		in.Balance.SessionTimeoutSeconds = 12 * 3600
		in.Balance.TimeEntitled = ptr(int64(3600))
		in.Balance.TimeUsed = 3300 // 5 minutes left

		if got := Evaluate(in).SessionTimeout; got != 300*time.Second {
			t.Errorf("SessionTimeout = %v, want 5m — the time left, "+
				"not the package's 12 hours", got)
		}
	})
}

func TestIdleTimeout(t *testing.T) {
	// Without this, a customer who walks away from the cafe leaves the
	// session open and his hours drain for nothing.
	t.Run("sent when the package asks for one", func(t *testing.T) {
		in := base()
		in.Balance.IdleTimeoutSeconds = 900

		if got := Evaluate(in).IdleTimeout; got != 15*time.Minute {
			t.Errorf("IdleTimeout = %v, want 15m", got)
		}
	})

	t.Run("not sent when the package does not set one", func(t *testing.T) {
		in := base()
		in.Balance.IdleTimeoutSeconds = 0

		if got := Evaluate(in).IdleTimeout; got != 0 {
			t.Errorf("IdleTimeout = %v, want 0 so the attribute is omitted", got)
		}
	})

	t.Run("never zero or negative", func(t *testing.T) {
		in := base()
		in.Balance.TimeEntitled = ptr(int64(1))
		in.Balance.TimeUsed = 0

		if got := Evaluate(in).SessionTimeout; got < time.Second {
			t.Errorf("SessionTimeout = %v, must be at least 1s", got)
		}
	})
}

func TestRateLimitIsPassedThrough(t *testing.T) {
	d := Evaluate(base())
	if d.UploadBps != 2_000_000 || d.DownloadBps != 4_000_000 {
		t.Errorf("rate = %d/%d, want 2000000/4000000",
			d.UploadBps, d.DownloadBps)
	}
}
