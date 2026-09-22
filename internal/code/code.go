// Package code makes and checks access codes.
//
// There is no password. The code alone connects the customer, so the code is
// the entire credential. Two things follow from that, and neither is optional:
//
//  1. The random part must come from a real random source, never from the
//     phone number, the name, or the vanity part.
//
//  2. The code is never stored. We store a keyed hash, and the key lives
//     outside the database. Someone who copies the cards table gets nothing.
//
// Storing a keyed hash is only possible because the hotspot is configured
// login-by=http-pap. CHAP would force the server to know the real code.
package code

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
)

// Alphabet has no O or 0, and no I or 1.
//
// These codes get read aloud down a phone line by a supplier to a customer,
// and typed into a captive portal on a cracked screen. Removing the pairs
// people confuse is worth more than the two extra symbols.
const Alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

const (
	// Prefix marks a code as ours at the point of sale and in support calls.
	Prefix = "NL"

	// RandomLength is the number of random characters the server adds.
	//
	// Eight. Do not lower this without redoing the arithmetic below.
	//
	// API.md section 12.1 suggests four and says four is only safe if
	// per-code and per-NAS lockout is guaranteed. Four is not safe at all.
	//
	// The question that matters is not "how long to guess one customer's
	// code". An attacker does not care whose code they find. It is "how long
	// to hit ANY valid code", and that gets easier the more we sell.
	//
	// At the Year 1 target of 500,000 live cards, and the 300 failures per
	// hour per router this service allows:
	//
	//	chars   space     a guess hits      time to first hit
	//	  4     1.0e6     1 in 2            immediately
	//	  6     1.1e9     1 in 2,147        7 hours   from ONE router
	//	  8     1.1e12    1 in 2,199,023    10 months from ONE router
	//
	// Six would give someone with access to a single shop router a working
	// code before lunch tomorrow.
	//
	// Eight also fixes a second problem. Codes must be unique, so a clash at
	// issue means a retry. Among 500,000 codes, six characters produces
	// about 116 clashes; eight produces 0.11.
	RandomLength = 8

	// MaxVanity is how much of the code a customer may choose.
	// The vanity part is public. It is not a secret and is never treated
	// as one.
	MaxVanity = 6
)

var (
	ErrTooShort    = errors.New("code is too short")
	ErrBadPrefix   = errors.New("code does not start with NL")
	ErrBadChar     = errors.New("code contains a character outside the alphabet")
	ErrVanityLong  = errors.New("vanity part is longer than 6 characters")
	ErrVanityChars = errors.New("vanity part contains a character outside the alphabet")
)

// Generate makes a new code. vanity may be empty.
//
//	Generate("")       → "NLK7M2PQ"
//	Generate("AHMED")  → "NLAHMEDK7M2PQ"
//
// The vanity part survives a top-up or a rotation. Only the random tail
// changes, so the customer keeps a code they recognise.
func Generate(vanity string) (string, error) {
	vanity = strings.ToUpper(strings.TrimSpace(vanity))

	if len(vanity) > MaxVanity {
		return "", ErrVanityLong
	}
	for _, r := range vanity {
		if !strings.ContainsRune(Alphabet, r) {
			return "", ErrVanityChars
		}
	}

	tail, err := randomString(RandomLength)
	if err != nil {
		return "", fmt.Errorf("generate code: %w", err)
	}
	return Prefix + vanity + tail, nil
}

// randomString takes characters from crypto/rand.
//
// It rejects values that would bias the result rather than using a plain
// modulo. The bias would be small, but this is the whole credential.
func randomString(n int) (string, error) {
	const max = 256 - (256 % len(Alphabet))

	out := make([]byte, 0, n)
	buf := make([]byte, n)

	for len(out) < n {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if int(b) >= max {
				continue // would bias the result
			}
			out = append(out, Alphabet[int(b)%len(Alphabet)])
			if len(out) == n {
				break
			}
		}
	}
	return string(out), nil
}

// Normalize turns whatever the customer typed into the canonical form.
//
// It accepts the realm suffix, lower case, spaces and dashes, because all of
// those turn up in real logins:
//
//	"nlahmed7k4m@free" → "NLAHMED0000"
//	"NL-AHMED-7K4M"    → "NLAHMED0000"
//	" nlahmed7k4m "    → "NLAHMED0000"
func Normalize(login string) string {
	s := strings.TrimSpace(login)

	// Strip the realm. It is only a routing label; it never changes a rule.
	if i := strings.IndexByte(s, '@'); i >= 0 {
		s = s[:i]
	}

	s = strings.ToUpper(s)
	s = strings.NewReplacer("-", "", " ", "", "_", "").Replace(s)
	return s
}

// SplitLogin separates the code from the realm.
//
// The realm is kept only for logging and for moving routers over to the new
// system. It is never used to decide anything: one code works at every
// hotspot in the country.
func SplitLogin(login string) (code, realm string) {
	s := strings.TrimSpace(login)
	if i := strings.IndexByte(s, '@'); i >= 0 {
		return Normalize(s[:i]), strings.ToLower(s[i+1:])
	}
	return Normalize(s), ""
}

// Validate checks the shape of a code before we go anywhere near a database.
//
// This is cheap and it throws away most nonsense from a code-guessing attack
// before it can cost us a query.
func Validate(c string) error {
	if !strings.HasPrefix(c, Prefix) {
		return ErrBadPrefix
	}
	if len(c) < len(Prefix)+RandomLength {
		return ErrTooShort
	}
	for _, r := range c[len(Prefix):] {
		if !strings.ContainsRune(Alphabet, r) {
			return ErrBadChar
		}
	}
	return nil
}

// ─── Keyed hashing ───────────────────────────────────────────────────────

// Hasher turns a code into the two values we store.
//
// The key is loaded from the secret store at startup and is never written to
// the database. That separation is the entire protection: a stolen database
// dump cannot be turned back into working vouchers.
type Hasher struct {
	key []byte
}

// NewHasher takes the server key. It must be at least 32 bytes.
func NewHasher(key []byte) (*Hasher, error) {
	if len(key) < 32 {
		return nil, fmt.Errorf("code key must be at least 32 bytes, got %d", len(key))
	}
	k := make([]byte, len(key))
	copy(k, key)
	return &Hasher{key: k}, nil
}

// Mac is what we compare against when checking a login.
func (h *Hasher) Mac(c string) []byte {
	return h.sum("netlink-code-mac-v1", c)
}

// Lookup is what we search the table by.
//
// It is a separate value from Mac so that the column we index on is not the
// same value we compare secrets with. Both need the key.
func (h *Hasher) Lookup(c string) []byte {
	return h.sum("netlink-code-lookup-v1", c)[:16]
}

func (h *Hasher) sum(domain, c string) []byte {
	m := hmac.New(sha256.New, h.key)
	m.Write([]byte(domain))
	m.Write([]byte{0})
	m.Write([]byte(Normalize(c)))
	return m.Sum(nil)
}

// Verify reports whether a typed code matches a stored mac.
//
// The comparison takes the same time whichever way it goes, so an attacker
// cannot learn anything from how long a rejection took.
func (h *Hasher) Verify(typed string, storedMac []byte) bool {
	return subtle.ConstantTimeCompare(h.Mac(typed), storedMac) == 1
}
