package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/query"
)

// A describe document is a JSON Schema object with extra members. The caller
// puts the schema keywords at the top level, not under a member of its own:
// "properties" and "$defs" hold the schemas, and each local "$ref" is a JSON
// Pointer from the document root. Other top-level members are metadata.

var (
	pointerEscaper   = strings.NewReplacer("~", "~0", "/", "~1")
	pointerUnescaper = strings.NewReplacer("~1", "/", "~0", "~")
)

func pointerTo(tokens ...string) string {
	var pointer strings.Builder
	for _, token := range tokens {
		pointer.WriteByte('/')
		pointer.WriteString(pointerEscaper.Replace(token))
	}
	return pointer.String()
}

func pointerTokens(pointer string) []string {
	if pointer == "" {
		return nil
	}
	tokens := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	for i, token := range tokens {
		tokens[i] = pointerUnescaper.Replace(token)
	}
	return tokens
}

// pointerWithin reports whether pointer is base or one of its descendants.
func pointerWithin(pointer, base string) bool {
	rest, ok := strings.CutPrefix(pointer, base)
	return ok && (rest == "" || rest[0] == '/')
}

func lookupPointer(value any, pointer string) (any, bool) {
	for _, token := range pointerTokens(pointer) {
		switch node := value.(type) {
		case map[string]any:
			child, ok := node[token]
			if !ok {
				return nil, false
			}
			value = child
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(node) {
				return nil, false
			}
			value = node[index]
		default:
			return nil, false
		}
	}
	return value, true
}

// decodeExact keeps the spelling of numbers, so a document encodes to the same bytes again.
func decodeExact(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(value)
}

// describeDocument returns a private generic copy of a describe response.
func describeDocument(value any) (map[string]any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var document map[string]any
	if err := decodeExact(data, &document); err != nil {
		return nil, err
	}
	if document == nil {
		return nil, errors.New("describe document is not an object")
	}
	return document, nil
}

// eachSubschema visits the direct object subschemas of node in a stable order.
// The pointer is relative to node. replace stores another schema at that place.
func eachSubschema(node map[string]any, visit func(pointer string, child map[string]any, replace func(map[string]any))) {
	for _, keyword := range slices.Sorted(maps.Keys(node)) {
		switch keyword {
		case "properties", "patternProperties", "dependentSchemas", "$defs", "definitions":
			children, _ := node[keyword].(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(children)) {
				if child, ok := children[name].(map[string]any); ok {
					visit(pointerTo(keyword, name), child, func(schema map[string]any) { children[name] = schema })
				}
			}
		case "allOf", "anyOf", "oneOf", "prefixItems":
			children, _ := node[keyword].([]any)
			for index, value := range children {
				if child, ok := value.(map[string]any); ok {
					visit(pointerTo(keyword, strconv.Itoa(index)), child, func(schema map[string]any) { children[index] = schema })
				}
			}
		case "items", "additionalItems", "unevaluatedItems", "contains", "additionalProperties", "unevaluatedProperties",
			"propertyNames", "not", "if", "then", "else", "contentSchema":
			if child, ok := node[keyword].(map[string]any); ok {
				visit(pointerTo(keyword), child, func(schema map[string]any) { node[keyword] = schema })
			}
		}
	}
}

func localRef(node map[string]any) (string, bool) {
	ref, _ := node["$ref"].(string)
	return strings.CutPrefix(ref, "#")
}

// eachRef visits the target of each local reference in node and its subschemas.
func eachRef(node map[string]any, visit func(target string)) {
	if target, ok := localRef(node); ok {
		visit(target)
	}
	eachSubschema(node, func(_ string, child map[string]any, _ func(map[string]any)) { eachRef(child, visit) })
}

// refClosure returns, in order, every target that the references in node reach.
func refClosure(document, node map[string]any) ([]string, error) {
	seen := make(map[string]bool)
	var failure error
	queue := []map[string]any{node}
	for next := 0; next < len(queue); next++ {
		eachRef(queue[next], func(target string) {
			if seen[target] {
				return
			}
			seen[target] = true
			value, ok := lookupPointer(document, target)
			if !ok {
				failure = fmt.Errorf("unresolved schema reference #%s", target)
				return
			}
			if schema, ok := value.(map[string]any); ok {
				queue = append(queue, schema)
			}
		})
	}
	return slices.Sorted(maps.Keys(seen)), failure
}

func schemaShape(schema any) (string, error) {
	data, err := json.Marshal(schema)
	return string(data), err
}

func definitionRef(name string) map[string]any {
	return map[string]any{"$ref": "#" + pointerTo("$defs", name)}
}

// A reference alone is already shared. Replacing it could also create a loop.
func bareRef(schema map[string]any) bool {
	_, ok := schema["$ref"]
	return ok && len(schema) == 1
}

// deduper holds the state of one dedupeSchema call.
type deduper struct {
	defs    map[string]any
	targets []string          // targets of the references in the source
	names   map[string]string // definition name by shape
	counts  map[string]int    // occurrences by shape
	number  int               // last number of a new definition name
	err     error
}

// pinned reports whether a subschema must stay in place, because a reference
// points to one of its descendants.
func (d *deduper) pinned(pointer string) bool {
	return slices.ContainsFunc(d.targets, func(target string) bool { return target != pointer && pointerWithin(target, pointer) })
}

func (d *deduper) shape(schema any) string {
	shape, err := schemaShape(schema)
	if err != nil {
		d.err = err
	}
	return shape
}

// alias turns each repeated definition into a reference to the first one. It
// keeps each name, because references can use it.
func (d *deduper) alias() {
	for _, name := range slices.Sorted(maps.Keys(d.defs)) {
		schema, ok := d.defs[name].(map[string]any)
		if !ok || bareRef(schema) {
			continue
		}
		shape := d.shape(schema)
		canonical, repeated := d.names[shape]
		if !repeated {
			d.names[shape], d.counts[shape] = name, 1
			continue
		}
		reference := definitionRef(canonical)
		if len(d.shape(reference)) < len(shape) && !d.pinned(pointerTo("$defs", name)) {
			d.defs[name] = reference
		}
	}
}

// count looks inside each shape only once, so that the parts of a repeated
// subschema do not count as repeated themselves.
func (d *deduper) count(node map[string]any) {
	eachSubschema(node, func(_ string, child map[string]any, _ func(map[string]any)) {
		shape := d.shape(child)
		if d.counts[shape]++; d.counts[shape] == 1 {
			d.count(child)
		}
	})
}

// share replaces the repeated subschemas of node with references, where that
// makes the document smaller. base is the pointer of node.
func (d *deduper) share(base string, node map[string]any) {
	eachSubschema(node, func(relative string, child map[string]any, replace func(map[string]any)) {
		pointer, shape := base+relative, d.shape(child)
		name, defined := d.names[shape]
		number := d.number
		if !defined {
			for taken := true; taken; _, taken = d.defs[name] {
				number++
				name = "shared_" + strconv.Itoa(number)
			}
		}
		reference := definitionRef(name)
		before, after := len(shape), len(d.shape(reference))
		if !defined {
			// A new definition also stores the shape once, with its name.
			before, after = d.counts[shape]*before, d.counts[shape]*after+len(shape)+len(name)+len(`"":,`)
		}
		if d.counts[shape] < 2 || bareRef(child) || after >= before || d.pinned(pointer) {
			d.share(pointer, child)
			return
		}
		replace(reference)
		if !defined {
			d.number, d.names[shape], d.defs[name] = number, name, child
			d.share(pointerTo("$defs", name), child)
		}
	})
}

// dedupeSchema moves repeated definitions and subschemas of a describe document
// into one definition each, in place. Every existing reference keeps its target.
func dedupeSchema(document map[string]any) error {
	d := &deduper{names: make(map[string]string), counts: make(map[string]int)}
	eachRef(document, func(target string) { d.targets = append(d.targets, target) })
	if d.defs, _ = document["$defs"].(map[string]any); d.defs == nil {
		d.defs = make(map[string]any)
	}
	d.alias()

	root := maps.Clone(document)
	delete(root, "$defs")
	sources := []map[string]any{root}
	pointers := []string{""}
	for _, name := range slices.Sorted(maps.Keys(d.defs)) {
		if schema, ok := d.defs[name].(map[string]any); ok {
			sources, pointers = append(sources, schema), append(pointers, pointerTo("$defs", name))
		}
	}
	for _, source := range sources {
		d.count(source)
	}
	for i, source := range sources {
		d.share(pointers[i], source)
	}
	maps.Copy(document, root)
	if len(d.defs) != 0 {
		document["$defs"] = d.defs
	}
	return d.err
}

const (
	maxPropertyDepth   = 16
	maxPropertyChoices = 40
)

// propertyLevel collects the declarations of one segment of a property path.
type propertyLevel struct {
	fixed, variants []any // declarations that always apply, and declarations of alternatives
	arrays          int   // arrays between the parent and the object that declares the property
	available       map[string]bool
}

// findProperty looks for name through references, combinators and array items.
func findProperty(document map[string]any, parents []map[string]any, name string) propertyLevel {
	level := propertyLevel{available: make(map[string]bool)}
	type visited struct {
		target      string
		alternative bool
	}
	seen := make(map[visited]bool)
	var visit func(node map[string]any, alternative bool, arrays int)
	visit = func(node map[string]any, alternative bool, arrays int) {
		properties, _ := node["properties"].(map[string]any)
		for key := range properties {
			level.available[key] = true
		}
		if schema, ok := properties[name]; ok {
			if len(level.fixed)+len(level.variants) == 0 {
				level.arrays = arrays
			}
			if alternative {
				level.variants = append(level.variants, schema)
			} else {
				level.fixed = append(level.fixed, schema)
			}
		}
		if target, ok := localRef(node); ok && !seen[visited{target, alternative}] {
			seen[visited{target, alternative}] = true
			if value, ok := lookupPointer(document, target); ok {
				if schema, ok := value.(map[string]any); ok {
					visit(schema, alternative, arrays)
				}
			}
		}
		for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
			branches, _ := node[keyword].([]any)
			for _, branch := range branches {
				if schema, ok := branch.(map[string]any); ok {
					visit(schema, alternative || keyword != "allOf" && len(branches) > 1, arrays)
				}
			}
		}
		if items, ok := node["items"].(map[string]any); ok {
			visit(items, alternative, arrays+1)
		}
	}
	for _, parent := range parents {
		visit(parent, false, 0)
	}
	return level
}

// requiresProperty reports whether the document requires the last name of path
// wherever the objects before it are present. A requirement of every alternative
// of an anyOf or oneOf holds; a requirement of only some of them does not.
func requiresProperty(document map[string]any, path []string) bool {
	type visited struct {
		target string
		names  int // length of the rest of path
	}
	known := make(map[visited]bool)
	var requires func(schema any, path []string) bool
	requires = func(schema any, path []string) bool {
		node, ok := schema.(map[string]any)
		if !ok {
			return false
		}
		holds := func(branch any) bool { return requires(branch, path) }
		if len(path) == 1 {
			if names, _ := node["required"].([]any); slices.Contains(names, any(path[0])) {
				return true
			}
		} else if properties, _ := node["properties"].(map[string]any); requires(properties[path[0]], path[1:]) {
			return true
		}
		if target, ok := localRef(node); ok {
			key := visited{target, len(path)}
			result, seen := known[key]
			if !seen {
				known[key] = false // A cycle adds no requirement.
				value, _ := lookupPointer(document, target)
				result = holds(value)
				known[key] = result
			}
			if result {
				return true
			}
		}
		if branches, _ := node["allOf"].([]any); slices.ContainsFunc(branches, holds) {
			return true
		}
		for _, keyword := range []string{"anyOf", "oneOf"} {
			branches, _ := node[keyword].([]any)
			if len(branches) != 0 && !slices.ContainsFunc(branches, func(branch any) bool { return !holds(branch) }) {
				return true
			}
		}
		return holds(node["items"])
	}
	return requires(document, path)
}

func uniqueSchemas(schemas []any) ([]any, error) {
	var result []any
	seen := make(map[string]bool)
	for _, schema := range schemas {
		shape, err := schemaShape(schema)
		if err != nil {
			return nil, err
		}
		if !seen[shape] {
			seen[shape] = true
			result = append(result, schema)
		}
	}
	return result, nil
}

// declaration joins all schemas that declare one property.
func (level propertyLevel) declaration() (any, error) {
	parts, err := uniqueSchemas(level.fixed)
	if err != nil {
		return nil, err
	}
	variants, err := uniqueSchemas(level.variants)
	if err != nil {
		return nil, err
	}
	if len(variants) > 1 {
		parts = append(parts, map[string]any{"anyOf": variants})
	} else {
		parts = append(parts, variants...)
	}
	if len(parts) == 1 {
		return parts[0], nil
	}
	return map[string]any{"allOf": parts}, nil
}

func unknownProperty(parent []string, available map[string]bool) error {
	names := slices.Sorted(maps.Keys(available))
	where := "At the top level"
	if len(parent) != 0 {
		where = fmt.Sprintf("In %q", strings.Join(parent, "."))
	}
	choices := "there are no properties"
	if len(names) != 0 {
		suffix := ""
		if len(names) > maxPropertyChoices {
			names, suffix = names[:maxPropertyChoices], ", ..."
		}
		choices = "use one of: " + strings.Join(names, ", ") + suffix
	}
	return query.ReadError{Code: "invalid_arguments", Message: "Unknown property. " + where + " " + choices + "."}
}

// selectProperty returns the describe document of one dotted property path, such
// as "fields" or "body.estoque": the nesting of the argument, its declaration,
// whether each level requires it, and everything that its references need. A
// referenced root property is complete, so that array pointers stay valid.
func selectProperty(document map[string]any, path string) (map[string]any, error) {
	segments := strings.SplitN(path, ".", maxPropertyDepth+1)
	if len(segments) > maxPropertyDepth {
		return nil, query.ReadError{Code: "invalid_arguments", Message: fmt.Sprintf("A property path has at most %d names.", maxPropertyDepth)}
	}
	parents := []map[string]any{document}
	levels := make([]propertyLevel, len(segments))
	for i, segment := range segments {
		levels[i] = findProperty(document, parents, segment)
		if len(levels[i].fixed)+len(levels[i].variants) == 0 {
			return nil, unknownProperty(segments[:i], levels[i].available)
		}
		// Equal parents would multiply the declarations at each later level.
		found, err := uniqueSchemas(slices.Concat(levels[i].fixed, levels[i].variants))
		if err != nil {
			return nil, err
		}
		parents = nil
		for _, schema := range found {
			if node, ok := schema.(map[string]any); ok {
				parents = append(parents, node)
			}
		}
	}
	selected, err := levels[len(levels)-1].declaration()
	if err != nil {
		return nil, err
	}
	var result map[string]any
	for i := len(segments) - 1; i >= 0; i-- {
		result = map[string]any{"type": "object", "properties": map[string]any{segments[i]: selected}}
		if requiresProperty(document, segments[:i+1]) {
			result["required"] = []any{segments[i]}
		}
		for range levels[i].arrays {
			result = map[string]any{"type": "array", "items": result}
		}
		selected = result
	}

	included := make(map[string]bool)
	var failure error
	queue := []map[string]any{result}
	for next := 0; next < len(queue); next++ {
		eachRef(queue[next], func(target string) {
			tokens := pointerTokens(target)
			if len(tokens) < 2 || tokens[0] != "properties" && tokens[0] != "$defs" {
				failure = fmt.Errorf("unsupported schema reference #%s", target)
				return
			}
			container, name := tokens[0], tokens[1]
			member := pointerTo(container, name)
			if included[member] {
				return
			}
			included[member] = true
			value, ok := lookupPointer(document, member)
			if !ok {
				failure = fmt.Errorf("unresolved schema reference #%s", target)
				return
			}
			members, _ := result[container].(map[string]any)
			if members == nil {
				members = make(map[string]any)
				result[container] = members
			}
			members[name] = value
			if schema, ok := value.(map[string]any); ok {
				queue = append(queue, schema)
			}
		})
	}
	if failure != nil {
		return nil, failure
	}
	// The result shares schemas with the source. A copy makes each place independent.
	return describeDocument(result)
}
