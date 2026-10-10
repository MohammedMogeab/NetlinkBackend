package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/MohammedMogeab/NetlinkBackend/internal/auth"
)

// Auth is the PostgreSQL side of the authentication service.
type Auth struct{ p *Postgres }

func (p *Postgres) Auth() *Auth { return &Auth{p: p} }

// CancelPendingDeletion clears a scheduled deletion. See store.Me for the
// rest of that flow; it lives on Auth as well because Login is what calls it
// and Login only ever holds an auth.Store.
func (a *Auth) CancelPendingDeletion(ctx context.Context, userID uuid.UUID) (bool, error) {
	return (&Me{p: a.p}).CancelDeletion(ctx, userID)
}

// ─── Users ───────────────────────────────────────────────────────────────

const userColumns = `id, phone_e164, full_name, COALESCE(email,''), role,
                     locale, COALESCE(region,''), status, created_at`

func scanUser(row pgx.Row, u *auth.User, hash *string) error {
	if hash != nil {
		return row.Scan(&u.ID, &u.Phone, &u.FullName, &u.Email, &u.Role,
			&u.Locale, &u.Region, &u.Status, &u.CreatedAt, hash)
	}
	return row.Scan(&u.ID, &u.Phone, &u.FullName, &u.Email, &u.Role,
		&u.Locale, &u.Region, &u.Status, &u.CreatedAt)
}

func (a *Auth) UserByPhone(ctx context.Context, phone string) (auth.User, string, error) {
	q := `SELECT ` + userColumns + `, password_hash FROM users
	      WHERE phone_e164 = $1 AND status <> 'deleted'`

	var u auth.User
	var hash string

	if err := scanUser(a.p.db.QueryRow(ctx, q, phone), &u, &hash); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, "", auth.ErrNotFound
		}
		return auth.User{}, "", err
	}
	return u, hash, nil
}

func (a *Auth) UserByID(ctx context.Context, id uuid.UUID) (auth.User, error) {
	q := `SELECT ` + userColumns + ` FROM users WHERE id = $1 AND status <> 'deleted'`

	var u auth.User
	if err := scanUser(a.p.db.QueryRow(ctx, q, id), &u, nil); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrNotFound
		}
		return auth.User{}, err
	}
	return u, nil
}

func (a *Auth) CreateUser(ctx context.Context, u auth.User, hash string) error {
	// phone_hash is SHA-256 of the E.164 number, so a supplier can match
	// their contacts without ever uploading an address book.
	sum := sha256.Sum256([]byte(u.Phone))

	const q = `
		INSERT INTO users (id, phone_e164, phone_hash, full_name, email,
		                   role, locale, region, status, password_hash, created_at,
		                   business_name, city)
		VALUES ($1, $2, $3, $4, NULLIF($5,''), $6, $7, NULLIF($8,''), $9, $10, $11,
		        NULLIF($12,''), NULLIF($13,''))`

	_, err := a.p.db.Exec(ctx, q,
		u.ID, u.Phone, sum[:], u.FullName, u.Email,
		u.Role, u.Locale, u.Region, u.Status, hash, u.CreatedAt,
		u.BusinessName, u.City)

	if isUniqueViolation(err) {
		return auth.ErrPhoneTaken
	}
	return err
}

func (a *Auth) UpdatePasswordHash(ctx context.Context, id uuid.UUID, hash string) error {
	const q = `UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1`
	_, err := a.p.db.Exec(ctx, q, id, hash)
	return err
}

// ─── OTP challenges ──────────────────────────────────────────────────────

func (a *Auth) CreateChallenge(ctx context.Context, c auth.Challenge) error {
	const q = `
		INSERT INTO otp_challenges
			(id, purpose, phone_e164, code_hash, payload,
			 attempts_remaining, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`

	_, err := a.p.db.Exec(ctx, q,
		c.ID, c.Purpose, c.Phone, c.CodeHash, c.Payload,
		c.AttemptsRemaining, c.ExpiresAt)
	return err
}

func (a *Auth) ChallengeByID(ctx context.Context, id uuid.UUID) (auth.Challenge, error) {
	const q = `
		SELECT id, purpose, phone_e164, code_hash, payload,
		       attempts_remaining, expires_at, consumed_at
		FROM otp_challenges WHERE id = $1`

	var c auth.Challenge
	err := a.p.db.QueryRow(ctx, q, id).Scan(
		&c.ID, &c.Purpose, &c.Phone, &c.CodeHash, &c.Payload,
		&c.AttemptsRemaining, &c.ExpiresAt, &c.ConsumedAt)

	if errors.Is(err, pgx.ErrNoRows) {
		return auth.Challenge{}, auth.ErrNotFound
	}
	return c, err
}

// ConsumeAttempt takes one attempt away and returns what is left.
//
// The decrement happens in the database rather than in Go, so five requests
// arriving at once cannot each read "3 left" and all be allowed. GREATEST
// keeps it from going negative.
func (a *Auth) ConsumeAttempt(ctx context.Context, id uuid.UUID) (int, error) {
	const q = `
		UPDATE otp_challenges
		SET attempts_remaining = GREATEST(attempts_remaining - 1, 0)
		WHERE id = $1 AND consumed_at IS NULL
		RETURNING attempts_remaining`

	var left int
	err := a.p.db.QueryRow(ctx, q, id).Scan(&left)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, auth.ErrNotFound
	}
	return left, err
}

// ConsumeChallenge burns a challenge, whether it succeeded or ran out of
// attempts. Either way the same code must never work again.
func (a *Auth) ConsumeChallenge(ctx context.Context, id uuid.UUID) error {
	const q = `UPDATE otp_challenges SET consumed_at = now()
	           WHERE id = $1 AND consumed_at IS NULL`
	_, err := a.p.db.Exec(ctx, q, id)
	return err
}

// RecentSends counts messages sent to a number, for the hourly limit.
//
// Counted across every challenge for that number rather than per challenge,
// or somebody could reset the count by starting a new registration.
func (a *Auth) RecentSends(ctx context.Context, phone string, since time.Time) (int, error) {
	const q = `SELECT count(*) FROM otp_challenges
	           WHERE phone_e164 = $1 AND created_at > $2`

	var n int
	err := a.p.db.QueryRow(ctx, q, phone, since).Scan(&n)
	return n, err
}

// ─── Devices ─────────────────────────────────────────────────────────────

func (a *Auth) UpsertDevice(ctx context.Context, d auth.Device) (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, err
	}

	// One row per installation per user, so reinstalling the app does not
	// fill the customer's device list with duplicates.
	const q = `
		INSERT INTO devices (id, user_id, installation_id, name, platform,
		                     os_version, app_version, push_token, last_active_at)
		VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,''), NULLIF($6,''),
		        NULLIF($7,''), NULLIF($8,''), now())
		ON CONFLICT (user_id, installation_id) DO UPDATE SET
			name           = COALESCE(EXCLUDED.name, devices.name),
			platform       = COALESCE(EXCLUDED.platform, devices.platform),
			os_version     = COALESCE(EXCLUDED.os_version, devices.os_version),
			app_version    = COALESCE(EXCLUDED.app_version, devices.app_version),
			push_token     = COALESCE(EXCLUDED.push_token, devices.push_token),
			last_active_at = now()
		RETURNING id`

	var out uuid.UUID
	err = a.p.db.QueryRow(ctx, q, id, d.UserID, d.InstallationID, d.Name,
		d.Platform, d.OSVersion, d.AppVersion, d.PushToken).Scan(&out)

	return out, err
}

// ─── Refresh tokens ──────────────────────────────────────────────────────

func (a *Auth) StoreRefresh(ctx context.Context, r auth.StoredRefresh) error {
	const q = `
		INSERT INTO refresh_tokens
			(id, family_id, user_id, device_id, audience, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`

	// audience is written explicitly rather than left to the column default.
	// The default exists so a forgotten insert lands on the weakest audience
	// instead of a NULL, not so that callers may rely on it.
	_, err := a.p.db.Exec(ctx, q,
		r.ID, r.FamilyID, r.UserID, r.DeviceID, r.Audience, r.Hash, r.ExpiresAt)
	return err
}

func (a *Auth) RefreshByHash(ctx context.Context, hash []byte) (auth.StoredRefresh, error) {
	const q = `
		SELECT id, family_id, user_id, device_id, audience, token_hash,
		       expires_at, used_at, revoked_at
		FROM refresh_tokens WHERE token_hash = $1`

	var r auth.StoredRefresh
	err := a.p.db.QueryRow(ctx, q, hash).Scan(
		&r.ID, &r.FamilyID, &r.UserID, &r.DeviceID, &r.Audience, &r.Hash,
		&r.ExpiresAt, &r.UsedAt, &r.RevokedAt)

	if errors.Is(err, pgx.ErrNoRows) {
		return auth.StoredRefresh{}, auth.ErrNotFound
	}
	return r, err
}

// MarkRefreshUsed records the one exchange this token is allowed.
//
// The WHERE clause is what makes it safe. Two requests arriving with the
// same token both read used_at as NULL, but only one UPDATE finds a row to
// change. The loser sees no rows and must be treated as a reuse, which is
// how a real race and a real theft end up handled the same way — correctly.
func (a *Auth) MarkRefreshUsed(ctx context.Context, id uuid.UUID) error {
	const q = `UPDATE refresh_tokens SET used_at = now()
	           WHERE id = $1 AND used_at IS NULL`

	tag, err := a.p.db.Exec(ctx, q, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrRefreshRejected
	}
	return nil
}

// RevokeFamily ends every token descended from one sign-in.
func (a *Auth) RevokeFamily(ctx context.Context, familyID uuid.UUID, reason string) error {
	const q = `
		UPDATE refresh_tokens
		SET revoked_at = now(), revoked_by = $2
		WHERE family_id = $1 AND revoked_at IS NULL`

	_, err := a.p.db.Exec(ctx, q, familyID, reason)
	return err
}

// RevokeAllForUser ends every session on every device.
func (a *Auth) RevokeAllForUser(ctx context.Context, userID uuid.UUID, reason string) error {
	const q = `
		UPDATE refresh_tokens
		SET revoked_at = now(), revoked_by = $2
		WHERE user_id = $1 AND revoked_at IS NULL`

	_, err := a.p.db.Exec(ctx, q, userID, reason)
	return err
}

// ─── Housekeeping ────────────────────────────────────────────────────────

// PurgeExpired removes tokens and challenges that are past use.
//
// Refresh tokens are kept for a while after they expire, because the family
// is what detects theft: deleting a used token the moment it expires would
// turn a detectable reuse into an unknown token.
func (a *Auth) PurgeExpired(ctx context.Context, now time.Time) (int64, error) {
	var total int64

	tag, err := a.p.db.Exec(ctx,
		`DELETE FROM refresh_tokens WHERE expires_at < $1`,
		now.Add(-30*24*time.Hour))
	if err != nil {
		return 0, fmt.Errorf("purge refresh tokens: %w", err)
	}
	total += tag.RowsAffected()

	tag, err = a.p.db.Exec(ctx,
		`DELETE FROM otp_challenges WHERE expires_at < $1`,
		now.Add(-24*time.Hour))
	if err != nil {
		return total, fmt.Errorf("purge challenges: %w", err)
	}
	return total + tag.RowsAffected(), nil
}

func isUniqueViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && pgErr.SQLState() == "23505"
}
