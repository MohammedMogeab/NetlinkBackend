// Package orders turns a purchase into internet a customer can use.
//
// Two things happen here and they are worth separating in your head:
//
//	buying      an order, a price, a payment
//	fulfilling  a card with a code, and what that code is entitled to
//
// The first is bookkeeping. The second is the product.
package orders

import (
	"time"

	"github.com/MohammedMogeab/NetlinkBackend/internal/catalog"
	"github.com/MohammedMogeab/NetlinkBackend/internal/domain"
)

// Grant is what one purchase adds to a card.
//
// nil means unlimited, everywhere, for the same reason it does in the database
// and in domain.Balance: zero and unlimited are different answers and a single
// int64 cannot hold both. A package with no data limit is not a package with a
// data limit of zero.
type Grant struct {
	DataBytes       *int64 // nil = unlimited
	TimeSeconds     *int64 // nil = unlimited
	ValiditySeconds int64  // always set; a card always expires eventually

	// Carried from the package, because card_balances keeps them so that the
	// login query reads one row and never joins back to packages.
	UploadBps             int64
	DownloadBps           int64
	SessionTimeoutSeconds int64
	IdleTimeoutSeconds    int64
}

// Unlimited reports whether this grant has no data limit.
func (g Grant) Unlimited() bool { return g.DataBytes == nil }

// FromPackage is what a customer gets for buying one package, once.
//
// The two timeouts are *int64 on a package and int64 on a balance, and the
// difference is deliberate rather than an oversight to paper over. On a package
// nil means "not set, use the server default"; on a balance that same idea is
// spelled 0, because domain.Balance says so: "0 means use the server default".
// Converting here keeps that translation in one place instead of at every
// reader.
//
// Data and time limits are NOT translated that way. There nil means unlimited,
// and flattening it to 0 would turn an unlimited package into one that grants
// nothing at all.
func FromPackage(p catalog.Package) Grant {
	return Grant{
		DataBytes:             p.DataLimitBytes,
		TimeSeconds:           p.TimeLimitSeconds,
		ValiditySeconds:       p.ValiditySeconds,
		UploadBps:             p.UploadBps,
		DownloadBps:           p.DownloadBps,
		SessionTimeoutSeconds: orZero(p.SessionTimeoutSeconds),
		IdleTimeoutSeconds:    orZero(p.IdleTimeoutSeconds),
	}
}

func orZero(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

// Remaining is what is left on a card, and therefore what a top-up must carry
// over to the new one.
//
// A customer who has 300 MB left and buys another gigabyte expects 1.3 GB, not
// 1 GB. Losing the remainder is taking something he paid for, and he will
// notice: the number is on his screen before he buys and after.
//
// Used is subtracted here rather than carried separately because the new card
// starts at zero used. Carrying both would mean the new card's "used" counted
// traffic that happened on a different code, and every report would have to
// know that.
func Remaining(b domain.Balance) Grant {
	g := Grant{
		UploadBps:             b.UploadBps,
		DownloadBps:           b.DownloadBps,
		SessionTimeoutSeconds: b.SessionTimeoutSeconds,
		IdleTimeoutSeconds:    b.IdleTimeoutSeconds,
	}

	// nil stays nil: unlimited minus anything used is still unlimited.
	if b.DataEntitled != nil {
		g.DataBytes = remainder(*b.DataEntitled, b.DataUsed)
	}
	if b.TimeEntitled != nil {
		g.TimeSeconds = remainder(*b.TimeEntitled, b.TimeUsed)
	}

	return g
}

// remainder is what is left, or nil if nothing is.
//
// Returning nil for an exhausted limit would mean unlimited, which is the
// opposite. So this returns a pointer to zero, and callers must treat "zero
// left" and "no limit" as the different things they are. The int64 it points
// at is deliberately never nil here.
func remainder(entitled, used int64) *int64 {
	left := entitled - used
	if left < 0 {
		// Overshoot. Accounting arrives in batches and the last one can take a
		// card past its limit, so this is ordinary rather than a bug. The
		// customer does not owe us the overshoot; he gets nothing extra.
		left = 0
	}
	return &left
}

// Add combines a carried-forward remainder with a freshly bought package.
//
// Unlimited absorbs: nil plus anything is nil. That is what the schema comment
// on card_entitlements says — "Unlimited (NULL) plus anything is still
// unlimited" — and it is the only answer that is not a downgrade. A customer
// holding an unlimited card who buys a 1 GB top-up must not end up capped at
// 1 GB, which is what adding would give if nil were treated as zero.
//
// The speed and timeout settings come from the NEW package, not the old one.
// They are properties of what was just bought, and the customer bought the new
// one most recently. card_balances says the same: "replaced on a top-up by the
// new package's values".
func Add(carried, bought Grant) Grant {
	out := Grant{
		ValiditySeconds:       carried.ValiditySeconds + bought.ValiditySeconds,
		UploadBps:             bought.UploadBps,
		DownloadBps:           bought.DownloadBps,
		SessionTimeoutSeconds: bought.SessionTimeoutSeconds,
		IdleTimeoutSeconds:    bought.IdleTimeoutSeconds,
	}

	if carried.DataBytes != nil && bought.DataBytes != nil {
		sum := *carried.DataBytes + *bought.DataBytes
		out.DataBytes = &sum
	}
	if carried.TimeSeconds != nil && bought.TimeSeconds != nil {
		sum := *carried.TimeSeconds + *bought.TimeSeconds
		out.TimeSeconds = &sum
	}

	return out
}

// ExpiryAfterTopUp is when the replacement card should die.
//
// Three cases, and the middle one is the one that would be got wrong:
//
//	never activated     nil — the clock has not started, and must not start
//	                    because the customer bought a voucher and has not
//	                    used it. Validity begins at first login.
//	active              the old expiry plus the new validity. He keeps the
//	                    days he already had.
//	already expired     now plus the new validity. Adding to a date in the
//	                    past would produce an expiry that has already
//	                    happened, and a card born dead.
func ExpiryAfterTopUp(oldExpiry *time.Time, extra time.Duration, now time.Time) *time.Time {
	if oldExpiry == nil {
		return nil
	}

	from := *oldExpiry
	if from.Before(now) {
		from = now
	}

	out := from.Add(extra)
	return &out
}
