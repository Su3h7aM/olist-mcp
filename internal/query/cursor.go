package query

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
)

type readGeneration struct {
	Revision     int64 `json:"-"`
	Dependencies []readDependency
	Window       *windowProof `json:",omitempty"`
}

type readDependency struct {
	Name        string
	ChangeCount int64
}

const cursorVersion = 2
const maxCursorLength = 2048

type readBoundary struct {
	Row     *readKey        `json:",omitempty"`
	Group   json.RawMessage `json:",omitempty"`
	Locator []byte          `json:",omitempty"`
}

type pageCursor struct {
	Version int
	Key     readBoundary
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
	if base64.RawURLEncoding.EncodedLen(len(body)+r.cursor.Overhead()) > maxCursorLength && cursor.Key.Group != nil {
		// Large group keys can be recovered by their digest from the grouped input.
		digest := sha256.Sum256(cursor.Key.Group)
		cursor.Key.Group, cursor.Key.Locator = nil, digest[:]
		body, _ = json.Marshal(cursor)
	}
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
	if err != nil || json.Unmarshal(body, &cursor) != nil || cursor.Version != cursorVersion {
		return pageCursor{}, invalidCursor
	}
	return cursor, nil
}

func (p readPlan) validBoundary() bool {
	key := p.After
	if p.grouped() {
		if key.Row != nil {
			return false
		}
		if len(key.Locator) != 0 {
			return len(key.Locator) == sha256.Size && key.Group == nil
		}
		want := len(p.Root.Fields) + 1
		if p.MetricSort != nil {
			want++
		}
		return len(groupBoundaryValues(key.Group)) == want
	}
	row := key.Row
	if row == nil || row.OlistID < 1 || !slices.Contains(p.AccountIDs, row.AccountID) || key.Group != nil || len(key.Locator) != 0 {
		return false
	}
	if (row.Ordinal != nil) != (p.Root.Owner != nil) || row.Ordinal != nil && *row.Ordinal < 0 {
		return false
	}
	if p.Sort == nil {
		return !row.NullDate && row.Date == nil
	}
	return row.NullDate == (row.Date == nil)
}

func groupBoundaryValues(raw json.RawMessage) []json.RawMessage {
	var values []json.RawMessage
	_ = json.Unmarshal(raw, &values)
	return values
}

// The cursor compares proof identities independently of how the extent was proved.
func cursorProof(generations []readGeneration) [32]byte {
	body, _ := json.Marshal(generations)
	return sha256.Sum256(body)
}
