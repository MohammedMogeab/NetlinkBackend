package auth

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var testKey = []byte("a-test-signing-key-long-enough-32")

func newIssuer(t *testing.T) *Issuer {
	t.Helper()
	i, err := NewIssuer(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func TestShortKeyIsRefused(t *testing.T) {
	if _, err := NewIssuer([]byte("short")); err == nil {
		t.Error("a short signing key was accepted")
	}
}

func TestAccessRoundTrip(t *testing.T) {
	i := newIssuer(t)
	user := uuid.New()

	token, expiresIn, err := i.Access(user, "customer", AudienceApp, "")
	if err != nil {
		t.Fatal(err)
	}
	if expiresIn != 900 {
		t.Errorf("expiresIn = %d, want 900 (API.md section 3)", expiresIn)
	}

	gotUser, gotRole, _, _, err := i.Verify(token)
	if err != nil {
		t.Fatal(err)
	}
	if gotUser != user {
		t.Errorf("user = %s, want %s", gotUser, user)
	}
	if gotRole != "customer" {
		t.Errorf("role = %q, want customer", gotRole)
	}
}

// A token signed with a different key must never verify. Without this, any
// server that ever held a key could mint tokens for ours forever.
func TestTokenFromAnotherKeyIsRejected(t *testing.T) {
	mine := newIssuer(t)
	theirs, _ := NewIssuer([]byte("a-different-key-also-long-enough32"))

	token, _, _ := theirs.Access(uuid.New(), "customer", AudienceApp, "")

	if _, _, _, _, err := mine.Verify(token); err != ErrSignature {
		t.Errorf("err = %v, want ErrSignature", err)
	}
}

// The whole reason this is not a JWT. A JWT carries the algorithm in the
// token, chosen by whoever sends it, which is where "alg: none" comes from.
// Here there is one algorithm and nothing to negotiate.
func TestPayloadCannotBeEditedWithoutTheKey(t *testing.T) {
	i := newIssuer(t)
	victim, attacker := uuid.New(), uuid.New()

	token, _, _ := i.Access(victim, "customer", AudienceApp, "")
	payload, sig, _ := strings.Cut(token, ".")

	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}

	var c claims
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}

	// Try to become somebody else, and an admin while we are at it.
	c.UserID = attacker
	c.Role = "staff"
	c.Expiry = time.Now().Add(100 * 365 * 24 * time.Hour).Unix()

	edited, _ := json.Marshal(c)
	forged := base64.RawURLEncoding.EncodeToString(edited) + "." + sig

	if _, _, _, _, err := i.Verify(forged); err != ErrSignature {
		t.Fatalf("an edited token verified with err = %v. "+
			"Anyone holding a token could become anyone else.", err)
	}
}

func TestExpiredTokenIsReportedAsExpired(t *testing.T) {
	i := newIssuer(t)

	// Issue in the past so it is already dead.
	i.now = func() time.Time { return time.Now().Add(-2 * AccessTTL) }
	token, _, _ := i.Access(uuid.New(), "customer", AudienceApp, "")

	i.now = time.Now

	// Expired, not malformed. The app refreshes on one and signs the
	// customer out on the other.
	if _, _, _, _, err := i.Verify(token); err != ErrExpired {
		t.Errorf("err = %v, want ErrExpired", err)
	}
}

func TestMalformedTokens(t *testing.T) {
	i := newIssuer(t)
	valid, _, _ := i.Access(uuid.New(), "customer", AudienceApp, "")
	payload, sig, _ := strings.Cut(valid, ".")

	cases := map[string]string{
		"empty":          "",
		"no separator":   "abcdef",
		"two separators": payload + "." + sig + ".extra",
		"no signature":   payload + ".",
		"no payload":     "." + sig,
		"not base64":     "!!!.@@@",
		"signature only": sig,
		"separator only": ".",
		"reversed":       sig + "." + payload,
	}

	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, _, _, err := i.Verify(token); err == nil {
				t.Errorf("%q was accepted", token)
			}
		})
	}
}

// An access token travels through logs, crash reports and proxies. Every
// field in it is a field that leaks.
func TestAccessTokenCarriesNoPersonalData(t *testing.T) {
	i := newIssuer(t)
	token, _, _ := i.Access(uuid.New(), "customer", AudienceApp, "")

	payload, _, _ := strings.Cut(token, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)

	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}

	for _, forbidden := range []string{
		"phone", "email", "name", "fullName", "password", "code",
	} {
		if _, found := fields[forbidden]; found {
			t.Errorf("the access token carries %q", forbidden)
		}
	}
}

// ─── Refresh tokens ──────────────────────────────────────────────────────

func TestRefreshTokensAreUniqueAndLongEnough(t *testing.T) {
	now := time.Now()
	seen := make(map[string]bool, 5000)

	for n := 0; n < 5000; n++ {
		tok, err := NewRefreshToken(now)
		if err != nil {
			t.Fatal(err)
		}
		if seen[tok.Value] {
			t.Fatalf("a refresh token repeated after %d draws", n)
		}
		seen[tok.Value] = true

		// 32 bytes base64 without padding.
		if len(tok.Value) < 40 {
			t.Fatalf("refresh token is only %d characters", len(tok.Value))
		}
	}
}

func TestRefreshTokenExpiry(t *testing.T) {
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)

	tok, err := NewRefreshToken(now)
	if err != nil {
		t.Fatal(err)
	}
	if want := now.Add(RefreshTTL); !tok.Expiry.Equal(want) {
		t.Errorf("expiry = %v, want %v", tok.Expiry, want)
	}
}

// The token itself is never stored, so a stolen database dump cannot be
// replayed as a live session.
func TestRefreshTokenHashIsStableAndNotTheToken(t *testing.T) {
	tok, err := NewRefreshToken(time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if string(tok.Hash) == tok.Value {
		t.Fatal("the stored hash is the token itself")
	}
	if len(tok.Hash) != 32 {
		t.Errorf("hash is %d bytes, want 32", len(tok.Hash))
	}

	// Looking it up again must produce the same value.
	again := HashRefreshToken(tok.Value)
	if string(again) != string(tok.Hash) {
		t.Error("hashing the same token twice gave different results")
	}

	other, _ := NewRefreshToken(time.Now())
	if string(HashRefreshToken(other.Value)) == string(tok.Hash) {
		t.Error("two different tokens hashed the same")
	}
}

// ─── OTP ─────────────────────────────────────────────────────────────────

func TestOTPIsSixDigits(t *testing.T) {
	for n := 0; n < 500; n++ {
		code, err := NewOTP()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != 6 {
			t.Fatalf("%q is %d characters, want 6", code, len(code))
		}
		for _, r := range code {
			if r < '0' || r > '9' {
				t.Fatalf("%q contains a non-digit", code)
			}
		}
	}
}

// A code guessable from the time of day is not a code.
func TestOTPUsesTheWholeRange(t *testing.T) {
	first := map[byte]int{}

	for n := 0; n < 3000; n++ {
		code, _ := NewOTP()
		first[code[0]]++
	}

	// All ten leading digits should appear, including the zeros that a
	// naive implementation drops.
	if len(first) != 10 {
		t.Errorf("only %d distinct leading digits in 3000 codes", len(first))
	}
}

func TestOTPVerify(t *testing.T) {
	key := []byte("otp-key-that-is-long-enough-here")
	const phone = "+967771234567"

	code, _ := NewOTP()
	stored := HashOTP(key, phone, code)

	if !VerifyOTP(key, phone, code, stored) {
		t.Error("the correct code did not verify")
	}
	if VerifyOTP(key, phone, "000000", stored) {
		t.Error("a wrong code verified")
	}
}

// The hash is bound to the phone number, so a code sent to one number
// cannot be replayed against another.
func TestOTPIsBoundToThePhoneNumber(t *testing.T) {
	key := []byte("otp-key-that-is-long-enough-here")
	code, _ := NewOTP()

	stored := HashOTP(key, "+967771234567", code)

	if VerifyOTP(key, "+967777777777", code, stored) {
		t.Error("a code issued for one number verified against another")
	}
}

func TestOTPIsBoundToTheKey(t *testing.T) {
	code, _ := NewOTP()
	const phone = "+967771234567"

	stored := HashOTP([]byte("first-key-long-enough-for-this-1"), phone, code)

	if VerifyOTP([]byte("second-key-long-enough-for-this"), phone, code, stored) {
		t.Error("a code hashed under one key verified under another")
	}
}
