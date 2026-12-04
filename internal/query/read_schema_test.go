package query

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

func TestDescribeReadExtendsCompactListing(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	var roots []any
	scopes := make(map[string]policy.ModuleGrant)
	for _, entity := range model.entities {
		scopes[entity.module] = policy.ModuleGrant{Level: catalog.Read}
		if entity.demand.operation != "" || entity.listOperation != "" {
			roots = append(roots, entity.name)
		}
	}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[string]policy.ModuleGrant{"test": scopes}}
	compact := decodeReadSchema(t, reader.ReadSchema(credential))
	if got := compact.Properties["entity"].Enum; !slices.Equal(got, roots) {
		t.Fatalf("compact root entities = %v, want %v", got, roots)
	}
	compactResolved, err := compact.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range reader.ReadEntities(credential) {
		t.Run(name, func(t *testing.T) {
			desc := reader.DescribeRead(credential, name)
			full := decodeReadSchema(t, desc.InputSchema)
			resolved, err := full.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(full.Required, compact.Required) {
				t.Errorf("required names = %v, want %v", full.Required, compact.Required)
			}
			for key := range full.Properties {
				if compact.Properties[key] == nil {
					t.Errorf("property %q is missing from the compact listing", key)
				}
			}
			fields := full.Properties["fields"]
			if fields == nil || fields.Items == nil || len(fields.Items.AnyOf) == 0 {
				t.Fatal("root field choices are empty")
			}
			args := map[string]any{"entity": name, "accounts": []any{"test"}, "fields": []any{fields.Items.AnyOf[0].Enum[0]}}
			if err := resolved.Validate(args); err != nil {
				t.Fatalf("full schema rejects its own field choice: %v", err)
			}
			if err := compactResolved.Validate(args); err != nil {
				t.Errorf("compact listing rejects arguments from the full schema: %v", err)
			}
		})
	}
	credential.Accounts["test"] = nil
	if reader.DescribeRead(credential, "orders") != nil || reader.DescribeRead(credential, "unknown_entity") != nil {
		t.Error("describe disclosed an unknown or ungranted entity")
	}
}

func decodeReadSchema(t *testing.T, raw map[string]any) *jsonschema.Schema {
	t.Helper()
	if raw == nil {
		t.Fatal("missing schema")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var result jsonschema.Schema
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return &result
}

func TestReadDiscoveryLimitsAndRelations(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	read := policy.ModuleGrant{Level: catalog.Read}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[string]policy.ModuleGrant{
		"test": {"orders": read, "products": read, "service_orders": read},
	}}
	service := reader.DescribeRead(credential, "service_orders")
	fields := service.InputSchema["properties"].(schema)["fields"].(schema)
	choices := fields["items"].(schema)["anyOf"].([]schema)
	if !slices.ContainsFunc(choices, func(choice schema) bool {
		return choice["x-detail-only"] == true && choice["x-type"] != nil && slices.Contains(choice["enum"].([]string), "equipment")
	}) || !strings.Contains(fields["description"].(string), "Omit on a root read with count or sum") {
		t.Fatalf("service order fields = %v", fields)
	}
	full := reader.DescribeRead(credential, "orders")
	limit := full.InputSchema["properties"].(schema)["limit"].(schema)
	if limit["default"] != defaultReadLimit || !strings.Contains(limit["description"].(string), "has_more") {
		t.Fatalf("root limit = %v", limit)
	}
	if got := full.Relations["items"]; got != (ReadRelation{"order_items", "many", 10}) {
		t.Fatalf("items relation = %+v", got)
	}
	items := reader.DescribeRead(credential, "orders", "items")
	child := decodeReadSchema(t, items.InputSchema)
	if !slices.Contains(child.Required, "fields") || slices.Contains(child.Required, "limit") || !strings.Contains(child.Properties["match"].Description, `"match":true`) {
		t.Fatalf("include schema has incorrect limits, fields, or match example: %+v", child)
	}
	product := reader.DescribeRead(credential, "orders", "items", "product")
	limit = product.InputSchema["properties"].(schema)["limit"].(schema)
	if limit["default"] != 1 || limit["maximum"] != 1 {
		t.Fatalf("reference limit = %v", limit)
	}
	if _, present := full.Relations["customer"]; present || reader.DescribeRead(credential, "orders", "customer") != nil {
		t.Fatal("discovery exposed an ungranted relation")
	}
	deepest := []string{"items", "order", "items", "order"}
	last := reader.DescribeRead(credential, "orders", deepest...)
	if last == nil || len(last.Relations) != 0 || last.InputSchema["properties"].(schema)["include"] != nil {
		t.Fatal("discovery exposed relations beyond the depth limit")
	}
	if reader.DescribeRead(credential, "orders", append(deepest, "items")...) != nil {
		t.Fatal("discovery accepted a path beyond the depth limit")
	}

	credential.Accounts["other"] = map[string]policy.ModuleGrant{"products": read}
	delete(credential.Accounts["test"], "products")
	items = reader.DescribeRead(credential, "orders", "items")
	if _, present := items.Relations["product"]; present || reader.DescribeRead(credential, "orders", "items", "product") != nil {
		t.Fatal("discovery combined grants from two accounts")
	}
}

func TestReadDiscoveryDateAndGroupOptions(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[string]policy.ModuleGrant{
		"test": {"orders": {Level: catalog.Read}},
	}}
	compact := reader.ReadSchema(credential)
	include := compact["$defs"].(schema)["include"].(schema)["properties"].(schema)
	if limit := include["limit"].(schema)["maximum"]; limit != runtimeReadLimits.SelectorRows {
		t.Fatalf("compact include maximum = %v", limit)
	}
	discovered := decodeReadSchema(t, reader.DescribeRead(credential, "orders").InputSchema)
	resolved, err := discovered.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args string
		ok   bool
	}{
		{`{"entity":"orders","fields":["id"],"order_by":[{"field":"created_at","direction":"asc"}]}`, true},
		{`{"entity":"orders","fields":["id"],"order_by":[{"field":"order_number","direction":"asc"}]}`, false},
		{`{"entity":"orders","sum":["amount"],"group_by":[{"field":"created_at","period":"month"},"status"],"limit":75,"total":true,"order_by":[{"metric":"sum","field":"amount","direction":"desc"}]}`, true},
		{`{"entity":"orders","count":true,"group_by":[{"field":"created_at","period":"year"}]}`, false},
		{`{"entity":"orders","count":true,"limit":76}`, false},
		{`{"entity":"orders","fields":["id"],"include":[{"relation":"items","fields":["quantity"]}]}`, true},
		{`{"entity":"orders","fields":["id"],"where":[{"field":"status","operator":"eq","values":["open"]}]}`, true},
		{`{"entity":"orders","fields":["id"],"where":[{"field":"status","operator":"gte","values":["open"]}]}`, false},
		{`{"entity":"orders","fields":["id"],"where":[{"field":"id","operator":"eq","values":[0]}]}`, false},
	} {
		var value map[string]any
		if err := json.Unmarshal([]byte(tc.args), &value); err != nil {
			t.Fatal(err)
		}
		if err := resolved.Validate(value); (err == nil) != tc.ok {
			t.Errorf("schema validity for %s = %v", tc.args, err)
		}
	}
}

func TestDiscoveredRelationsCompile(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	scopes := make(map[string]policy.ModuleGrant)
	grant := readGrant{AccountID: accountA, ReadModules: make(map[string]bool)}
	entities := make(map[string]entityDescriptor)
	for _, entity := range model.entities {
		entities[entity.name] = entity
		scopes[entity.module] = policy.ModuleGrant{Level: catalog.Read}
		grant.ReadModules[entity.module] = true
	}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[string]policy.ModuleGrant{"test": scopes}}
	for _, rootName := range reader.ReadEntities(credential) {
		t.Run(rootName, func(t *testing.T) {
			root := entities[rootName]
			type selectorKey struct {
				entity string
				depth  int
			}
			visited := make(map[selectorKey]bool)
			var visit func(string, []string, []readInclude)
			visit = func(entity string, path []string, selectors []readInclude) {
				key := selectorKey{entity, len(path)}
				if visited[key] {
					return
				}
				visited[key] = true
				desc := reader.DescribeRead(credential, rootName, path...)
				if desc == nil || desc.Relations == nil {
					t.Fatalf("missing selector or relation map for %v", path)
				}
				for relation, edge := range desc.Relations {
					child := entities[edge.Target]
					if len(child.fields) == 0 {
						t.Fatalf("invalid relation %q: %+v", relation, edge)
					}
					next := append(slices.Clone(selectors), readInclude{Relation: relation, readSelection: readSelection{Fields: []string{child.fields[0].name}, Limit: 1}})
					var include []readInclude
					for i := len(next) - 1; i >= 0; i-- {
						step := next[i]
						step.Include = include
						include = []readInclude{step}
					}
					request := readRequest{Entity: rootName, readSelection: readSelection{Fields: []string{root.fields[0].name}, Limit: 1, Include: include}}
					if root.listOperation == "" {
						request.ID = 1
					}
					_, _, _, err := model.compileRead(queryTestTable, request, []readGrant{grant}, runtimeReadLimits)
					childPath := append(slices.Clone(path), relation)
					if err != nil {
						t.Fatalf("advertised include path %v did not compile: %v", childPath, err)
					}
					visit(edge.Target, childPath, next)
				}
			}
			visit(rootName, nil, nil)
		})
	}
}

func TestReadDimensionSchemaUsesCommonAccountGrants(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	read := policy.ModuleGrant{Level: catalog.Read}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[string]policy.ModuleGrant{
		"first": {"orders": read}, "second": {"contacts": read},
	}}
	const name = "customer.tax_id"
	if _, found := reader.DescribeRead(credential, "orders").Dimensions[name]; found {
		t.Fatal("dimension used grants from different accounts")
	}
	credential.Accounts["first"]["contacts"] = read
	description := reader.DescribeRead(credential, "orders")
	entry := description.Dimensions["customer.id"]
	if description.Dimensions[name].Type != "string" || entry.BusinessKey != "tax_id" || entry.Label != "name" {
		t.Fatalf("incorrect contact dimension metadata: %v", description.Dimensions)
	}
	where := description.InputSchema["properties"].(schema)["where"].(schema)
	branches := where["items"].(schema)["oneOf"].([]schema)
	if !slices.ContainsFunc(branches, func(branch schema) bool {
		field := branch["properties"].(schema)["field"].(schema)
		return field["x-single-account"] == true && slices.Contains(field["enum"].([]string), "customer.id")
	}) {
		t.Fatal("missing the single-account requirement for customer.id")
	}
	resolved, err := decodeReadSchema(t, description.InputSchema).Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{
		`{"entity":"orders","count":true,"group_by":["customer.tax_id"]}`,
		`{"entity":"orders","fields":["id"],"where":[{"field":"customer.tax_id","operator":"eq","values":["01234567890"]}]}`,
	} {
		var value map[string]any
		if err := json.Unmarshal([]byte(args), &value); err != nil {
			t.Fatal(err)
		}
		if err := resolved.Validate(value); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCompactReadSchemaAcceptsMetricOrderUnderMixedGrants checks both that the
// compact ReadSchema accepts valid metric order_by queries under mixed grants
// and that DescribeRead keeps metric order_by compact (one branch per metric shape).
func TestCompactReadSchemaAcceptsMetricOrderUnderMixedGrants(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	cred := &policy.Credential{ID: "test", Accounts: map[string]map[string]policy.ModuleGrant{
		"first": {
			"orders":   {Level: catalog.Read},
			"contacts": {Level: catalog.Read},
		},
	}}
	compact := decodeReadSchema(t, reader.ReadSchema(cred))
	resolved, err := compact.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(`{"entity":"orders","accounts":["first"],"group_by":["status"],"sum":["amount"],"order_by":[{"metric":"sum","field":"amount","direction":"desc"}]}`), &args); err != nil {
		t.Fatal(err)
	}
	if err := resolved.Validate(args); err != nil {
		t.Fatalf("compact ReadSchema rejected valid metric order_by: %v", err)
	}

	// Ensure sum.items in DescribeRead stays compact rather than duplicating choices.
	desc := reader.DescribeRead(cred, "orders")
	if desc == nil {
		t.Fatal("DescribeRead(orders) returned nil")
	}
	orderBy := desc.InputSchema["properties"].(schema)["order_by"].(schema)
	branches := orderBy["items"].(schema)["oneOf"].([]schema)
	metricBranches := 0
	for _, b := range branches {
		props := b["properties"].(schema)
		if _, hasMetric := props["metric"]; hasMetric {
			metricBranches++
		}
	}
	if metricBranches > 2 {
		t.Errorf("DescribeRead emitted %d metric order_by branches (expected <= 2: count + decimal metric enum)", metricBranches)
	}
}
