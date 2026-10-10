package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// Registration, and the OTP flow around it.
//
// The rule that shapes all of this: the account does not exist until the
// phone is verified. API.md section 3.1 says so, and the reason is that
// creating the user first would let anyone occupy a phone number they do
// not own — and in this product the phone number is the account.

// ChallengeResult is what the client gets back after an OTP is sent.
type ChallengeResult struct {
	ChallengeID       uuid.UUID
	MaskedPhone       string
	ExpiresAt         time.Time
	AttemptsRemaining int
	ResendAfter       int
}

// pendingRegistration is held inside the challenge until the phone is
// verified. It is not a user row, because there is no user yet.
type pendingRegistration struct {
	FullName     string `json:"fullName"`
	Phone        string `json:"phone"`
	PasswordHash string `json:"passwordHash"`
	Role         string `json:"role"`
	Locale       string `json:"locale"`
	Email        string `json:"email,omitempty"`
	BusinessName string `json:"businessName,omitempty"`
	City         string `json:"city,omitempty"`
}

// RegisterInput is what the app sends to POST /auth/register.
type RegisterInput struct {
	FullName     string
	Phone        string
	Password     string
	Role         string
	Email        string
	BusinessName string
	City         string
	Locale       string
}

// Register sends an OTP and holds the registration until it is verified.
//
// The password is hashed here rather than at verification, so the plaintext
// lives for the length of one request and never sits in the challenge row
// waiting for somebody to read it.
func (s *Service) Register(ctx context.Context, in RegisterInput) (ChallengeResult, error) {
	now := s.now()

	if err := ValidatePassword(in.Password); err != nil {
		return ChallengeResult{}, err
	}

	// A number that already has an account is told so. This is not an
	// enumeration leak the way it would be on sign-in or password reset:
	// registration has to say whether the number is available, or the
	// customer has no way to proceed.
	if _, _, err := s.store.UserByPhone(ctx, in.Phone); err == nil {
		return ChallengeResult{}, ErrPhoneTaken
	} else if !errors.Is(err, ErrNotFound) {
		return ChallengeResult{}, err
	}

	if err := s.throttle(ctx, in.Phone, now); err != nil {
		return ChallengeResult{}, err
	}

	hash, err := HashPassword(in.Password)
	if err != nil {
		return ChallengeResult{}, err
	}

	// Registration always creates a customer. Always.
	//
	// This used to read:
	//
	//	role := in.Role
	//	if role != "supplier" { role = "customer" }
	//
	// which honoured the caller's choice precisely when they chose "supplier".
	// So anybody could POST {"role":"supplier"} to /v1/auth/register and, one
	// OTP later, read wholesale prices on every package from the public
	// catalogue endpoint — our buy prices, and therefore our margin.
	//
	// It was not a missing check. It was a check that permitted the one thing
	// it looked like it was restricting, which is why it survived review.
	//
	// A supplier is now made by an admin, on an account that already exists,
	// and that is recorded in the audit log. See Admin.SetUserRole.
	//
	// in.Role is still accepted and ignored, so an older app build that sends
	// it keeps working instead of failing validation. BusinessName and City are
	// still kept: a real reseller signing up is exactly the person we want to
	// be able to find afterwards and promote.
	role := "customer"

	// Logged because it is the only trace that somebody tried. At info, not
	// warn — a shipped app build may well send this field in good faith, and an
	// alarm on every reseller signup would be noise. A burst from one number is
	// still visible.
	if in.Role != "" && in.Role != "customer" {
		s.log.Info("registration asked for a role it cannot have; creating a customer",
			slog.String("phone", MaskPhone(in.Phone)),
			slog.String("asked", in.Role))
	}

	locale := in.Locale
	if locale != "en" {
		locale = "ar"
	}

	payload, err := json.Marshal(pendingRegistration{
		FullName:     in.FullName,
		Phone:        in.Phone,
		PasswordHash: hash,
		Role:         role,
		Locale:       locale,
		Email:        in.Email,
		BusinessName: in.BusinessName,
		City:         in.City,
	})
	if err != nil {
		return ChallengeResult{}, err
	}

	return s.sendChallenge(ctx, "register", in.Phone, payload, now)
}

// VerifyOTP checks a code and completes whatever the challenge was for.
//
// For a registration this is where the account is finally created.
// The audience is threaded through for the same reason Login takes one: this
// is the other path that mints a session, and a door left unguarded here would
// be the whole point of audience.go undone. It cannot be used to escalate —
// issue still refuses any audience the role does not belong to — so taking it
// from the request rather than from the challenge is safe, and it keeps a
// client that starts a flow and finishes it saying the same thing twice.
func (s *Service) VerifyOTP(ctx context.Context, challengeID uuid.UUID,
	code string, d Device, audience string) (Session, error) {

	now := s.now()

	c, err := s.consume(ctx, challengeID, code, now)
	if err != nil {
		return Session{}, err
	}

	switch c.Purpose {
	case "register":
		return s.completeRegistration(ctx, c, d, audience, now)
	case "login":
		user, _, err := s.store.UserByPhone(ctx, c.Phone)
		if err != nil {
			return Session{}, ErrChallengeGone
		}
		return s.startSession(ctx, user, d, audience, now)
	default:
		// password_reset does not return a session; the client is sent to
		// set a new password.
		return Session{}, ErrChallengeGone
	}
}

func (s *Service) completeRegistration(ctx context.Context, c Challenge,
	d Device, audience string, now time.Time) (Session, error) {

	var p pendingRegistration
	if err := json.Unmarshal(c.Payload, &p); err != nil {
		return Session{}, err
	}

	// Check again. Somebody else may have registered this number in the
	// five minutes the code was valid.
	if _, _, err := s.store.UserByPhone(ctx, p.Phone); err == nil {
		return Session{}, ErrPhoneTaken
	} else if !errors.Is(err, ErrNotFound) {
		return Session{}, err
	}

	id, err := uuid.NewV7()
	if err != nil {
		return Session{}, err
	}

	user := User{
		ID:        id,
		Phone:     p.Phone,
		FullName:  p.FullName,
		Email:     p.Email,
		Role:      p.Role,
		Locale:    p.Locale,
		Status:    "active",
		CreatedAt: now,

		BusinessName: p.BusinessName,
		City:         p.City,
	}

	if err := s.store.CreateUser(ctx, user, p.PasswordHash); err != nil {
		return Session{}, err
	}

	s.log.Info("account created",
		slog.String("user", user.ID.String()),
		slog.String("role", user.Role))

	return s.startSession(ctx, user, d, audience, now)
}

func (s *Service) startSession(ctx context.Context, user User, d Device,
	audience string, now time.Time) (Session, error) {

	d.UserID = user.ID
	deviceID, err := s.store.UpsertDevice(ctx, d)
	if err != nil {
		return Session{}, err
	}

	family, err := uuid.NewV7()
	if err != nil {
		return Session{}, err
	}

	return s.issue(ctx, user, family, &deviceID, audience, now)
}

// ResendOTP sends a new code for an existing challenge.
func (s *Service) ResendOTP(ctx context.Context, challengeID uuid.UUID) (ChallengeResult, error) {
	now := s.now()

	c, err := s.store.ChallengeByID(ctx, challengeID)
	if err != nil {
		return ChallengeResult{}, ErrChallengeGone
	}
	if c.ConsumedAt != nil {
		return ChallengeResult{}, ErrChallengeGone
	}

	if err := s.throttle(ctx, c.Phone, now); err != nil {
		return ChallengeResult{}, err
	}

	// A fresh challenge rather than a new code on the old one, so the
	// attempt count starts again and an old code stops working.
	if err := s.store.ConsumeChallenge(ctx, c.ID); err != nil {
		return ChallengeResult{}, err
	}

	return s.sendChallenge(ctx, c.Purpose, c.Phone, c.Payload, now)
}

// ForgotPassword starts a reset.
//
// It answers the same way whether or not the number is registered. API.md
// section 3.6: returning PHONE_NOT_REGISTERED here would let anyone work
// through Yemeni numbers and learn which hold NetLink accounts.
//
// The code is only really sent when the account exists, but the caller
// cannot tell the difference.
func (s *Service) ForgotPassword(ctx context.Context, phone string) (ChallengeResult, error) {
	now := s.now()

	_, _, err := s.store.UserByPhone(ctx, phone)
	switch {
	case err == nil:
		// Real. Send it.
		if throttleErr := s.throttle(ctx, phone, now); throttleErr != nil {
			return ChallengeResult{}, throttleErr
		}
		return s.sendChallenge(ctx, "password_reset", phone, nil, now)

	case errors.Is(err, ErrNotFound):
		// Not registered. Produce an answer of the same shape, with a
		// challenge id that exists but leads nowhere, so the response is
		// indistinguishable.
		s.log.Info("password reset for an unregistered number",
			slog.String("phone", MaskPhone(phone)))

		id, idErr := uuid.NewV7()
		if idErr != nil {
			return ChallengeResult{}, idErr
		}
		return ChallengeResult{
			ChallengeID:       id,
			MaskedPhone:       MaskPhone(phone),
			ExpiresAt:         now.Add(s.cfg.OTPTTL),
			AttemptsRemaining: s.cfg.OTPAttempts,
			ResendAfter:       60,
		}, nil

	default:
		return ChallengeResult{}, err
	}
}

// ResetPassword sets a new password after a verified reset code.
//
// Every session is revoked. If the reset was because somebody else had the
// account, leaving their sessions alive would make the reset pointless.
func (s *Service) ResetPassword(ctx context.Context, challengeID uuid.UUID,
	code, newPassword string) error {

	now := s.now()

	if err := ValidatePassword(newPassword); err != nil {
		return err
	}

	c, err := s.consume(ctx, challengeID, code, now)
	if err != nil {
		return err
	}
	if c.Purpose != "password_reset" {
		return ErrChallengeGone
	}

	user, _, err := s.store.UserByPhone(ctx, c.Phone)
	if err != nil {
		return ErrChallengeGone
	}

	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := s.store.UpdatePasswordHash(ctx, user.ID, hash); err != nil {
		return err
	}

	return s.store.RevokeAllForUser(ctx, user.ID, "password_reset")
}

// ─── Shared ──────────────────────────────────────────────────────────────

// sendChallenge makes a code, stores its hash, and sends it.
func (s *Service) sendChallenge(ctx context.Context, purpose, phone string,
	payload []byte, now time.Time) (ChallengeResult, error) {

	code, err := NewOTP()
	if err != nil {
		return ChallengeResult{}, err
	}

	id, err := uuid.NewV7()
	if err != nil {
		return ChallengeResult{}, err
	}

	c := Challenge{
		ID:                id,
		Purpose:           purpose,
		Phone:             phone,
		CodeHash:          HashOTP(s.otpKey, phone, code),
		Payload:           payload,
		AttemptsRemaining: s.cfg.OTPAttempts,
		ExpiresAt:         now.Add(s.cfg.OTPTTL),
	}

	if err := s.store.CreateChallenge(ctx, c); err != nil {
		return ChallengeResult{}, err
	}

	if err := s.sender.SendOTP(ctx, phone, code, c.ID); err != nil {
		// The challenge exists but the message did not go. Say so rather
		// than leaving the customer waiting for a code that will not come.
		s.log.Error("could not send OTP",
			slog.String("phone", MaskPhone(phone)), "err", err)
		return ChallengeResult{}, err
	}

	return ChallengeResult{
		ChallengeID:       c.ID,
		MaskedPhone:       MaskPhone(phone),
		ExpiresAt:         c.ExpiresAt,
		AttemptsRemaining: c.AttemptsRemaining,
		ResendAfter:       60,
	}, nil
}

// consume checks a code and burns the challenge if it is right.
func (s *Service) consume(ctx context.Context, id uuid.UUID, code string,
	now time.Time) (Challenge, error) {

	c, err := s.store.ChallengeByID(ctx, id)
	if err != nil {
		return Challenge{}, ErrChallengeGone
	}
	if c.ConsumedAt != nil {
		return Challenge{}, ErrChallengeGone
	}
	if !now.Before(c.ExpiresAt) {
		return Challenge{}, ErrOTPExpired
	}
	if c.AttemptsRemaining <= 0 {
		return Challenge{}, ErrChallengeGone
	}

	if !VerifyOTP(s.otpKey, c.Phone, code, c.CodeHash) {
		left, err := s.store.ConsumeAttempt(ctx, c.ID)
		if err != nil {
			return Challenge{}, err
		}
		// Burned after five wrong tries. A six-digit code is only a
		// million possibilities, so the attempt limit is what protects it,
		// not the length.
		if left <= 0 {
			if err := s.store.ConsumeChallenge(ctx, c.ID); err != nil {
				s.log.Error("could not burn a challenge", "err", err)
			}
			s.log.Warn("otp challenge burned after too many attempts",
				slog.String("phone", MaskPhone(c.Phone)))
		}
		return Challenge{}, ErrOTPWrong
	}

	// Right. Burn it so the same code cannot be used twice.
	if err := s.store.ConsumeChallenge(ctx, c.ID); err != nil {
		return Challenge{}, err
	}
	return c, nil
}

func (s *Service) throttle(ctx context.Context, phone string, now time.Time) error {
	sent, err := s.store.RecentSends(ctx, phone, now.Add(-time.Hour))
	if err != nil {
		return err
	}
	// SRS FR-AUTH-07: at most five per number per hour. Each SMS costs
	// money, so this is a bill as well as a control.
	if sent >= s.cfg.OTPMaxPerHour {
		return ErrOTPThrottled
	}
	return nil
}

// MaskPhone hides the middle of a number.
//
//	+967771234567 -> +9677••••567
//
// API.md section 12.8 forbids a full number in a log line. It appears in
// responses too, so the customer can confirm which number a code went to
// without the number being readable over their shoulder.
func MaskPhone(phone string) string {
	r := []rune(phone)
	if len(r) < 8 {
		return "••••"
	}
	keepFront, keepBack := 5, 3
	if len(r) < keepFront+keepBack+1 {
		keepFront = 2
	}
	return string(r[:keepFront]) + "••••" + string(r[len(r)-keepBack:])
}

// ─── Changing a password while signed in ─────────────────────────────────

// ChangePassword swaps a password for a caller who is already signed in.
//
// The current password is required even though the caller holds a valid
// token, and that is the whole point of the endpoint existing separately from
// the reset flow. A phone left unlocked on a table is exactly the situation
// where somebody changes the password and takes the account; knowing the old
// one is the only thing that tells the owner apart from whoever picked it up.
//
// Every session ends, including the caller's own. ResetPassword does the same
// and for the same reason: a password change is what somebody does when they
// think they have been compromised, and leaving any existing session alive
// makes the gesture pointless. The practical cost is that the app signs out
// within the access token's fifteen minutes and they sign in again — which is
// what a person changing a password expects, and is cheaper than reasoning
// about which family to spare.
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID,
	current, next string) error {

	// The new one is checked first, before anything is read. Telling somebody
	// their current password is wrong and then, once they fix it, that the new
	// one is too short, is two round trips for one form.
	if err := ValidatePassword(next); err != nil {
		return err
	}

	user, err := s.store.UserByID(ctx, userID)
	if err != nil {
		// A valid token for a user who is not there. Not their problem to
		// solve and not a credential error, so it stays an error.
		return err
	}

	_, hash, err := s.store.UserByPhone(ctx, user.Phone)
	if err != nil {
		return err
	}

	ok, err := VerifyPassword(current, hash)
	if err != nil {
		s.log.Error("stored password hash is malformed",
			slog.String("user", userID.String()))
		return ErrBadCredentials
	}
	if !ok {
		return ErrBadCredentials
	}

	newHash, err := HashPassword(next)
	if err != nil {
		return err
	}
	if err := s.store.UpdatePasswordHash(ctx, userID, newHash); err != nil {
		return err
	}

	return s.store.RevokeAllForUser(ctx, userID, "password_change")
}
