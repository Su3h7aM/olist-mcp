package query

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
)

type readGeneration struct {
	Revision int64
	Observed int64
}

type pageCursor struct {
	Key         readKey
	Scope       [32]byte
	Generations []readGeneration
}

func (r *TypedReader) signCursor(cursor pageCursor) string {
	body, _ := json.Marshal(cursor)
	signature := cursorHMAC(r.cursorKey[:], body)
	return base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func (r *TypedReader) parseCursor(value string, scope [32]byte) (pageCursor, error) {
	var cursor pageCursor
	if value == "" {
		return cursor, nil
	}
	body, signature, found := strings.Cut(value, ".")
	if !found || len(value) > 2048 {
		return cursor, invalidCursor
	}
	data, err := base64.RawURLEncoding.DecodeString(body)
	mac, macErr := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || macErr != nil || !hmac.Equal(mac, cursorHMAC(r.cursorKey[:], data)) ||
		json.Unmarshal(data, &cursor) != nil || cursor.Scope != scope || cursor.Key.OlistID < 1 {
		return pageCursor{}, invalidCursor
	}
	return cursor, nil
}

func cursorHMAC(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}
