package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// enumCollector gathers every enum of the contract by its scope: a JSON
// pointer for a schema or a response, and kind/operation/name for a parameter.
type enumCollector struct {
	doc   document
	enums map[string][]string
}

func collectEnums(doc document) (map[string][]string, error) {
	c := enumCollector{doc: doc, enums: make(map[string][]string)}
	for _, name := range slices.Sorted(maps.Keys(doc.Components.Schemas)) {
		if err := c.schema(doc.Components.Schemas[name], pointer("#/components/schemas", name), nil); err != nil {
			return nil, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(doc.Components.Parameters)) {
		if err := c.schema(doc.Components.Parameters[name].Schema, pointer("#/components/parameters", name)+"/schema", nil); err != nil {
			return nil, err
		}
	}
	for _, path := range slices.Sorted(maps.Keys(doc.Paths)) {
		if err := c.path(path, doc.Paths[path]); err != nil {
			return nil, err
		}
	}
	return c.enums, nil
}

func (c enumCollector) path(path string, item map[string]json.RawMessage) error {
	var common []parameter
	if raw := item["parameters"]; raw != nil {
		if err := json.Unmarshal(raw, &common); err != nil {
			return fmt.Errorf("%s parameters: %w", path, err)
		}
	}
	for _, method := range httpMethods {
		raw := item[method]
		if raw == nil {
			continue
		}
		var op operation
		if err := json.Unmarshal(raw, &op); err != nil {
			return fmt.Errorf("%s %s: %w", method, path, err)
		}
		if err := c.operation(pointer("#/paths", path)+"/"+method, op, common); err != nil {
			return fmt.Errorf("%s %s: %w", method, path, err)
		}
	}
	return nil
}

func (c enumCollector) operation(scope string, op operation, common []parameter) error {
	params := make(map[[2]string]parameter)
	for _, input := range append(slices.Clone(common), op.Parameters...) {
		p, err := c.doc.resolveParameter(input)
		if err != nil {
			return err
		}
		params[[2]string{p.In, p.Name}] = p
	}
	for _, key := range slices.SortedFunc(maps.Keys(params), func(a, b [2]string) int {
		return strings.Compare(a[0]+"\x00"+a[1], b[0]+"\x00"+b[1])
	}) {
		p := params[key]
		kind := p.In
		switch kind {
		case "query":
		case "path":
			kind = "path_parameter"
		default:
			return fmt.Errorf("unsupported %s parameter %q", p.In, p.Name)
		}
		if err := c.schema(p.Schema, pointer(pointer(kind, op.ID), p.Name), nil); err != nil {
			return err
		}
	}
	if op.RequestBody != nil {
		for _, contentType := range slices.Sorted(maps.Keys(op.RequestBody.Content)) {
			if body := op.RequestBody.Content[contentType]; body.Schema != nil {
				if err := c.schema(*body.Schema, pointer(scope+"/requestBody/content", contentType)+"/schema", nil); err != nil {
					return err
				}
			}
		}
	}
	for _, status := range slices.Sorted(maps.Keys(op.Responses)) {
		response := op.Responses[status]
		for _, contentType := range slices.Sorted(maps.Keys(response.Content)) {
			var body mediaType
			if err := json.Unmarshal(response.Content[contentType], &body); err != nil {
				return err
			}
			if body.Schema != nil {
				location := pointer(scope+"/responses/"+status+"/content", contentType) + "/schema"
				if err := c.schema(*body.Schema, location, nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// schema records the enums of s. A named schema reached by $ref has its own scope,
// except where allOf merges its fields into the scope of the parent.
func (c enumCollector) schema(s schema, scope string, ancestors []string) error {
	if s.Ref != "" {
		if _, _, err := c.doc.resolveSchema(s.Ref); err != nil {
			return fmt.Errorf("%s: %w", scope, err)
		}
		return nil
	}
	for _, child := range s.AllOf {
		seen := ancestors
		if child.Ref != "" {
			name, target, err := c.doc.resolveSchema(child.Ref)
			if err != nil {
				return fmt.Errorf("%s: %w", scope, err)
			}
			if slices.Contains(ancestors, name) {
				return fmt.Errorf("%s: cyclic allOf reference %q", scope, name)
			}
			child, seen = target, append(slices.Clone(ancestors), name)
		}
		if err := c.schema(child, scope, seen); err != nil {
			return err
		}
	}
	for _, raw := range s.Enum {
		code, err := formatEnumValue(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", scope, err)
		}
		if !slices.Contains(c.enums[scope], code) {
			c.enums[scope] = append(c.enums[scope], code)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		if err := c.schema(s.Properties[name], pointer(scope+"/properties", name), ancestors); err != nil {
			return err
		}
	}
	if s.Items != nil {
		if err := c.schema(*s.Items, scope+"/items", ancestors); err != nil {
			return err
		}
	}
	for _, alternatives := range []struct {
		name string
		list []schema
	}{{"oneOf", s.OneOf}, {"anyOf", s.AnyOf}} {
		for index, child := range alternatives.list {
			if err := c.schema(child, fmt.Sprintf("%s/%s/%d", scope, alternatives.name, index), ancestors); err != nil {
				return err
			}
		}
	}
	return nil
}

var pointerEscape = strings.NewReplacer("~", "~0", "/", "~1")

func pointer(base, name string) string {
	return base + "/" + pointerEscape.Replace(name)
}

func renderEnums(b *bytes.Buffer, enums map[string][]string) {
	fmt.Fprint(b, "\nvar enums = map[string][]string{\n")
	for _, scope := range slices.Sorted(maps.Keys(enums)) {
		fmt.Fprintf(b, "%q: {", scope)
		for _, code := range enums[scope] {
			fmt.Fprintf(b, "%q,", code)
		}
		fmt.Fprintln(b, "},")
	}
	fmt.Fprintln(b, "}")
}
