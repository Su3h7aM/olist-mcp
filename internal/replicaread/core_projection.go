package replicaread

import "context"

// projectionFields builds API-named fields from a scanned replica row.
type projectionFields func(context.Context, *Reader, string, map[string]any) (map[string]any, error)

type projection struct {
	list, detail projectionFields
	refs         []refSpec
}

// refSpec describes a reference in the projected object. path traverses
// object keys and arrays; idKey is the ID key in an object, or empty for a scalar.
type refSpec struct {
	path   []string
	idKey  string
	target string
}

var projections = map[string]projection{}

func register(resource string, p projection) {
	if resource == "" || p.list == nil || p.detail == nil {
		panic("replicaread: invalid projection")
	}
	if _, exists := projections[resource]; exists {
		panic("replicaread: duplicate projection")
	}
	projections[resource] = p
}

func projectFields(ctx context.Context, reader *Reader, account string, p projection, detail bool, record map[string]any) (map[string]any, error) {
	fields := p.list
	if detail {
		fields = p.detail
	}
	return fields(ctx, reader, account, record)
}
