package query

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestReferenceKeyPlans(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	value := []json.RawMessage{json.RawMessage("42")}
	requests := []readRequest{
		{Entity: "orders", readSelection: readSelection{Fields: []string{"customer_id"}}},
		{Entity: "orders", ID: 1, readSelection: readSelection{Fields: []string{"customer_id"}}},
		{Entity: "orders", readSelection: readSelection{Fields: []string{"id"}, Where: []readPredicate{{Field: "customer_id", Operator: "in", Values: value}}}},
		{Entity: "orders", Count: true, GroupBy: []readGroup{{Field: "customer_id"}}},
		{Entity: "orders", readSelection: readSelection{Fields: []string{"id"}, Include: []readInclude{{Relation: "items", readSelection: readSelection{Fields: []string{"product_id"}, Limit: 1}}}}},
	}
	for _, request := range requests {
		statement, _, plan, err := model.compileRead(queryTestTable, request, grants, runtimeReadLimits)
		if err != nil {
			t.Fatalf("%+v: %v", request, err)
		}
		if !strings.Contains(statement.SQL, `LEFT JOIN "replica".`) || !strings.Contains(statement.SQL, ".olist_id") {
			t.Fatalf("unexpected SQL: %s", statement.SQL)
		}
		joinPattern := regexp.MustCompile(`LEFT JOIN "replica"\."(?:contacts|products)" (q[0-9]+)`)
		for _, match := range joinPattern.FindAllStringSubmatch(statement.SQL, -1) {
			columns := regexp.MustCompile(`\b`+match[1]+`\.([a-z_]+)`).FindAllStringSubmatch(statement.SQL, -1)
			for _, name := range []string{"id", "account_id"} {
				if count := len(regexp.MustCompile(`\b`+match[1]+`\.`+name+`\b`).FindAllString(statement.SQL, -1)); count != 1 {
					t.Fatalf("target join key %s.%s appears %d times in %s", match[1], name, count, statement.SQL)
				}
			}
			if !strings.Contains(statement.SQL, match[1]+".olist_id") {
				t.Fatalf("target Olist ID is absent: %s", statement.SQL)
			}
			for _, column := range columns {
				if column[1] != "id" && column[1] != "account_id" && column[1] != "olist_id" {
					t.Fatalf("target payload column %q in %s", column[1], statement.SQL)
				}
			}
		}
		if len(plan.Root.Where) > 0 && len(plan.extentPredicates(accountA)) != 0 {
			t.Fatal("reference predicate narrowed coverage")
		}
	}
	for _, pred := range []string{"customer.tax_id", "customer_id"} {
		request := readRequest{Entity: "orders", readSelection: readSelection{Fields: []string{"id"}, Where: []readPredicate{{Field: pred, Operator: "eq", Values: value}}}}
		if pred == "customer.tax_id" {
			if _, err := model.planRead(queryTestTable, request, grants, runtimeReadLimits); err != deniedReadModule {
				t.Fatalf("target grant: %v", err)
			}
			continue
		}
		two := append(grants, readGrant{AccountID: accountB, ReadModules: map[string]bool{"orders": true}})
		_, err := model.planRead(queryTestTable, request, two, runtimeReadLimits)
		if err == nil || !strings.Contains(err.Error(), "Select one account to use this field.") || strings.Contains(err.Error(), "tax_id") {
			t.Fatalf("multi-account refusal: %v", err)
		}
	}
}

func TestReferenceSQLAndOwnerFilter(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grant := readGrant{AccountID: accountA, ReadModules: map[string]bool{"orders": true}, Fixed: map[string][]readPredicate{
		"orders":   {{Field: "status", Operator: "eq", Values: []json.RawMessage{json.RawMessage(`"open"`)}}},
		"contacts": {{Field: "tax_id", Operator: "eq", Values: []json.RawMessage{json.RawMessage(`"fictional"`)}}},
	}}
	req := readRequest{Entity: "orders", Count: true, GroupBy: []readGroup{{Field: "customer_id"}}, readSelection: readSelection{Where: []readPredicate{{Field: "customer_id", Operator: "eq", Values: []json.RawMessage{json.RawMessage("42")}}}}}
	stmt, demands, _, err := model.compileRead(queryTestTable, req, []readGrant{grant}, runtimeReadLimits)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{`LEFT JOIN "replica"."contacts"`, `.account_id=root.account_id`, `.id=root."customer_id"`, `.olist_id=`, `GROUP BY root.account_id,`, `root."status"=`} {
		if !strings.Contains(stmt.SQL, fragment) {
			t.Fatalf("missing %q in %s", fragment, stmt.SQL)
		}
	}
	if len(demands) != 1 || strings.Contains(stmt.SQL, `"tax_id"`) || strings.Contains(stmt.SQL, `.deleted_at`) && strings.Contains(stmt.SQL, `q1.deleted_at`) {
		t.Fatalf("unexpected target access: %s %+v", stmt.SQL, demands)
	}
	owned := readRequest{Entity: "order_items", readSelection: readSelection{Fields: []string{"quantity"}}}
	stmt, _, plan, err := model.compileRead(queryTestTable, owned, []readGrant{grant}, runtimeReadLimits)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Root.Owner == nil || len(plan.Root.Owner.Fixed[accountA]) != 1 || !strings.Contains(stmt.SQL, `owner."status"=`) {
		t.Fatalf("owner filter missing: %s", stmt.SQL)
	}
}

func TestReferenceDependencies(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grant := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	for _, tc := range []struct {
		name    string
		request readRequest
		target  bool
	}{
		{"projection", readRequest{Entity: "orders", readSelection: readSelection{Fields: []string{"customer_id"}}}, true},
		{"filter", readRequest{Entity: "orders", readSelection: readSelection{Fields: []string{"id"}, Where: []readPredicate{{Field: "customer_id", Operator: "eq", Values: []json.RawMessage{json.RawMessage("1")}}}}}, true},
		{"group", readRequest{Entity: "orders", Count: true, GroupBy: []readGroup{{Field: "customer_id"}}}, true},
		{"unaffected", readRequest{Entity: "orders", readSelection: readSelection{Fields: []string{"id"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := model.planRead(queryTestTable, tc.request, grant, runtimeReadLimits)
			if err != nil {
				t.Fatal(err)
			}
			got := slices.Contains(readDependencyTables(plan.Root), "contacts")
			if got != tc.target {
				t.Fatalf("contacts dependency = %v, want %v", got, tc.target)
			}
		})
	}
}
