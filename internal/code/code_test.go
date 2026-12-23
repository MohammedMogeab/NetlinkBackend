package code

import (
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	t.Run("no vanity", func(t *testing.T) {
		c, err := Generate("")
		if err != nil {
			t.Fatal(err)
		}
		if want := len(Prefix) + RandomLength; len(c) != want {
			t.Errorf("len(%q) = %d, want %d", c, len(c), want)
		}
		if err := Validate(c); err != nil {
			t.Errorf("a generated code failed Validate: %v", err)
		}
	})

	t.Run("with vanity", func(t *testing.T) {
		c, err := Generate("AHMED")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(c, "NLAHMED") {
			t.Errorf("%q should start with NLAHMED", c)
		}
		if len(c) != len("NLAHMED")+RandomLength {
			t.Errorf("len(%q) = %d", c, len(c))
		}
	})

	t.Run("vanity is upper-cased", func(t *testing.T) {
		c, _ := Generate("ahmed")
		if !strings.HasPrefix(c, "NLAHMED") {
			t.Errorf("%q should start with NLAHMED", c)
		}
	})

	t.Run("vanity longer than 6 is refused", func(t *testing.T) {
		if _, err := Generate("ABCDEFG"); err != ErrVanityLong {
			t.Errorf("err = %v, want ErrVanityLong", err)
		}
	})

	t.Run("confusable characters are refused in vanity", func(t *testing.T) {
		for _, v := range []string{"HELLO", "AHM0D", "L1NK"} {
			if _, err := Generate(v); err != ErrVanityChars {
				t.Errorf("Generate(%q) err = %v, want ErrVanityChars", v, err)
			}
		}
	})
}

// The alphabet exists so a supplier can read a code down a phone line
// without the customer typing the wrong character.
func TestAlphabetHasNoConfusableCharacters(t *testing.T) {
	for _, r := range "O0I1" {
		if strings.ContainsRune(Alphabet, r) {
			t.Errorf("%q is in the alphabet; O/0 and I/1 must not be", r)
		}
	}
	if len(Alphabet) != 32 {
		t.Errorf("alphabet is %d characters, expected 32", len(Alphabet))
	}
	seen := map[rune]bool{}
	for _, r := range Alphabet {
		if seen[r] {
			t.Errorf("%q appears twice in the alphabet", r)
		}
		seen[r] = true
	}
}

// The size of the random tail is a security decision, not a style one.
// This test exists so it cannot be quietly lowered.
//
// An attacker does not care whose code they find. What matters is how long
// it takes to hit ANY valid code, and that gets easier the more cards we
// sell. At the Year 1 target of 500,000 cards, and the 300 failures per hour
// per router the limiter allows:
//
//	chars   a guess hits      time to first hit from one router
//	  4     1 in 2            immediately
//	  6     1 in 2,147        7 hours
//	  8     1 in 2,199,023    10 months
//
// This test was originally written against six characters and caught the
// problem by failing on a collision.
func TestRandomTailIsLongEnough(t *testing.T) {
	const (
		cards            = 500_000 // Year 1 target
		guessesPerHour   = 300     // Limiter.PerRouter
		wantMonthsToHit  = 6.0     // from a single router
		wantMaxCollision = 1.0     // expected clashes among `cards` codes
	)

	space := 1.0
	for i := 0; i < RandomLength; i++ {
		space *= float64(len(Alphabet))
	}

	hoursToHit := space / cards / guessesPerHour
	if months := hoursToHit / 24 / 30; months < wantMonthsToHit {
		t.Errorf("%d random characters gives %.1f months to guess a valid "+
			"code from one router; want at least %.0f. Raise RandomLength.",
			RandomLength, months, wantMonthsToHit)
	}

	// Birthday problem: about n^2 / 2N clashes among n codes.
	if c := float64(cards) * float64(cards) / (2 * space); c > wantMaxCollision {
		t.Errorf("%d random characters gives about %.0f clashes among %d "+
			"codes; want under %.0f", RandomLength, c, cards, wantMaxCollision)
	}
}

// The code is the whole credential. If the random tail repeated, two
// customers would share internet.
//
// 20,000 draws from a space of 32^8 gives roughly a 0.02% chance of a
// collision, so this is stable in CI. At six characters it was about 19% —
// which is how the problem above was found.
func TestGeneratedCodesDoNotRepeat(t *testing.T) {
	const n = 20000
	seen := make(map[string]bool, n)

	for i := 0; i < n; i++ {
		c, err := Generate("")
		if err != nil {
			t.Fatal(err)
		}
		if seen[c] {
			t.Fatalf("%q was generated twice in %d tries", c, n)
		}
		seen[c] = true
	}
}

// A clash is rare but never impossible, so issuing a card must retry rather
// than fail. The unique index on cards.code_lookup is what catches it.
func TestCollisionsAreRareEnoughToRetry(t *testing.T) {
	a, _ := Generate("AHMED")
	b, _ := Generate("AHMED")
	if a == b {
		t.Fatal("two codes with the same vanity part came out identical")
	}
	// Same vanity, different tail. The vanity part survives a top-up; only
	// the tail changes.
	if a[:7] != b[:7] {
		t.Errorf("the vanity part differs between %q and %q", a, b)
	}
}

// A weak random source would show up as some characters appearing far more
// than others. This is a rough check, not a statistics suite.
func TestRandomCharactersAreSpreadOut(t *testing.T) {
	counts := map[rune]int{}
	const rounds = 5000

	for i := 0; i < rounds; i++ {
		c, _ := Generate("")
		for _, r := range c[len(Prefix):] {
			counts[r]++
		}
	}

	if len(counts) != len(Alphabet) {
		t.Errorf("only %d of %d characters ever appeared",
			len(counts), len(Alphabet))
	}

	expected := rounds * RandomLength / len(Alphabet)
	for r, n := range counts {
		if n < expected/2 || n > expected*2 {
			t.Errorf("%q appeared %d times, expected around %d", r, n, expected)
		}
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"NLAHMED7K4M", "NLAHMED7K4M"},
		{"nlahmed7k4m", "NLAHMED7K4M"},
		{"  nlahmed7k4m  ", "NLAHMED7K4M"},
		{"NLAHMED7K4M@free", "NLAHMED7K4M"},
		{"nlahmed7k4m@main", "NLAHMED7K4M"},
		{"NL-AHMED-7K4M", "NLAHMED7K4M"},
		{"NL AHMED 7K4M", "NLAHMED7K4M"},
		{"", ""},
	}

	for _, tc := range cases {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSplitLogin(t *testing.T) {
	cases := []struct{ in, code, realm string }{
		{"NLAHMED7K4M@free", "NLAHMED7K4M", "free"},
		{"nlahmed7k4m@MAIN", "NLAHMED7K4M", "main"},
		{"NLAHMED7K4M", "NLAHMED7K4M", ""},
		{"NLAHMED7K4M@r2", "NLAHMED7K4M", "r2"},
	}

	for _, tc := range cases {
		c, r := SplitLogin(tc.in)
		if c != tc.code || r != tc.realm {
			t.Errorf("SplitLogin(%q) = (%q, %q), want (%q, %q)",
				tc.in, c, r, tc.code, tc.realm)
		}
	}
}

// One code works at every hotspot. The realm is an address label and must
// never change which card is found.
func TestRealmDoesNotChangeTheCode(t *testing.T) {
	a, _ := SplitLogin("NLAHMED7K4M@free")
	b, _ := SplitLogin("NLAHMED7K4M@main")
	c, _ := SplitLogin("NLAHMED7K4M")

	if a != b || b != c {
		t.Errorf("the same code resolved differently per realm: %q %q %q", a, b, c)
	}
}

func TestValidate(t *testing.T) {
	// Built from the constants so these do not go stale the next time
	// RandomLength changes. They did once already.
	tail := strings.Repeat("K", RandomLength)
	short := strings.Repeat("K", RandomLength-1)

	good := []string{
		Prefix + tail,
		Prefix + "AHMED" + tail,
		Prefix + strings.Repeat("2", RandomLength),
	}
	for _, c := range good {
		if err := Validate(c); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", c, err)
		}
	}

	bad := []struct {
		c    string
		want error
	}{
		{"XX" + tail, ErrBadPrefix},
		{Prefix + short, ErrTooShort},
		{Prefix + short + "0", ErrBadChar}, // 0 is not in the alphabet
		{Prefix + short + "I", ErrBadChar}, // I is not in the alphabet
		{Prefix + short + "!", ErrBadChar},
	}
	for _, tc := range bad {
		if err := Validate(tc.c); err != tc.want {
			t.Errorf("Validate(%q) = %v, want %v", tc.c, err, tc.want)
		}
	}
}

// ─── Hashing ─────────────────────────────────────────────────────────────

func newTestHasher(t *testing.T) *Hasher {
	t.Helper()
	h, err := NewHasher([]byte("a-test-key-that-is-long-enough-32"))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHasherRejectsAShortKey(t *testing.T) {
	if _, err := NewHasher([]byte("too short")); err == nil {
		t.Error("a short key must be refused")
	}
}

func TestVerify(t *testing.T) {
	h := newTestHasher(t)
	c, _ := Generate("AHMED")
	mac := h.Mac(c)

	if !h.Verify(c, mac) {
		t.Error("the correct code did not verify")
	}
	if h.Verify("NLWRONG123", mac) {
		t.Error("a wrong code verified")
	}
}

// A customer types their code in any of these ways. All of them must work.
func TestVerifyAcceptsHowPeopleActuallyType(t *testing.T) {
	h := newTestHasher(t)
	const stored = "NLAHMED7K4M"
	mac := h.Mac(stored)

	for _, typed := range []string{
		"NLAHMED7K4M",
		"nlahmed7k4m",
		"NLAHMED7K4M@free",
		"nlahmed7k4m@main",
		" NLAHMED7K4M ",
		"NL-AHMED-7K4M",
	} {
		if !h.Verify(typed, mac) {
			t.Errorf("%q did not verify against the stored code", typed)
		}
	}
}

// Without the key, the stored values are useless. This is what makes a
// stolen database dump worthless.
func TestADifferentKeyProducesDifferentValues(t *testing.T) {
	h1, _ := NewHasher([]byte("first-key-that-is-long-enough-32b"))
	h2, _ := NewHasher([]byte("second-key-that-is-long-enough-32"))

	const c = "NLAHMED7K4M"

	if string(h1.Mac(c)) == string(h2.Mac(c)) {
		t.Error("two different keys produced the same mac")
	}
	if h2.Verify(c, h1.Mac(c)) {
		t.Error("a mac made with one key verified under another key")
	}
}

// Mac and Lookup must be different values, so the column we index is never
// the value we compare a secret against.
func TestMacAndLookupDiffer(t *testing.T) {
	h := newTestHasher(t)
	const c = "NLAHMED7K4M"

	if string(h.Mac(c)[:16]) == string(h.Lookup(c)) {
		t.Error("Lookup is a prefix of Mac; they must be separate")
	}
	if len(h.Lookup(c)) != 16 {
		t.Errorf("Lookup is %d bytes, want 16", len(h.Lookup(c)))
	}
	if len(h.Mac(c)) != 32 {
		t.Errorf("Mac is %d bytes, want 32", len(h.Mac(c)))
	}
}

func TestHashingIsStable(t *testing.T) {
	h := newTestHasher(t)
	const c = "NLAHMED7K4M"

	first := string(h.Mac(c))
	for i := 0; i < 100; i++ {
		if string(h.Mac(c)) != first {
			t.Fatal("the same code hashed to two different values")
		}
	}
}

func BenchmarkVerify(b *testing.B) {
	h, _ := NewHasher([]byte("a-test-key-that-is-long-enough-32"))
	c, _ := Generate("AHMED")
	mac := h.Mac(c)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Verify(c, mac)
	}
}
