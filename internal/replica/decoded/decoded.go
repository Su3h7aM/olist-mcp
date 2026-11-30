// Package decoded holds the records and collections that a decoder read from an
// Olist response. Only this package builds them, so a writer of the replica
// cannot pass a raw payload value to a store: the decoder rules hold by type
// (0109).
package decoded

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// ErrInvalidReference is the fixed description of a value that is not an Olist
// reference.
var ErrInvalidReference = telemetry.NewCause("invalid reference to another resource")

const causeCollection = "expected records in an embedded collection"

// Reference is one reference that a response carries. present reports that the
// response carried the key; a key that is present and names no row (0 or null)
// clears the stored foreign key, and an absent key keeps it.
type Reference struct {
	present bool
	id      int64
	// body is a string, so the constructors copy the input and Body returns a
	// fresh slice: a caller cannot change the bytes it validated.
	body string
}

// Present reports that the response carried the reference key.
func (r Reference) Present() bool { return r.present }

// Body is the record of the referenced resource in the form that a store reads.
// It is a copy, so changing it does not change the reference, and it is nil when
// the reference names no row.
func (r Reference) Body() []byte {
	if r.body == "" {
		return nil
	}
	return []byte(r.body)
}

// ID is the Olist identity of the reference, or 0 when it names no row.
func (r Reference) ID() int64 { return r.id }

// ReferenceOf reads a reference to another replicated resource. The contract
// sends a record that holds an Olist ID; Olist also sends the bare ID, and 0 for
// an unset reference. A record keeps its other fields and gets a numeric id. A
// negative ID, a value that is not a number and an array are errors.
func ReferenceOf(raw []byte) (Reference, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Reference{}, nil
	}
	switch trimmed[0] {
	case '{':
		var record map[string]json.RawMessage
		if json.Unmarshal(trimmed, &record) != nil || record == nil {
			return Reference{}, ErrInvalidReference
		}
		rawID, ok := record["id"]
		if !ok {
			// A record must name its identity. An object without an id is no
			// reference, and it is not a clear either.
			return Reference{present: true}, ErrInvalidReference
		}
		if id := bytes.TrimSpace(rawID); len(id) == 0 || string(id) == "null" {
			// A record that names no identity is an observed reference that is not set.
			return Reference{present: true}, nil
		}
		identity, err := referenceIdentity(rawID)
		if err != nil {
			return Reference{present: true}, err
		}
		if identity == 0 {
			return Reference{present: true}, nil
		}
		record["id"] = json.RawMessage(strconv.FormatInt(identity, 10))
		body, err := json.Marshal(record)
		if err != nil {
			return Reference{}, ErrInvalidReference
		}
		return Reference{present: true, id: identity, body: string(body)}, nil
	case '[':
		return Reference{}, ErrInvalidReference
	case 'n':
		if string(trimmed) == "null" {
			return Reference{present: true}, nil
		}
		return Reference{}, ErrInvalidReference
	}
	id, err := referenceIdentity(trimmed)
	if err != nil {
		return Reference{}, err
	}
	if id == 0 {
		return Reference{present: true}, nil
	}
	return Reference{present: true, id: id, body: fmt.Sprintf(`{"id":%d}`, id)}, nil
}

// Optional reads a reference that a response may carry as a partial record
// without an identity (live: the ecommerce summary of an order list item). Such
// a record names no row, so it is no observation and the store keeps the stored
// key; every other invalid value is an error.
func Optional(raw []byte) (Reference, error) {
	value, err := ReferenceOf(raw)
	if err != nil && errors.Is(err, ErrInvalidReference) && recordWithoutID(raw) {
		return Reference{}, nil
	}
	return value, err
}

// recordWithoutID reports whether a value is a JSON object that carries no id.
func recordWithoutID(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var record map[string]json.RawMessage
	if json.Unmarshal(trimmed, &record) != nil || record == nil {
		return false
	}
	_, ok := record["id"]
	return !ok
}

// Whole reads a record that a store keeps as it arrives, such as the detail of a
// resource. The bytes stay unchanged when the identity is already a number,
// because a store compares the stored detail with the observation; a text
// identity is normalized so that a store can read it.
func Whole(body []byte) (Reference, error) {
	var record map[string]json.RawMessage
	if json.Unmarshal(body, &record) != nil || record == nil {
		return Reference{}, ErrInvalidReference
	}
	rawID := bytes.TrimSpace(record["id"])
	// The bytes stay unchanged only when the identity is already a JSON number,
	// because a store compares the stored detail with the observation.
	if len(rawID) > 0 && rawID[0] != '"' {
		if id, err := referenceIdentity(rawID); err == nil && id > 0 {
			// Copy the input, so a caller cannot change the stored detail later.
			return Reference{present: true, id: id, body: string(body)}, nil
		}
	}
	value, err := ReferenceOf(body)
	if err != nil {
		return Reference{}, err
	}
	if value.body == "" {
		return Reference{}, ErrInvalidReference
	}
	return value, nil
}

// referenceIdentity reads a bare Olist ID, as a JSON number or as text. Olist
// writes 0 when the reference is not set.
func referenceIdentity(raw json.RawMessage) (int64, error) {
	text := strings.TrimSpace(string(raw))
	if strings.HasPrefix(text, `"`) {
		if json.Unmarshal(raw, &text) != nil {
			return 0, ErrInvalidReference
		}
		text = strings.TrimSpace(text)
	}
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil || id < 0 {
		return 0, ErrInvalidReference
	}
	return id, nil
}

// Collection is one embedded collection of a response. present reports that the
// response observed a collection; whole reports that it proves the whole
// collection, which a store needs before it replaces or reconciles the extent.
type Collection struct {
	rows    []json.RawMessage
	present bool
	whole   bool
}

// Rows are the records of the collection.
func (c Collection) Rows() []json.RawMessage { return c.rows }

// Present reports that the response observed the collection.
func (c Collection) Present() bool { return c.present }

// Whole reports that the response proves that it holds the whole collection.
func (c Collection) Whole() bool { return c.whole }

// CollectionOf reads a collection value that Olist sends as a bare array, as one
// object, or as an array with paging metadata. A null collection is no
// observation; an empty array is an observed empty collection.
func CollectionOf(raw, pagination []byte) (Collection, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return Collection{}, nil
	}
	switch trimmed[0] {
	case '[':
		var rows []json.RawMessage
		if json.Unmarshal(trimmed, &rows) != nil {
			return Collection{}, telemetry.NewCause(causeCollection)
		}
		whole, err := provesWhole(pagination, len(rows))
		if err != nil {
			return Collection{}, err
		}
		return Collection{rows: rows, present: true, whole: whole}, nil
	case '{':
		whole, err := provesWhole(pagination, 1)
		if err != nil {
			return Collection{}, err
		}
		return Collection{rows: []json.RawMessage{bytes.Clone(trimmed)}, present: true, whole: whole}, nil
	default:
		return Collection{}, telemetry.NewCause(causeCollection)
	}
}

// provesWhole reports whether paging metadata proves that a collection holds the
// whole extent. No metadata proves it; with metadata, only offset 0 and a total
// equal to the records do.
func provesWhole(pagination []byte, records int) (bool, error) {
	if len(pagination) == 0 || string(bytes.TrimSpace(pagination)) == "null" {
		return true, nil
	}
	var metadata struct{ Offset, Total *int64 }
	if json.Unmarshal(pagination, &metadata) != nil {
		return false, telemetry.NewCause(causeCollection)
	}
	return metadata.Offset != nil && *metadata.Offset == 0 && metadata.Total != nil && *metadata.Total == int64(records), nil
}
