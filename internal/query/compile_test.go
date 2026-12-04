package query

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCompileReadSQL(t *testing.T) {
	model, err := testReadModel()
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
	for _, target := range []string{`"orders" root`, `"order_items" q1`, `"order_items" q2`, `"products" q6`} {
		alias := target[strings.LastIndexByte(target, ' ')+1:]
		if !strings.Contains(sql, target) || !strings.Contains(sql, alias+".account_id=ANY("+accountArray+")") {
			t.Fatalf("missing account predicate for %s in %s", alias, sql)
		}
	}
	for _, target := range []string{`q1."order_id"=root."id"`, `q6."id"=q3."product_id"`, `ORDER BY root.account_id,root.olist_id LIMIT`, `ORDER BY q2."ordinal"`, `q6."name"=$`} {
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
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	limits := readLimits{Accounts: 2, Nodes: 8, SelectorRows: 5, SelectedRows: 10, Offset: 2, InValues: 2}
	request := readRequest{Entity: "orders", GroupBy: []readGroup{{Field: "status"}}, Count: true, Sum: []string{"amount"}, readSelection: readSelection{Limit: 3}}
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

// The stock group of the replica is one entity with two child collections. A
// read that asks for a balance and its deposit compiles to one statement.
func TestCompileStockRead(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	request := readRequest{Entity: "stock_items", readSelection: readSelection{
		Fields: []string{"id", "balance", "available"}, Limit: 3,
		Include: []readInclude{
			{Relation: "deposits", readSelection: readSelection{
				Fields: []string{"balance"}, Limit: 3,
				Include: []readInclude{{Relation: "deposit", readSelection: readSelection{Fields: []string{"id"}}}},
			}},
			{Relation: "movements", readSelection: readSelection{Fields: []string{"type", "quantity", "origin_type"}, Limit: 3}},
		},
	}}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"stock": true, "deposits": true}}}
	limits := readLimits{Accounts: 2, Nodes: 30, SelectorRows: 10, SelectedRows: 60, Offset: 2, InValues: 2}
	statement, demand, _, err := model.compileRead(queryTestTable, request, grants, limits)
	if err != nil {
		t.Fatal(err)
	}
	if len(demand) == 0 || !demand[0].Whole || demand[0].Operation != "ListarEstoqueAction" {
		t.Fatalf("unexpected demand: %+v", demand)
	}
	for _, target := range []string{
		`"stock_items" root`, `"stock_item_deposits"`, `"stock_movement_logs"`,
		`"stock_item_id"=root."id"`, `root."balance"`, `root."available"`,
	} {
		if !strings.Contains(statement.SQL, target) {
			t.Fatalf("missing %s in %s", target, statement.SQL)
		}
	}
	for _, forbidden := range []string{`"raw"`, `"detail"`, `"list_item"`} {
		if strings.Contains(statement.SQL, forbidden) {
			t.Fatalf("unexpected SQL fragment %s", forbidden)
		}
	}
	// The deposit reference is a relation of the balance row, not a payload path.
	if !strings.Contains(statement.SQL, `"deposits"`) {
		t.Fatalf("missing the deposit relation in %s", statement.SQL)
	}
	// A stock balance is a quantity in the contract, not money: it keeps the
	// exact decimal form even though its column is called balance.
	if !strings.Contains(statement.SQL, `root."balance"::text`) || strings.Contains(statement.SQL, `'amount',root."balance"`) {
		t.Fatalf("the stock balance is not an exact decimal: %s", statement.SQL)
	}
	// A financial balance stays money, because its registry field carries money.
	grantsMoney := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"receivables": true}}}
	money, _, _, err := model.compileRead(queryTestTable, readRequest{Entity: "receivables", readSelection: readSelection{
		Fields: []string{"id", "balance"}, Limit: 1,
	}}, grantsMoney, limits)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(money.SQL, `'currency'`) || !strings.Contains(money.SQL, `'amount',root."balance"`) {
		t.Fatalf("a financial balance is not money: %s", money.SQL)
	}
	// An owned collection has its own observation (D0079): a read that uses it
	// requires the response that carried its array, and never the parent detail.
	for _, name := range []string{"deposits_checked_at", "movements_checked_at"} {
		if !slices.ContainsFunc(model.relations, func(edge relationDescriptor) bool {
			return edge.collection && edge.checkedAt == name && edge.collectionOperation != ""
		}) {
			t.Fatalf("no collection edge proves itself with %s", name)
		}
	}
	delete(grants[0].ReadModules, "deposits")
	if _, _, _, err := model.compileRead(queryTestTable, request, grants, limits); err != deniedReadModule {
		t.Fatalf("ungranted deposit module was compiled: %v", err)
	}
}

func TestCompileOptionalTotal(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	for _, request := range []readRequest{
		{Entity: "orders", OrderBy: []readOrder{{Field: "created_at", Direction: "desc"}}, readSelection: readSelection{Fields: []string{"id"}, Limit: 3}},
		{Entity: "orders", GroupBy: []readGroup{{Field: "created_at", Period: "month"}}, Sum: []string{"amount"}, readSelection: readSelection{Limit: 70}},
	} {
		statement, _, plan, err := model.compileRead(queryTestTable, request, grants, runtimeReadLimits)
		if err != nil || strings.Contains(statement.SQL, "count(") || strings.Contains(statement.SQL, "total_rows") {
			t.Fatalf("unexpected count work: %s, %v", statement.SQL, err)
		}
		if plan.EstRows != request.Limit+1 {
			t.Fatalf("row budget = %d, want %d with lookahead", plan.EstRows, request.Limit+1)
		}
		if !plan.grouped() && strings.Count(statement.SQL, `ORDER BY root."created_at" DESC NULLS LAST,root.account_id ASC NULLS LAST,root.olist_id ASC NULLS LAST`) != 2 {
			t.Fatalf("row order differs inside and outside the page: %s", statement.SQL)
		}
		request.Total = true
		statement, _, _, err = model.compileRead(queryTestTable, request, grants, runtimeReadLimits)
		if err != nil || strings.Count(statement.SQL, "count(*)") != 1 || !strings.Contains(statement.SQL, "total_rows LEFT JOIN") {
			t.Fatalf("missing optional count: %s, %v", statement.SQL, err)
		}
	}
}

// TestCompileUngroupedMetricOrderSeek verifies ungrouped aggregate ordering
// with a 2-element cursor boundary [metric_value, account_id].
func TestCompileUngroupedMetricOrderSeek(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	grants := []readGrant{{AccountID: accountA, ReadModules: map[string]bool{"orders": true}}}
	req := readRequest{
		Entity:        "orders",
		Sum:           []string{"amount"},
		OrderBy:       []readOrder{{Metric: "sum", Field: "amount", Direction: "desc"}},
		After:         &readBoundary{Group: json.RawMessage(`["100.00","` + accountA + `"]`)},
		readSelection: readSelection{Limit: 2},
	}
	stmt, _, _, err := model.compileRead(queryTestTable, req, grants, runtimeReadLimits)
	if err != nil {
		t.Fatalf("ungrouped metric seek failed: %v", err)
	}
	for _, want := range []string{"LEFT JOIN", `sum(root."total_value")`, "boundary", "DESC"} {
		if !strings.Contains(stmt.SQL, want) {
			t.Errorf("ungrouped metric seek SQL missing %q:\n%s", want, stmt.SQL)
		}
	}
}
