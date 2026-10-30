package replicasync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEndpointModeClassification(t *testing.T) {
	want := map[string]string{}
	for mode, names := range map[string][]string{
		ModeTimestamp: {"contacts", "products", "orders", "receivables", "stock"},
		ModeWindow:    {"invoices", "payables", "cash", "bank_statements", "quotes", "separations", "shipment_groups", "crm_cases", "service_orders"},
		ModeDimension: {"contact_types", "users", "deposits", "receipt_means", "categories", "brands", "tags", "tag_groups", "sellers", "bank_accounts", "financial_accounts", "services", "crm_stages", "quote_templates"},
		ModeSingle:    {"account_info"},
		ModeChild:     {"crm_action_detail", "invoice_item_detail", "purchase_order_markers", "order_markers", "invoice_markers", "shipment_labels", "shipment_group_labels", "invoice_link", "contact_persons", "product_attachments", "product_tags", "product_kit", "product_production", "stock_detail", "product_costs", "stock_movements", "payable_receipts", "receivable_receipts", "crm_actions", "crm_notes", "product_changes", "payable_markers", "receivable_markers", "quote_markers", "service_order_markers", "crm_markers"},
	} {
		for _, name := range names {
			want[name] = mode
		}
	}
	endpoints := append(append(append(Stage0Endpoints(), Stage1Endpoints()...), Stage2Endpoints()...), ChildrenEndpoints()...)
	for _, ep := range endpoints {
		if want[ep.Name] != ep.Mode {
			t.Errorf("%s mode %q want %q", ep.Name, ep.Mode, want[ep.Name])
		}
		delete(want, ep.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing endpoints: %v", want)
	}
}

func TestWindowPass(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		_, _ = w.Write([]byte(`{"itens":[]}`))
	}))
	defer server.Close()
	db := engineOpenTestDB(t)
	engine := engineTestEngine(t, db, server)
	ep := engineBrandEndpoint("window-test", "100")
	ep.Mode = ModeWindow
	ep.WindowFrom = "from"
	ep.WindowTo = "to"
	for i := 0; i < 2; i++ {
		if err := engine.RunEndpoint(context.Background(), ep); err != nil {
			t.Fatal(err)
		}
	}
	if len(queries) != 2 {
		t.Fatal(queries)
	}
	first, _ := http.NewRequest("GET", "http://example/?"+queries[0], nil)
	if first.URL.Query().Has("from") || first.URL.Query().Has("to") {
		t.Fatal(queries)
	}
	q, err := http.NewRequest("GET", "http://example/?"+queries[1], nil)
	if err != nil {
		t.Fatal(err)
	}
	if q.URL.Query().Get("from") != "2026-10-28" || q.URL.Query().Get("to") != "2026-10-29" {
		t.Fatal(queries)
	}
	var watermark *string
	if err := db.QueryRow(`SELECT watermark FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, ep.Name).Scan(&watermark); err != nil {
		t.Fatal(err)
	}
	if watermark == nil || *watermark == "" {
		t.Fatal("missing watermark")
	}
}

func TestDimensionOnlyNewDetails(t *testing.T) {
	detailCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/depositos" {
			_, _ = w.Write([]byte(`[{"id":1,"descricao":"one"}]`))
			return
		}
		detailCalls++
		_, _ = w.Write([]byte(`{"id":1,"descricao":"one"}`))
	}))
	defer server.Close()
	engine := engineTestEngine(t, engineOpenTestDB(t), server)
	var ep Endpoint
	for _, candidate := range Stage0Endpoints() {
		if candidate.Name == "deposits" {
			ep = candidate
		}
	}
	for i := 0; i < 2; i++ {
		if err := engine.RunDimension(context.Background(), ep); err != nil {
			t.Fatal(err)
		}
	}
	if detailCalls != 1 {
		t.Fatalf("detail calls %d", detailCalls)
	}
}

func TestChildPassEmptyParents(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer server.Close()
	engine := engineTestEngine(t, engineOpenTestDB(t), server)
	ep := ChildrenEndpoints()[0]
	if err := engine.RunChildPass(context.Background(), ep, nil); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("calls %d", calls)
	}
}

func TestWindowReconciliationUnfiltered(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		_, _ = w.Write([]byte(`{"itens":[]}`))
	}))
	defer server.Close()
	engine := engineTestEngine(t, engineOpenTestDB(t), server)
	ep := engineBrandEndpoint("reconcile-test", "100")
	ep.Mode, ep.WindowFrom, ep.WindowTo = ModeWindow, "from", "to"
	if err := engine.RunEndpoint(context.Background(), ep); err != nil {
		t.Fatal(err)
	}
	if err := engine.RunReconciliation(context.Background(), ep); err != nil {
		t.Fatal(err)
	}
	if err := engine.RunEndpoint(context.Background(), ep); err != nil {
		t.Fatal(err)
	}
	for i, raw := range queries {
		req, _ := http.NewRequest("GET", "http://example/?"+raw, nil)
		q := req.URL.Query()
		if i < 2 && (q.Has("from") || q.Has("to")) {
			t.Fatal(queries)
		}
		if i == 2 && (q.Get("from") != "2026-10-28" || q.Get("to") != "2026-10-29") {
			t.Fatal(queries)
		}
	}
}

func TestRunEndpointRejectsChild(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer server.Close()
	engine := engineTestEngine(t, engineOpenTestDB(t), server)
	if err := engine.RunEndpoint(context.Background(), ChildrenEndpoints()[0]); err == nil {
		t.Fatal("expected child endpoint error")
	}
	if calls != 0 {
		t.Fatalf("unexpected calls: %d", calls)
	}
}
