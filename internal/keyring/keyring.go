// Package keyring encrypts secrets with AES-256-GCM.
//
// GATEWAY_ENCRYPTION_KEYS contains a comma-separated list of id:base64key
// pairs. Each key has 32 bytes before encoding. The first key seals new
// values. All keys can open values. To rotate, put the new key first and
// restart all instances. Re-encrypt stored values before removing old keys.
package keyring

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Keyring holds active and old encryption keys.
type Keyring struct {
	active string
	keys   map[string]cipher.AEAD
}

// Sealed holds an encrypted value and its key ID and nonce.
type Sealed struct {
	// KeyID identifies the encryption key.
	KeyID string
	// Nonce is the encryption nonce.
	Nonce []byte
	// Ciphertext is the encrypted value.
	Ciphertext []byte
}

// Parse reads an ordered list of id:base64key pairs. Errors omit the input.
func Parse(list string) (*Keyring, error) {
	k := &Keyring{keys: make(map[string]cipher.AEAD)}
	for entry := range strings.SplitSeq(list, ",") {
		// Trim so that "k2:...,\nk1:..." and a key file with a final newline work.
		id, encoded, found := strings.Cut(strings.TrimSpace(entry), ":")
		id, encoded = strings.TrimSpace(id), strings.TrimSpace(encoded)
		if !found || id == "" {
			return nil, errors.New("each encryption key requires an ID and a base64 value")
		}
		if _, exists := k.keys[id]; exists {
			return nil, errors.New("duplicate encryption key ID")
		}
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(raw) != 32 {
			return nil, errors.New("each encryption key must encode 32 bytes in base64")
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, errors.New("cannot create AES cipher")
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, errors.New("cannot create cipher")
		}
		k.keys[id] = aead
		if k.active == "" {
			k.active = id
		}
	}
	return k, nil
}

func associated(accountID, field string) []byte { return []byte(accountID + "\x00" + field) }

// Seal encrypts a value bound to its account and field.
func (k *Keyring) Seal(accountID, field string, plaintext []byte) (Sealed, error) {
	a := k.keys[k.active]
	nonce := make([]byte, a.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return Sealed{}, fmt.Errorf("generate nonce: %w", err)
	}
	return Sealed{
		KeyID:      k.active,
		Nonce:      nonce,
		Ciphertext: a.Seal(nil, nonce, plaintext, associated(accountID, field)),
	}, nil
}

// Open decrypts a value bound to its account and field.
func (k *Keyring) Open(accountID, field string, s Sealed) ([]byte, error) {
	a, ok := k.keys[s.KeyID]
	if !ok {
		return nil, errors.New("unknown key ID")
	}
	if len(s.Nonce) != a.NonceSize() {
		return nil, errors.New("invalid nonce")
	}
	p, err := a.Open(nil, s.Nonce, s.Ciphertext, associated(accountID, field))
	if err != nil {
		return nil, errors.New("cannot decrypt secret")
	}
	return p, nil
}
