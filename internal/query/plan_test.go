package query

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	accountA = "aa000000-0000-0000-0000-000000000001"
	accountB = "bb000000-0000-0000-0000-000000000002"
)

func queryTestTable(name string) (string, bool) {
	return name, true
}

func TestPlanRead(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	request := readRequest{Entity: "orders", readSelection: readSelection{
		Fields: []string{"id"}, Limit: 2,
		Where: []readPredicate{{Field: "order_number", Operator: "gte", Values: []json.RawMessage{json.RawMessage("9007199254740993")}}},
		Include: []readInclude{{Relation: "items", Match: true, readSelection: readSelection{
			Fields: []string{"quantity"}, Limit: 3,
			Include: []readInclude{{Relation: "product", readSelection: readSelection{Fields: []string{"id"}}}},
		}}},
	}}
	grants := []readGrant{
		{AccountID: accountB, ReadModules: map[string]bool{"orders": true, "products": true}},
		{AccountID: accountA, ReadModules: map[string]bool{"orders": true, "products": true}, Fixed: map[string][]readPredicate{
			"orders": {{Field: "status", Operator: "eq", Values: []json.RawMessage{json.RawMessage(`"open"`)}}},
		}},
	}
	limits := readLimits{Accounts: 2, Nodes: 17, SelectorRows: 5, SelectedRows: 30, Offset: 2, InValues: 2}
	plan, err := model.planRead(queryTestTable, request, grants, limits)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Root.Table != "orders" || plan.AccountIDs[0] != accountA || plan.EstRows != 27 ||
		plan.Root.Observation != detailObservation || plan.Root.Where[0].Values[0] != int64(9007199254740993) {
		t.Fatalf("wrong bound root: %+v", plan.Root)
	}
	if plan.Root.Fixed[accountA][0].Values[0] != int64(0) || len(plan.Root.Fixed[accountB]) != 0 {
		t.Fatalf("wrong fixed predicates: %+v", plan.Root.Fixed)
	}
	items := plan.Root.Include[0]
	if items.Edge.foreignKey != "order_id" || !items.Match || items.Child.Include[0].Child.Entity.module != "products" {
		t.Fatalf("wrong relation plan: %+v", items)
	}
	grants[1].ReadModules["products"] = false
	if plan, err := model.planRead(queryTestTable, request, grants, limits); err != deniedReadModule || plan.Root != nil {
		t.Fatalf("ungranted relation admitted: %+v, %v", plan, err)
	}
}

func TestPlanPurchaseOrderRead(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	request := readRequest{Entity: "purchase_orders", readSelection: readSelection{
		Fields: []string{"id", "number"}, Limit: 2,
		Include: []readInclude{{Relation: "items", readSelection: readSelection{
			Fields: []string{"quantity", "unit_price"}, Limit: 3,
			Include: []readInclude{{Relation: "product", readSelection: readSelection{Fields: []string{"id"}}}},
		}}},
	}}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"purchase_orders": true, "products": true}}}
	limits := readLimits{Accounts: 1, Nodes: 8, SelectorRows: 5, SelectedRows: 30, Offset: 2, InValues: 2}
	plan, err := model.planRead(queryTestTable, request, grants, limits)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Root.Table != "purchase_orders" || len(plan.Root.Include) != 1 {
		t.Fatalf("unexpected purchase order plan: %+v", plan.Root)
	}
	items := plan.Root.Include[0]
	if items.Edge.foreignKey != "purchase_order_id" || items.Child.Table != "purchase_order_items" || len(items.Child.Include) != 1 || items.Child.Include[0].Child.Table != "products" {
		t.Fatalf("unexpected item plan: %+v", items)
	}
	grants[0].ReadModules["products"] = false
	if plan, err := model.planRead(queryTestTable, request, grants, limits); err != deniedReadModule || plan.Root != nil {
		t.Fatalf("ungranted product relation admitted: %+v, %v", plan, err)
	}
}

func TestPlanReadRefusals(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, code string
		change     func(*readRequest, *readGrant, *readLimits)
	}{
		{"unindexed field", "invalid_arguments", func(q *readRequest, _ *readGrant, _ *readLimits) {
			q.Where = []readPredicate{{"amount", "eq", []json.RawMessage{json.RawMessage(`"12.00"`)}}}
		}},
		{"payload", "invalid_arguments", func(q *readRequest, _ *readGrant, _ *readLimits) { q.Fields[0] = "raw" }},
		{"unknown enum", "invalid_arguments", func(q *readRequest, _ *readGrant, _ *readLimits) {
			q.Where = []readPredicate{{"status", "eq", []json.RawMessage{json.RawMessage(`"foreign_status"`)}}}
		}},
		{"null value", "invalid_arguments", func(q *readRequest, _ *readGrant, _ *readLimits) {
			q.Where = []readPredicate{{"order_number", "eq", []json.RawMessage{json.RawMessage(` null `)}}}
		}},
		{"unmapped fixed filter", "unsupported_fixed_filter", func(_ *readRequest, g *readGrant, _ *readLimits) {
			g.Fixed = map[string][]readPredicate{"orders": {{"missing", "eq", []json.RawMessage{json.RawMessage("1")}}}}
		}},
		{"offset", "query_limit", func(q *readRequest, _ *readGrant, l *readLimits) { q.Offset = l.Offset + 1 }},
		{"lookahead", "query_limit", func(_ *readRequest, _ *readGrant, l *readLimits) { l.SelectedRows = 2 }},
		{"nodes", "query_limit", func(_ *readRequest, _ *readGrant, l *readLimits) { l.Nodes = 1 }},
		{"in values", "query_limit", func(q *readRequest, _ *readGrant, _ *readLimits) {
			q.Where = []readPredicate{{"id", "in", []json.RawMessage{json.RawMessage("1"), json.RawMessage("2"), json.RawMessage("3")}}}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := readRequest{Entity: "orders", readSelection: readSelection{Fields: []string{"id"}, Limit: 2}}
			grant := readGrant{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}
			limits := readLimits{Accounts: 2, Nodes: 8, SelectorRows: 3, SelectedRows: 12, Offset: 2, InValues: 2}
			tc.change(&request, &grant, &limits)
			plan, err := model.planRead(queryTestTable, request, []readGrant{grant}, limits)
			refusal, ok := err.(readRefusal)
			if !ok || refusal.Code != tc.code || plan.Root != nil {
				t.Fatalf("got plan %+v and error %#v, want refusal %q", plan, err, tc.code)
			}
		})
	}
}

func TestReadArgumentDiagnostics(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true, "products": true}}}
	for _, tc := range []struct {
		input, path, hint string
	}{
		{`{"fields":["unknown"]}`, "fields[0]", "Call describe for the allowed values."},
		{`{"fields":["id","id"]}`, "fields[1]", "Select each field once."},
		{`{}`, "fields", "Select at least one field."},
		{`{"fields":["id"],"include":[{"relation":"items","limit":1}]}`, "include[0].fields", "Allowed values are quantity, order_id, product_id."},
		{`{"fields":["id"],"include":[{"relation":"items","fields":["quantity","missing"],"limit":1}]}`, "include[0].fields[1]", "Allowed values are quantity, order_id, product_id."},
		{`{"fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limit":1,"include":[{"relation":"product","fields":["missing"]}]}]}`, "include[0].include[0].fields[0]", "Allowed values are id, description, brand_id, product_category_id."},
		{`{"fields":["id"],"include":[{"relation":"unknown"}]}`, "include[0].relation", "Select an allowed relation."},
		{`{"fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limit":1},{"relation":"items"}]}`, "include[1].relation", "Select each relation once."},
		{`{"fields":["id"],"where":[{"field":"amount","operator":"eq","values":[1]}]}`, "where[0].field", "Call describe for the allowed values."},
		{`{"fields":["id"],"where":[{"field":"status","operator":"gte","values":["open"]}]}`, "where[0].operator", "Allowed values are eq, in."},
		{`{"fields":["id"],"where":[{"field":"id","operator":"other","values":[1]}]}`, "where[0].operator", "Allowed values are eq, in, gte, lte."},
		{`{"fields":["id"],"where":[{"field":"id","operator":"eq","values":[1,2]}]}`, "where[0].values", "Supply one filter value"},
		{`{"fields":["id"],"where":[{"field":"id","operator":"in","values":[]}]}`, "where[0].values", "Supply at least one filter value."},
		{`{"fields":["id"],"where":[{"field":"id","operator":"in","values":[1,0]}]}`, "where[0].values[1]", "Use a positive integer."},
		{`{"fields":["id"],"where":[{"field":"status","operator":"eq","values":["unknown"]}]}`, "where[0].values[0]", "Call describe for the allowed values."},
		{`{"count":true,"group_by":["unknown"]}`, "group_by[0]", "Select an allowed field."},
		{`{"sum":["id"]}`, "sum[0]", "Allowed values are amount."},
		{`{"sum":["amount","amount"]}`, "sum[1]", "Select each field once."},
		{`{"count":true,"fields":["id"]}`, "fields", "Remove this argument when you use count or sum."},
		{`{"count":true,"id":2}`, "id", "Remove this argument when you use count or sum."},
		{`{"count":true,"include":[{"relation":"items"}]}`, "include", "Remove this argument when you use count or sum."},
		{`{"group_by":["status"]}`, "group_by", "Add count or sum"},
		{`{"id":-1,"fields":["id"]}`, "id", "Use a positive integer."},
		{`{"id":1,"fields":["id"],"offset":1}`, "offset", "Remove the offset"},
		{`{"id":1,"fields":["id"],"limit":2}`, "limit", "Use a limit of 1"},
	} {
		t.Run(tc.path+"/"+tc.hint, func(t *testing.T) {
			request := readRequest{Entity: "orders", readSelection: readSelection{Limit: 1}}
			if err := json.Unmarshal([]byte(tc.input), &request); err != nil {
				t.Fatal(err)
			}
			_, err := model.planRead(queryTestTable, request, grants, runtimeReadLimits)
			problem := PublicReadError(err)
			if problem.Code != "invalid_arguments" || !strings.HasPrefix(problem.Message, "Entity orders, "+tc.path+". ") || !strings.Contains(problem.Message, tc.hint) {
				t.Fatalf("got %+v, want orders, %s and %q", problem, tc.path, tc.hint)
			}
		})
	}
}

func TestDefaultCollectionLimitChargesRowBudget(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	request := readRequest{Entity: "orders", readSelection: readSelection{
		Fields: []string{"id"}, Limit: 2,
		Include: []readInclude{{Relation: "items", readSelection: readSelection{Fields: []string{"quantity"}}}},
	}}
	limits := runtimeReadLimits
	limits.SelectedRows = 36 // Three root rows and eleven child rows per root, including lookahead.
	plan, err := model.planRead(queryTestTable, request, grants, limits)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Root.Include[0].Child.Limit; got != 10 || plan.EstRows != 36 {
		t.Fatalf("collection limit = %d, estimated rows = %d", got, plan.EstRows)
	}
	limits.SelectedRows--
	_, err = model.planRead(queryTestTable, request, grants, limits)
	if problem := PublicReadError(err); problem.Code != "query_limit" || !strings.Contains(problem.Message, "include[0].limit to 9 or less") {
		t.Fatalf("row budget error = %+v", problem)
	}
}

// TestPlanReadExactNodeBudgetBoundary verifies both sides of the exact node
// budget (passing at exact N, failing at N-1) so off-by-one regressions fail.
func TestPlanReadExactNodeBudgetBoundary(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	request := readRequest{
		Entity:        "orders",
		GroupBy:       []readGroup{{Field: "status"}},
		Sum:           []string{"amount"},
		OrderBy:       []readOrder{{Metric: "sum", Field: "amount", Direction: "desc"}},
		readSelection: readSelection{Limit: 2},
	}
	limits := readLimits{Accounts: 2, Nodes: 4, SelectorRows: 5, SelectedRows: 20, Offset: 2, InValues: 4}
	if _, err := model.planRead(queryTestTable, request, grants, limits); err != nil {
		t.Fatalf("request at exact node budget (Nodes=4) failed: %v", err)
	}
	limits.Nodes = 3
	if _, err := model.planRead(queryTestTable, request, grants, limits); err == nil {
		t.Fatal("request exceeding node budget (Nodes=3) was accepted")
	}
}

// TestEmptySumArrayBehavior pins the behavior of an empty aggregate array
// ({"sum":[]}) so aggregate detection stays explicit and regression-tested.
func TestEmptySumArrayBehavior(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	var req readRequest
	if err := json.Unmarshal([]byte(`{"entity":"orders","group_by":["status"],"sum":[]}`), &req); err != nil {
		t.Fatal(err)
	}
	if _, err := model.planRead(queryTestTable, req, grants, runtimeReadLimits); err == nil {
		t.Fatal("empty sum array with group_by must be rejected")
	}
}
