package query

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCompileReadSQL(t *testing.T) {
	model, err := buildReadModel()
	if err != nil {
		t.Fatal(err)
	}
	request := readRequest{Entity: "orders", readSelection: readSelection{
		Fields: []string{"id", "status"}, Limit: 2,
		Include: []readInclude{{Relation: "items", Match: true, readSelection: readSelection{
			Fields: []string{"quantity"}, Limit: 3,
			Include: []readInclude{{Relation: "product", readSelection: readSelection{Fields: []string{"id"}}}},
		}}},
	}}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true, "products": true}, Fixed: map[string][]readPredicate{
		"products": {{Field: "description", Operator: "eq", Values: []json.RawMessage{json.RawMessage(`"Fictional product"`)}}},
	}}}
	limits := readLimits{Accounts: 2, Nodes: 17, SelectorRows: 5, SelectedRows: 30, Offset: 2, InValues: 2}
	statement, demand, _, err := model.compileRead(queryTestTable, request, grants, limits)
	if err != nil {
		t.Fatal(err)
	}
	if len(demand) != 3 || !demand[0].Whole || demand[0].Operation != "ListarPedidosAction" ||
		demand[1].Operation != "" || !slices.Equal(demand[2].Relation, []string{"items", "product"}) || demand[2].IDParameter != "idProduto" {
		t.Fatalf("unexpected demand: %+v", demand)
	}
	if statement.ScanRevisions == 0 {
		t.Fatal("list has no generation binding")
	}
	if _, err := statement.bindRevisions([]int64{0}); err == nil {
		t.Fatal("unproved scan revision accepted")
	}
	bound, err := statement.bindRevisions([]int64{7})
	if err != nil || bound.ScanRevisions != 0 || !slices.Equal(bound.Args[statement.ScanRevisions-1].([]int64), []int64{7}) {
		t.Fatalf("generation binding failed: %+v, %v", bound, err)
	}
	sql := statement.SQL
	for _, target := range []string{`"orders" root`, `"order_items" q1`, `"order_items" q2`, `"products" q5`} {
		alias := target[strings.LastIndexByte(target, ' ')+1:]
		if !strings.Contains(sql, target) || !strings.Contains(sql, alias+".account_id=ANY("+accountArray+")") {
			t.Fatalf("missing account predicate for %s in %s", alias, sql)
		}
	}
	for _, target := range []string{`q1."order_id"=root."id"`, `q5."id"=q3."product_id"`, `ORDER BY root.account_id,root.olist_id LIMIT`, `ORDER BY q2."ordinal"`, `q5."name"=$`} {
		if !strings.Contains(sql, target) {
			t.Fatalf("missing %s in %s", target, sql)
		}
	}
	for _, forbidden := range []string{`"contacts"`, `"raw"`, `"list_item"`, "Fictional product"} {
		if strings.Contains(sql, forbidden) {
			t.Fatalf("unexpected SQL fragment %s", forbidden)
		}
	}
	delete(grants[0].ReadModules, "products")
	statement, demand, plan, err := model.compileRead(queryTestTable, request, grants, limits)
	if err != deniedReadModule || statement.SQL != "" || demand != nil || plan.Root != nil {
		t.Fatalf("ungranted relation was compiled: %+v, %+v, %+v, %v", statement, demand, plan, err)
	}
}

func TestCompileReadGroupAndKnownID(t *testing.T) {
	model, err := buildReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	limits := readLimits{Accounts: 2, Nodes: 8, SelectorRows: 5, SelectedRows: 10, Offset: 2, InValues: 2}
	request := readRequest{Entity: "orders", GroupBy: []string{"status"}, Count: true, Sum: []string{"amount"}, readSelection: readSelection{Limit: 3}}
	statement, _, _, err := model.compileRead(queryTestTable, request, grants, limits)
	if err != nil || !strings.Contains(statement.SQL, `GROUP BY root.account_id,root."status"`) || !strings.Contains(statement.SQL, `sum(root."total_value")`) {
		t.Fatalf("wrong grouped statement: %+v, %v", statement, err)
	}
	request.Include = []readInclude{{Relation: "items", readSelection: readSelection{Fields: []string{"quantity"}, Limit: 1}}}
	if statement, _, _, err := model.compileRead(queryTestTable, request, grants, limits); err == nil || statement.SQL != "" {
		t.Fatalf("group with include admitted: %+v, %v", statement, err)
	}
	request = readRequest{Entity: "orders", ID: 42, readSelection: readSelection{Fields: []string{"id"}}}
	statement, demand, _, err := model.compileRead(queryTestTable, request, grants, limits)
	if err != nil || statement.ScanRevisions != 0 || len(demand) != 1 || demand[0].Whole || demand[0].ID != 42 || demand[0].IDParameter != "idPedido" {
		t.Fatalf("wrong known-ID statement: %+v, %+v, %v", statement, demand, err)
	}
}
