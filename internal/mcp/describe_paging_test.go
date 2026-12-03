package mcp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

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

func testPager(t *testing.T, wireBytes int) describePager {
	t.Helper()
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	return describePager{cipher: aead, wireBytes: wireBytes}
}

func testCall() describeCall {
	return describeCall{
		Credential: "credential", Selector: describeSelector{"entity", "orders"},
		Relations: []string{"items", "customer"}, Accounts: []string{"empresa_01", "empresa_02"},
		Grants: sha256.Sum256([]byte("grants")),
	}
}

// answer returns the payload of one successful call and checks its wire size.
func answer(t *testing.T, pager describePager, response any, call describeCall) []byte {
	t.Helper()
	result, err := pager.reply(response, call)
	if err != nil {
		t.Fatal(err)
	}
	wire := jsonText(t, result)
	if len(wire) > pager.wireBytes {
		t.Fatalf("reply has %d bytes, bound is %d", len(wire), pager.wireBytes)
	}
	data := result.StructuredContent.(json.RawMessage)
	if result.IsError || len(result.Content) != 1 || result.Content[0].(*sdk.TextContent).Text != string(data) {
		t.Fatal("reply copies differ")
	}
	return data
}

type receivedPage struct {
	Mode         string             `json:"mode"`
	PageIndex    int                `json:"page_index"`
	NextPage     *string            `json:"next_page"`
	Instruction  string             `json:"instruction"`
	Metadata     map[string]any     `json:"metadata"`
	Fragments    []describeFragment `json:"fragments"`
	SharedDeps   []describeFragment `json:"shared_deps"`
	Omitted      []any              `json:"omitted_relations"`
	SchemaDigest string             `json:"schema_digest"`
	Chunk        string             `json:"chunk"`
}

func decodePage(t *testing.T, data []byte) receivedPage {
	t.Helper()
	var page receivedPage
	if err := decodeExact(data, &page); err != nil {
		t.Fatal(err)
	}
	return page
}

// walkPages follows next_page to the end and checks that the pages rebuild the unpaged answer.
func walkPages(t *testing.T, pager describePager, response any, call describeCall) ([]receivedPage, [][]byte) {
	t.Helper()
	var pages []receivedPage
	var raw [][]byte
	for {
		data := answer(t, pager, response, call)
		page := decodePage(t, data)
		pages, raw = append(pages, page), append(raw, data)
		if page.PageIndex != len(pages) {
			t.Fatalf("page_index = %d, want %d", page.PageIndex, len(pages))
		}
		if page.NextPage == nil {
			break
		}
		if page.Mode == fragmentMode && !strings.Contains(page.Instruction, *page.NextPage) {
			t.Fatalf("instruction does not carry next_page: %s", page.Instruction)
		}
		call.Page = *page.NextPage
	}
	call.Page = ""
	whole := answer(t, testPager(t, maxResultBytes*4), response, call)
	rebuilt, err := reconstructDescribe(raw)
	if err != nil {
		t.Fatal(err)
	}
	if string(rebuilt) != string(whole) {
		t.Fatalf("reconstruction differs:\n%s\n%s", rebuilt, whole)
	}
	return pages, raw
}

// assertSelfContained checks that a fragment page holds the target of each of its references.
func assertSelfContained(t *testing.T, page receivedPage) {
	t.Helper()
	parts := slices.Concat(page.Fragments, page.SharedDeps)
	held := func(target string) bool {
		if tokens := pointerTokens(target); page.Metadata != nil && len(tokens) != 0 && page.Metadata[tokens[0]] != nil {
			return true
		}
		return slices.ContainsFunc(parts, func(part describeFragment) bool { return pointerWithin(target, part.Pointer) })
	}
	nodes := []any{page.Metadata}
	for _, part := range parts {
		nodes = append(nodes, part.Value)
	}
	for _, node := range nodes {
		if schema, ok := node.(testObject); ok {
			eachRef(schema, func(target string) {
				if !held(target) {
					t.Errorf("page %d misses #%s", page.PageIndex, target)
				}
			})
		}
	}
}

func largeResponse() testObject {
	properties := testObject{
		"fields": testObject{"type": "array", "items": testObject{"anyOf": []any{
			testObject{"enum": []any{"id", "number"}}, testObject{"enum": []any{"total"}, "description": strings.Repeat("money ", 40)},
		}}},
		"sum": testObject{"type": "array", "items": testObject{"$ref": "#/properties/fields/items/anyOf/1"}},
	}
	for i := range 16 {
		properties[fmt.Sprintf("property_%02d", i)] = testObject{
			"type": "object", "description": fmt.Sprintf("Property %d. %s", i, strings.Repeat("detail ", 30)),
			"properties": testObject{
				"money": testObject{"$ref": "#/$defs/Money"},
				"group": testObject{"$ref": "#/properties/fields/items"},
				"limit": testObject{"type": "integer", "maximum": json.Number("9007199254740993")},
			},
		}
	}
	var omitted []any
	for i := range 90 {
		omitted = append(omitted, fmt.Sprintf("items.product.relation_%03d", i))
	}
	return testObject{
		"type": "object", "additionalProperties": false, "required": []any{"fields"}, "properties": properties,
		"allOf": []any{testObject{"$ref": "#/$defs/Rule"}},
		"$defs": testObject{
			"Money":    testObject{"type": "string", "description": strings.Repeat("amount ", 30), "not": testObject{"$ref": "#/$defs/Currency"}},
			"Currency": testObject{"const": "currency"},
			"Rule":     testObject{"type": "object"},
			"Orphan":   testObject{"type": "null", "description": "No reference."},
			"a/b~c":    testObject{"type": "boolean"},
		},
		"relations":   testObject{"items": testObject{"target": "order_items"}},
		omittedMember: omitted,
	}
}

func TestDescribePassthrough(t *testing.T) {
	response := testObject{"type": "object", "properties": testObject{"id": testObject{"type": "integer"}}}
	data := answer(t, testPager(t, 32<<10), response, testCall())
	if string(data) != `{"properties":{"id":{"type":"integer"}},"type":"object"}` {
		t.Fatalf("answer = %s", data)
	}
}

func TestDescribeFragmentPages(t *testing.T) {
	for _, bound := range []int{4 << 10, 6 << 10, 12 << 10} {
		pages, _ := walkPages(t, testPager(t, bound), largeResponse(), testCall())
		if len(pages) < 2 {
			t.Fatalf("bound %d: %d pages", bound, len(pages))
		}
		repeated := make(map[string]int)
		omittedPages := 0
		for i, page := range pages {
			if page.Mode != fragmentMode || (page.Metadata != nil) != (i == 0) {
				t.Fatalf("bound %d page %d: mode %s, metadata %v", bound, i+1, page.Mode, page.Metadata != nil)
			}
			assertSelfContained(t, page)
			if len(page.Omitted) != 0 {
				omittedPages++
			}
			for _, dependency := range page.SharedDeps {
				repeated[dependency.Pointer]++
			}
		}
		if bound > 4<<10 {
			continue
		}
		if omittedPages < 2 {
			t.Errorf("omitted_relations on %d pages", omittedPages)
		}
		for _, pointer := range []string{"/$defs/Money", "/$defs/Currency", "/properties/fields/items"} {
			if repeated[pointer] < 2 {
				t.Errorf("%s is shared on %d pages", pointer, repeated[pointer])
			}
		}
	}
}

func TestDescribeDividesLargeProperty(t *testing.T) {
	fields := testObject{}
	for i := range 60 {
		fields[fmt.Sprintf("field_%02d", i)] = testObject{"type": "string", "description": strings.Repeat("text ", 20), "not": testObject{"$ref": "#/$defs/Empty"}}
	}
	response := testObject{"type": "object", "properties": testObject{
		"body": testObject{"type": "object", "required": []any{"field_00"}, "properties": testObject{
			"nested": testObject{"type": "object", "properties": fields},
		}},
	}, "$defs": testObject{"Empty": testObject{"const": ""}}}
	pages, _ := walkPages(t, testPager(t, 4<<10), response, testCall())
	var pointers []string
	for _, page := range pages {
		if page.Mode != fragmentMode {
			t.Fatalf("mode = %s", page.Mode)
		}
		assertSelfContained(t, page)
		for _, fragment := range page.Fragments {
			pointers = append(pointers, fragment.Pointer)
		}
	}
	for _, pointer := range []string{"/properties/body", "/properties/body/properties/nested", "/properties/body/properties/nested/properties/field_59"} {
		if !slices.Contains(pointers, pointer) {
			t.Errorf("no fragment %s", pointer)
		}
	}
}

func TestDescribeConflictingSharedDeps(t *testing.T) {
	_, raw := walkPages(t, testPager(t, 4<<10), largeResponse(), testCall())
	for _, pointer := range []string{"/$defs/Money", "/properties/fields/items"} {
		changed := slices.Clone(raw)
		for i := len(changed) - 1; i >= 0; i-- {
			var page testObject
			if err := decodeExact(changed[i], &page); err != nil {
				t.Fatal(err)
			}
			dependencies, _ := page["shared_deps"].([]any)
			index := slices.IndexFunc(dependencies, func(value any) bool { return value.(testObject)["pointer"] == pointer })
			if index >= 0 {
				dependencies[index].(testObject)["value"] = testObject{"type": "null"}
				changed[i] = []byte(jsonText(t, page))
				break
			}
		}
		if _, err := reconstructDescribe(changed); err == nil || !strings.Contains(err.Error(), "conflicting shared_deps at "+pointer) {
			t.Errorf("%s: %v", pointer, err)
		}
	}
	if _, err := reconstructDescribe(raw[1:]); err == nil {
		t.Error("accepted a missing page")
	}
}

func assertChunks(t *testing.T, pages []receivedPage) {
	t.Helper()
	if len(pages) < 2 {
		t.Fatalf("%d pages", len(pages))
	}
	for _, page := range pages {
		if page.Mode != chunkMode || page.Chunk == "" || !utf8.ValidString(page.Chunk) || strings.ContainsRune(page.Chunk, utf8.RuneError) || len(page.SchemaDigest) != 64 {
			t.Fatalf("page %d: %+v", page.PageIndex, page)
		}
	}
}

func TestDescribeChunksIndivisibleProperty(t *testing.T) {
	text := strings.Repeat(`Descrição de ação: "não" é 😀 <çãõ> \ 日本. `, 200)
	response := testObject{"type": "object", "properties": testObject{
		"huge": testObject{"type": "string", "description": text, "not": testObject{"$ref": "#/$defs/Node"}},
	}, "$defs": testObject{"Node": testObject{"type": "object", "properties": testObject{"next": testObject{"$ref": "#/$defs/Node"}}}}}
	// Different bounds move the cuts across all bytes of the multibyte characters.
	for bound := 2000; bound < 2012; bound++ {
		pages, _ := walkPages(t, testPager(t, bound), response, testCall())
		assertChunks(t, pages)
	}
	_, raw := walkPages(t, testPager(t, 4<<10), response, testCall())
	raw[0] = []byte(strings.Replace(string(raw[0]), "Descri", "Outro_", 1))
	if _, err := reconstructDescribe(raw); err == nil {
		t.Error("accepted changed chunks")
	}
}

func TestDescribeChunksRecursiveDefinition(t *testing.T) {
	// A property is a reference to one large definition that refers to itself.
	response := testObject{"type": "object", "properties": testObject{"tree": testObject{"$ref": "#/$defs/Tree"}}, "$defs": testObject{
		"Tree": testObject{"type": "object", "properties": testObject{
			"left":  testObject{"$ref": "#/$defs/Tree", "description": strings.Repeat("l", 3000)},
			"right": testObject{"$ref": "#/$defs/Tree", "description": strings.Repeat("r", 3000)},
		}},
	}}
	pages, _ := walkPages(t, testPager(t, 4<<10), response, testCall())
	assertChunks(t, pages)
}

func TestDescribeChunksAccountList(t *testing.T) {
	var accounts []any
	for i := range 600 {
		accounts = append(accounts, fmt.Sprintf("empresa_%03d", i))
	}
	response := testObject{"type": "object", "properties": testObject{"id": testObject{"type": "integer"}}, "accounts": accounts}
	pages, _ := walkPages(t, testPager(t, 4<<10), response, testCall())
	assertChunks(t, pages)
}

func TestDescribeWritePages(t *testing.T) {
	const smallBound = 8 << 10
	modes := make(map[string]int)
	for _, mutation := range writeTools() {
		schema := mutation.schema()
		call := testCall()
		// At the smallest planned bound, each write schema needs one reply.
		if data := answer(t, testPager(t, 32<<10), schema, call); decodePage(t, data).Mode != "" {
			t.Errorf("%s needs pages at 32 KiB", mutation.spec.name)
		}
		pager := testPager(t, smallBound)
		if decodePage(t, answer(t, pager, schema, call)).Mode == "" {
			continue
		}
		pages, _ := walkPages(t, pager, schema, call)
		modes[pages[0].Mode]++
		call.Property = "body"
		if decodePage(t, answer(t, pager, schema, call)).Mode != "" {
			walkPages(t, pager, schema, call)
		}
	}
	if modes[fragmentMode]+modes[chunkMode] == 0 {
		t.Fatal("no write schema needed pages")
	}
	t.Log("paged write schemas by mode:", modes)
}

func TestDescribeSmallBound(t *testing.T) {
	_, err := testPager(t, 200).reply(largeResponse(), testCall())
	var problem query.ReadError
	if err == nil || errors.As(err, &problem) {
		t.Fatalf("error = %v", err)
	}
}

func TestDescribePageToken(t *testing.T) {
	pager := testPager(t, 4<<10)
	call := testCall()
	first := decodePage(t, answer(t, pager, largeResponse(), call))
	call.Page = *first.NextPage
	if got := decodePage(t, answer(t, pager, largeResponse(), call)).PageIndex; got != 2 {
		t.Fatalf("page_index = %d", got)
	}
	reordered := call
	reordered.Relations, reordered.Accounts = []string{"customer", "items"}, []string{"empresa_02", "empresa_01"}
	answer(t, pager, largeResponse(), reordered)

	data, err := base64.RawURLEncoding.DecodeString(call.Page)
	if err != nil {
		t.Fatal(err)
	}
	// A random-nonce GCM output is nonce, ciphertext and tag. The ciphertext is a
	// stream, so these changes alter exactly one value of the sealed payload.
	const nonce = 12
	flip := func(offset int, mask byte) string {
		changed := slices.Clone(data)
		changed[offset] ^= mask
		return base64.RawURLEncoding.EncodeToString(changed)
	}
	additional, err := call.additionalData()
	if err != nil {
		t.Fatal(err)
	}
	token, err := pager.open(call.Page, additional)
	if err != nil {
		t.Fatal(err)
	}
	forged := func(change func(*describeToken)) string {
		altered := token
		change(&altered)
		value, err := pager.seal(altered, additional)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	invalid := map[string]func(*describeCall){
		"text":        func(c *describeCall) { c.Page = "not a token!" },
		"truncated":   func(c *describeCall) { c.Page = c.Page[:20] },
		"oversized":   func(c *describeCall) { c.Page = strings.Repeat("A", maxDescribeToken+1) },
		"nonce":       func(c *describeCall) { c.Page = flip(0, 1) },
		"tag":         func(c *describeCall) { c.Page = flip(len(data)-1, 1) },
		"mode":        func(c *describeCall) { c.Page = flip(nonce+len(`{"v":1,"mode":"`), 'f'^'c') },
		"index":       func(c *describeCall) { c.Page = flip(nonce+len(`{"v":1,"mode":"fragments","index":`), '2'^'3') },
		"credential":  func(c *describeCall) { c.Credential = "other" },
		"selector":    func(c *describeCall) { c.Selector.Name = "invoices" },
		"kind":        func(c *describeCall) { c.Selector.Kind = "action" },
		"relations":   func(c *describeCall) { c.Relations = []string{"items"} },
		"accounts":    func(c *describeCall) { c.Accounts = []string{"empresa_01"} },
		"property":    func(c *describeCall) { c.Property = "fields" },
		"other mode":  func(c *describeCall) { c.Page = forged(func(v *describeToken) { v.Mode = chunkMode }) },
		"past end":    func(c *describeCall) { c.Page = forged(func(v *describeToken) { v.Index = maxDescribePages }) },
		"first page":  func(c *describeCall) { c.Page = forged(func(v *describeToken) { v.Index = 1 }) },
		"old version": func(c *describeCall) { c.Page = forged(func(v *describeToken) { v.Version = 0 }) },
	}
	for name, change := range invalid {
		changed := call
		change(&changed)
		if _, err := pager.reply(largeResponse(), changed); err != invalidPage {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A response that now fits has no pages.
	if _, err := (describePager{pager.cipher, maxResultBytes}).reply(largeResponse(), call); err != invalidPage {
		t.Errorf("unpaged response: %v", err)
	}

	regranted := call
	regranted.Grants = sha256.Sum256([]byte("new grants"))
	if _, err := pager.reply(largeResponse(), regranted); err != stalePage {
		t.Errorf("changed grants: %v", err)
	}
	changed := largeResponse()
	changed["relations"] = testObject{}
	if _, err := pager.reply(changed, call); err != stalePage {
		t.Errorf("changed response: %v", err)
	}
}
