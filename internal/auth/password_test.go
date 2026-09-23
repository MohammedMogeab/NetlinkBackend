package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashAndVerify(t *testing.T) {
	const password = "a-reasonable-password"

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}

	ok, err := VerifyPassword(password, hash)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Error("the correct password did not verify")
	}

	ok, err = VerifyPassword("the wrong password", hash)
	if err != nil {
		t.Fatalf("a wrong password returned an error: %v", err)
	}
	if ok {
		t.Error("a wrong password verified")
	}
}

// A wrong password is a normal answer, not a fault. If it came back as an
// error, every mistyped password would raise an alert and the real ones
// would be lost in the noise.
func TestWrongPasswordIsNotAnError(t *testing.T) {
	hash, _ := HashPassword("correct-password")

	if _, err := VerifyPassword("wrong", hash); err != nil {
		t.Errorf("err = %v, want nil", err)
	}
}

// The salt is what stops one cracked password revealing every account that
// shares it.
func TestSamePasswordHashesDifferentlyEachTime(t *testing.T) {
	const password = "the-same-password"

	a, _ := HashPassword(password)
	b, _ := HashPassword(password)

	if a == b {
		t.Fatal("two hashes of the same password are identical; there is no salt")
	}

	// Both must still verify.
	for _, h := range []string{a, b} {
		if ok, _ := VerifyPassword(password, h); !ok {
			t.Error("a salted hash did not verify")
		}
	}
}

// The whole reason for Argon2id. A fast hash lets someone who steals the
// table try billions of guesses a second on a GPU.
func TestHashingIsDeliberatelySlow(t *testing.T) {
	start := time.Now()
	if _, err := HashPassword("measure-me"); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)

	if took < 10*time.Millisecond {
		t.Errorf("hashing took %v. That is fast enough to brute force a "+
			"stolen database. Raise argonMemory or argonTime.", took)
	}
	if took > 2*time.Second {
		t.Errorf("hashing took %v, which is slow enough to be a way to "+
			"exhaust the server. Lower the parameters.", took)
	}
	t.Logf("one hash takes %v", took)
}

// The parameters travel inside the hash, so they can be raised later
// without locking anybody out.
func TestHashCarriesItsOwnParameters(t *testing.T) {
	hash, _ := HashPassword("something")

	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Errorf("hash does not say what made it: %q", hash)
	}
	if parts := strings.Split(hash, "$"); len(parts) != 6 {
		t.Errorf("hash has %d parts, want 6", len(parts))
	}
	if !strings.Contains(hash, "m=65536,t=2") {
		t.Errorf("hash does not carry its parameters: %q", hash)
	}
}

func TestMalformedHashIsAnError(t *testing.T) {
	cases := map[string]string{
		"empty":            "",
		"not a hash":       "hello",
		"wrong algorithm":  "$bcrypt$v=19$m=65536,t=2,p=4$c2FsdA$aGFzaA",
		"missing parts":    "$argon2id$v=19$m=65536,t=2,p=4",
		"bad base64":       "$argon2id$v=19$m=65536,t=2,p=4$!!!$!!!",
		"bad parameters":   "$argon2id$v=19$nonsense$c2FsdA$aGFzaA",
		"plaintext hiding": "$argon2id$password",
	}

	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			ok, err := VerifyPassword("anything", h)
			if err == nil {
				t.Error("a malformed hash was accepted as readable")
			}
			if ok {
				t.Error("a malformed hash verified")
			}
		})
	}
}

func TestNeedsRehash(t *testing.T) {
	current, _ := HashPassword("x")
	if NeedsRehash(current) {
		t.Error("a hash made with the current parameters wants a rehash")
	}

	weak := "$argon2id$v=19$m=4096,t=1,p=1$c2FsdHNhbHRzYWx0cw$aGFzaGhhc2hoYXNoaGFzaA"
	if !NeedsRehash(weak) {
		t.Error("a weak old hash does not want a rehash")
	}
	if !NeedsRehash("rubbish") {
		t.Error("an unreadable hash does not want a rehash")
	}
}

// ─── Validation ──────────────────────────────────────────────────────────

func TestValidatePassword(t *testing.T) {
	good := []string{
		"a-reasonable-password",
		"12345678a",
		"مرحبا بالعالم",
	}
	for _, p := range good {
		if err := ValidatePassword(p); err != nil {
			t.Errorf("ValidatePassword(%q) = %v, want nil", p, err)
		}
	}

	t.Run("too short", func(t *testing.T) {
		for _, p := range []string{"", "short", "1234567"} {
			if err := ValidatePassword(p); err != ErrPasswordTooShort {
				t.Errorf("ValidatePassword(%q) = %v, want ErrPasswordTooShort", p, err)
			}
		}
	})

	t.Run("common", func(t *testing.T) {
		for _, p := range []string{
			"password", "12345678", "netlink123", "yemen123", "PASSWORD",
		} {
			if err := ValidatePassword(p); err != ErrPasswordCommon {
				t.Errorf("ValidatePassword(%q) = %v, want ErrPasswordCommon", p, err)
			}
		}
	})
}

// Arabic is the primary language. Counting bytes rather than characters
// would reject a perfectly good Arabic password as too short.
func TestPasswordLengthCountsCharactersNotBytes(t *testing.T) {
	// 12 characters, but 21 bytes. len() would call this 21 and pass for
	// the wrong reason; a shorter Arabic password would be rejected for the
	// wrong reason too.
	const arabic = "كلمة سر قوية"

	if err := ValidatePassword(arabic); err != nil {
		t.Errorf("an Arabic password of %d characters was rejected: %v",
			len([]rune(arabic)), err)
	}
}

// ─── Timing ──────────────────────────────────────────────────────────────

// Answering identically is not enough if the timing differs. Returning
// immediately for an unknown number and taking 50 ms for a real one tells
// an attacker which Yemeni numbers hold NetLink accounts.
func TestUnknownAccountTakesTheSameTime(t *testing.T) {
	hash, _ := HashPassword("a-real-password")

	const rounds = 5

	var real, absent time.Duration
	for i := 0; i < rounds; i++ {
		start := time.Now()
		_, _ = VerifyPassword("a-guess", hash)
		real += time.Since(start)

		start = time.Now()
		VerifyAgainstNothing("a-guess")
		absent += time.Since(start)
	}

	real /= rounds
	absent /= rounds

	// Within 3x of each other. Exact timing is not achievable and not the
	// point; what matters is that one is not instant while the other is not.
	if absent*3 < real || real*3 < absent {
		t.Errorf("known account took %v, unknown took %v. "+
			"The difference reveals which numbers are registered.", real, absent)
	}
	t.Logf("known %v, unknown %v", real, absent)
}

func BenchmarkHashPassword(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = HashPassword("benchmark-password")
	}
}

// The bug the test above is really guarding against: an Arabic password
// that is long enough to a person but short in bytes, or the reverse.
func TestArabicPasswordLengthEdges(t *testing.T) {
	// 7 characters — too short, and must be rejected even though it is
	// 13 bytes, which a byte count would wave through.
	const short = "كلمةسرق"
	if err := ValidatePassword(short); err != ErrPasswordTooShort {
		t.Errorf("a 7-character Arabic password (%d bytes) gave %v, "+
			"want ErrPasswordTooShort. Counting bytes would let it pass.",
			len(short), err)
	}

	// 8 characters — the minimum, and must be accepted.
	const exactly = "كلمةسرقو"
	if err := ValidatePassword(exactly); err != nil {
		t.Errorf("an 8-character Arabic password was rejected: %v", err)
	}
}
