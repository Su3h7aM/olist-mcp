package query

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
)

type readGeneration struct {
	Revision int64
	Observed int64
	Related  string
}

type pageCursor struct {
	Key         readKey
	Generations []readGeneration
}

func newCursorCipher(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (r *TypedReader) signCursor(cursor pageCursor, scope [32]byte) string {
	body, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(r.cursor.Seal(nil, nil, body, scope[:]))
}

func (r *TypedReader) parseCursor(value string, scope [32]byte) (pageCursor, error) {
	var cursor pageCursor
	if value == "" {
		return cursor, nil
	}
	if len(value) > 2048 {
		return cursor, invalidCursor
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return cursor, invalidCursor
	}
	body, err := r.cursor.Open(nil, nil, data, scope[:])
	if err != nil || json.Unmarshal(body, &cursor) != nil || cursor.Key.OlistID < 1 {
		return pageCursor{}, invalidCursor
	}
	return cursor, nil
}
