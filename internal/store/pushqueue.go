package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// The queue of notifications that have not reached a phone yet.
//
// A notification row is the record and the bell reads it. This is the tap on
// the shoulder, for the case the bell cannot cover: the app is closed, and
// the two warnings that matter most are the ones that need acting on BEFORE
// the customer next opens anything.
//
// ─── Why the queue is a NULL column and not a table ──────────────────────
//
// notifications.pushed_at IS NULL is the whole queue. An outbox table would
// be a second list that has to be kept in step with the notifications it
// describes, and the way two lists drift is a customer getting the same push
// twice, or never.

// Pushable is one notification, with the devices to send it to.
type Pushable struct {
	ID     uuid.UUID
	UserID uuid.UUID

	Title string
	Body  string

	DeepLink string

	// Tokens is every live token this customer has. A person with a phone and
	// a tablet gets it on both, which is what they expect — and the record of
	// which device saw it first is not worth keeping.
	Tokens []string
}

// PendingPushes returns notifications nobody has been pushed about yet.
//
// ─── Why unpushed notifications with no device are claimed too ───────────
//
// A customer with no app installed still gets notification ROWS written —
// the bell is correct for them the day they install it. They must not sit in
// this queue for ever, so they come back with no tokens and the caller marks
// them pushed with a reason. Leaving them would mean the queue grows by
// every notification for every customer who never installed the app.
func (m *Me) PendingPushes(ctx context.Context, locale string, limit int) ([]Pushable, error) {
	if limit <= 0 {
		limit = 50
	}

	// Oldest first. A backlog should drain in the order it arrived, or the
	// customer who has been waiting longest waits longest — the same reason
	// the support queue is read this way round.
	const q = `
		SELECT n.id, n.user_id,
		       CASE WHEN $1 = 'en' THEN n.title_en ELSE n.title_ar END,
		       CASE WHEN $1 = 'en' THEN n.body_en  ELSE n.body_ar  END,
		       COALESCE(n.deep_link, ''),
		       COALESCE(
		           array_agg(d.push_token) FILTER (WHERE d.push_token IS NOT NULL),
		           '{}'
		       )
		FROM notifications n
		JOIN users u ON u.id = n.user_id
		LEFT JOIN devices d
		       ON d.user_id = n.user_id
		      AND d.push_token IS NOT NULL
		WHERE n.pushed_at IS NULL
		  AND u.status = 'active'
		GROUP BY n.id, n.user_id, n.title_en, n.title_ar, n.body_en, n.body_ar,
		         n.deep_link, n.created_at
		ORDER BY n.created_at
		LIMIT $2`

	rows, err := m.p.db.Query(ctx, q, localeKey(locale), limit)
	if err != nil {
		return nil, fmt.Errorf("read the push queue: %w", err)
	}
	defer rows.Close()

	out := []Pushable{}
	for rows.Next() {
		var p Pushable
		if err := rows.Scan(&p.ID, &p.UserID, &p.Title, &p.Body,
			&p.DeepLink, &p.Tokens); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MarkPushed records that a notification has been handed to the push service.
//
// reason is empty on success and names the failure otherwise. Set either way:
// a notification nobody could receive must not be retried for ever against a
// token that will never work again.
func (m *Me) MarkPushed(ctx context.Context, id uuid.UUID, at time.Time,
	reason string) error {

	const q = `
		UPDATE notifications
		SET pushed_at = $2, push_failed_reason = NULLIF($3, '')
		WHERE id = $1 AND pushed_at IS NULL`

	if _, err := m.p.db.Exec(ctx, q, id, at, reason); err != nil {
		return fmt.Errorf("mark pushed: %w", err)
	}
	return nil
}

// RetirePushToken stops using a token the push service says is dead.
//
// DeviceNotRegistered means the app was uninstalled, its data was cleared, or
// the store reissued the token. It will never work again, and continuing to
// send to it is a failure on every notification for that customer for ever.
//
// The DEVICE row stays. It is the customer's own record of a phone that
// signed in and is what GET /me/devices lists; deleting it would make a
// sign-out look like it never happened. Only the token goes, with the date,
// so "this phone has no token" and "this phone never had one" stay apart.
func (m *Me) RetirePushToken(ctx context.Context, token string, at time.Time) error {
	const q = `
		UPDATE devices
		SET push_token = NULL, push_token_invalid_at = $2
		WHERE push_token = $1`

	if _, err := m.p.db.Exec(ctx, q, token, at); err != nil {
		return fmt.Errorf("retire push token: %w", err)
	}
	return nil
}

// SetPushToken attaches a push token to one of this customer's devices.
//
// ─── Why this is not part of sign-in ─────────────────────────────────────
//
// The device is registered at sign-in, and devices.push_token has been a
// column since migration 0007 that nothing ever filled. The obvious fix is
// to send the token with the sign-in — and it is wrong, because getting one
// means asking for notification permission, and a system prompt during
// sign-in, before the customer knows what the app is, is the prompt people
// refuse. On Android 13 and later a refusal is close to permanent.
//
// So the app signs in first, asks later, and calls this.
//
// Scoped by user AND installation. A token is for one physical phone, and
// writing it against the wrong row would send this customer's warnings to
// somebody else's handset.
func (m *Me) SetPushToken(ctx context.Context, userID uuid.UUID,
	installationID, token string) error {

	const q = `
		UPDATE devices
		SET push_token = NULLIF($3, ''),
		    push_token_invalid_at = NULL,
		    last_active_at = now()
		WHERE user_id = $1 AND installation_id = $2`

	tag, err := m.p.db.Exec(ctx, q, userID, installationID, token)
	if err != nil {
		return fmt.Errorf("set push token: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// No device row for this installation. The app registers one at
		// sign-in, so this means the two disagree about which phone this is —
		// worth refusing rather than silently doing nothing, because the
		// symptom otherwise is "push never arrives" with no explanation.
		return ErrNoSuchRow
	}
	return nil
}
