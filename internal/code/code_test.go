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

// The code is the whole credential. If the random tail ever repeated, two
// customers would share internet.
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
		{"NLAHMED0000", "NLAHMED0000"},
		{"nlahmed7k4m", "NLAHMED0000"},
		{"  nlahmed7k4m  ", "NLAHMED0000"},
		{"NLAHMED0000@free", "NLAHMED0000"},
		{"nlahmed7k4m@main", "NLAHMED0000"},
		{"NL-AHMED-7K4M", "NLAHMED0000"},
		{"NL AHMED 7K4M", "NLAHMED0000"},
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
		{"NLAHMED0000@free", "NLAHMED0000", "free"},
		{"nlahmed7k4m@MAIN", "NLAHMED0000", "main"},
		{"NLAHMED0000", "NLAHMED0000", ""},
		{"NLAHMED0000@r2", "NLAHMED0000", "r2"},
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
	a, _ := SplitLogin("NLAHMED0000@free")
	b, _ := SplitLogin("NLAHMED0000@main")
	c, _ := SplitLogin("NLAHMED0000")

	if a != b || b != c {
		t.Errorf("the same code resolved differently per realm: %q %q %q", a, b, c)
	}
}

func TestValidate(t *testing.T) {
	good := []string{"NLK7M2PQ", "NLAHMEDK7M2PQ", "NL234567"}
	for _, c := range good {
		if err := Validate(c); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", c, err)
		}
	}

	bad := []struct {
		c    string
		want error
	}{
		{"XXK7M2PQ", ErrBadPrefix},
		{"NL123", ErrTooShort},
		{"NLK7M2PQ0", ErrBadChar}, // 0 is not in the alphabet
		{"NLK7M2PQI", ErrBadChar}, // I is not in the alphabet
		{"NLK7M2P!", ErrBadChar},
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
	const stored = "NLAHMED0000"
	mac := h.Mac(stored)

	for _, typed := range []string{
		"NLAHMED0000",
		"nlahmed7k4m",
		"NLAHMED0000@free",
		"nlahmed7k4m@main",
		" NLAHMED0000 ",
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

	const c = "NLAHMED0000"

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
	const c = "NLAHMED0000"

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
	const c = "NLAHMED0000"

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
