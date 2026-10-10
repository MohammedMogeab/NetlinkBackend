package auth

import (
	"context"
	"errors"
	"testing"
)

// Signing in at the wrong door, and the two things that must be true about it:
// it is refused, and it is refused in a way that says where to go instead.

func TestAStaffAccountCannotSignInToTheApp(t *testing.T) {
	svc, store, user, _ := newServiceWithSender(t)

	// The same person, promoted. Nothing else about the account changes.
	user.Role = "staff"
	store.users[user.ID] = user

	_, err := svc.Login(context.Background(), testPhone, testPassword,
		Device{InstallationID: "inst_1"}, AudienceApp)

	if !errors.Is(err, ErrWrongAudience) {
		t.Fatalf("a staff account signed into the app: err = %v.\n"+
			"The phone would then hold a staff token, and staff may enrol "+
			"routers — which answers with the RADIUS secret in the clear.", err)
	}

	// And it names the right door, because the point of answering separately
	// is to be useful. Otherwise it is a politer way of saying no.
	var wrong WrongAudience
	if !errors.As(err, &wrong) {
		t.Fatalf("error does not carry where to go instead: %#v", err)
	}
	if wrong.Home != AudienceConsole {
		t.Errorf("sent to %q, want %q", wrong.Home, AudienceConsole)
	}
}

func TestAnOperatorCannotSignInToTheApp(t *testing.T) {
	svc, store, user, _ := newServiceWithSender(t)
	user.Role = "operator"
	store.users[user.ID] = user

	_, err := svc.Login(context.Background(), testPhone, testPassword,
		Device{}, AudienceApp)

	var wrong WrongAudience
	if !errors.As(err, &wrong) {
		t.Fatalf("an operator signed into the app: err = %v", err)
	}
	if wrong.Home != AudienceOperator {
		t.Errorf("sent to %q, want the portal", wrong.Home)
	}
}

func TestACustomerCannotSignInToTheDashboard(t *testing.T) {
	svc, _, _, _ := newServiceWithSender(t)

	_, err := svc.Login(context.Background(), testPhone, testPassword,
		Device{}, AudienceConsole)

	if !errors.Is(err, ErrWrongAudience) {
		t.Fatalf("a customer signed in at the console door: err = %v", err)
	}
}

func TestBothAppRolesStillSignIn(t *testing.T) {
	for _, role := range []string{"customer", "supplier"} {
		svc, store, user, _ := newServiceWithSender(t)
		user.Role = role
		store.users[user.ID] = user

		sess, err := svc.Login(context.Background(), testPhone, testPassword,
			Device{}, AudienceApp)
		if err != nil {
			t.Fatalf("%s refused at the app: %v", role, err)
		}

		_, _, aud, _, err := newIssuer(t).Verify(sess.AccessToken)
		if err != nil {
			t.Fatalf("verify: %v", err)
		}
		if aud != AudienceApp {
			t.Errorf("%s got a %q token from the app door", role, aud)
		}
	}
}

// ─── The ordering that is the security argument ──────────────────────────

// The wrong-door answer must come only after the password has been checked.
//
// If it came first, anyone could type a Yemeni phone number into the app and
// be told whether it is a NetLink staff account — an oracle for finding the
// administrators of the thing you want to attack. After the password check it
// discloses nothing: you already had the password.
func TestAWrongPasswordOnAStaffAccountLooksLikeAnyOtherWrongPassword(t *testing.T) {
	svc, store, user, _ := newServiceWithSender(t)
	user.Role = "admin"
	store.users[user.ID] = user

	_, err := svc.Login(context.Background(), testPhone, "not-the-password",
		Device{}, AudienceApp)

	if errors.Is(err, ErrWrongAudience) {
		t.Fatal("a wrong password on an admin account answered WRONG_AUDIENCE.\n" +
			"That turns sign-in into an oracle: type numbers until one says " +
			"'team account' and you have found the admins.")
	}
	if !errors.Is(err, ErrBadCredentials) {
		t.Errorf("err = %v, want ErrBadCredentials", err)
	}
}

// An account that does not exist must answer the same way as a wrong password,
// which was already true and must stay true now that there is a third answer.
func TestAnUnknownNumberStillLooksLikeAWrongPassword(t *testing.T) {
	svc, _, _, _ := newServiceWithSender(t)

	_, err := svc.Login(context.Background(), "+967700000000", testPassword,
		Device{}, AudienceConsole)

	if !errors.Is(err, ErrBadCredentials) {
		t.Errorf("err = %v, want ErrBadCredentials", err)
	}
}

// ─── Refreshing cannot change what a session may reach ───────────────────

// The one that matters most.
//
// An access token lasts fifteen minutes; a refresh token mints replacements
// for ninety days. If the audience were re-decided at each rotation, a token
// on a phone would only have to wait a quarter of an hour to become something
// else. It is stored on the refresh row and carried forward unchanged.
func TestRefreshingAnAppSessionNeverYieldsAConsoleToken(t *testing.T) {
	svc, _, _, _ := newServiceWithSender(t)
	ctx := context.Background()

	sess, err := svc.Login(ctx, testPhone, testPassword, Device{}, AudienceApp)
	if err != nil {
		t.Fatal(err)
	}

	iss := newIssuer(t)
	for i := 0; i < 5; i++ {
		sess, err = svc.Refresh(ctx, sess.RefreshToken)
		if err != nil {
			t.Fatalf("refresh %d: %v", i, err)
		}

		_, _, aud, _, err := iss.Verify(sess.AccessToken)
		if err != nil {
			t.Fatalf("verify after refresh %d: %v", i, err)
		}
		if aud != AudienceApp {
			t.Fatalf("after %d refreshes the session became %q", i+1, aud)
		}
	}
}

// A console session stays a console session too — the same property, checked
// in the direction where getting it wrong locks the team out rather than
// letting a phone in. Both are bugs; only one of them would be reported.
func TestRefreshingAConsoleSessionStaysConsole(t *testing.T) {
	svc, store, user, _ := newServiceWithSender(t)
	user.Role = "admin"
	store.users[user.ID] = user
	ctx := context.Background()

	sess, err := svc.Login(ctx, testPhone, testPassword, Device{}, AudienceConsole)
	if err != nil {
		t.Fatal(err)
	}

	sess, err = svc.Refresh(ctx, sess.RefreshToken)
	if err != nil {
		t.Fatalf("an admin's dashboard session could not be refreshed: %v", err)
	}

	_, _, aud, _, err := newIssuer(t).Verify(sess.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if aud != AudienceConsole {
		t.Errorf("audience %q after refresh, want console", aud)
	}
}

// Promotion ends the sessions that predate it.
//
// A customer who becomes staff is holding an app session. Letting it keep
// refreshing would hand the new staff role to a token on a phone — exactly
// what this whole change prevents at the front door, arriving through the back
// one instead. They sign in again, at the console.
func TestPromotingSomeoneEndsTheirPhoneSession(t *testing.T) {
	svc, store, user, _ := newServiceWithSender(t)
	ctx := context.Background()

	sess, err := svc.Login(ctx, testPhone, testPassword, Device{}, AudienceApp)
	if err != nil {
		t.Fatal(err)
	}

	user.Role = "staff"
	store.users[user.ID] = user

	if _, err := svc.Refresh(ctx, sess.RefreshToken); !errors.Is(err, ErrRefreshRejected) {
		t.Fatalf("err = %v, want ErrRefreshRejected.\n"+
			"A session minted for a phone went on refreshing after the account "+
			"became staff.", err)
	}
}

// ─── The refresh row records it ──────────────────────────────────────────

func TestTheAudienceIsStoredOnTheRefreshToken(t *testing.T) {
	svc, store, user, _ := newServiceWithSender(t)
	user.Role = "admin"
	store.users[user.ID] = user
	ctx := context.Background()

	sess, err := svc.Login(ctx, testPhone, testPassword, Device{}, AudienceConsole)
	if err != nil {
		t.Fatal(err)
	}

	row, err := store.RefreshByHash(ctx, HashRefreshToken(sess.RefreshToken))
	if err != nil {
		t.Fatal(err)
	}
	if row.Audience != AudienceConsole {
		t.Errorf("stored audience %q, want console — without it Refresh has "+
			"nothing to carry forward and has to guess", row.Audience)
	}
}

// ─── OTP verification is the other door into a session ───────────────────

// Registration completes through VerifyOTP, not Login. A check on Login alone
// would be a check somebody walks around.
func TestRegisteringCannotMintAConsoleSession(t *testing.T) {
	svc, _, sender := newBlank(t)
	ctx := context.Background()

	ch, err := svc.Register(ctx, registerInput())
	if err != nil {
		t.Fatal(err)
	}

	// Registration always creates a customer, so a console audience here is
	// a request for a token the role may not hold.
	_, err = svc.VerifyOTP(ctx, ch.ChallengeID, sender.sent[0], Device{}, AudienceConsole)
	if !errors.Is(err, ErrWrongAudience) {
		t.Fatalf("err = %v, want ErrWrongAudience.\n"+
			"A new account reached the console door through OTP verification.", err)
	}
}

func TestRegisteringThroughTheAppGivesAnAppSession(t *testing.T) {
	svc, _, sender := newBlank(t)
	ctx := context.Background()

	ch, err := svc.Register(ctx, registerInput())
	if err != nil {
		t.Fatal(err)
	}

	sess, err := svc.VerifyOTP(ctx, ch.ChallengeID, sender.sent[0], Device{}, AudienceApp)
	if err != nil {
		t.Fatal(err)
	}

	_, _, aud, _, err := newIssuer(t).Verify(sess.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if aud != AudienceApp {
		t.Errorf("a new customer got a %q session", aud)
	}
}
