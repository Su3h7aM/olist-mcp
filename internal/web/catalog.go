package web

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

// tagOperations are the operations of one catalog tag.
type tagOperations struct {
	tag        string
	operations []catalog.Operation
}

// operationsByTag groups the catalog by tag, with the operations that can be
// granted first in each group.
func operationsByTag() []tagOperations {
	rank := func(op catalog.Operation) int {
		if admin.Ungrantable(op) == "" {
			return 0
		}
		return 1
	}
	operations := catalog.Operations()
	slices.SortStableFunc(operations, func(a, b catalog.Operation) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Tag), strings.ToLower(b.Tag)),
			cmp.Compare(rank(a), rank(b)),
		)
	})
	var groups []tagOperations
	for _, op := range operations {
		if len(groups) == 0 || groups[len(groups)-1].tag != op.Tag {
			groups = append(groups, tagOperations{tag: op.Tag})
		}
		last := &groups[len(groups)-1]
		last.operations = append(last.operations, op)
	}
	return groups
}
