package query

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
)

type readGeneration struct {
	Revision int64
	Observed int64
	Related  string
}

const cursorVersion = 1
const maxCursorLength = 2048

type pageCursor struct {
	Version int
	Key     readKey
	Proof   [32]byte
}

func newCursorCipher(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (r *TypedReader) signCursor(cursor pageCursor, scope [32]byte) string {
	cursor.Version = cursorVersion
	body, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(r.cursor.Seal(nil, nil, body, scope[:]))
}

func (r *TypedReader) parseCursor(value string, scope [32]byte) (pageCursor, error) {
	var cursor pageCursor
	if value == "" {
		return cursor, nil
	}
	if len(value) > maxCursorLength {
		return cursor, invalidCursor
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return cursor, invalidCursor
	}
	body, err := r.cursor.Open(nil, nil, data, scope[:])
	if err != nil || json.Unmarshal(body, &cursor) != nil || cursor.Version != cursorVersion || cursor.Key.OlistID < 1 {
		return pageCursor{}, invalidCursor
	}
	return cursor, nil
}

// The cursor compares proof identities independently of how the extent was proved.
func cursorProof(generations []readGeneration) [32]byte {
	body, _ := json.Marshal(generations)
	return sha256.Sum256(body)
}
