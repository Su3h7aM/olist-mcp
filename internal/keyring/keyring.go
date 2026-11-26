// Package keyring encrypts secrets with AES-256-GCM.
//
// The JSON key file has an "active" key ID and a "keys" object mapping IDs
// to base64-encoded 32-byte keys. To rotate, add a new key, set it active,
// restart all instances, and re-encrypt stored values before removing old keys.
package keyring

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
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

// Load reads a keyring from a JSON file.
func Load(path string) (*Keyring, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read key file: %w", err)
	}
	var file struct {
		Active string            `json:"active"`
		Keys   map[string]string `json:"keys"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil, errors.New("invalid key file JSON")
	}
	k := &Keyring{
		active: file.Active,
		keys:   make(map[string]cipher.AEAD),
	}
	for id, encoded := range file.Keys {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(raw) != 32 || id == "" {
			return nil, errors.New("invalid key in key file")
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, errors.New("invalid key in key file")
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, errors.New("cannot create cipher")
		}
		k.keys[id] = aead
	}
	if _, ok := k.keys[k.active]; !ok || k.active == "" {
		return nil, errors.New("active key is missing")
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
