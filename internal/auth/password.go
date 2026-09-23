package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Account passwords use Argon2id, deliberately slow.
//
// This is the opposite decision from access codes and refresh tokens, and
// the reason is the same in both directions: what matters is where the
// randomness comes from.
//
//	refresh token   256 bits from crypto/rand   nothing to guess   SHA-256
//	access code     8 characters from crypto/rand                  HMAC
//	account password   chosen by a person       very guessable     Argon2id
//
// A human picks "ahmed1234". A fast hash lets somebody who steals the
// database try billions of those a second on a GPU. A slow hash is the only
// thing that makes a weak password expensive to attack, and passwords are
// weak because people choose them.

const (
	// Tuned for roughly 50 ms on a modest server.
	//
	// 50 ms is invisible to a customer signing in once, and brutal to
	// somebody working through a stolen table. It is the whole point of the
	// choice, so do not lower it to make a benchmark look better.
	argonTime    = 2
	argonMemory  = 64 * 1024 // 64 MiB
	argonKeyLen  = 32
	argonSaltLen = 16
)

var (
	ErrPasswordTooShort = errors.New("password must be at least 8 characters")
	ErrPasswordCommon   = errors.New("password is too common")
	ErrHashMalformed    = errors.New("stored password hash is malformed")
)

// commonPasswords is the denylist required by SRS FR-AUTH-09.
//
// Short on purpose. A long list belongs in a file loaded at startup; this
// covers what people actually type when asked to invent a password in a
// hurry, plus the local variants a global list would miss.
var commonPasswords = map[string]bool{
	"password": true, "12345678": true, "123456789": true, "1234567890": true,
	"qwerty123": true, "password1": true, "password123": true, "11111111": true,
	"00000000": true, "abc12345": true, "iloveyou": true, "sunshine": true,
	"princess": true, "football": true, "welcome1": true, "admin123": true,
	"netlink": true, "netlink123": true, "internet": true, "wifi1234": true,
	"yemen123": true, "sanaa123": true, "aden1234": true,
}

// ValidatePassword checks a new password before it is ever hashed.
//
// SRS FR-AUTH-09: at least 8 characters, and not on a common list.
func ValidatePassword(p string) error {
	if len([]rune(p)) < 8 {
		return ErrPasswordTooShort
	}
	if commonPasswords[strings.ToLower(strings.TrimSpace(p))] {
		return ErrPasswordCommon
	}
	return nil
}

// HashPassword returns a self-describing hash.
//
//	$argon2id$v=19$m=65536,t=2,p=4$<salt>$<hash>
//
// The parameters travel with the hash, so they can be raised later without
// invalidating everyone's password. An old hash keeps verifying under its
// own parameters, and can be re-hashed at the next successful sign-in.
func HashPassword(password string) (string, error) {
	return hashWith(password, argonMemory, argonTime, parallelism())
}

// hashWith is HashPassword with explicit parameters.
//
// Only used to raise the cost later, and by the test that proves an old
// weak hash is upgraded at the next sign-in.
func hashWith(password string, memory, time uint32, par uint8) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}

	sum := argon2.IDKey([]byte(password), salt, time, memory, par, argonKeyLen)

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, memory, time, par,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum),
	), nil
}

// VerifyPassword checks a password against a stored hash.
//
// It returns an error only when the stored hash cannot be read. A wrong
// password is (false, nil) — a normal answer, not a fault, and it must not
// be logged as one or every mistyped password becomes an alert.
func VerifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrHashMalformed
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, ErrHashMalformed
	}
	if version != argon2.Version {
		return false, ErrHashMalformed
	}

	var memory, time uint32
	var par uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &par); err != nil {
		return false, ErrHashMalformed
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, ErrHashMalformed
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, ErrHashMalformed
	}

	// The stored parameters are used, not the current ones, so raising the
	// cost later does not lock anybody out.
	got := argon2.IDKey([]byte(password), salt, time, memory, par, uint32(len(want)))

	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// NeedsRehash reports whether a hash was made with weaker parameters than we
// use now, so it can be upgraded at the next successful sign-in.
func NeedsRehash(encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 {
		return true
	}

	var memory, time uint32
	var par uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &par); err != nil {
		return true
	}
	return memory < argonMemory || time < argonTime
}

func parallelism() uint8 {
	n := runtime.NumCPU()
	if n > 4 {
		n = 4
	}
	if n < 1 {
		n = 1
	}
	return uint8(n)
}

// ─── Timing ──────────────────────────────────────────────────────────────

// dummyHash is verified against when no account exists for a phone number.
//
// Without it, sign-in for an unknown number returns immediately while a real
// one takes 50 ms, and that difference alone tells an attacker which Yemeni
// numbers hold NetLink accounts. API.md section 12.3 forbids enumeration;
// answering the same way is not enough if the timing differs.
var dummyHash string

func init() {
	h, err := HashPassword("this password belongs to nobody")
	if err != nil {
		panic("auth: cannot hash the dummy password: " + err.Error())
	}
	dummyHash = h
}

// VerifyAgainstNothing burns the same time a real check would.
//
// Call it when the account was not found, then reject.
func VerifyAgainstNothing(password string) {
	_, _ = VerifyPassword(password, dummyHash)
}
