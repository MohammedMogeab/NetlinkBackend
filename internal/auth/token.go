// Package auth issues and checks the tokens the mobile app uses.
//
// Two different things, deliberately built differently:
//
//	access token   short-lived, signed, stateless. Checked without a
//	               database read, because it is checked on every request.
//
//	refresh token  long-lived, opaque, stored hashed. Checked against the
//	               database, because it must be revocable — a signed token
//	               that cannot be revoked is a session nobody can end.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const (
	// AccessTTL is 900 seconds, as API.md section 3 recommends.
	//
	// Short because an access token cannot be revoked. This is the window
	// in which a stolen one still works, so it is a real number rather than
	// a convenience.
	AccessTTL = 15 * time.Minute

	// RefreshTTL is long, because the customer must not be signed out while
	// their phone has no connectivity — which in Yemen may be days.
	RefreshTTL = 90 * 24 * time.Hour
)

var (
	ErrMalformed = errors.New("token is malformed")
	ErrSignature = errors.New("token signature does not match")
	ErrExpired   = errors.New("token has expired")
)

// claims is what an access token carries.
//
// Only what authorisation needs. No phone number, no name, no email: an
// access token travels through logs, crash reports and proxies, and every
// field in it is a field that leaks.
type claims struct {
	UserID uuid.UUID `json:"u"`
	Role   string    `json:"r"`

	// Audience is which front door this token was minted at — see
	// audience.go. Empty on tokens issued before audiences existed; Verify
	// fills those in from the role.
	Audience string `json:"a,omitempty"`

	// Device is the installation this session was opened on, when there is
	// one. It is here so GET /me/devices can say which row is the phone
	// asking — the alternative is guessing from last_active_at, and offering
	// to sign somebody out of the device they are holding is worse than not
	// marking it at all.
	//
	// Empty for sessions with no device: netlinkctl and the two web clients
	// send none.
	Device string `json:"d,omitempty"`

	Expiry int64 `json:"e"`
	Issued int64 `json:"i"`
}

// Issuer signs and checks access tokens.
type Issuer struct {
	key []byte
	now func() time.Time
}

// NewIssuer takes the signing key. It must be at least 32 bytes.
func NewIssuer(key []byte) (*Issuer, error) {
	if len(key) < 32 {
		return nil, fmt.Errorf("token key must be at least 32 bytes, got %d", len(key))
	}
	k := make([]byte, len(key))
	copy(k, key)
	return &Issuer{key: k, now: time.Now}, nil
}

// Access issues a signed access token.
//
// The format is our own rather than a JWT. A JWT would bring an algorithm
// field the caller chooses, which is the source of the whole family of
// "alg: none" and RS256-to-HS256 confusion attacks. Here there is one
// algorithm, it is not negotiable, and there is nothing to confuse.
func (i *Issuer) Access(userID uuid.UUID, role, audience, device string) (token string, expiresIn int, err error) {
	now := i.now()
	exp := now.Add(AccessTTL)

	// Refused rather than defaulted. Every caller reaches here through
	// Service.issue, which has already decided the audience; an empty one
	// means a new code path forgot to, and the safe answer to that is to fail
	// loudly now rather than mint a token whose reach nobody chose.
	if !KnownAudience(audience) {
		return "", 0, fmt.Errorf("access token audience %q is not one of app, console, operator", audience)
	}

	body, err := json.Marshal(claims{
		UserID:   userID,
		Role:     role,
		Audience: audience,
		Device:   device,
		Expiry:   exp.Unix(),
		Issued:   now.Unix(),
	})
	if err != nil {
		return "", 0, err
	}

	payload := base64.RawURLEncoding.EncodeToString(body)
	sig := base64.RawURLEncoding.EncodeToString(i.sign([]byte(payload)))

	return payload + "." + sig, int(AccessTTL.Seconds()), nil
}

// Verify checks an access token and returns who it belongs to.
//
// The signature is checked before the contents are parsed. Parsing attacker
// input before proving it is ours means the parser itself is attack surface.
func (i *Issuer) Verify(token string) (uuid.UUID, string, string, string, error) {
	dot := -1
	for n := 0; n < len(token); n++ {
		if token[n] == '.' {
			if dot >= 0 {
				return uuid.Nil, "", "", "", ErrMalformed // more than one separator
			}
			dot = n
		}
	}
	if dot <= 0 || dot == len(token)-1 {
		return uuid.Nil, "", "", "", ErrMalformed
	}

	payload, sig := token[:dot], token[dot+1:]

	want, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return uuid.Nil, "", "", "", ErrMalformed
	}
	if subtle.ConstantTimeCompare(want, i.sign([]byte(payload))) != 1 {
		return uuid.Nil, "", "", "", ErrSignature
	}

	body, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return uuid.Nil, "", "", "", ErrMalformed
	}

	var c claims
	if err := json.Unmarshal(body, &c); err != nil {
		return uuid.Nil, "", "", "", ErrMalformed
	}

	// Expiry last, so an expired token is still reported as expired rather
	// than as malformed. The app treats the two differently: expired means
	// refresh and retry, malformed means sign in again.
	if i.now().Unix() >= c.Expiry {
		return uuid.Nil, "", "", "", ErrExpired
	}
	if c.UserID == uuid.Nil {
		return uuid.Nil, "", "", "", ErrMalformed
	}

	// A token minted before audiences existed carries none. Read it as the
	// audience its role belongs to, so deploying this does not sign out
	// everyone holding a valid token.
	//
	// This is not a hole held open. The claim is signed, so the role is not
	// the caller's to choose; these tokens already exist and already work;
	// and they are gone in at most AccessTTL, after which every token says
	// explicitly what it is for. Team *refresh* tokens are revoked by
	// migration 0021, so this window does not extend past one quarter-hour.
	if c.Audience == "" {
		c.Audience = AudienceFor(c.Role)
	}

	return c.UserID, c.Role, c.Audience, c.Device, nil
}

func (i *Issuer) sign(payload []byte) []byte {
	m := hmac.New(sha256.New, i.key)
	m.Write([]byte("netlink-access-v1"))
	m.Write([]byte{0})
	m.Write(payload)
	return m.Sum(nil)
}

// ─── Refresh tokens ──────────────────────────────────────────────────────

// RefreshToken is a freshly minted refresh token.
//
// Value is given to the client once and never again. Hash is what the
// database keeps, so a stolen dump cannot be replayed as a session.
type RefreshToken struct {
	Value  string
	Hash   []byte
	Expiry time.Time
}

// NewRefreshToken makes a 256-bit random token.
//
// Opaque and random, not signed. A signed token proves itself without a
// database read, which sounds efficient until you need to end a session and
// find you cannot. Refresh tokens must be revocable, so they are looked up.
func NewRefreshToken(now time.Time) (RefreshToken, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return RefreshToken{}, fmt.Errorf("generate refresh token: %w", err)
	}

	value := base64.RawURLEncoding.EncodeToString(b[:])
	return RefreshToken{
		Value:  value,
		Hash:   HashRefreshToken(value),
		Expiry: now.Add(RefreshTTL),
	}, nil
}

// HashRefreshToken is how a presented token is looked up.
//
// Plain SHA-256, not a slow hash. The token is 256 bits of randomness, so
// there is nothing to brute force; a slow hash here would only make every
// refresh slower for no gain. That reasoning does not carry over to account
// passwords, which humans choose — those use Argon2id.
func HashRefreshToken(value string) []byte {
	sum := sha256.Sum256([]byte("netlink-refresh-v1\x00" + value))
	return sum[:]
}

// ─── OTP ─────────────────────────────────────────────────────────────────

// NewOTP makes a six-digit code from a real random source.
//
// Not math/rand. An OTP guessable from the time of day is not an OTP.
func NewOTP() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate otp: %w", err)
	}
	n := binary.BigEndian.Uint64(b[:]) % 1_000_000
	return fmt.Sprintf("%06d", n), nil
}

// HashOTP keys the hash so a stolen database does not reveal live codes.
//
// A six-digit code has a million possibilities, which a plain hash gives up
// instantly. What actually protects it is the attempt limit — five tries,
// then the challenge is burned — and the short expiry.
func HashOTP(key []byte, phone, code string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("netlink-otp-v1"))
	m.Write([]byte{0})
	m.Write([]byte(phone))
	m.Write([]byte{0})
	m.Write([]byte(code))
	return m.Sum(nil)
}

// VerifyOTP compares in constant time.
func VerifyOTP(key []byte, phone, code string, stored []byte) bool {
	return subtle.ConstantTimeCompare(HashOTP(key, phone, code), stored) == 1
}
