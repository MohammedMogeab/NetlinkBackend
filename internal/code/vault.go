package code

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// Storing the code so the customer can read it back.
//
// This is a correction. The first design stored only an HMAC, on the
// reasoning that a one-way hash is safer than anything reversible. It is —
// but it also makes the code unreadable to us, and API.md section 2.4
// requires the opposite:
//
//	"it is returned on every fetch of the card. The customer needs to be
//	 able to read it back."
//
// That is not a nicety. There is no password, so the code is the whole
// credential; a customer who reinstalls the app, or moves to a new phone,
// would otherwise lose internet they had already paid for. Rotation exists
// as a recovery path, but making it the only one turns every new phone into
// a support call.
//
// So the code is encrypted rather than hashed, with a key that lives outside
// the database. Three columns, three jobs, two keys:
//
//	code_lookup     HMAC   find the row               auth path
//	code_mac        HMAC   verify what was typed      auth path
//	code_encrypted  AES    show the owner their code  never on the auth path
//
// What this protects against, and what it does not:
//
//	stolen backup, leaked dump, SQL injection, read-only access
//	    -> useless without the key, which is not in the database
//
//	full compromise of a running server
//	    -> the attacker has the key. But they can also mint new cards and
//	       read the traffic, so the codes are not what is lost that day.
//
// The authentication path never decrypts. It compares HMACs, so a RADIUS
// packet never causes the encryption key to be touched.

var (
	ErrKeyTooShort = errors.New("code encryption key must be 32 bytes")
	ErrCiphertext  = errors.New("stored code could not be read")
)

// Vault encrypts and decrypts access codes.
type Vault struct{ aead cipher.AEAD }

// NewVault takes a 32-byte key, separate from the HMAC key.
//
// Separate on purpose. One key that both finds rows and decrypts them means
// anything that needs to look a card up also has the power to read every
// code, and the AAA service needs the first without the second.
func NewVault(key []byte) (*Vault, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("%w, got %d", ErrKeyTooShort, len(key))
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Vault{aead: aead}, nil
}

// Seal encrypts a code for storage.
//
// GCM, so the stored value is authenticated as well as hidden: somebody who
// can write to the database cannot swap one customer's code for another's
// without the change being detected on read.
func (v *Vault) Seal(cardID, plaintext string) ([]byte, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}

	// The card id is authenticated but not stored with the ciphertext, so a
	// row copied to another card fails to open.
	out := v.aead.Seal(nonce, nonce, []byte(plaintext), []byte(cardID))
	return out, nil
}

// Open decrypts a stored code.
func (v *Vault) Open(cardID string, sealed []byte) (string, error) {
	n := v.aead.NonceSize()
	if len(sealed) < n {
		return "", ErrCiphertext
	}

	plain, err := v.aead.Open(nil, sealed[:n], sealed[n:], []byte(cardID))
	if err != nil {
		return "", ErrCiphertext
	}
	return string(plain), nil
}
