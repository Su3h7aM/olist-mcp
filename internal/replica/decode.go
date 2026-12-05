package replica

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// A decoder reads what Olist sends, not only what the contract documents. Four
// rules keep one live form from stopping the sync of a resource (0109):
//
//  1. It does not check the key set of a record. Olist adds fields that the
//     contract does not list, and the stored JSON keeps them. The identity stays: a record
//     without a positive Olist ID names no replica row.
//  2. A reference to another resource that Olist sends as 0 is unset: SQL NULL
//     and no foreign key. A negative ID, or a value that is not a number, is an
//     error.
//  3. A number, a date and a timestamp pass the shared cast (olistNumeric,
//     olistTemporal), never a bare SQL cast.
//  4. An embedded collection reads as an array or as one object, because the
//     contract and the live response do not always agree.
//
// README.md states the same four rules, with the reason of each.

// decodeObject reads one record as its keys. A body that is not a JSON object
// names no record.
func decodeObject(body []byte, cause error) (fields, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item == nil {
		return nil, cause
	}
	return item, nil
}

// decodeIdentified reads one record and its positive Olist identity.
func decodeIdentified(body []byte, cause error) (fields, int64, error) {
	item, err := decodeObject(body, cause)
	if err != nil {
		return nil, 0, err
	}
	id := item.id("id")
	if id <= 0 {
		return nil, 0, cause
	}
	return item, id, nil
}

// olistReference reads a reference to another replicated resource. The reading
// and the type live in the decoded package, so a writer can only receive one.
func olistReference(raw json.RawMessage) (decoded.Reference, error) {
	return decoded.ReferenceOf(raw)
}

// olistReferenceOptional reads a reference that may arrive as a partial record
// without an identity, which is no observation.
func olistReferenceOptional(raw json.RawMessage) (decoded.Reference, error) {
	return decoded.Optional(raw)
}

// wholeReference reads a record that a store keeps as it arrives.
func wholeReference(body []byte) (decoded.Reference, error) {
	return decoded.Whole(body)
}

// referenceOf reads one reference key of a record into the form that a store
// assigns, so the rule of the decoded package holds for every caller.
func referenceOf(column, resource string, raw json.RawMessage) (reference, error) {
	value, err := decoded.ReferenceOf(raw)
	if err != nil {
		return reference{}, err
	}
	return reference{column: column, resource: resource, value: value}, nil
}

// collection reads one embedded collection of a record (rule 4). A key that the
// response omits, or carries as null, is no observation.
func (f fields) collection(path string) (decoded.Collection, error) {
	return decoded.CollectionOf(f[path], nil)
}

// collectionOf reads a collection value with the paging metadata that may follow
// it in the same response.
func collectionOf(raw, pagination json.RawMessage) (decoded.Collection, error) {
	return decoded.CollectionOf(raw, pagination)
}

// uniqueReferences keeps the first raw row and decoded reference for each ID.
func uniqueReferences(rows []json.RawMessage) ([]decoded.Reference, []json.RawMessage, error) {
	refs := make([]decoded.Reference, 0, len(rows))
	uniqueRows := make([]json.RawMessage, 0, len(rows))
	seen := make(map[int64]int, len(rows))
	for _, row := range rows {
		ref, err := olistReference(row)
		if err != nil || ref.ID() <= 0 {
			return nil, nil, telemetry.NewCause("invalid or missing reference identity")
		}
		if index, duplicate := seen[ref.ID()]; duplicate {
			if !equalReferenceBodies(refs[index].Body(), ref.Body()) {
				return nil, nil, telemetry.NewCause("conflicting duplicate reference identity")
			}
			continue
		}
		seen[ref.ID()] = len(refs)
		refs = append(refs, ref)
		uniqueRows = append(uniqueRows, row)
	}
	return refs, uniqueRows, nil
}

func equalReferenceBodies(first, second []byte) bool {
	var a, b map[string]any
	left := json.NewDecoder(bytes.NewReader(first))
	right := json.NewDecoder(bytes.NewReader(second))
	// Float conversion can make two distinct large numbers compare equal.
	left.UseNumber()
	right.UseNumber()
	return left.Decode(&a) == nil && right.Decode(&b) == nil && reflect.DeepEqual(a, b)
}
