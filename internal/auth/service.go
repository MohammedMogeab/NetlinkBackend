package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

var (
	ErrPhoneTaken      = errors.New("phone already registered")
	ErrBadCredentials  = errors.New("wrong phone or password")
	ErrSuspended       = errors.New("account suspended")
	ErrChallengeGone   = errors.New("challenge not found")
	ErrOTPWrong        = errors.New("wrong code")
	ErrOTPExpired      = errors.New("code expired")
	ErrOTPThrottled    = errors.New("too many codes requested")
	ErrRefreshRejected = errors.New("refresh token rejected")

	// ErrWrongAudience is a correct password at the wrong front door: a staff
	// account in the phone app, a customer at the team dashboard. See
	// audience.go. Never returned before the password has been checked.
	ErrWrongAudience = errors.New("this account cannot sign in here")
)

// WrongAudience is ErrWrongAudience plus where the caller should have gone.
//
// Carried on the error because only the service knows the role, and only the
// API layer should be writing sentences for people to read. Home is an
// audience name, so the message stays in one place and this stays a fact.
//
// Safe to disclose: it is only ever returned after the password has been
// verified, so it tells the caller nothing they could not already see by
// signing in at the right door.
type WrongAudience struct{ Home string }

func (e WrongAudience) Error() string {
	return "this account signs in at " + e.Home
}

// Is makes errors.Is(err, ErrWrongAudience) true for this, so callers that do
// not care which door it was can keep treating it as one case.
func (e WrongAudience) Is(target error) bool { return target == ErrWrongAudience }

// Store is everything the auth service needs from the database.
type Store interface {
	// UserByPhone returns the user and their password hash.
	//
	// The hash is returned separately rather than living on User, so it
	// cannot travel by accident into a response, a log line or a cache.
	// The only caller that wants it is Login.
	UserByPhone(ctx context.Context, phone string) (User, string, error)
	UserByID(ctx context.Context, id uuid.UUID) (User, error)
	CreateUser(ctx context.Context, u User, passwordHash string) error
	UpdatePasswordHash(ctx context.Context, id uuid.UUID, hash string) error

	CreateChallenge(ctx context.Context, c Challenge) error
	ChallengeByID(ctx context.Context, id uuid.UUID) (Challenge, error)
	ConsumeAttempt(ctx context.Context, id uuid.UUID) (attemptsLeft int, err error)
	ConsumeChallenge(ctx context.Context, id uuid.UUID) error
	RecentSends(ctx context.Context, phone string, since time.Time) (int, error)

	UpsertDevice(ctx context.Context, d Device) (uuid.UUID, error)

	StoreRefresh(ctx context.Context, r StoredRefresh) error
	RefreshByHash(ctx context.Context, hash []byte) (StoredRefresh, error)
	MarkRefreshUsed(ctx context.Context, id uuid.UUID) error
	RevokeFamily(ctx context.Context, familyID uuid.UUID, reason string) error
	RevokeAllForUser(ctx context.Context, userID uuid.UUID, reason string) error

	// CancelPendingDeletion clears a scheduled account deletion and reports
	// whether there was one. Called from Login: signing back in is how a
	// customer takes it back, which is what EditProfileScreen already tells
	// them — "Signing back in during that window cancels it."
	CancelPendingDeletion(ctx context.Context, userID uuid.UUID) (bool, error)
}

// Sender delivers an OTP. SMS in production, a recorder in tests.
//
// challengeID is passed so the delivery side can carry it to the provider as a
// correlation id. It is the answer to the only question support ever asks about
// this — "the customer says no code arrived, what happened to it?" — which needs
// one id that appears in both our log and the provider's.
//
// It is NOT an idempotency key, and an implementation must not treat it as one.
// Our gateway does not deduplicate on it, so a Sender that retried on the same
// id would deliver two codes and charge us for two messages.
//
// Returning nil means accepted for delivery. It does not mean delivered; with an
// SMS gateway nothing can mean that without a callback.
type Sender interface {
	SendOTP(ctx context.Context, phone, code string, challengeID uuid.UUID) error
}

var ErrNotFound = errors.New("not found")

type User struct {
	ID        uuid.UUID
	Phone     string
	FullName  string
	Email     string
	Role      string
	Locale    string
	Region    string
	Status    string
	CreatedAt time.Time

	// What a reseller typed at sign-up. Collected by RegisterInput since the
	// beginning and discarded at CreateUser, because until migration 0022
	// there were no columns to put them in.
	BusinessName string
	City         string
}

type Device struct {
	UserID         uuid.UUID
	InstallationID string
	Name           string
	Platform       string
	OSVersion      string
	AppVersion     string
	PushToken      string
}

// Challenge is a pending OTP.
type Challenge struct {
	ID                uuid.UUID
	Purpose           string
	Phone             string
	CodeHash          []byte
	Payload           []byte // the pending registration, until the phone is verified
	AttemptsRemaining int
	ExpiresAt         time.Time
	ConsumedAt        *time.Time
}

// StoredRefresh is one refresh token as the database holds it.
type StoredRefresh struct {
	ID       uuid.UUID
	FamilyID uuid.UUID
	UserID   uuid.UUID
	DeviceID *uuid.UUID

	// Audience is carried here, and not only on the access token, because a
	// refresh token mints access tokens for ninety days. If the audience were
	// not stored, Refresh would have to pick one — and picking anything but
	// the original turns a phone's token into whatever it picked. It travels
	// with the family exactly as DeviceID does.
	Audience string

	Hash      []byte
	ExpiresAt time.Time
	UsedAt    *time.Time
	RevokedAt *time.Time
}

// Session is what a successful sign-in returns.
type Session struct {
	AccessToken  string
	ExpiresIn    int
	RefreshToken string
	User         User
}

// Config holds the tunable numbers.
type Config struct {
	OTPTTL        time.Duration
	OTPMaxPerHour int
	OTPAttempts   int
}

func DefaultConfig() Config {
	// SRS FR-AUTH-07: valid 5 minutes, at most 5 sends per number per hour.
	return Config{
		OTPTTL:        5 * time.Minute,
		OTPMaxPerHour: 5,
		OTPAttempts:   5,
	}
}

type Service struct {
	store  Store
	issuer *Issuer
	sender Sender
	otpKey []byte
	cfg    Config
	log    *slog.Logger

	now func() time.Time
}

func NewService(store Store, issuer *Issuer, sender Sender, otpKey []byte,
	cfg Config, log *slog.Logger) (*Service, error) {

	if len(otpKey) < 32 {
		return nil, fmt.Errorf("otp key must be at least 32 bytes, got %d", len(otpKey))
	}
	return &Service{
		store: store, issuer: issuer, sender: sender,
		otpKey: otpKey, cfg: cfg, log: log, now: time.Now,
	}, nil
}

// ─── Refresh: the part that matters ──────────────────────────────────────

// Refresh exchanges a refresh token for a new pair.
//
// The token is rotated: the one presented is marked used and a new one is
// issued in the same family.
//
// If a token that has already been used is presented again, the whole family
// is revoked. API.md section 12.4 asks for this, and the reason is worth
// stating because rotation on its own looks like it is enough and is not:
//
//	Rotation alone cannot detect theft. If the attacker refreshes first,
//	the real customer's next refresh simply fails, they sign in again, and
//	the attacker keeps a working session that nobody ever notices.
//
// The second use is the only visible signal. Whoever is the victim and
// whoever is the thief, one of them will present a used token — and at that
// moment both sessions end and the customer signs in again. Ending a real
// customer's session is a small cost; leaving a thief inside is not.
func (s *Service) Refresh(ctx context.Context, presented string) (Session, error) {
	now := s.now()

	stored, err := s.store.RefreshByHash(ctx, HashRefreshToken(presented))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Session{}, ErrRefreshRejected
		}
		return Session{}, err
	}

	// Already used once. Treat as theft.
	if stored.UsedAt != nil {
		s.log.Warn("refresh token reused; revoking the family",
			slog.String("user", stored.UserID.String()),
			slog.String("family", stored.FamilyID.String()))

		if err := s.store.RevokeFamily(ctx, stored.FamilyID, "reuse_detected"); err != nil {
			s.log.Error("could not revoke family", "err", err)
		}
		return Session{}, ErrRefreshRejected
	}

	if stored.RevokedAt != nil || !now.Before(stored.ExpiresAt) {
		return Session{}, ErrRefreshRejected
	}

	user, err := s.store.UserByID(ctx, stored.UserID)
	if err != nil {
		return Session{}, ErrRefreshRejected
	}
	if user.Status != "active" {
		return Session{}, ErrSuspended
	}

	// Mark used before issuing the replacement. If the process dies between
	// the two, the customer signs in again — annoying. The other order
	// would leave a token usable twice, which is the thing we are
	// protecting against.
	if err := s.store.MarkRefreshUsed(ctx, stored.ID); err != nil {
		return Session{}, err
	}

	// stored.Audience, never a fresh decision. This is the line that stops a
	// phone's app token from becoming a console token by waiting fifteen
	// minutes and refreshing.
	//
	// A role changed since sign-in can now contradict the audience — promote
	// a customer to staff and their phone's session stops refreshing. That is
	// the right outcome: the new role is a console role, and it should be
	// picked up at the console's door, not inherited by a session minted for
	// a phone.
	if !Allows(stored.Audience, user.Role) {
		s.log.Info("refresh refused: the role no longer belongs to the session's audience",
			slog.String("user", user.ID.String()),
			slog.String("audience", stored.Audience),
			slog.String("role", user.Role))
		return Session{}, ErrRefreshRejected
	}

	return s.issue(ctx, user, stored.FamilyID, stored.DeviceID, stored.Audience, now)
}

// issue mints an access token and a refresh token in the given family.
//
// The one place a session is created — Login, VerifyOTP and Refresh all end
// here — which is why the audience is checked here and nowhere else.
func (s *Service) issue(ctx context.Context, user User, family uuid.UUID,
	device *uuid.UUID, audience string, now time.Time) (Session, error) {

	// Belt and braces. Login and VerifyOTP have already refused a role that
	// does not belong to this audience; Refresh reads the audience back from
	// a row it trusts. This catches the fourth caller, whenever it is written.
	if !Allows(audience, user.Role) {
		return Session{}, ErrWrongAudience
	}

	// The device goes on the token so /me/devices can mark the caller's own
	// row. Empty when there is none — netlinkctl and the two web clients send
	// no device, and the account screens they do not have are the only reader.
	deviceClaim := ""
	if device != nil {
		deviceClaim = device.String()
	}

	access, expiresIn, err := s.issuer.Access(user.ID, user.Role, audience, deviceClaim)
	if err != nil {
		return Session{}, err
	}

	refresh, err := NewRefreshToken(now)
	if err != nil {
		return Session{}, err
	}

	id, err := uuid.NewV7()
	if err != nil {
		return Session{}, err
	}

	if err := s.store.StoreRefresh(ctx, StoredRefresh{
		ID:        id,
		FamilyID:  family,
		UserID:    user.ID,
		DeviceID:  device,
		Audience:  audience,
		Hash:      refresh.Hash,
		ExpiresAt: refresh.Expiry,
	}); err != nil {
		return Session{}, err
	}

	return Session{
		AccessToken:  access,
		ExpiresIn:    expiresIn,
		RefreshToken: refresh.Value,
		User:         user,
	}, nil
}

// ─── Sign in ─────────────────────────────────────────────────────────────

// Login checks a phone and password.
//
// Both "no such account" and "wrong password" return the same error and take
// the same time. Answering differently, or faster, would tell an attacker
// which Yemeni numbers hold NetLink accounts.
func (s *Service) Login(ctx context.Context, phone, password string, d Device,
	audience string) (Session, error) {

	now := s.now()

	user, hash, err := s.store.UserByPhone(ctx, phone)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			// Spend the same time a real check would.
			VerifyAgainstNothing(password)
			return Session{}, ErrBadCredentials
		}
		return Session{}, err
	}

	ok, err := VerifyPassword(password, hash)
	if err != nil {
		// The stored hash is unreadable. That is our fault, not the
		// customer's, and it must be visible.
		s.log.Error("stored password hash is malformed",
			slog.String("user", user.ID.String()))
		return Session{}, ErrBadCredentials
	}
	if !ok {
		return Session{}, ErrBadCredentials
	}

	if user.Status == "suspended" {
		return Session{}, ErrSuspended
	}
	if user.Status != "active" {
		return Session{}, ErrBadCredentials
	}

	// The wrong door.
	//
	// Deliberately *after* the password check, and the ordering is the whole
	// security argument. Before it, this endpoint would answer "that is a
	// team account" to anybody who typed a phone number — an oracle for
	// walking Yemeni numbers until the admins fall out. After it, the only
	// people who can learn this already hold the password, and they learn
	// nothing they did not have.
	//
	// A distinct error rather than ErrBadCredentials because the password WAS
	// right. Telling them it was wrong sends them to the forgot-password
	// screen, which costs an SMS, changes a working password, and still does
	// not let them in.
	if !Allows(audience, user.Role) {
		s.log.Info("sign-in refused: wrong door for this role",
			slog.String("user", user.ID.String()),
			slog.String("role", user.Role),
			slog.String("asked", audience))
		return Session{}, WrongAudience{Home: AudienceFor(user.Role)}
	}

	// A password that still verifies under old, weaker parameters is
	// upgraded now, while we have the plaintext.
	if NeedsRehash(hash) {
		if newHash, err := HashPassword(password); err == nil {
			if err := s.store.UpdatePasswordHash(ctx, user.ID, newHash); err != nil {
				s.log.Warn("could not upgrade password hash", "err", err)
			}
		}
	}

	// Signing in takes back a request to delete the account.
	//
	// This is the behaviour the app already promises: EditProfileScreen's
	// confirmation says "Signing back in during that window cancels it." It is
	// also the least surprising reading of what somebody means by returning to
	// an account they asked to close — making them hunt for a separate
	// "cancel" button would be a trap, and the window exists precisely because
	// the button is easy to press by accident on a phone.
	//
	// A failure here must not stop the sign-in. They are in; the worst case is
	// that the purge job finds the account later and the log says why.
	if cancelled, err := s.store.CancelPendingDeletion(ctx, user.ID); err != nil {
		s.log.Error("could not cancel a pending account deletion on sign-in",
			slog.String("user", user.ID.String()), "err", err)
	} else if cancelled {
		s.log.Info("account deletion cancelled by signing in",
			slog.String("user", user.ID.String()))
	}

	d.UserID = user.ID
	deviceID, err := s.store.UpsertDevice(ctx, d)
	if err != nil {
		return Session{}, err
	}

	// A new sign-in starts a new family, so signing out one device does not
	// end the others.
	family, err := uuid.NewV7()
	if err != nil {
		return Session{}, err
	}

	return s.issue(ctx, user, family, &deviceID, audience, now)
}

// Logout revokes the presented refresh token's family.
//
// The family rather than the one token, because the customer means "end this
// session", and the session is the chain.
func (s *Service) Logout(ctx context.Context, presented string) error {
	stored, err := s.store.RefreshByHash(ctx, HashRefreshToken(presented))
	if err != nil {
		// Already gone. From the client's point of view logout always
		// succeeds; it clears its own tokens regardless.
		return nil
	}
	return s.store.RevokeFamily(ctx, stored.FamilyID, "logout")
}

// RevokeEverything ends every session for a user.
//
// Used on password change and password reset. A customer changing their
// password after a scare expects it to throw everyone else out, and API.md
// section 3.7 requires it on reset.
func (s *Service) RevokeEverything(ctx context.Context, userID uuid.UUID, reason string) error {
	return s.store.RevokeAllForUser(ctx, userID, reason)
}
