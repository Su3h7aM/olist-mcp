package replicaread

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/su3h7am/olist-mcp/internal/replica"
	_ "modernc.org/sqlite"
)

func fixture(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "replica.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := replica.Apply(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO accounts (id) VALUES ('a'), ('b')`, `INSERT INTO deposits (account_id,id,descricao,padrao) VALUES ('a',1,'A',1),('a',2,'B',0),('b',3,'private',1)`, `INSERT INTO services (account_id,id) VALUES ('a',1)`, `INSERT INTO crm_stages (account_id,id) VALUES ('a',1)`, `INSERT INTO categories (account_id,id,parent_id) VALUES ('a',1,NULL),('a',2,1)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestStableResourceShapes(t *testing.T) {
	db := fixture(t)
	r := New(db)
	ctx := context.Background()
	tests := []struct {
		resource string
		keys     []string
	}{
		{"depositos", []string{"id", "descricao", "tipo", "desconsideraSaldo", "padrao", "possuiReserva"}},
		{"servicos", []string{"id", "nome", "codigo", "preco", "situacao", "descricaoComplementar", "observacoes", "unidade", "tipoItemSped", "nbs", "codigoListaServicos"}},
		{"crm/estagios", []string{"id", "descricao", "ordem"}},
		{"categorias/todas", []string{"id", "descricao", "filhas", "categoriaPai"}},
	}
	for _, tt := range tests {
		t.Run(tt.resource, func(t *testing.T) {
			raw, found, err := r.Record(ctx, "a", tt.resource, "1")
			if err != nil || !found {
				t.Fatalf("found=%v err=%v", found, err)
			}
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Fatal(err)
			}
			var keys []string
			for k := range obj {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			sort.Strings(tt.keys)
			if !reflect.DeepEqual(keys, tt.keys) {
				t.Fatalf("keys %v want %v", keys, tt.keys)
			}
			if obj["descricao"] != nil && tt.resource != "depositos" {
				t.Fatalf("descricao = %v", obj["descricao"])
			}
			if tt.resource == "categorias/todas" {
				if obj["categoriaPai"] != nil {
					t.Fatal("expected null parent")
				}
				children := obj["filhas"].([]any)
				if len(children) != 1 {
					t.Fatalf("children %v", children)
				}
				if len(children[0].(map[string]any)["filhas"].([]any)) != 0 {
					t.Fatal("expected empty array")
				}
			}
			page, err := r.Page(ctx, "a", tt.resource, 1, 0)
			if err != nil {
				t.Fatal(err)
			}
			if string(page.Items[0]) != string(raw) {
				t.Fatalf("page and detail differ: %s / %s", page.Items[0], raw)
			}
		})
	}
}

func TestAccountIsolationAndPagination(t *testing.T) {
	r := New(fixture(t))
	ctx := context.Background()
	_, found, err := r.Record(ctx, "a", "depositos", "3")
	if err != nil || found {
		t.Fatalf("cross-account lookup found=%v err=%v", found, err)
	}
	page, err := r.Page(ctx, "a", "depositos", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Offset != 1 || page.Limit != 1 || len(page.Items) != 1 {
		t.Fatalf("page=%+v", page)
	}
	empty, err := r.Page(ctx, "a", "depositos", 1, 5)
	if err != nil || empty.Items == nil || len(empty.Items) != 0 || empty.Total != 2 {
		t.Fatalf("empty=%+v err=%v", empty, err)
	}
}

func TestInvoicePositionAndContactSnapshot(t *testing.T) {
	db := fixture(t)
	for _, q := range []string{
		`INSERT INTO invoices (account_id,id,cliente_nome,cliente_endereco_uf) VALUES ('a',10,'Snapshot','SP'),('b',10,'Other','RJ')`,
		`INSERT INTO invoice_items (account_id,invoice_id,position,item_id,descricao,valor_unitario_cents) VALUES ('a',10,2,4,'second',450),('a',10,1,NULL,'first',125),('b',10,1,7,'private',100)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	r := New(db)
	raw, found, err := r.Record(context.Background(), "a", "notas", "10")
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	contact := obj["cliente"].(map[string]any)
	if contact["nome"] != "Snapshot" || contact["endereco"].(map[string]any)["uf"] != "SP" {
		t.Fatalf("contact=%v", contact)
	}
	items := obj["itens"].([]any)
	if len(items) != 2 {
		t.Fatalf("items=%v", items)
	}
	first := items[0].(map[string]any)
	if first["idItem"] != nil || first["descricao"] != "first" || first["valorUnitario"] != 1.25 {
		t.Fatalf("item=%v", first)
	}
	second := items[1].(map[string]any)
	if second["idItem"] != float64(4) || second["descricao"] != "second" {
		t.Fatalf("item=%v", second)
	}
	if _, ok := obj["parcelas"].([]any); !ok {
		t.Fatalf("parcelas=%v", obj["parcelas"])
	}
}

func TestOrderContactSnapshot(t *testing.T) {
	db := fixture(t)
	if _, err := db.Exec(`INSERT INTO orders (account_id,id,cliente_nome,cliente_endereco_uf) VALUES ('a',20,'Historical','MG')`); err != nil {
		t.Fatal(err)
	}
	raw, found, err := New(db).Record(context.Background(), "a", "pedidos", "20")
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	contact := obj["cliente"].(map[string]any)
	if contact["nome"] != "Historical" || contact["endereco"].(map[string]any)["uf"] != "MG" {
		t.Fatalf("contact=%v", contact)
	}
	if items, ok := obj["itens"].([]any); !ok || len(items) != 0 {
		t.Fatalf("itens=%v", obj["itens"])
	}
}

func TestOrderItemPositionAndAmounts(t *testing.T) {
	db := fixture(t)
	for _, q := range []string{
		`INSERT INTO orders (account_id,id) VALUES ('a',30),('b',30)`,
		`INSERT INTO order_items (account_id,order_id,position,quantidade,valor_unitario_cents,info_adicional) VALUES ('a',30,2,2,500,'second'),('a',30,1,1,125,'first'),('b',30,1,8,900,'private')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	r := New(db)
	raw, found, err := r.Record(context.Background(), "a", "pedidos", "30")
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	items := obj["itens"].([]any)
	if len(items) != 2 {
		t.Fatalf("items=%v", items)
	}
	first := items[0].(map[string]any)
	if first["infoAdicional"] != "first" || first["valorUnitario"] != 1.25 || first["produto"] != nil {
		t.Fatalf("first=%v", first)
	}
	second := items[1].(map[string]any)
	if second["infoAdicional"] != "second" || second["valorUnitario"] != 5.0 {
		t.Fatalf("second=%v", second)
	}
	page, err := r.Page(context.Background(), "a", "pedidos", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || string(page.Items[0]) != string(raw) {
		t.Fatalf("page=%+v raw=%s", page, raw)
	}
}

func TestOrderEmbeddedSnapshots(t *testing.T) {
	db := fixture(t)
	for _, q := range []string{
		`INSERT INTO orders (account_id,id,ecommerce_nome,ecommerce_canal_venda,vendedor_nome,transportador_nome,transportador_forma_envio_nome,transportador_forma_frete_nome,pagamento_forma_recebimento_nome,pagamento_meio_pagamento_nome,pagamento_categoria_descricao) VALUES ('a',40,'Store','Web','Seller','Carrier','Ship','Freight','Receipt','Payment','Category')`,
		`INSERT INTO order_items (account_id,order_id,position,produto_sku,produto_descricao,produto_tipo) VALUES ('a',40,1,'SKU','Original','P')`,
		`INSERT INTO order_installments (account_id,order_id,installment,forma_recebimento_nome,meio_pagamento_nome) VALUES ('a',40,1,'Installment receipt','Installment payment')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	raw, found, err := New(db).Record(context.Background(), "a", "pedidos", "40")
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	var o map[string]any
	if err := json.Unmarshal(raw, &o); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		object map[string]any
		key    string
		want   any
	}{
		{o["ecommerce"].(map[string]any), "nome", "Store"}, {o["ecommerce"].(map[string]any), "canalVenda", "Web"}, {o["vendedor"].(map[string]any), "nome", "Seller"},
		{o["transportador"].(map[string]any), "nome", "Carrier"}, {o["transportador"].(map[string]any)["formaEnvio"].(map[string]any), "nome", "Ship"}, {o["transportador"].(map[string]any)["formaFrete"].(map[string]any), "nome", "Freight"},
		{o["itens"].([]any)[0].(map[string]any)["produto"].(map[string]any), "sku", "SKU"}, {o["itens"].([]any)[0].(map[string]any)["produto"].(map[string]any), "descricao", "Original"}, {o["itens"].([]any)[0].(map[string]any)["produto"].(map[string]any), "tipo", "P"},
	}
	pay := o["pagamento"].(map[string]any)
	checks = append(checks, struct {
		object map[string]any
		key    string
		want   any
	}{pay["formaRecebimento"].(map[string]any), "nome", "Receipt"}, struct {
		object map[string]any
		key    string
		want   any
	}{pay["meioPagamento"].(map[string]any), "nome", "Payment"}, struct {
		object map[string]any
		key    string
		want   any
	}{pay["categoria"].(map[string]any), "descricao", "Category"})
	installment := pay["parcelas"].([]any)[0].(map[string]any)
	checks = append(checks, struct {
		object map[string]any
		key    string
		want   any
	}{installment["formaRecebimento"].(map[string]any), "nome", "Installment receipt"}, struct {
		object map[string]any
		key    string
		want   any
	}{installment["meioPagamento"].(map[string]any), "nome", "Installment payment"})
	for _, check := range checks {
		if check.object[check.key] != check.want {
			t.Errorf("%s=%v want %v", check.key, check.object[check.key], check.want)
		}
	}
}
