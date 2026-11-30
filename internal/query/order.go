package query

import (
	"encoding/json"
	"strings"
)

type readOrder struct {
	Field     string `json:"field,omitempty"`
	Metric    string `json:"metric,omitempty"`
	Direction string `json:"direction"`
}

func dateOrderField(field fieldDescriptor) bool {
	return field.rangeKey != "" && (field.kind == date || field.kind == timestamp)
}

type sortKey struct {
	expr string
	kind fieldType
	desc bool
}

func orderBy(keys []sortKey) string {
	terms := make([]string, 0, len(keys))
	for _, key := range keys {
		direction := " ASC"
		if key.desc {
			direction = " DESC"
		}
		terms = append(terms, key.expr+direction+" NULLS LAST")
	}
	return " ORDER BY " + strings.Join(terms, ",")
}

// A null boundary can only advance through a later key with the same prefix.
func afterKeys(keys []sortKey, boundaries []string, next string) string {
	for i := len(keys) - 1; i >= 0; i-- {
		key, value := keys[i], boundaries[i]
		op := ">"
		if key.desc {
			op = "<"
		}
		next = "((" + value + " IS NOT NULL AND (" + key.expr + " IS NULL OR " + key.expr + op + value + ")) OR (" +
			key.expr + " IS NOT DISTINCT FROM " + value + " AND " + next + "))"
	}
	return next
}

func keyExpressions(keys []sortKey) []string {
	expressions := make([]string, 0, len(keys))
	for _, key := range keys {
		expressions = append(expressions, key.expr)
	}
	return expressions
}

func (b *sqlRead) keyArgument(kind fieldType, value json.RawMessage) string {
	return "(" + b.arg(string(value), "text") + "::jsonb #>> '{}')::" + string(kind)
}
