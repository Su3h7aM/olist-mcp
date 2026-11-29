package query

import (
	"encoding/json"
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
		Where: []readPredicate{{Field: "id", Operator: "gte", Values: []json.RawMessage{json.RawMessage("9007199254740993")}}},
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
			q.Where = []readPredicate{{"created_at", "eq", []json.RawMessage{json.RawMessage(`"2026-11-29"`)}}}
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
