package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
)

const newPhone = "+967779998888"

// newBlank builds a service with no accounts in it, and hands back the
// sender so the test can read the code that was "sent".
func newBlank(t *testing.T) (*Service, *fakeStore, *nopSender) {
	t.Helper()

	store := newFakeStore()
	issuer, err := NewIssuer(testKey)
	if err != nil {
		t.Fatal(err)
	}
	sender := &nopSender{}

	svc, err := NewService(store, issuer, sender,
		[]byte("otp-key-that-is-long-enough-here"), DefaultConfig(),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return svc, store, sender
}

func registerInput() RegisterInput {
	return RegisterInput{
		FullName: "Ahmed Al-Kareem",
		Phone:    newPhone,
		Password: testPassword,
		Role:     "customer",
		Locale:   "ar",
	}
}

// ─── The rule that shapes registration ───────────────────────────────────

// The account does not exist until the phone is verified. Creating the user
// first would let anyone occupy a phone number they do not own — and here
// the phone number is the account.
func TestRegisterDoesNotCreateTheAccount(t *testing.T) {
	svc, store, sender := newBlank(t)
	ctx := context.Background()

	res, err := svc.Register(ctx, registerInput())
	if err != nil {
		t.Fatal(err)
	}

	if len(store.users) != 0 {
		t.Fatal("an account was created before the phone was verified")
	}
	if len(sender.sent) != 1 {
		t.Fatalf("%d codes sent, want 1", len(sender.sent))
	}
	if res.MaskedPhone == newPhone {
		t.Error("the response carries the full phone number")
	}
}

func TestVerifyCreatesTheAccount(t *testing.T) {
	svc, store, sender := newBlank(t)
	ctx := context.Background()

	res, err := svc.Register(ctx, registerInput())
	if err != nil {
		t.Fatal(err)
	}

	sess, err := svc.VerifyOTP(ctx, res.ChallengeID, sender.sent[0],
		Device{InstallationID: "inst_1"}, AudienceApp)
	if err != nil {
		t.Fatal(err)
	}

	if len(store.users) != 1 {
		t.Fatalf("%d accounts after verification, want 1", len(store.users))
	}
	if sess.AccessToken == "" || sess.RefreshToken == "" {
		t.Fatal("verification returned no tokens")
	}
	if sess.User.Phone != newPhone {
		t.Errorf("phone = %q, want %q", sess.User.Phone, newPhone)
	}

	// And the new account can sign in.
	if _, err := svc.Login(ctx, newPhone, testPassword,
		Device{InstallationID: "inst_1"}, AudienceApp); err != nil {
		t.Errorf("the new account cannot sign in: %v", err)
	}
}

// The plaintext password lives for the length of one request. It is hashed
// before the challenge is written, so it never sits in a row waiting for
// somebody to read it.
func TestThePasswordIsNeverStoredInTheChallenge(t *testing.T) {
	svc, store, _ := newBlank(t)

	res, err := svc.Register(context.Background(), registerInput())
	if err != nil {
		t.Fatal(err)
	}

	c := store.challenges[res.ChallengeID]
	if c == nil {
		t.Fatal("no challenge was stored")
	}

	if bytesContain(c.Payload, testPassword) {
		t.Fatal("the plaintext password is sitting in the challenge row")
	}
	if !bytesContain(c.Payload, "$argon2id$") {
		t.Error("the challenge does not carry a hashed password")
	}
}

func bytesContain(b []byte, s string) bool {
	if len(s) == 0 || len(b) < len(s) {
		return false
	}
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}

func TestRegisteringAnExistingNumberIsRefused(t *testing.T) {
	svc, _, _ := newService(t) // already has testPhone
	in := registerInput()
	in.Phone = testPhone

	if _, err := svc.Register(context.Background(), in); !errors.Is(err, ErrPhoneTaken) {
		t.Errorf("err = %v, want ErrPhoneTaken", err)
	}
}

// Somebody else may register the number during the five minutes the code is
// valid. The check has to happen again at verification.
func TestNumberTakenWhileTheCodeWasValid(t *testing.T) {
	svc, store, sender := newBlank(t)
	ctx := context.Background()

	res, err := svc.Register(ctx, registerInput())
	if err != nil {
		t.Fatal(err)
	}

	// Someone else gets there first.
	hash, _ := HashPassword("another-password")
	if err := store.CreateUser(ctx, User{
		ID: uuid.New(), Phone: newPhone, Role: "customer", Status: "active",
	}, hash); err != nil {
		t.Fatal(err)
	}

	_, err = svc.VerifyOTP(ctx, res.ChallengeID, sender.sent[0],
		Device{InstallationID: "inst_1"}, AudienceApp)

	if !errors.Is(err, ErrPhoneTaken) {
		t.Errorf("err = %v, want ErrPhoneTaken", err)
	}
}

func TestWeakPasswordIsRefusedBeforeAnySMS(t *testing.T) {
	svc, _, sender := newBlank(t)

	in := registerInput()
	in.Password = "password"

	if _, err := svc.Register(context.Background(), in); !errors.Is(err, ErrPasswordCommon) {
		t.Errorf("err = %v, want ErrPasswordCommon", err)
	}
	if len(sender.sent) != 0 {
		t.Error("an SMS was sent for a registration that was going to fail. " +
			"Each one costs money.")
	}
}

// ─── The OTP itself ──────────────────────────────────────────────────────

func TestWrongCodeIsRejected(t *testing.T) {
	svc, _, _ := newBlank(t)
	ctx := context.Background()

	res, _ := svc.Register(ctx, registerInput())

	_, err := svc.VerifyOTP(ctx, res.ChallengeID, "000000",
		Device{InstallationID: "inst_1"}, AudienceApp)

	if !errors.Is(err, ErrOTPWrong) {
		t.Errorf("err = %v, want ErrOTPWrong", err)
	}
}

// A six-digit code is only a million possibilities. What protects it is the
// attempt limit, not the length.
func TestChallengeIsBurnedAfterFiveWrongAttempts(t *testing.T) {
	svc, _, sender := newBlank(t)
	ctx := context.Background()

	res, _ := svc.Register(ctx, registerInput())
	dev := Device{InstallationID: "inst_1"}

	for i := 0; i < 5; i++ {
		if _, err := svc.VerifyOTP(ctx, res.ChallengeID, "000000", dev, AudienceApp); !errors.Is(err, ErrOTPWrong) {
			t.Fatalf("attempt %d: err = %v, want ErrOTPWrong", i+1, err)
		}
	}

	// Even the correct code must not work now.
	_, err := svc.VerifyOTP(ctx, res.ChallengeID, sender.sent[0], dev, AudienceApp)
	if !errors.Is(err, ErrChallengeGone) {
		t.Errorf("after five wrong attempts the real code gave %v, "+
			"want ErrChallengeGone", err)
	}
}

// A code that worked once must not work again.
func TestTheSameCodeCannotBeUsedTwice(t *testing.T) {
	svc, _, sender := newBlank(t)
	ctx := context.Background()
	dev := Device{InstallationID: "inst_1"}

	res, _ := svc.Register(ctx, registerInput())

	if _, err := svc.VerifyOTP(ctx, res.ChallengeID, sender.sent[0], dev, AudienceApp); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.VerifyOTP(ctx, res.ChallengeID, sender.sent[0], dev, AudienceApp); !errors.Is(err, ErrChallengeGone) {
		t.Errorf("the code worked a second time: %v", err)
	}
}

func TestExpiredCodeIsRejected(t *testing.T) {
	svc, store, sender := newBlank(t)
	ctx := context.Background()

	res, _ := svc.Register(ctx, registerInput())

	c := store.challenges[res.ChallengeID]
	c.ExpiresAt = svc.now().Add(-time.Minute)

	_, err := svc.VerifyOTP(ctx, res.ChallengeID, sender.sent[0],
		Device{InstallationID: "inst_1"}, AudienceApp)

	if !errors.Is(err, ErrOTPExpired) {
		t.Errorf("err = %v, want ErrOTPExpired", err)
	}
}

// Each SMS costs money, so this is a bill as well as a control.
// SRS FR-AUTH-07: at most five per number per hour.
func TestSendsAreThrottledPerNumber(t *testing.T) {
	svc, _, sender := newBlank(t)
	ctx := context.Background()

	res, err := svc.Register(ctx, registerInput())
	if err != nil {
		t.Fatal(err)
	}

	// Four more resends reaches the limit of five.
	for i := 0; i < 4; i++ {
		res, err = svc.ResendOTP(ctx, res.ChallengeID)
		if err != nil {
			t.Fatalf("resend %d: %v", i+1, err)
		}
	}

	if _, err := svc.ResendOTP(ctx, res.ChallengeID); !errors.Is(err, ErrOTPThrottled) {
		t.Errorf("the sixth send gave %v, want ErrOTPThrottled", err)
	}
	if len(sender.sent) != 5 {
		t.Errorf("%d messages sent, want 5", len(sender.sent))
	}
}

// A resend starts a fresh challenge, so the attempt count resets and the
// old code stops working.
func TestResendRetiresTheOldCode(t *testing.T) {
	svc, _, sender := newBlank(t)
	ctx := context.Background()
	dev := Device{InstallationID: "inst_1"}

	first, _ := svc.Register(ctx, registerInput())
	second, err := svc.ResendOTP(ctx, first.ChallengeID)
	if err != nil {
		t.Fatal(err)
	}

	if second.ChallengeID == first.ChallengeID {
		t.Error("a resend reused the same challenge")
	}

	// The old challenge is dead.
	if _, err := svc.VerifyOTP(ctx, first.ChallengeID, sender.sent[0], dev, AudienceApp); !errors.Is(err, ErrChallengeGone) {
		t.Errorf("the old challenge still works: %v", err)
	}

	// The new one works.
	if _, err := svc.VerifyOTP(ctx, second.ChallengeID, sender.sent[1], dev, AudienceApp); err != nil {
		t.Errorf("the new code failed: %v", err)
	}
}

// ─── Password reset ──────────────────────────────────────────────────────

// API.md section 3.6: answer identically whether or not the number is
// registered. Otherwise anyone can work through Yemeni numbers and learn
// which hold NetLink accounts.
func TestForgotPasswordRevealsNothing(t *testing.T) {
	svc, _, _, sender := newServiceWithSender(t) // has testPhone, not newPhone
	ctx := context.Background()

	real, err := svc.ForgotPassword(ctx, testPhone)
	if err != nil {
		t.Fatal(err)
	}
	fake, err := svc.ForgotPassword(ctx, "+967700000000")
	if err != nil {
		t.Fatalf("an unregistered number returned an error: %v", err)
	}

	if real.ChallengeID == uuid.Nil || fake.ChallengeID == uuid.Nil {
		t.Error("one of the answers has no challenge id; they must look alike")
	}
	if real.AttemptsRemaining != fake.AttemptsRemaining {
		t.Error("the two answers differ in attemptsRemaining")
	}
	if real.ResendAfter != fake.ResendAfter {
		t.Error("the two answers differ in resendAfter")
	}

	_ = sender
}

// The unregistered number gets a challenge id that leads nowhere, so the
// shape matches but nothing can be done with it.
func TestTheFakeChallengeDoesNothing(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()

	fake, err := svc.ForgotPassword(ctx, "+967700000000")
	if err != nil {
		t.Fatal(err)
	}

	err = svc.ResetPassword(ctx, fake.ChallengeID, "123456", "a-new-password")
	if !errors.Is(err, ErrChallengeGone) {
		t.Errorf("err = %v, want ErrChallengeGone", err)
	}
}

// If the reset was because somebody else had the account, leaving their
// sessions alive would make the reset pointless. API.md section 3.7.
func TestResetEndsEverySession(t *testing.T) {
	svc, _, _, sender := newServiceWithSender(t)
	ctx := context.Background()

	phone, _ := svc.Login(ctx, testPhone, testPassword, Device{InstallationID: "phone"}, AudienceApp)
	tablet, _ := svc.Login(ctx, testPhone, testPassword, Device{InstallationID: "tablet"}, AudienceApp)

	res, err := svc.ForgotPassword(ctx, testPhone)
	if err != nil {
		t.Fatal(err)
	}

	const brandNew = "a-brand-new-password"
	if err := svc.ResetPassword(ctx, res.ChallengeID, sender.sent[0], brandNew); err != nil {
		t.Fatal(err)
	}

	for name, tok := range map[string]string{
		"phone": phone.RefreshToken, "tablet": tablet.RefreshToken,
	} {
		if _, err := svc.Refresh(ctx, tok); !errors.Is(err, ErrRefreshRejected) {
			t.Errorf("%s still has a working session after the reset", name)
		}
	}

	// The old password is gone and the new one works.
	if _, err := svc.Login(ctx, testPhone, testPassword,
		Device{InstallationID: "phone"}, AudienceApp); !errors.Is(err, ErrBadCredentials) {
		t.Error("the old password still works")
	}
	if _, err := svc.Login(ctx, testPhone, brandNew,
		Device{InstallationID: "phone"}, AudienceApp); err != nil {
		t.Errorf("the new password does not work: %v", err)
	}
}

func TestResetRefusesAWeakPassword(t *testing.T) {
	svc, _, _, sender := newServiceWithSender(t)
	ctx := context.Background()

	res, _ := svc.ForgotPassword(ctx, testPhone)

	if err := svc.ResetPassword(ctx, res.ChallengeID, sender.sent[0],
		"password"); !errors.Is(err, ErrPasswordCommon) {
		t.Errorf("err = %v, want ErrPasswordCommon", err)
	}
}

// ─── Masking ─────────────────────────────────────────────────────────────

// API.md section 12.8 forbids a full number in a log line, and the masked
// form appears in responses so a customer can confirm which number a code
// went to without it being readable over their shoulder.
func TestMaskPhone(t *testing.T) {
	cases := map[string]string{
		"+967771234567": "+9677••••567",
		"+966501234567": "+9665••••567",
		"12345":         "••••",
		"":              "••••",
	}

	for in, want := range cases {
		if got := MaskPhone(in); got != want {
			t.Errorf("MaskPhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMaskedPhoneHidesTheMiddle(t *testing.T) {
	masked := MaskPhone("+967771234567")

	// The digits that identify the subscriber must not survive.
	for _, secret := range []string{"7712345", "71234", "1234567"} {
		if bytesContain([]byte(masked), secret) {
			t.Errorf("%q still shows %q", masked, secret)
		}
	}
}

// ─── Registration cannot choose its own role ──────────────────────────────

// TestRegistrationAlwaysCreatesACustomer covers a real hole, not a hypothetical.
//
// The code used to be `if role != "supplier" { role = "customer" }`, which
// honoured the caller's choice exactly when they chose supplier. One request and
// one OTP got anybody wholesale prices on every package — our buy prices, and
// so our margin — from an endpoint that needs no token to read.
//
// Every role is tried, not just supplier, because the next mistake is not
// necessarily the same one. `admin` is in the list for the obvious reason.
func TestRegistrationAlwaysCreatesACustomer(t *testing.T) {
	for _, asked := range []string{
		"supplier", "staff", "admin", "SUPPLIER", " supplier", "customer", "",
		"operator", "root",
	} {
		t.Run("asked_for_"+asked, func(t *testing.T) {
			svc, store, sender := newBlank(t)
			ctx := context.Background()

			in := registerInput()
			in.Role = asked

			res, err := svc.Register(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.VerifyOTP(ctx, res.ChallengeID, sender.sent[0],
				Device{InstallationID: "inst_1"}, AudienceApp); err != nil {
				t.Fatal(err)
			}

			if len(store.users) != 1 {
				t.Fatalf("%d accounts, want 1", len(store.users))
			}
			for _, u := range store.users {
				if u.Role != "customer" {
					t.Fatalf("registration asking for %q produced role %q.\n"+
						"Registration must never grant anything but customer: a "+
						"supplier sees wholesale prices, and staff and admin see "+
						"everything. Promotion is Admin.SetUserRole, by an admin, "+
						"recorded in the audit log.", asked, u.Role)
				}
			}
		})
	}
}
