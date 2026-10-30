package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func requestWithAccounts(accounts []string) *mcp.CallToolRequest {
	if accounts == nil {
		return &mcp.CallToolRequest{}
	}
	return &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: &auth.TokenInfo{Extra: map[string]any{"accounts": accounts}}}}
}

func TestAddAccountToolsRegisters(t *testing.T) {
	database := openReplicaDB(t, "a")
	reader := openReplicaReader(t, database)
	if err := addAccountTools(New(), reader); err != nil {
		t.Fatalf("addAccountTools: %v", err)
	}
	if err := addAccountTools(nil, reader); err == nil {
		t.Fatal("expected error for nil server")
	}
	if err := addAccountTools(New(), nil); err == nil {
		t.Fatal("expected error for nil reader")
	}
}

func TestAccountToolsRejectNilTokenInfo(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	if _, _, err := getRecord(reader)(ctx, requestWithAccounts(nil), getRecordInput{Account: "a", Resource: "produtos", ID: "100"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("get_record nil TokenInfo: %v", err)
	}
	if _, _, err := syncStatus(reader)(ctx, requestWithAccounts(nil), syncStatusInput{Account: "a"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("sync_status nil TokenInfo: %v", err)
	}
	if _, _, err := listAccounts()(ctx, requestWithAccounts(nil), listAccountsInput{}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("list_accounts nil TokenInfo: %v", err)
	}
	bare := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{}}
	if _, _, err := getRecord(reader)(ctx, bare, getRecordInput{Account: "a", Resource: "produtos", ID: "100"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("get_record nil TokenInfo struct: %v", err)
	}
	if _, _, err := syncStatus(reader)(ctx, bare, syncStatusInput{Account: "a"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("sync_status nil TokenInfo struct: %v", err)
	}
}

func TestAccountToolsRejectOutsideGrant(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	if _, _, err := getRecord(reader)(ctx, req, getRecordInput{Account: "b", Resource: "produtos", ID: "100"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("get_record outside grant: %v", err)
	}
	if _, _, err := syncStatus(reader)(ctx, req, syncStatusInput{Account: "b"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("sync_status outside grant: %v", err)
	}
	for _, wide := range []string{"all", "*"} {
		if _, _, err := getRecord(reader)(ctx, req, getRecordInput{Account: wide, Resource: "produtos", ID: "100"}); err == nil || err.Error() != "account access denied" {
			t.Fatalf("get_record %q must not widen access: %v", wide, err)
		}
		if _, _, err := syncStatus(reader)(ctx, req, syncStatusInput{Account: wide}); err == nil || err.Error() != "account access denied" {
			t.Fatalf("sync_status %q must not widen access: %v", wide, err)
		}
	}
}

func TestAccountDefaultsToSingleGrant(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a", "b")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	// Omitting account defaults to the single granted account.
	if _, out, err := getRecord(reader)(ctx, req, getRecordInput{Resource: "produtos", ID: "100"}); err != nil || out.Account != "a" {
		t.Fatalf("get_record default account: %+v %v", out, err)
	}
	if _, out, err := syncStatus(reader)(ctx, req, syncStatusInput{}); err != nil || out.Account != "a" {
		t.Fatalf("sync_status default account: %+v %v", out, err)
	}
	// With two grants the account is required.
	two := requestWithAccounts([]string{"a", "b"})
	if _, _, err := getRecord(reader)(ctx, two, getRecordInput{Resource: "produtos", ID: "100"}); err == nil || !strings.Contains(err.Error(), "account is required") {
		t.Fatalf("get_record two grants without account: %v", err)
	}
	if _, _, err := syncStatus(reader)(ctx, two, syncStatusInput{}); err == nil || !strings.Contains(err.Error(), "account is required") {
		t.Fatalf("sync_status two grants without account: %v", err)
	}
	if _, _, err := searchRecords(&fakeGateway{})(ctx, two, searchRecordsInput{Resource: "produtos"}); err == nil || !strings.Contains(err.Error(), "account is required") {
		t.Fatalf("search_records two grants without account: %v", err)
	}
	// An explicit granted account still works with two grants; the other
	// account holds no such record.
	if _, _, err := getRecord(reader)(ctx, two, getRecordInput{Account: "b", Resource: "produtos", ID: "100"}); err == nil || err.Error() != "record not found" {
		t.Fatalf("get_record explicit granted account: %v", err)
	}
}

func TestGetRecordRejectsUngrantedExisting(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a", "b")
	seedReplicaCatalog(t, database, "b")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	if _, _, err := getRecord(reader)(ctx, req, getRecordInput{Account: "b", Resource: "produtos", ID: "100"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("ungranted existing record: %v", err)
	}
}

func TestGetRecordPreservesIntegerIDs(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	_, out, err := getRecord(reader)(ctx, req, getRecordInput{Account: "a", Resource: "pedidos", ID: "12"})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := out.Payload.(map[string]any)
	if !ok {
		t.Fatalf("payload type %T", out.Payload)
	}
	// Replica integer columns arrive as int64, never lossy float64.
	id, ok := m["id"].(int64)
	if !ok || id != 12 {
		t.Fatalf("id = %v (%T), want int64 12", m["id"], m["id"])
	}
	if out.ID != "12" || out.Account != "a" || out.Resource != "pedidos" || out.ObservedAt == "" {
		t.Fatalf("envelope: %+v", out)
	}
	if _, err := time.Parse(time.RFC3339, out.ObservedAt); err != nil {
		t.Fatalf("observed_at %q is not RFC3339: %v", out.ObservedAt, err)
	}
}

func TestGetRecordNotFound(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	if _, _, err := getRecord(reader)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "999"}); err == nil || err.Error() != "record not found" {
		t.Fatalf("expected record not found, got %v", err)
	}
	// A non-integer id cannot match an Olist integer id.
	if _, _, err := getRecord(reader)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "missing"}); err == nil || err.Error() != "record not found" {
		t.Fatalf("expected record not found, got %v", err)
	}
}

func TestGetRecordRejectsBadResourceAndEmptyID(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	for _, tc := range []struct {
		name  string
		input getRecordInput
	}{
		{"unsupported resource", getRecordInput{Account: "a", Resource: "stock", ID: "100"}},
		{"empty resource", getRecordInput{Account: "a", Resource: "", ID: "100"}},
		{"empty id", getRecordInput{Account: "a", Resource: "produtos", ID: ""}},
	} {
		if _, out, err := getRecord(reader)(ctx, req, tc.input); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		} else if out != (RecordOutput{}) {
			t.Fatalf("%s: expected empty output on error, got %+v", tc.name, out)
		}
	}
	if _, _, err := getRecord(reader)(ctx, req, getRecordInput{Account: "a", Resource: "stock", ID: "100"}); err == nil || !strings.Contains(err.Error(), "unsupported resource") {
		t.Fatalf("unsupported resource message: %v", err)
	}
}

func TestGetRecordEmptyIDMessage(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	// An empty id is its own error, not an unsupported resource.
	if _, _, err := getRecord(reader)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: ""}); err == nil || err.Error() != "id is required" {
		t.Fatalf("empty id: %v", err)
	}
}

func TestDetailResourcePathNames(t *testing.T) {
	want := []string{"depositos", "categorias/todas", "servicos", "crm/estagios", "contatos", "produtos", "pedidos", "notas", "contas-pagar", "contas-receber", "caixa", "extratos-bancarios", "orcamentos", "separacao", "expedicao", "crm/assuntos", "ordem-servico"}
	if len(DetailResources) != len(want) {
		t.Fatalf("got %d detail resources, want %d", len(DetailResources), len(want))
	}
	for _, name := range want {
		_, endpoint, ok := DetailResource(name)
		if !ok || strings.TrimPrefix(endpoint.Path, "/") != name {
			t.Errorf("detail resource %q: %+v, %v", name, endpoint, ok)
		}
	}
	for _, old := range []string{"products", "customers", "orders", "contacts", "categories", "crm_cases"} {
		if _, _, ok := DetailResource(old); ok {
			t.Errorf("old resource name %q accepted", old)
		}
	}
}

func TestResourceMapping(t *testing.T) {
	for public, stored := range map[string]string{"produtos": "produtos", "contatos": "contatos", "pedidos": "pedidos"} {
		got, err := parseResource(public)
		if err != nil || got != stored {
			t.Fatalf("%s maps to %q, %v", public, got, err)
		}
	}
	if _, err := parseResource("products"); err == nil {
		t.Fatal("old public name products accepted")
	}
	if _, err := parseResource(""); err == nil {
		t.Fatal("empty resource accepted")
	}
}

func TestSyncStatusPendingAndValues(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	markReplicaDone(t, database, "a", "products")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	_, out, err := syncStatus(reader)(ctx, req, syncStatusInput{Account: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Account != "a" || len(out.Resources) != 3 {
		t.Fatalf("envelope: %+v", out)
	}
	wantOrder := []string{"produtos", "contatos", "pedidos"}
	for i, want := range wantOrder {
		if out.Resources[i].Resource != want {
			t.Fatalf("order: got %+v", out.Resources)
		}
	}
	got := out.Resources[0]
	if got.Status != "done" || got.LastSuccessAt == "" {
		t.Fatalf("products: %+v", got)
	}
	if _, err := time.Parse(time.RFC3339, got.LastSuccessAt); err != nil {
		t.Fatalf("last_success_at %q is not RFC3339: %v", got.LastSuccessAt, err)
	}
	for _, r := range out.Resources[1:] {
		if r.Status != "pending" || r.LastSuccessAt != "" {
			t.Fatalf("missing coverage must be pending and empty: %+v", r)
		}
	}
	// progress and cursor must not be exposed.
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"cursor", "sync_class", "syncClass", "complete"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("sync_status exposes %q: %s", banned, raw)
		}
	}
}

func TestGetRecordSuccess(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	_, out, err := getRecord(reader)(ctx, req, getRecordInput{Account: "a", Resource: "contatos", ID: "800"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Account != "a" || out.Resource != "contatos" || out.ID != "800" {
		t.Fatalf("envelope: %+v", out)
	}
	m, ok := out.Payload.(map[string]any)
	if !ok || m["nome"] != "Ada" {
		t.Fatalf("payload: %v", out.Payload)
	}
	if _, err := time.Parse(time.RFC3339, out.ObservedAt); err != nil {
		t.Fatalf("observed_at: %v", err)
	}
}

func TestListAccounts(t *testing.T) {
	ctx := context.Background()
	// The grant is the whole list; the replica holds no account directory.
	_, out, err := listAccounts()(ctx, requestWithAccounts([]string{"b", "a"}), listAccountsInput{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Accounts) != 2 || out.Accounts[0].ID != "b" || out.Accounts[0].DisplayName != "b" || out.Accounts[1].ID != "a" || out.Accounts[1].DisplayName != "a" {
		t.Fatalf("accounts: %+v", out)
	}
	_, out, err = listAccounts()(ctx, requestWithAccounts([]string{"a"}), listAccountsInput{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Accounts) != 1 || out.Accounts[0].ID != "a" {
		t.Fatalf("grant not intersected: %+v", out)
	}
}

func schemaProp(t *testing.T, schema any, prop string) *jsonschema.Schema {
	t.Helper()
	s, ok := schema.(*jsonschema.Schema)
	if !ok {
		t.Fatalf("schema type %T", schema)
	}
	p, ok := s.Properties[prop]
	if !ok || p == nil {
		t.Fatalf("property %q missing", prop)
	}
	return p
}

func requireStringSet(t *testing.T, schema any, want ...string) {
	t.Helper()
	s, ok := schema.(*jsonschema.Schema)
	if !ok {
		t.Fatalf("schema type %T", schema)
	}
	got := map[string]bool{}
	for _, r := range s.Required {
		got[r] = true
	}
	if len(got) != len(want) {
		t.Fatalf("required = %v, want %v", s.Required, want)
	}
	for _, w := range want {
		if !got[w] {
			t.Fatalf("required = %v, want %v", s.Required, want)
		}
	}
}

func TestInputSchemasCarryEnumsAndBounds(t *testing.T) {
	getSchema, err := getRecordInputSchema()
	if err != nil {
		t.Fatal(err)
	}
	if got := schemaProp(t, getSchema, "resource").Enum; len(got) != len(DetailResourceNames()) {
		t.Fatalf("get_record resource enum: %v", got)
	}
	requireStringSet(t, getSchema, "resource", "id")

	listSchema, err := listRecordsInputSchema()
	if err != nil {
		t.Fatal(err)
	}
	if got := schemaProp(t, listSchema, "resource").Enum; len(got) != 3 {
		t.Fatalf("list_records resource enum: %v", got)
	}
	view := schemaProp(t, listSchema, "view")
	if len(view.Enum) != 2 {
		t.Fatalf("list_records view enum: %v", view.Enum)
	}
	limit := schemaProp(t, listSchema, "limit")
	if limit.Minimum == nil || *limit.Minimum != 1 || limit.Maximum == nil || *limit.Maximum != 100 {
		t.Fatalf("list_records limit bounds: %+v", limit)
	}
	offset := schemaProp(t, listSchema, "offset")
	if offset.Minimum == nil || *offset.Minimum != 0 || offset.Maximum != nil {
		t.Fatalf("list_records offset bounds: %+v", offset)
	}
	requireStringSet(t, listSchema, "resource")

	searchSchema, err := searchRecordsInputSchema()
	if err != nil {
		t.Fatal(err)
	}
	status := schemaProp(t, searchSchema, "status")
	has := map[string]bool{}
	for _, v := range status.Enum {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("status enum value %v (%T) is not a string", v, v)
		}
		has[s] = true
	}
	for _, want := range []string{"A", "I", "E", "B", "L", "P", "C", "0", "10"} {
		if !has[want] {
			t.Fatalf("search status enum %v misses %q", status.Enum, want)
		}
	}
	slimit := schemaProp(t, searchSchema, "limit")
	if slimit.Minimum == nil || *slimit.Minimum != 1 || slimit.Maximum == nil || *slimit.Maximum != MaxSearchLimit {
		t.Fatalf("search_records limit bounds: %+v", slimit)
	}
	requireStringSet(t, searchSchema, "resource")

	if _, err := syncStatusInputSchema(); err != nil {
		t.Fatal(err)
	}
	accountsSchema, err := listAccountsInputSchema()
	if err != nil {
		t.Fatal(err)
	}
	if s := accountsSchema.(*jsonschema.Schema); len(s.Properties) != 0 || len(s.Required) != 0 {
		t.Fatalf("list_accounts takes no inputs: %+v", s)
	}
}

func TestValidateStatusPerResource(t *testing.T) {
	for _, tc := range []struct {
		resource string
		ok       []string
		bad      []string
	}{
		{"produtos", []string{"", "A", "I", "E"}, []string{"B", "L", "0", "1", "10", "a"}},
		{"contatos", []string{"", "A", "B", "I", "E", "L", "P", "C"}, []string{"0", "1", "10", "X"}},
		{"pedidos", []string{"", "0", "1", "5", "10"}, []string{"A", "I", "B", "11", "-1", "1 "}},
	} {
		for _, s := range tc.ok {
			if err := validateStatus(tc.resource, s); err != nil {
				t.Fatalf("%s %q rejected: %v", tc.resource, s, err)
			}
		}
		for _, s := range tc.bad {
			if err := validateStatus(tc.resource, s); err == nil {
				t.Fatalf("%s %q accepted", tc.resource, s)
			}
		}
	}
	// The search handler enforces the resource domain before calling Olist.
	gw := &fakeGateway{searchRes: SearchResult{}}
	h := searchRecords(gw)
	req := requestWithAccounts([]string{"a"})
	if _, _, err := h(ctxForTest(), req, searchRecordsInput{Account: "a", Resource: "produtos", Status: "B"}); err == nil {
		t.Fatal("products status B accepted")
	}
	if gw.searchCalls != 0 {
		t.Fatal("gateway called before status validation")
	}
}

func ctxForTest() context.Context { return context.Background() }

func TestSummarizeView(t *testing.T) {
	product := map[string]any{
		"id": 1, "sku": "S1", "descricao": "Camisa", "gtin": "789", "situacao": "A",
		"unidade": "un", "precos": map[string]any{"preco": 9.5, "precoCusto": 4.0},
		"estoque": map[string]any{"saldo": 3}, "extra": true,
	}
	got, ok := summarizeView("produtos", product).(map[string]any)
	if !ok {
		t.Fatalf("type %T", summarizeView("produtos", product))
	}
	for _, k := range []string{"id", "sku", "descricao", "gtin", "situacao", "unidade"} {
		if _, present := got[k]; !present {
			t.Fatalf("products summary misses %q: %v", k, got)
		}
	}
	for _, k := range []string{"precos", "estoque", "extra", "precoCusto", "price"} {
		if _, present := got[k]; present {
			t.Fatalf("products summary leaks %q: %v", k, got)
		}
	}
	customer := map[string]any{
		"id": 2, "nome": "Ada", "cpfCnpj": "123", "email": "a@b.c",
		"telefone": "999", "situacao": "B", "endereco": map[string]any{"uf": "SP"},
	}
	got = summarizeView("contatos", customer).(map[string]any)
	if len(got) != 6 {
		t.Fatalf("customers summary: %v", got)
	}

	full := map[string]any{"id": 1, "numeroPedido": 7, "data": "2026-01-02", "situacao": 1,
		"cliente": map[string]any{"id": 9, "nome": "Ada", "email": "a@b.c"}, "valorTotalPedido": 12.5}
	got = summarizeView("pedidos", full).(map[string]any)
	cliente, ok := got["cliente"].(map[string]any)
	if !ok || len(cliente) != 2 || cliente["nome"] != "Ada" {
		t.Fatalf("orders cliente: %v", got)
	}
	if got["data"] != "2026-01-02" || got["valorTotalPedido"] != 12.5 || got["numeroPedido"] != 7 {
		t.Fatalf("orders summary: %v", got)
	}
	// Fallbacks: dataCriacao for data, valor for valorTotalPedido.
	legacy := summarizeView("pedidos", map[string]any{"id": 1, "dataCriacao": "2026-03-04", "valor": "30.0"}).(map[string]any)
	if legacy["data"] != "2026-03-04" || legacy["valorTotalPedido"] != "30.0" {
		t.Fatalf("orders fallbacks: %v", legacy)
	}
	// Non-object payloads pass through.
	if summarizeView("produtos", "x") != "x" {
		t.Fatal("non-object changed")
	}
}
