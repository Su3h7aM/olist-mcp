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
	scopes := make(map[catalog.Scope]policy.Grant)
	for _, entity := range model.entities {
		scopes[catalog.Scope{Module: entity.module, Capability: catalog.Read}] = nil
		if entity.demand.operation != "" || entity.listOperation != "" {
			roots = append(roots, entity.name)
		}
	}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[catalog.Scope]policy.Grant{"test": scopes}}
	compact := decodeReadSchema(t, reader.ReadSchema(credential))
	if got := compact.Properties["entity"].Enum; !slices.Equal(got, roots) {
		t.Fatalf("compact root entities = %v, want %v", got, roots)
	}
	compactResolved, err := compact.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	aliases := 0
	for _, entity := range compact.Properties["entity"].Enum {
		name := entity.(string)
		t.Run(name, func(t *testing.T) {
			full := decodeReadSchema(t, reader.DescribeRead(credential, name))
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
			for key, def := range full.Defs {
				if !strings.HasSuffix(key, "_fields") || def.Ref == "" {
					continue
				}
				aliases++
				target := full.Defs[strings.TrimPrefix(def.Ref, "#/$defs/")]
				if target == nil || target.Items == nil || len(target.Items.Enum) == 0 {
					t.Errorf("field alias %q does not point to field choices: %q", key, def.Ref)
				}
			}
			fields := full.Defs[name+"_fields"]
			if fields == nil || full.Properties["fields"] == nil || full.Properties["fields"].Ref != "#/$defs/"+name+"_fields" {
				t.Fatal("full schema lacks entity field choices")
			}
			if fields.Ref != "" {
				fields = full.Defs[strings.TrimPrefix(fields.Ref, "#/$defs/")]
			}
			if fields == nil || fields.Items == nil || len(fields.Items.Enum) == 0 {
				t.Fatal("root field choices are empty")
			}
			args := map[string]any{"entity": name, "accounts": []any{"test"}, "fields": []any{fields.Items.Enum[0]}}
			if err := resolved.Validate(args); err != nil {
				t.Fatalf("full schema rejects its own field choice: %v", err)
			}
			if err := compactResolved.Validate(args); err != nil {
				t.Errorf("compact listing rejects arguments from the full schema: %v", err)
			}
		})
	}
	if aliases == 0 {
		t.Error("the fixture did not exercise deduplicated field definitions")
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
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[catalog.Scope]policy.Grant{
		"test": {catalog.ParseScope("orders:read"): nil, catalog.ParseScope("products:read"): nil, catalog.ParseScope("service_orders:read"): nil},
	}}
	service := decodeReadSchema(t, reader.DescribeRead(credential, "service_orders"))
	fields := service.Defs["service_orders_fields"]
	if !strings.Contains(fields.Description, "Detail-only fields are equipment") || !strings.Contains(fields.Description, "Omit on a root read with count or sum") {
		t.Fatalf("service order field description = %q", fields.Description)
	}
	full := reader.DescribeRead(credential, "orders")
	limit := full["properties"].(schema)["limit"].(schema)
	if limit["default"] != defaultReadLimit || !strings.Contains(limit["description"].(string), "has_more") {
		t.Fatalf("root limit = %v", limit)
	}
	relations := full["x-relations"].(schema)
	items := relations["items"].(schema)
	if items["target"] != "order_items" || items["cardinality"] != "many" || items["default_limit"] != nil {
		t.Fatalf("items relation = %v", items)
	}
	child := decodeReadSchema(t, reader.DescribeRead(credential, "orders", "items"))
	if !slices.Contains(child.Required, "fields") || !slices.Contains(child.Required, "limit") || !strings.Contains(child.Properties["match"].Description, `"match":true`) {
		t.Fatalf("include schema misses limits, fields, or match example: %+v", child)
	}
	product := reader.DescribeRead(credential, "orders", "items", "product")
	limit = product["properties"].(schema)["limit"].(schema)
	if limit["default"] != 1 || limit["maximum"] != 1 {
		t.Fatalf("reference limit = %v", limit)
	}
	if _, present := relations["customer"]; present || reader.DescribeRead(credential, "orders", "customer") != nil {
		t.Fatal("discovery exposed an ungranted relation")
	}
}

func TestReadDiscoveryDateAndGroupOptions(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[catalog.Scope]policy.Grant{
		"test": {catalog.ParseScope("orders:read"): nil},
	}}
	compact := reader.ReadSchema(credential)
	include := compact["$defs"].(schema)["include"].(schema)["properties"].(schema)
	if limit := include["limit"].(schema)["maximum"]; limit != runtimeReadLimits.SelectorRows {
		t.Fatalf("compact include maximum = %v", limit)
	}
	discovered := decodeReadSchema(t, reader.DescribeRead(credential, "orders"))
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

func TestReadDimensionSchemaUsesCommonAccountGrants(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	orders, contacts := catalog.ParseScope("orders:read"), catalog.ParseScope("contacts:read")
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[catalog.Scope]policy.Grant{
		"first": {orders: nil}, "second": {contacts: nil},
	}}
	const name = "customer.tax_id"
	if dimensions, _ := reader.DescribeRead(credential, "orders")["x-dimensions"].(schema); dimensions[name] != nil {
		t.Fatalf("dimension used grants from different accounts: %v", dimensions[name])
	}
	credential.Accounts["first"][contacts] = nil
	description := reader.DescribeRead(credential, "orders")
	dimensions := description["x-dimensions"].(schema)
	entry := dimensions["customer.id"].(schema)
	if dimensions[name] == nil || entry["business_key"] != name || entry["single_account"] != true || entry["label"] != "name" {
		t.Fatalf("incorrect contact dimension metadata: %v", dimensions)
	}
	resolved, err := decodeReadSchema(t, description).Resolve(nil)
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
