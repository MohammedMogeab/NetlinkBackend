package store

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Me is everything the signed-in customer reads about themselves.
//
// One store rather than spreading these across Auth and Cards, because they
// share a single rule that is easier to keep when the queries sit together:
// every one of them is scoped by the user id from the token, and none of them
// takes a user id from the request. The same rule internal/store/portal.go
// keeps for operators, for the same reason — a route that accepts "whose?" as
// a parameter is a route somebody will eventually pass a stranger's id to.
type Me struct{ p *Postgres }

func (p *Postgres) Me() *Me { return &Me{p: p} }

// ErrNoSuchRow is "you asked for something of yours that is not there".
//
// Deliberately one error for "does not exist" and "belongs to somebody else".
// Telling them apart would let a caller walk uuids and learn which ones are
// real, and the honest answer to both is the same: not yours, not here.
var ErrNoSuchRow = errors.New("not found")

// ─── The profile ─────────────────────────────────────────────────────────

// Profile is the account as its owner sees it.
//
// Shaped to the app's ApiUser (src/shared/api/contract.ts) rather than to the
// users table, because this is a read model and the app is its only reader.
type Profile struct {
	// Avatar is the re-encoded JPEG, or nil when there is none.
	//
	// Read on the same query as the rest of the profile rather than from an
	// endpoint of its own. GET /me runs on every cold start, and the comment
	// on alertsResponse already argues the case: a second round trip is a
	// second thing that can fail, in an app whose customers are frequently on
	// no connection at all. Six kilobytes on a query that was happening
	// anyway is cheaper than a request that was not.
	Avatar []byte

	ID        uuid.UUID
	Phone     string
	FullName  string
	Email     string
	Role      string
	Locale    string
	Region    string
	CreatedAt time.Time

	// Supplier only, and null for everybody else. These were accepted at
	// registration and dropped on the floor until migration 0022.
	BusinessName string
	City         string

	// Set while an account deletion is pending. The app does not read it yet;
	// it is here so a support question — "he says he deleted it, did he?" —
	// has an answer that is not a database shell.
	DeletionScheduledFor *time.Time

	// What the customer asked to be told about.
	//
	// On the profile rather than on a settings route of their own, because the
	// app reads this on every cold start anyway and a second round trip to
	// learn three booleans would be a second thing that can fail on a bad
	// connection. notice.sweep is the only reader that matters.
	AlertLowBalance bool
	AlertExpiry     bool
	AlertPromotions bool
}

const profileColumns = `
	id, phone_e164, full_name, COALESCE(email, ''), role, locale,
	COALESCE(region, ''), created_at,
	COALESCE(business_name, ''), COALESCE(city, ''),
	deletion_scheduled_for,
	alert_low_balance, alert_expiry, alert_promotions`

// The same list with the avatar joined on.
//
// Separate, because RETURNING cannot see a joined table and UpdateProfile
// uses profileColumns in exactly that position.
const profileColumnsWithAvatar = profileColumns + `, a.bytes`

func scanProfile(row pgx.Row) (Profile, error) {
	var p Profile
	err := row.Scan(&p.ID, &p.Phone, &p.FullName, &p.Email, &p.Role, &p.Locale,
		&p.Region, &p.CreatedAt, &p.BusinessName, &p.City,
		&p.DeletionScheduledFor,
		&p.AlertLowBalance, &p.AlertExpiry, &p.AlertPromotions)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNoSuchRow
	}
	return p, err
}

func scanProfileWithAvatar(row pgx.Row) (Profile, error) {
	var p Profile
	err := row.Scan(&p.ID, &p.Phone, &p.FullName, &p.Email, &p.Role, &p.Locale,
		&p.Region, &p.CreatedAt, &p.BusinessName, &p.City,
		&p.DeletionScheduledFor,
		&p.AlertLowBalance, &p.AlertExpiry, &p.AlertPromotions,
		&p.Avatar)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNoSuchRow
	}
	return p, err
}

// Profile reads the signed-in account.
//
// This is the query GET /me runs, and GET /me is what the app calls on every
// cold start to decide whether it is still signed in. It is therefore on the
// path of every single app launch, which is why it is one row by primary key
// and nothing else.
func (m *Me) Profile(ctx context.Context, userID uuid.UUID) (Profile, error) {
	q := `SELECT ` + profileColumnsWithAvatar + ` FROM users
	      LEFT JOIN user_avatars a ON a.user_id = users.id
	      WHERE users.id = $1 AND status <> 'deleted'`
	return scanProfileWithAvatar(m.p.db.QueryRow(ctx, q, userID))
}

// ProfilePatch is what the profile screen may change.
//
// Pointers, so "not sent" and "sent as empty" are different requests. The app
// clears an email by sending "", and a nil here must leave it alone — one type
// that cannot express the difference would make every save overwrite every
// field with whatever the screen happened to be holding.
type ProfilePatch struct {
	FullName     *string
	Email        *string
	Locale       *string
	BusinessName *string
	City         *string

	// Pointers, like everything else here, so "not mentioned" and "set to
	// false" are different. A plain bool would make every PATCH that did not
	// mention alerts silently turn all three off.
	AlertLowBalance *bool
	AlertExpiry     *bool
	AlertPromotions *bool
}

// UpdateProfile applies a patch and returns the account as it now stands.
//
// Phone is not here on purpose. Changing it re-identifies the account and has
// to go through an OTP, which the app already knows — EditProfileScreen shows
// the field as read-only and says so. Role is not here for the obvious reason.
func (m *Me) UpdateProfile(ctx context.Context, userID uuid.UUID, patch ProfilePatch) (Profile, error) {
	// COALESCE against the parameter rather than building the SET list in Go.
	// One statement, one plan, and no string concatenation anywhere near a
	// write. An empty string is a real value and must survive, so email and
	// the two supplier fields are NULLIF'd to nothing only when the caller
	// meant to clear them — which they signal by sending "".
	const q = `
		UPDATE users SET
			full_name     = COALESCE($2, full_name),
			email         = CASE WHEN $3::text IS NULL THEN email
			                     ELSE NULLIF($3, '') END,
			locale        = COALESCE($4, locale),
			business_name = CASE WHEN $5::text IS NULL THEN business_name
			                     ELSE NULLIF($5, '') END,
			city          = CASE WHEN $6::text IS NULL THEN city
			                     ELSE NULLIF($6, '') END,

			alert_low_balance = COALESCE($7, alert_low_balance),
			alert_expiry      = COALESCE($8, alert_expiry),
			alert_promotions  = COALESCE($9, alert_promotions),

			updated_at    = now()
		WHERE id = $1 AND status <> 'deleted'
		RETURNING ` + profileColumns

	if _, err := scanProfile(m.p.db.QueryRow(ctx, q, userID,
		patch.FullName, patch.Email, patch.Locale, patch.BusinessName, patch.City,
		patch.AlertLowBalance, patch.AlertExpiry, patch.AlertPromotions)); err != nil {
		return Profile{}, err
	}

	// Read back through Profile so the answer carries the avatar.
	//
	// RETURNING cannot reach the joined table, and a response without the
	// avatar would make the photo vanish from the screen every time somebody
	// saved their name — a bug that looks like the upload failed.
	return m.Profile(ctx, userID)
}

// ─── The avatar ──────────────────────────────────────────────────────────

// SetAvatar stores the re-encoded image, replacing whatever was there.
//
// The bytes are expected to be the encoder's output and not the customer's
// upload. See internal/api for where that happens and why.
func (m *Me) SetAvatar(ctx context.Context, userID uuid.UUID, jpeg []byte) error {
	const q = `
		INSERT INTO user_avatars (user_id, content_type, bytes, updated_at)
		VALUES ($1, 'image/jpeg', $2, now())
		ON CONFLICT (user_id) DO UPDATE
		   SET bytes      = EXCLUDED.bytes,
		       updated_at = now()`
	_, err := m.p.db.Exec(ctx, q, userID, jpeg)
	return err
}

// DeleteAvatar removes it. Removing one that is not there is not an error:
// the caller asked for a state, and that state is the one that results.
func (m *Me) DeleteAvatar(ctx context.Context, userID uuid.UUID) error {
	_, err := m.p.db.Exec(ctx, `DELETE FROM user_avatars WHERE user_id = $1`, userID)
	return err
}

// ─── Devices ─────────────────────────────────────────────────────────────

// Device is one phone that has signed in.
type Device struct {
	ID           uuid.UUID
	Name         string
	Platform     string
	LastActiveAt time.Time
}

// Devices lists what has signed into this account, most recent first.
//
// Only devices with a live session. A device row survives sign-out — it is
// keyed on the installation so a reinstall does not pile up entries — so
// listing the table directly would show phones the customer signed out of
// months ago and invite them to "sign out" something already gone.
func (m *Me) Devices(ctx context.Context, userID uuid.UUID) ([]Device, error) {
	const q = `
		SELECT d.id, COALESCE(d.name, ''), COALESCE(d.platform, ''),
		       d.last_active_at
		FROM devices d
		WHERE d.user_id = $1
		  AND EXISTS (
		      SELECT 1 FROM refresh_tokens rt
		      WHERE rt.device_id = d.id
		        AND rt.revoked_at IS NULL
		        AND rt.expires_at > now()
		  )
		ORDER BY d.last_active_at DESC`

	rows, err := m.p.db.Query(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.Name, &d.Platform, &d.LastActiveAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SignOutDevice ends every session belonging to one device.
//
// The device row is left alone. It is keyed on the installation, so deleting
// it would only mean the next sign-in from the same phone creates a new one
// and the customer's list grows a duplicate.
//
// Scoped by user_id in the same statement as the device id: without it, a
// valid token plus somebody else's device uuid signs a stranger out of their
// account.
func (m *Me) SignOutDevice(ctx context.Context, userID, deviceID uuid.UUID) error {
	const q = `
		UPDATE refresh_tokens rt
		   SET revoked_at = now(), revoked_by = 'device_removed'
		  FROM devices d
		 WHERE d.id = rt.device_id
		   AND d.id = $2
		   AND d.user_id = $1
		   AND rt.user_id = $1
		   AND rt.revoked_at IS NULL`

	tag, err := m.p.db.Exec(ctx, q, userID, deviceID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// Either not their device, or it had no live session. Both are
		// ErrNoSuchRow: see the note on the error.
		return ErrNoSuchRow
	}
	return nil
}

// ─── Deleting the account ────────────────────────────────────────────────

// DeletionGrace is how long an account sits before it is actually purged.
//
// Thirty days because that is what the app already tells the customer:
// EditProfileScreen's comment reads "Opens a 30-day window rather than
// deleting outright, then signs out. Signing back in during that window
// cancels it." Changing this number changes a promise already on the screen.
const DeletionGrace = 30 * 24 * time.Hour

// RequestDeletion opens the window and returns when it closes.
//
// Idempotent: asking twice does not push the date further out. A customer who
// taps the button, is signed out, signs back in — which cancels it — and taps
// again gets a fresh window, which is correct. One who taps it twice in the
// same second does not get sixty days.
func (m *Me) RequestDeletion(ctx context.Context, userID uuid.UUID, now time.Time) (time.Time, error) {
	const q = `
		UPDATE users
		   SET deletion_requested_at  = COALESCE(deletion_requested_at, $2),
		       deletion_scheduled_for = COALESCE(deletion_scheduled_for, $3),
		       updated_at             = now()
		 WHERE id = $1 AND status <> 'deleted'
		 RETURNING deletion_scheduled_for`

	var when time.Time
	err := m.p.db.QueryRow(ctx, q, userID, now, now.Add(DeletionGrace)).Scan(&when)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrNoSuchRow
	}
	return when, err
}

// CancelDeletion clears a pending deletion and says whether there was one.
//
// Called from Login. Signing in is how a customer takes it back, which is the
// behaviour the app describes and the least surprising one: somebody who
// returns to an account they asked to delete has changed their mind, and
// making them find a button to say so would be a trap.
//
// The boolean exists so the caller can log it. An account coming back from the
// brink is worth a line.
func (m *Me) CancelDeletion(ctx context.Context, userID uuid.UUID) (bool, error) {
	const q = `
		UPDATE users
		   SET deletion_requested_at = NULL, deletion_scheduled_for = NULL,
		       updated_at = now()
		 WHERE id = $1 AND deletion_scheduled_for IS NOT NULL`

	tag, err := m.p.db.Exec(ctx, q, userID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// PurgeDue anonymises every account whose window has closed, and says how many.
//
// Anonymised, not deleted. A row removed outright would take its orders and
// cards with it — orders.user_id and cards.owner_user_id both reference users
// — and those are money and traffic we are required to be able to account for.
// What a customer is actually asking for is that their name and number stop
// being held, and that is what this removes.
//
// The phone is replaced rather than nulled because the column is NOT NULL,
// UNIQUE and CHECKed against an E.164 pattern. It comes from
// purged_account_seq: +99 is not a dialable country code, so the result passes
// the pattern, can never collide with a real number, and leaves the person's
// actual number free to register again — which a row still holding it would
// not.
//
// The first attempt at this built the replacement out of the uuid and was
// rejected outright by users_phone_e164, because '+0…' fails the leading
// [1-9] and a 32-character hex string is not fifteen digits. The constraint
// caught it; see migration 0022 for why a sequence and not a derivation.
func (m *Me) PurgeDue(ctx context.Context, now time.Time) (int64, error) {
	const q = `
		UPDATE users SET
			status        = 'deleted',
			full_name     = 'Deleted account',
			phone_e164    = '+99' || lpad(nextval('purged_account_seq')::text, 12, '0'),
			phone_hash    = sha256(id::text::bytea),
			email         = NULL,
			business_name = NULL,
			city          = NULL,
			password_hash = '',
			deletion_requested_at  = NULL,
			deletion_scheduled_for = NULL,
			updated_at    = now()
		WHERE deletion_scheduled_for IS NOT NULL
		  AND deletion_scheduled_for <= $1
		  AND status <> 'deleted'`

	tag, err := m.p.db.Exec(ctx, q, now)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// RevokeEverySession ends all of a user's sessions. Used when the account is
// purged, and by the deletion request so the phone does not keep a live token
// into a window the customer thinks has closed the account.
func (m *Me) RevokeEverySession(ctx context.Context, userID uuid.UUID, reason string) error {
	const q = `UPDATE refresh_tokens SET revoked_at = now(), revoked_by = $2
	           WHERE user_id = $1 AND revoked_at IS NULL`
	_, err := m.p.db.Exec(ctx, q, userID, reason)
	return err
}

// ─── Transactions ────────────────────────────────────────────────────────

// Transaction is one line in the activity list.
//
// Built from orders, because an order is the only thing in this system that
// moves a customer's money. Usage is deliberately not a transaction here: the
// app's own type allows it, but a row per fifteen-minute usage flush would
// bury the three purchases a customer actually wants to find, and the card
// screen already shows what has been consumed.
type Transaction struct {
	ID          uuid.UUID
	Type        string // purchase | topup | refund
	Title       string
	Subtitle    string
	AmountMinor int64
	Currency    string
	Status      string // completed | pending | failed
	OrderID     uuid.UUID
	CardID      *uuid.UUID
	CreatedAt   time.Time
}

const transactionColumns = `
	o.id,
	CASE WHEN o.status = 'refunded' THEN 'refund'
	     WHEN o.is_top_up           THEN 'topup'
	     ELSE 'purchase' END                                   AS type,
	COALESCE(pk.name ->> $2, pk.name ->> 'en', pk.name ->> 'ar', '') AS title,
	o.payment_method,
	o.total_minor, o.currency,
	CASE WHEN o.status IN ('fulfilled', 'refunded')    THEN 'completed'
	     WHEN o.status IN ('failed', 'cancelled')      THEN 'failed'
	     ELSE 'pending' END                                    AS status,
	c.id                                                       AS card_id,
	o.created_at`

const transactionFrom = `
	FROM orders o
	LEFT JOIN packages pk
	       ON pk.id = COALESCE(o.package_id,
	                           '11111111-1111-4111-8111-111111111111'::uuid)
	LEFT JOIN cards c ON c.issued_by_order_id = o.id`

func scanTransaction(row pgx.Row) (Transaction, error) {
	var t Transaction
	err := row.Scan(&t.ID, &t.Type, &t.Title, &t.Subtitle, &t.AmountMinor,
		&t.Currency, &t.Status, &t.CardID, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transaction{}, ErrNoSuchRow
	}
	t.OrderID = t.ID
	return t, err
}

// Transactions lists what this customer has bought, newest first.
//
// Keyset paging on (created_at, id), not OFFSET. Two orders can share a
// millisecond, so the id breaks the tie and makes the order total — without it
// a row can appear on two pages or on none, which in a list about money is the
// kind of bug that gets reported as "it charged me twice".
func (m *Me) Transactions(ctx context.Context, userID uuid.UUID, locale string,
	cursor string, limit int) ([]Transaction, string, error) {

	limit = clampPageSize(limit)

	after, afterID, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}

	// One row more than asked for, so "is there a next page" is answered by
	// the query rather than by a second count.
	q := `SELECT ` + transactionColumns + transactionFrom + `
		WHERE o.user_id = $1
		  AND ($3::timestamptz IS NULL
		       OR (o.created_at, o.id) < ($3, $4))
		ORDER BY o.created_at DESC, o.id DESC
		LIMIT $5`

	var (
		cur *time.Time
		cid *uuid.UUID
	)
	if !after.IsZero() {
		cur, cid = &after, &afterID
	}

	rows, err := m.p.db.Query(ctx, q, userID, localeKey(locale), cur, cid, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	out := []Transaction{}
	for rows.Next() {
		t, err := scanTransaction(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = encodeCursor(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

// Transaction reads one, scoped to its owner.
func (m *Me) Transaction(ctx context.Context, userID, id uuid.UUID, locale string) (Transaction, error) {
	q := `SELECT ` + transactionColumns + transactionFrom + `
	      WHERE o.user_id = $1 AND o.id = $3`
	return scanTransaction(m.p.db.QueryRow(ctx, q, userID, localeKey(locale), id))
}

// ─── Notifications ───────────────────────────────────────────────────────

type Notification struct {
	ID        uuid.UUID
	Type      string
	Title     string
	Body      string
	Read      bool
	DeepLink  string
	CreatedAt time.Time
}

// NewNotification is one to write. Both languages are required: a row with
// only Arabic renders as an empty line for a customer reading in English, and
// nothing in the type system would have caught it.
type NewNotification struct {
	UserID  uuid.UUID
	Type    string
	TitleAr string
	TitleEn string
	BodyAr  string
	BodyEn  string

	// CardID makes this notification deduplicated: one of each type per card,
	// ever. Set it for anything that is a condition rather than an event —
	// lowBalance and expiry — or a nightly check will say the same thing every
	// night.
	//
	// Leave it as the zero uuid for promo and system, which are about the
	// account or about nothing and may repeat freely.
	CardID uuid.UUID

	DeepLink string
}

// Execer is a pool or a transaction.
//
// Its own interface rather than widening store.Querier, which is a read shape
// — Query and QueryRow — used by the statement code. Adding Exec to it would
// hand a write method to every caller that only ever meant to read.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Notify writes one notification.
//
// Takes an Execer so it can join the transaction that caused it. A purchase
// notification written outside the transaction that issued the card is a
// notification that can exist for a card that does not.
//
// ─── Why the duplicate is not an error ───────────────────────────────────
//
// ON CONFLICT DO NOTHING against notifications_one_per_card_idx, which allows
// one notification of each type per card. That matters for the two types that
// are a CONDITION rather than an event: a job looking for cards running low
// finds the same card every time it runs, and without this the customer gets
// told every fifteen minutes until they top up.
//
// Swallowed rather than returned, because the caller's correct response to it
// is always "fine, carry on" — and a job that had to distinguish "already
// said" from "could not say" would end up ignoring both.
//
// A notification with no card_id is never deduplicated. promo and system are
// about the account or about nothing, and there can be any number of them.
func (m *Me) Notify(ctx context.Context, q Execer, n NewNotification) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}

	const ins = `
		INSERT INTO notifications
			(id, user_id, type, title_ar, title_en, body_ar, body_en,
			 deep_link, card_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9)
		ON CONFLICT DO NOTHING`

	var cardID *uuid.UUID
	if n.CardID != uuid.Nil {
		cardID = &n.CardID
	}

	_, err = q.Exec(ctx, ins, id, n.UserID, n.Type,
		n.TitleAr, n.TitleEn, n.BodyAr, n.BodyEn, n.DeepLink, cardID)
	return err
}

func (m *Me) Notifications(ctx context.Context, userID uuid.UUID, locale string,
	cursor string, limit int) ([]Notification, string, error) {

	limit = clampPageSize(limit)

	after, afterID, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}

	q := `
		SELECT id, type,
		       CASE WHEN $2 = 'en' THEN title_en ELSE title_ar END,
		       CASE WHEN $2 = 'en' THEN body_en  ELSE body_ar  END,
		       read_at IS NOT NULL, COALESCE(deep_link, ''), created_at
		FROM notifications
		WHERE user_id = $1
		  AND ($3::timestamptz IS NULL OR (created_at, id) < ($3, $4))
		ORDER BY created_at DESC, id DESC
		LIMIT $5`

	var (
		cur *time.Time
		cid *uuid.UUID
	)
	if !after.IsZero() {
		cur, cid = &after, &afterID
	}

	rows, err := m.p.db.Query(ctx, q, userID, localeKey(locale), cur, cid, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	out := []Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Body, &n.Read,
			&n.DeepLink, &n.CreatedAt); err != nil {
			return nil, "", err
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = encodeCursor(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

func (m *Me) UnreadCount(ctx context.Context, userID uuid.UUID) (int, error) {
	const q = `SELECT count(*) FROM notifications
	           WHERE user_id = $1 AND read_at IS NULL`
	var n int
	err := m.p.db.QueryRow(ctx, q, userID).Scan(&n)
	return n, err
}

// MarkRead is idempotent and keeps the first time it was read. Re-reading a
// notification does not move its timestamp.
func (m *Me) MarkRead(ctx context.Context, userID, id uuid.UUID) error {
	const q = `UPDATE notifications SET read_at = COALESCE(read_at, now())
	           WHERE user_id = $1 AND id = $2`
	tag, err := m.p.db.Exec(ctx, q, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNoSuchRow
	}
	return nil
}

func (m *Me) MarkAllRead(ctx context.Context, userID uuid.UUID) error {
	const q = `UPDATE notifications SET read_at = now()
	           WHERE user_id = $1 AND read_at IS NULL`
	_, err := m.p.db.Exec(ctx, q, userID)
	return err
}

// ─── Paging ──────────────────────────────────────────────────────────────

// The page size the app gets when it does not ask, and the most it may have.
//
// A ceiling because `?limit=100000` is otherwise a way for one request to read
// a customer's whole history into memory, and because the screens that call
// these are lists somebody scrolls.
const (
	defaultPageSize = 20
	maxPageSize     = 100
)

func clampPageSize(n int) int {
	switch {
	case n <= 0:
		return defaultPageSize
	case n > maxPageSize:
		return maxPageSize
	default:
		return n
	}
}

// The cursor is opaque to the app and says so in its contract, so the format
// is ours to change. It is not encrypted and does not need to be: it holds a
// timestamp and an id the caller already has, and every query that accepts one
// is still scoped by the user id from the token. A forged cursor can page
// through your own rows from a different place, which is not an attack.
func encodeCursor(at time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id.String()))
}

func decodeCursor(s string) (time.Time, uuid.UUID, error) {
	if s == "" {
		return time.Time{}, uuid.Nil, nil
	}

	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("cursor is not valid: %w", err)
	}

	at, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return time.Time{}, uuid.Nil, errors.New("cursor is not valid")
	}

	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("cursor is not valid: %w", err)
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("cursor is not valid: %w", err)
	}
	return t, u, nil
}

// localeKey narrows whatever the Accept-Language header produced to the two
// languages the content is actually written in. Arabic is the default, as
// everywhere else in this codebase — it is the language of the market.
func localeKey(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "en") {
		return "en"
	}
	return "ar"
}
