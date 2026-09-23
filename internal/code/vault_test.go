package code

import (
	"bytes"
	"testing"
)

func newVault(t *testing.T, seed byte) *Vault {
	t.Helper()
	key := bytes.Repeat([]byte{seed}, 32)
	v, err := NewVault(key)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSealAndOpen(t *testing.T) {
	v := newVault(t, 1)
	const card = "01a0cbdf-c7ba-7d75-9670-3a1bb1ac027c"
	const plain = "NLAHMEDK7M2PQRS"

	sealed, err := v.Seal(card, plain)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Contains(sealed, []byte(plain)) {
		t.Fatal("the code is readable in the stored value")
	}

	got, err := v.Open(card, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if got != plain {
		t.Errorf("got %q, want %q", got, plain)
	}
}

// The same code stored twice must not produce the same bytes, or the
// database itself shows which customers share a vanity prefix.
func TestSealIsNotDeterministic(t *testing.T) {
	v := newVault(t, 1)
	const card = "card-1"

	a, _ := v.Seal(card, "NLAHMEDK7M2PQRS")
	b, _ := v.Seal(card, "NLAHMEDK7M2PQRS")

	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same code are identical; there is no nonce")
	}
}

// The whole point: a stolen dump without the key is useless.
func TestAnotherKeyCannotOpenIt(t *testing.T) {
	mine, theirs := newVault(t, 1), newVault(t, 2)

	sealed, _ := mine.Seal("card-1", "NLAHMEDK7M2PQRS")

	if _, err := theirs.Open("card-1", sealed); err != ErrCiphertext {
		t.Errorf("err = %v, want ErrCiphertext", err)
	}
}

// The card id is authenticated, so a row copied onto another card fails to
// open rather than handing that customer somebody else's code.
func TestACodeCannotBeMovedToAnotherCard(t *testing.T) {
	v := newVault(t, 1)

	sealed, _ := v.Seal("card-1", "NLAHMEDK7M2PQRS")

	if _, err := v.Open("card-2", sealed); err != ErrCiphertext {
		t.Errorf("a code moved to another card opened: %v", err)
	}
}

// GCM authenticates, so somebody with write access to the database cannot
// alter a stored code without it being detected on read.
func TestTamperingIsDetected(t *testing.T) {
	v := newVault(t, 1)
	sealed, _ := v.Seal("card-1", "NLAHMEDK7M2PQRS")

	for i := range sealed {
		bad := bytes.Clone(sealed)
		bad[i] ^= 0x01

		if _, err := v.Open("card-1", bad); err == nil {
			t.Fatalf("flipping byte %d went undetected", i)
		}
	}
}

func TestShortKeyIsRefused(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := NewVault(bytes.Repeat([]byte{1}, n)); err == nil {
			t.Errorf("a %d-byte key was accepted", n)
		}
	}
}

func TestTruncatedCiphertext(t *testing.T) {
	v := newVault(t, 1)
	sealed, _ := v.Seal("card-1", "NLAHMEDK7M2PQRS")

	for n := 0; n < len(sealed); n++ {
		if _, err := v.Open("card-1", sealed[:n]); err == nil {
			t.Fatalf("a %d-byte fragment opened", n)
		}
	}
}
