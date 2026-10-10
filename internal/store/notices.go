package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// The two notifications that are a condition rather than an event.
//
// A purchase happens at a moment, inside a transaction, and the code that
// causes it writes the notification. Running low on data does not happen at a
// moment — it is simply true of a card from some point onwards, and something
// has to go looking.
//
// Which means these are the two that can be said twice, and the reason
// notifications_one_per_card_idx exists. Both queries below are written so the
// insert is the only thing that decides whether the customer hears about it:
// they find every card that currently qualifies, every run, and the unique
// index throws away what has already been said.
//
// That is deliberately the cheap way round. The alternative — tracking what we
// have told whom in the job — is state in two places that can disagree, and
// the way it disagrees is a customer being told eighteen times.
//
// ─── Both queries check the customer asked for it ────────────────────────
//
// users.alert_low_balance and users.alert_expiry. The toggles existed in the
// app from the beginning as useState, then as a device-local preference, and
// neither of those reached this code — so a customer who turned a warning off
// was warned anyway. A preference the acting system cannot see is not a
// preference.
//
// A deleted or suspended account is skipped too. Writing a notification for
// somebody who cannot sign in is a row nobody will ever read, attached to a
// user row that is about to be purged.

// ExpiryNotice is how close to expiry a card has to be.
//
// Three days. Long enough to do something about it in a country where topping
// up can mean walking to a shop, short enough that it is still news. A week
// would arrive while the customer still has data and be ignored.
const ExpiryNotice = 72 * time.Hour

// NoticeCounts is what one sweep said.
type NoticeCounts struct {
	LowBalance int
	Expiring   int
}

// SweepNotices writes the low-balance and expiry notifications that are due.
//
// Returns how many were actually written, which is not how many cards
// qualified: the unique index silently discards a card that has already been
// told. The difference is the point — on a steady system the counts are zero
// most of the time and a spike means something changed.
func (m *Me) SweepNotices(ctx context.Context, now time.Time) (NoticeCounts, error) {
	var out NoticeCounts

	low, err := m.sweepLowBalance(ctx, now)
	if err != nil {
		return out, err
	}
	out.LowBalance = low

	soon, err := m.sweepExpiring(ctx, now)
	if err != nil {
		return out, err
	}
	out.Expiring = soon

	return out, nil
}

// LowBalanceFraction is the default threshold: a tenth of what was granted.
//
// Used when a package does not name its own low_balance_bytes. A number rather
// than a column default, because it applies to the GRANT on the card — which
// on a topped-up card is the remainder carried forward plus the new package,
// not the package's own limit.
const LowBalanceFraction = 10

// sweepLowBalance tells customers whose data is nearly gone.
//
// ─── Where the threshold comes from ──────────────────────────────────────
//
// "Nearly out" is not one number: a tenth of a 100 GB bundle is 10 GB, which
// is not low, and a tenth of 1 GB is 100 MB, which is. So a package may name
// its own figure.
//
// A NULL falls back to a tenth of the grant rather than meaning "never warn".
// That distinction is the whole reason this is a COALESCE and not a filter: a
// backfill reaches only the packages that exist when it runs, so every package
// created afterwards would be NULL — and a forgotten field would silently have
// meant "say nothing", which lands on a customer who runs out with no warning.
//
// An unlimited package needs no special case. data_entitled IS NULL for one,
// and the condition below requires a limit to exist.
//
// ─── Why there is no index for this ──────────────────────────────────────
//
// The condition compares two columns of the same row, so no index can answer
// it and this scans card_balances. That is acceptable at this size and is
// written down here so nobody adds an index that cannot be used.
func (m *Me) sweepLowBalance(ctx context.Context, now time.Time) (int, error) {
	// One statement: find them and insert, so there is no window between
	// deciding and writing, and nothing is held in memory.
	//
	// ON CONFLICT DO NOTHING is what makes this safe to run every fifteen
	// minutes. Without it the same nearly-empty card produces a notification
	// on every run.
	const q = `
		INSERT INTO notifications
			(id, user_id, type, title_ar, title_en, body_ar, body_en,
			 deep_link, card_id)
		SELECT
			gen_random_uuid(), c.owner_user_id, 'lowBalance',
			'بياناتك على وشك الانتهاء',
			'You are nearly out of data',
			'تبقى القليل من البيانات على رمزك. أضف حزمة جديدة قبل أن تنتهي.',
			'There is not much data left on your code. Top up before it runs out.',
			'netlink://cards/' || c.id::text,
			c.id
		FROM cards c
		JOIN card_balances b     ON b.card_id = c.id
		JOIN users u             ON u.id = c.owner_user_id
		LEFT JOIN packages p     ON p.id = c.package_id
		WHERE c.owner_user_id IS NOT NULL
		  AND c.status = 'active'

		  -- What the customer asked for. The toggle on the Settings screen was
		  -- useState for the whole life of the app, then device-local, and
		  -- neither of those reached the thing doing the notifying — so a
		  -- customer who turned this off was told anyway.
		  AND u.alert_low_balance
		  AND u.status = 'active'

		  AND b.data_entitled IS NOT NULL

		  -- Still has something, so this is a warning and not an obituary. A
		  -- card at exactly zero is cut off by the AAA path and told so there;
		  -- "you are nearly out" arriving after that would be absurd.
		  AND (b.data_entitled - b.data_used) > 0

		  AND (b.data_entitled - b.data_used) <=
		      COALESCE(p.low_balance_bytes,
		               GREATEST(b.data_entitled / $1, 1))
		ON CONFLICT DO NOTHING`

	tag, err := m.p.db.Exec(ctx, q, LowBalanceFraction)
	if err != nil {
		return 0, fmt.Errorf("sweep low balances: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// sweepExpiring tells customers whose card is about to run out of days.
//
// Only cards that have been activated. An unused card has no expiry — validity
// starts at the first successful login, so a card in a drawer is not running
// out of anything and telling its owner otherwise would be false.
//
// Deliberately NOT bounded below by now(): a card that expired an hour ago and
// was not yet moved to 'expired' by the login path still deserves the warning,
// because the customer has data they are about to lose access to and no idea.
func (m *Me) sweepExpiring(ctx context.Context, now time.Time) (int, error) {
	const q = `
		INSERT INTO notifications
			(id, user_id, type, title_ar, title_en, body_ar, body_en,
			 deep_link, card_id)
		SELECT
			gen_random_uuid(), c.owner_user_id, 'expiry',
			'حزمتك تنتهي قريبًا',
			'Your plan ends soon',
			'تنتهي صلاحية رمزك قريبًا. أضف حزمة جديدة للاستمرار.',
			'Your code expires soon. Top up to stay connected.',
			'netlink://cards/' || c.id::text,
			c.id
		FROM cards c
		JOIN users u ON u.id = c.owner_user_id
		WHERE c.owner_user_id IS NOT NULL
		  AND c.status = 'active'
		  AND u.alert_expiry
		  AND u.status = 'active'
		  AND c.expires_at IS NOT NULL
		  AND c.expires_at <= $1
		ON CONFLICT DO NOTHING`

	tag, err := m.p.db.Exec(ctx, q, now.Add(ExpiryNotice))
	if err != nil {
		return 0, fmt.Errorf("sweep expiring cards: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// NotifyAccount writes a notification with no card attached.
//
// For promo and system, which are about the account or about nothing and may
// repeat freely — notifications_one_per_card_idx is partial on card_id, so
// these are never deduplicated.
//
// Exported and taking the pool, unlike Notify, because the things that produce
// these have no transaction of their own: an administrator announcing
// maintenance is not inside anything.
func (m *Me) NotifyAccount(ctx context.Context, userID uuid.UUID,
	kind, titleAr, titleEn, bodyAr, bodyEn string) error {

	switch kind {
	case "promo", "system":
	default:
		return fmt.Errorf("%w: %q is not an account-level notification type; "+
			"the others are about a card and must go through Notify", ErrInvalid, kind)
	}

	return m.Notify(ctx, m.p.db, NewNotification{
		UserID:  userID,
		Type:    kind,
		TitleAr: titleAr,
		TitleEn: titleEn,
		BodyAr:  bodyAr,
		BodyEn:  bodyEn,
	})
}
