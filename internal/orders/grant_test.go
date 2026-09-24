package orders_test

import (
	"testing"
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
	"github.com/MohammedMogeab/NetlinkBackend/internal/orders"
)

// These need nothing: no database, no clock, no network. That is the point of
// keeping them pure — this is the arithmetic that decides what a customer gets
// for his money, and it should be cheap enough to test every awkward case.

func i64(v int64) *int64 { return &v }

const (
	gb = int64(1024 * 1024 * 1024)
	mb = int64(1024 * 1024)
)

func TestRemainingIsWhatIsLeft(t *testing.T) {
	got := orders.Remaining(domain.Balance{
		DataEntitled: i64(gb),
		DataUsed:     700 * mb,
		TimeEntitled: i64(3600),
		TimeUsed:     600,
	})

	if got.DataBytes == nil {
		t.Fatal("a limited card came back unlimited")
	}
	if want := gb - 700*mb; *got.DataBytes != want {
		t.Errorf("data left %d, want %d", *got.DataBytes, want)
	}
	if got.TimeSeconds == nil || *got.TimeSeconds != 3000 {
		t.Errorf("time left %v, want 3000", got.TimeSeconds)
	}
}

// Accounting arrives in batches, and the last one can take a card past its
// limit. That is ordinary, not a bug — but the remainder must not go negative,
// or a top-up would silently deduct the overshoot from what was just bought.
func TestOvershootDoesNotEatIntoTheNewPurchase(t *testing.T) {
	got := orders.Remaining(domain.Balance{
		DataEntitled: i64(gb),
		DataUsed:     gb + 50*mb, // 50 MB over
	})

	if got.DataBytes == nil {
		t.Fatal("an exhausted card came back unlimited")
	}
	if *got.DataBytes != 0 {
		t.Errorf("remainder is %d, want 0 — the customer does not owe us the overshoot",
			*got.DataBytes)
	}
}

// An exhausted limit and no limit at all are opposite answers. Returning nil
// for "nothing left" would hand the customer unlimited internet.
func TestNothingLeftIsNotTheSameAsUnlimited(t *testing.T) {
	exhausted := orders.Remaining(domain.Balance{
		DataEntitled: i64(gb),
		DataUsed:     gb,
	})
	if exhausted.DataBytes == nil {
		t.Fatal("a fully used card came back as unlimited")
	}
	if *exhausted.DataBytes != 0 {
		t.Errorf("got %d, want 0", *exhausted.DataBytes)
	}

	unlimited := orders.Remaining(domain.Balance{
		DataEntitled: nil,
		DataUsed:     500 * gb,
	})
	if unlimited.DataBytes != nil {
		t.Error("an unlimited card stopped being unlimited after heavy use")
	}
}

// A customer with 300 MB left who buys 1 GB expects 1.3 GB. The number is on
// his screen before he buys and after, so he will notice.
func TestTopUpAddsToWhatIsLeft(t *testing.T) {
	carried := orders.Grant{DataBytes: i64(300 * mb), TimeSeconds: i64(600), ValiditySeconds: 3 * 86400}
	bought := orders.Grant{DataBytes: i64(gb), TimeSeconds: i64(3600), ValiditySeconds: 30 * 86400}

	got := orders.Add(carried, bought)

	if want := 300*mb + gb; got.DataBytes == nil || *got.DataBytes != want {
		t.Errorf("data %v, want %d", got.DataBytes, want)
	}
	if want := int64(4200); got.TimeSeconds == nil || *got.TimeSeconds != want {
		t.Errorf("time %v, want %d", got.TimeSeconds, want)
	}
	if want := int64(33 * 86400); got.ValiditySeconds != want {
		t.Errorf("validity %d, want %d", got.ValiditySeconds, want)
	}
}

// The one that would be a real complaint: an unlimited customer tops up with a
// small package and ends up capped at the small package's size.
func TestUnlimitedSurvivesATopUp(t *testing.T) {
	unlimited := orders.Grant{DataBytes: nil, TimeSeconds: nil}
	small := orders.Grant{DataBytes: i64(gb), TimeSeconds: i64(3600)}

	if got := orders.Add(unlimited, small); got.DataBytes != nil || got.TimeSeconds != nil {
		t.Errorf("unlimited became %v / %v after topping up", got.DataBytes, got.TimeSeconds)
	}

	// And the other way round: buying unlimited must not be capped by what was
	// left of a limited card.
	if got := orders.Add(small, unlimited); got.DataBytes != nil || got.TimeSeconds != nil {
		t.Errorf("buying unlimited left the customer capped at %v / %v",
			got.DataBytes, got.TimeSeconds)
	}
}

// Speed and timeouts belong to what was bought most recently. card_balances
// says so: "replaced on a top-up by the new package's values".
func TestTheNewPackageDecidesSpeed(t *testing.T) {
	old := orders.Grant{DataBytes: i64(mb), UploadBps: 1_000_000, DownloadBps: 2_000_000,
		SessionTimeoutSeconds: 60, IdleTimeoutSeconds: 30}
	bought := orders.Grant{DataBytes: i64(gb), UploadBps: 5_000_000, DownloadBps: 10_000_000,
		SessionTimeoutSeconds: 7200, IdleTimeoutSeconds: 600}

	got := orders.Add(old, bought)

	if got.UploadBps != 5_000_000 || got.DownloadBps != 10_000_000 {
		t.Errorf("speed came from the old package: %d/%d", got.UploadBps, got.DownloadBps)
	}
	if got.SessionTimeoutSeconds != 7200 || got.IdleTimeoutSeconds != 600 {
		t.Errorf("timeouts came from the old package: %d/%d",
			got.SessionTimeoutSeconds, got.IdleTimeoutSeconds)
	}
}

// nil on a package means "use the server default", and the balance spells that
// 0. Data limits are the opposite — nil there means unlimited — so the two must
// not be converted the same way.
func TestPackageTimeoutsBecomeZeroButLimitsDoNot(t *testing.T) {
	got := orders.FromPackage(catalog.Package{
		DataLimitBytes:        nil, // unlimited
		TimeLimitSeconds:      nil, // unlimited
		ValiditySeconds:       86400,
		SessionTimeoutSeconds: nil, // server default
		IdleTimeoutSeconds:    nil, // server default
	})

	if got.DataBytes != nil || got.TimeSeconds != nil {
		t.Error("an unlimited package stopped being unlimited")
	}
	if got.SessionTimeoutSeconds != 0 || got.IdleTimeoutSeconds != 0 {
		t.Errorf("unset timeouts became %d/%d, want 0",
			got.SessionTimeoutSeconds, got.IdleTimeoutSeconds)
	}
}

func TestExpiryAfterTopUp(t *testing.T) {
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	thirtyDays := 30 * 24 * time.Hour

	t.Run("never activated stays unstarted", func(t *testing.T) {
		// He bought a voucher and has not used it. Starting the clock now would
		// take days he paid for, and validity begins at first login.
		if got := orders.ExpiryAfterTopUp(nil, thirtyDays, now); got != nil {
			t.Errorf("an unused card was given an expiry of %v", got)
		}
	})

	t.Run("active keeps the days it had", func(t *testing.T) {
		old := now.Add(5 * 24 * time.Hour)
		got := orders.ExpiryAfterTopUp(&old, thirtyDays, now)
		if got == nil {
			t.Fatal("an active card lost its expiry")
		}
		if want := old.Add(thirtyDays); !got.Equal(want) {
			t.Errorf("expiry %v, want %v", got, want)
		}
	})

	t.Run("already expired counts from now, not from the past", func(t *testing.T) {
		old := now.Add(-10 * 24 * time.Hour)
		got := orders.ExpiryAfterTopUp(&old, thirtyDays, now)
		if got == nil {
			t.Fatal("no expiry returned")
		}
		if !got.After(now) {
			t.Errorf("expiry %v is in the past; the card was born dead", got)
		}
		if want := now.Add(thirtyDays); !got.Equal(want) {
			t.Errorf("expiry %v, want %v", got, want)
		}
	})
}
