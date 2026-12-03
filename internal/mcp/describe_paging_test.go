package mcp

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/Su3h7aM/olist-mcp/internal/query"
)

type testObject = map[string]any

func testDocument(t *testing.T, value any) map[string]any {
	t.Helper()
	document, err := describeDocument(value)
	if err != nil {
		t.Fatal(err)
	}
	return document
}

func jsonText(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// expanded inlines every reference, up to a depth that covers cycles.
func expanded(root map[string]any, value any, depth int) any {
	switch node := value.(type) {
	case map[string]any:
		if target, ok := localRef(node); ok && len(node) == 1 {
			if depth == 0 {
				return "cycle"
			}
			resolved, ok := lookupPointer(root, target)
			if !ok {
				return "dangling " + target
			}
			return expanded(root, resolved, depth-1)
		}
		result := make(map[string]any)
		for key, child := range node {
			if key != "$defs" {
				result[key] = expanded(root, child, depth)
			}
		}
		return result
	case []any:
		result := make([]any, len(node))
		for i, child := range node {
			result[i] = expanded(root, child, depth)
		}
		return result
	default:
		return value
	}
}

func assertRefsResolve(t *testing.T, document map[string]any) {
	t.Helper()
	if _, err := refClosure(document, document); err != nil {
		t.Fatal(err)
	}
}

func TestDedupeSchema(t *testing.T) {
	address := testObject{"type": "object", "properties": testObject{
		"street": testObject{"type": "string", "description": "Street and number of the address."},
		"city":   testObject{"type": "string", "description": "City of the address."},
	}}
	source := testObject{
		"type": "object",
		"properties": testObject{
			"billing":  address,
			"shipping": address,
			"pickup":   testObject{"$ref": "#/$defs/second"},
			"small":    testObject{"type": "string"},
			"other":    testObject{"type": "string"},
			"list":     testObject{"type": "array", "items": address},
			"choice":   testObject{"anyOf": []any{address, testObject{"type": "null"}}},
			"by_ref":   testObject{"$ref": "#/properties/choice/anyOf/1"},
		},
		"$defs": testObject{"first": address, "second": address, "shared_1": testObject{"type": "integer"}},
		// Metadata is not a schema and stays as it is.
		"relations": testObject{"a": address, "b": address},
	}
	original := testDocument(t, source)
	document := testDocument(t, source)
	if err := dedupeSchema(document); err != nil {
		t.Fatal(err)
	}
	assertRefsResolve(t, document)
	if got, want := jsonText(t, expanded(document, document, 8)), jsonText(t, expanded(original, original, 8)); got != want {
		t.Fatalf("meaning changed:\n%s\n%s", got, want)
	}
	if len(jsonText(t, document)) >= len(jsonText(t, original)) {
		t.Fatal("document did not shrink")
	}
	properties := document["properties"].(testObject)
	for _, name := range []string{"billing", "shipping"} {
		if got := jsonText(t, properties[name]); got != `{"$ref":"#/$defs/first"}` {
			t.Errorf("%s = %s", name, got)
		}
	}
	if got := jsonText(t, document["$defs"].(testObject)["second"]); got != `{"$ref":"#/$defs/first"}` {
		t.Errorf("identical definition = %s", got)
	}
	if got := jsonText(t, properties["small"]); got != `{"type":"string"}` {
		t.Errorf("small schema moved: %s", got)
	}
	if !reflect.DeepEqual(document["relations"], original["relations"]) {
		t.Error("metadata changed")
	}
}

func TestDedupeSchemaCreatesDefinitions(t *testing.T) {
	leaf := testObject{"type": "string", "description": strings.Repeat("a repeated explanation ", 5)}
	branch := testObject{"type": "object", "properties": testObject{"x": leaf, "y": testObject{"type": "boolean"}}}
	source := testObject{"type": "object", "properties": testObject{"a": branch, "b": branch, "c": branch},
		"$defs": testObject{"shared_1": testObject{"type": "integer"}}}
	document := testDocument(t, source)
	if err := dedupeSchema(document); err != nil {
		t.Fatal(err)
	}
	assertRefsResolve(t, document)
	defs := document["$defs"].(testObject)
	// The leaf appears only inside the repeated branch, so one definition is enough.
	if len(defs) != 2 || jsonText(t, document["properties"].(testObject)["c"]) != `{"$ref":"#/$defs/shared_2"}` {
		t.Fatalf("definitions = %s", jsonText(t, document))
	}
	original := testDocument(t, source)
	if got, want := jsonText(t, expanded(document, document, 8)), jsonText(t, expanded(original, original, 8)); got != want {
		t.Fatalf("meaning changed:\n%s\n%s", got, want)
	}
	again := testDocument(t, source)
	if err := dedupeSchema(again); err != nil || jsonText(t, again) != jsonText(t, document) {
		t.Fatalf("not deterministic: %v", err)
	}
}

func TestDedupeWriteSchemas(t *testing.T) {
	for _, mutation := range writeTools() {
		original := testDocument(t, mutation.schema())
		document := testDocument(t, mutation.schema())
		if err := dedupeSchema(document); err != nil {
			t.Fatal(mutation.spec.name, err)
		}
		assertRefsResolve(t, document)
		if len(jsonText(t, document)) > len(jsonText(t, original)) {
			t.Errorf("%s grew", mutation.spec.name)
		}
		if got, want := jsonText(t, expanded(document, document, 12)), jsonText(t, expanded(original, original, 12)); got != want {
			t.Errorf("%s changed meaning", mutation.spec.name)
		}
		var schema jsonschema.Schema
		if err := json.Unmarshal([]byte(jsonText(t, document)), &schema); err != nil {
			t.Fatal(mutation.spec.name, err)
		}
		if _, err := schema.Resolve(nil); err != nil {
			t.Errorf("%s does not resolve: %v", mutation.spec.name, err)
		}
	}
}

func propertyDocument() testObject {
	return testObject{
		"type":     "object",
		"required": []any{"body"},
		"properties": testObject{
			"account": testObject{"type": "string"},
			"body":    testObject{"$ref": "#/$defs/Create"},
			"fields":  testObject{"type": "array", "items": testObject{"anyOf": []any{testObject{"enum": []any{"id"}}, testObject{"enum": []any{"total"}}}}},
			"sum":     testObject{"type": "array", "items": testObject{"$ref": "#/properties/fields/items/anyOf/1"}},
			"unused":  testObject{"$ref": "#/$defs/Unused"},
		},
		"$defs": testObject{
			"Create": testObject{"type": "object", "allOf": []any{
				testObject{"$ref": "#/$defs/Base"},
				testObject{"type": "object", "required": []any{"estoque"}, "properties": testObject{
					"estoque": testObject{"$ref": "#/$defs/Stock"},
					"items":   testObject{"type": "array", "items": testObject{"$ref": "#/$defs/Item"}},
				}},
			}},
			"Base":  testObject{"type": "object", "properties": testObject{"note": testObject{"type": "string"}, "estoque": testObject{"type": "object"}}},
			"Stock": testObject{"type": "object", "properties": testObject{"unit": testObject{"$ref": "#/$defs/Unit"}}},
			"Unit":  testObject{"type": "string", "maxLength": 3},
			"Item": testObject{"oneOf": []any{
				testObject{"properties": testObject{"qty": testObject{"type": "integer"}, "self": testObject{"$ref": "#/$defs/Item"}}, "required": []any{"qty"}},
				testObject{"properties": testObject{"qty": testObject{"type": "number"}}},
			}},
			"Unused": testObject{"type": "null"},
		},
		"relations": testObject{},
	}
}

func TestSelectProperty(t *testing.T) {
	document := testDocument(t, propertyDocument())
	for _, test := range []struct {
		path, want string
		defs       []string
	}{
		{"account", `{"account":{"type":"string"}}`, nil},
		{"body", `{"body":{"$ref":"#/$defs/Create"}}`, []string{"Base", "Create", "Item", "Stock", "Unit"}},
		{"body.note", `{"body":{"properties":{"note":{"type":"string"}},"type":"object"}}`, nil},
		{"body.estoque", `{"body":{"properties":{"estoque":{"allOf":[{"type":"object"},{"$ref":"#/$defs/Stock"}]}},"required":["estoque"],"type":"object"}}`, []string{"Stock", "Unit"}},
		{"body.estoque.unit", `{"body":{"properties":{"estoque":{"properties":{"unit":{"$ref":"#/$defs/Unit"}},"type":"object"}},"required":["estoque"],"type":"object"}}`, []string{"Unit"}},
		{"body.items.qty", `{"body":{"properties":{"items":{"items":{"properties":{"qty":{"anyOf":[{"type":"integer"},{"type":"number"}]}},"type":"object"},"type":"array"}},"type":"object"}}`, nil},
		{"body.items.self", `{"body":{"properties":{"items":{"items":{"properties":{"self":{"$ref":"#/$defs/Item"}},"type":"object"},"type":"array"}},"type":"object"}}`, []string{"Item"}},
	} {
		result, err := selectProperty(document, test.path)
		if err != nil {
			t.Fatal(test.path, err)
		}
		assertRefsResolve(t, result)
		if got := jsonText(t, result["properties"]); got != test.want {
			t.Errorf("%s properties = %s", test.path, got)
		}
		defs, _ := result["$defs"].(testObject)
		if got := slices.Sorted(maps.Keys(defs)); !slices.Equal(got, test.defs) {
			t.Errorf("%s definitions = %v, want %v", test.path, got, test.defs)
		}
		if required := strings.HasPrefix(test.path, "body"); required != (result["required"] != nil) {
			t.Errorf("%s required = %v", test.path, result["required"])
		}
	}
	// A reference into another root property brings that property whole.
	result, err := selectProperty(document, "sum")
	if err != nil {
		t.Fatal(err)
	}
	assertRefsResolve(t, result)
	properties := result["properties"].(testObject)
	if len(properties) != 2 || !reflect.DeepEqual(properties["fields"], document["properties"].(testObject)["fields"]) {
		t.Fatalf("sum = %s", jsonText(t, result))
	}
	if !reflect.DeepEqual(document, testDocument(t, propertyDocument())) {
		t.Fatal("selection changed its source")
	}
}

func TestSelectWriteProperty(t *testing.T) {
	writes := writeTools()
	index := slices.IndexFunc(writes, func(w writeTool) bool { return w.spec.name == "create_product" })
	document := testDocument(t, writes[index].schema())
	result, err := selectProperty(document, "body.estoque")
	if err != nil {
		t.Fatal(err)
	}
	assertRefsResolve(t, result)
	body := result["properties"].(testObject)["body"].(testObject)["properties"].(testObject)
	if len(body) != 1 || body["estoque"] == nil || len(jsonText(t, result))*4 > len(jsonText(t, document)) {
		t.Fatalf("selection = %s", jsonText(t, result))
	}
}

func TestSelectPropertyRequiredByAlternatives(t *testing.T) {
	declared := testObject{"foo": testObject{"type": "string"}}
	require := testObject{"required": []any{"foo"}}
	free := testObject{"type": "object"}
	// holder declares x, whose schema declares foo.
	holder := func(x testObject) testObject {
		schema := testObject{"properties": testObject{"foo": testObject{"type": "string"}}}
		maps.Copy(schema, x)
		return testObject{"properties": testObject{"x": schema}}
	}
	alternatives := func(keyword string, branches ...any) testObject {
		return testObject{"properties": declared, keyword: branches}
	}
	for _, test := range []struct {
		name, path string
		schema     testObject
		required   bool
	}{
		{"every anyOf branch", "foo", alternatives("anyOf", require, require), true},
		{"every oneOf branch", "foo", alternatives("oneOf", require, require), true},
		{"one anyOf branch", "foo", alternatives("anyOf", require, free), false},
		{"one oneOf branch", "foo", alternatives("oneOf", free, require), false},
		{"declared in each branch", "foo", testObject{"oneOf": []any{
			testObject{"properties": declared, "required": []any{"foo"}},
			testObject{"properties": declared, "required": []any{"foo"}},
		}}, true},
		{"through references and allOf", "foo", alternatives("anyOf",
			testObject{"$ref": "#/$defs/Required"}, testObject{"allOf": []any{free, require}}), true},
		{"nested alternatives", "foo", alternatives("anyOf",
			require, testObject{"oneOf": []any{require, testObject{"$ref": "#/$defs/Required"}}}), true},
		{"array items in each branch", "foo", testObject{"anyOf": []any{
			testObject{"type": "array", "items": testObject{"properties": declared, "required": []any{"foo"}}},
			testObject{"properties": declared, "required": []any{"foo"}},
		}}, true},
		{"recursive branch", "foo", alternatives("anyOf", require, testObject{"$ref": "#/$defs/Loop"}), false},
		{"parent in every variant", "x.foo", testObject{"anyOf": []any{holder(require), holder(require)}}, true},
		{"parent in one variant", "x.foo", testObject{"anyOf": []any{holder(require), holder(free)}}, false},
		{"parent absent from a variant", "x.foo", testObject{"anyOf": []any{holder(require), free}}, false},
		{"parent required apart from declaration", "x.foo", testObject{"allOf": []any{
			holder(free), testObject{"properties": testObject{"x": require}},
		}}, true},
	} {
		document := testDocument(t, testObject{
			"properties": testObject{"root": test.schema},
			"$defs": testObject{
				"Required": require,
				"Loop":     testObject{"anyOf": []any{testObject{"$ref": "#/$defs/Loop"}, free}},
			},
		})
		result, err := selectProperty(document, "root."+test.path)
		if err != nil {
			t.Fatal(test.name, err)
		}
		// Go down to the object that holds foo.
		for _, name := range strings.Split("root."+strings.TrimSuffix(test.path, "foo"), ".") {
			if name == "" {
				continue
			}
			result = result["properties"].(testObject)[name].(testObject)
			for result["type"] == "array" {
				result = result["items"].(testObject)
			}
		}
		if got := result["required"] != nil; got != test.required {
			t.Errorf("%s: required = %v in %s", test.name, got, jsonText(t, result))
		}
	}
}

func TestSelectUnknownProperty(t *testing.T) {
	document := testDocument(t, propertyDocument())
	for path, want := range map[string]string{
		"":              "At the top level use one of: account, body, fields, sum, unused.",
		"nothing":       "At the top level use one of: account, body, fields, sum, unused.",
		"body.nothing":  `In "body" use one of: estoque, items, note.`,
		"body..estoque": `In "body" use one of: estoque, items, note.`,
		"account.x":     `In "account" there are no properties.`,
	} {
		_, err := selectProperty(document, path)
		var problem query.ReadError
		if !errors.As(err, &problem) || problem.Code != "invalid_arguments" || problem.Message != "Unknown property. "+want {
			t.Errorf("%q = %v", path, err)
		}
	}
}

func TestSelectPropertyBoundsPath(t *testing.T) {
	document := testDocument(t, testObject{"properties": testObject{"node": testObject{"$ref": "#/$defs/Node"}}, "$defs": testObject{
		"Node": testObject{"anyOf": []any{
			testObject{"properties": testObject{"node": testObject{"$ref": "#/$defs/Node"}}},
			testObject{"properties": testObject{"node": testObject{"$ref": "#/$defs/Node", "title": "other"}}},
		}},
	}})
	if _, err := selectProperty(document, strings.Repeat("node.", maxPropertyDepth-1)+"node"); err != nil {
		t.Fatal(err)
	}
	_, err := selectProperty(document, strings.Repeat("node.", 5000)+"node")
	var problem query.ReadError
	if !errors.As(err, &problem) || problem.Code != "invalid_arguments" {
		t.Fatalf("long path = %v", err)
	}
}
