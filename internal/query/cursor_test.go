package query

import (
	"encoding/base64"
	"fmt"
	"testing"
)

func TestPageCursorVersionAndScope(t *testing.T) {
	cipher, err := newCursorCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	r := &TypedReader{cursor: cipher}
	scope := [32]byte{1}
	key := readKey{OlistID: 7, AccountID: accountA, NullDate: true}
	current := r.signCursor(pageCursor{Key: readBoundary{Row: &key}}, scope)
	decoded, err := r.parseCursor(current, scope)
	if err != nil || decoded.Key.Row.OlistID != key.OlistID || decoded.Key.Row.AccountID != key.AccountID || !decoded.Key.Row.NullDate {
		t.Fatalf("cursor round trip = %+v, %v", decoded, err)
	}
	if _, err := r.parseCursor(current, [32]byte{2}); err != invalidCursor {
		t.Fatalf("changed scope = %v", err)
	}
	for _, version := range []int{0, cursorVersion - 1, cursorVersion + 1} {
		body := fmt.Appendf(nil, `{"Version":%d,"Key":{"OlistID":7}}`, version)
		encoded := base64.RawURLEncoding.EncodeToString(cipher.Seal(nil, nil, body, scope[:]))
		if _, err := r.parseCursor(encoded, scope); err != invalidCursor {
			t.Fatalf("version %d = %v", version, err)
		}
	}
}
