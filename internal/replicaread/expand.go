package replicaread

import "context"

// maxExpansionFetches bounds the number of upstream lookups in one read.
const maxExpansionFetches = 50

type expansionKey struct{ resource, id string }
type expansionResult struct {
	fields map[string]any
	found  bool
}

// projectReferences applies the registered reference rules once per read.
func (reader *Reader) projectReferences(ctx context.Context, account, resource string, rows []Row, expand bool) {
	p, registered := projections[resource]
	if !registered {
		return
	}
	cache := make(map[expansionKey]expansionResult)
	fetches := 0
	for _, row := range rows {
		for _, spec := range p.refs {
			visitReference(row.Fields, spec.path, func(parent map[string]any, field string) {
				value, exists := parent[field]
				if !exists || value == nil {
					return
				}
				idValue := value
				if spec.idKey != "" {
					object, ok := value.(map[string]any)
					if !ok {
						return
					}
					idValue = object[spec.idKey]
				}
				id, ok := remoteText(idValue)
				if !ok {
					return
				}
				if !expand {
					return
				}
				key := expansionKey{spec.target, id}
				result, seen := cache[key]
				if !seen {
					var internal bool
					result, internal = reader.internalReference(ctx, account, spec.target, id)
					if _, registered := projections[spec.target]; !internal && registered {
						target, found, err := reader.Record(ctx, account, spec.target, id, false)
						if err == nil && !found && reader.fetch != nil && fetches < maxExpansionFetches {
							fetches++
							_, _ = reader.fetch.FetchRecord(ctx, account, spec.target, id)
							target, found, err = reader.Record(ctx, account, spec.target, id, false)
						}
						result = expansionResult{target.Fields, err == nil && found}
					}
					cache[key] = result
				}
				if result.found {
					merged := make(map[string]any, len(result.fields))
					for key, value := range result.fields {
						merged[key] = value
					}
					if existing, ok := value.(map[string]any); ok {
						for key, value := range existing {
							merged[key] = value
						}
					}
					parent[field] = merged
				} else {
					unresolved := map[string]any{"id": idValue, "resolved": false}
					if existing, ok := value.(map[string]any); ok {
						for key, value := range existing {
							unresolved[key] = value
						}
						unresolved["resolved"] = false
					}
					parent[field] = unresolved
				}
			})
		}
	}
}

// visitReference traverses arrays without interpreting references recursively.
func visitReference(value any, path []string, visit func(map[string]any, string)) {
	if len(path) == 0 {
		return
	}
	switch item := value.(type) {
	case []any:
		for _, child := range item {
			visitReference(child, path, visit)
		}
	case map[string]any:
		if len(path) == 1 {
			if elements, ok := item[path[0]].([]any); ok {
				for index, element := range elements {
					wrapper := map[string]any{"element": element}
					visit(wrapper, "element")
					elements[index] = wrapper["element"]
				}
				return
			}
			visit(item, path[0])
			return
		}
		visitReference(item[path[0]], path[1:], visit)
	}
}
