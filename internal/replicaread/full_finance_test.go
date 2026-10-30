package replicaread

import (
	"context"
	"reflect"
	"testing"
)

func TestFinanceProjections(t *testing.T) {
	tests := []struct {
		resource, insert, ref string
		list, detail          map[string]any
	}{
		{"contas-pagar", `INSERT INTO payables(account_id,id,data,valor_cents,contato_id) VALUES ('acc-a',7,'2024-01-01',1250,9)`, "cliente", map[string]any{"id": int64(7), "data": "2024-01-01", "valor": 12.5, "cliente": int64(9)}, map[string]any{"id": int64(7), "data": "2024-01-01", "valor": 12.5, "contato": int64(9)}},
		{"contas-receber", `INSERT INTO receivables(account_id,id,data,valor_cents,contato_id) VALUES ('acc-a',7,'2024-01-01',1250,9)`, "cliente", map[string]any{"id": int64(7), "data": "2024-01-01", "valor": 12.5, "cliente": int64(9)}, map[string]any{"id": int64(7), "data": "2024-01-01", "valor": 12.5, "cliente": int64(9)}},
		{"caixa", `INSERT INTO cash_entries(account_id,id,data,valor_cents,contato_id) VALUES ('acc-a',7,'2024-01-01',1250,9)`, "contato", map[string]any{"id": int64(7), "data": "2024-01-01", "valor": 12.5, "contato": int64(9)}, map[string]any{"id": int64(7), "data": "2024-01-01", "valor": 12.5, "contato": int64(9)}},
		{"extratos-bancarios", `INSERT INTO bank_statements(account_id,id,data,arquivo,conta_id) VALUES ('acc-a',7,'2024-01-01','a.ofx',9)`, "conta", map[string]any{"id": int64(7), "data": "2024-01-01", "arquivo": "a.ofx", "conta": int64(9)}, map[string]any{"id": int64(7), "data": "2024-01-01", "arquivo": "a.ofx", "conta": int64(9)}},
	}
	for _, tc := range tests {
		t.Run(tc.resource, func(t *testing.T) {
			db := openReaderDB(t)
			for _, query := range []string{`INSERT INTO contacts(account_id,id,nome) VALUES ('acc-a',9,'Alice')`, `INSERT INTO financial_accounts(account_id,id,descricao) VALUES ('acc-a',9,'Banco')`, tc.insert} {
				if _, err := db.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			reader := New(db, nil)
			ctx := context.Background()
			page, err := reader.Page(ctx, "acc-a", tc.resource, false, 10, 0)
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("page: %#v %v", page, err)
			}
			if !reflect.DeepEqual(page.Items[0].Fields, tc.list) {
				t.Fatalf("list: %#v", page.Items[0].Fields)
			}
			row, found, err := reader.Record(ctx, "acc-a", tc.resource, "7", false)
			if err != nil || !found {
				t.Fatalf("detail: %v %v", found, err)
			}
			if !reflect.DeepEqual(row.Fields, tc.detail) {
				t.Fatalf("detail: %#v", row.Fields)
			}
			expanded, err := reader.Page(ctx, "acc-a", tc.resource, true, 10, 0)
			if err != nil {
				t.Fatal(err)
			}
			name := "nome"
			want := "Alice"
			if tc.resource == "extratos-bancarios" {
				name = "descricao"
				want = "Banco"
			}
			ref, ok := expanded.Items[0].Fields[tc.ref].(map[string]any)
			if !ok || ref[name] != want {
				t.Fatalf("expanded list: %#v", expanded.Items[0].Fields)
			}
			row, found, err = reader.Record(ctx, "acc-a", tc.resource, "7", true)
			if err != nil || !found {
				t.Fatalf("expanded detail: %v %v", found, err)
			}
			detailRef := tc.ref
			if tc.resource == "contas-pagar" {
				detailRef = "contato"
			}
			ref, ok = row.Fields[detailRef].(map[string]any)
			if !ok || ref[name] != want {
				t.Fatalf("expanded detail: %#v", row.Fields)
			}
		})
	}
}

func TestFinanceReferenceIsolation(t *testing.T) {
	db := openReaderDB(t)
	for _, query := range []string{`INSERT INTO contacts(account_id,id,nome) VALUES ('acc-a',9,'Alice')`, `INSERT INTO contacts(account_id,id,nome) VALUES ('acc-b',9,'Bob')`, `INSERT INTO payables(account_id,id,contato_id) VALUES ('acc-a',7,9)`} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	row, found, err := New(db, nil).Record(context.Background(), "acc-a", "contas-pagar", "7", true)
	if err != nil || !found {
		t.Fatalf("%v %v", found, err)
	}
	if ref, ok := row.Fields["contato"].(map[string]any); !ok || ref["nome"] != "Alice" {
		t.Fatalf("cross-account: %#v", row.Fields)
	}
}

func TestFinanceStatementMovement(t *testing.T) {
	db := openReaderDB(t)
	for _, query := range []string{
		`INSERT INTO contacts(account_id,id,nome) VALUES ('acc-a',9,'Alice')`,
		`INSERT INTO bank_statements(account_id,id) VALUES ('acc-a',7)`,
		`INSERT INTO bank_statements(account_id,id) VALUES ('acc-b',7)`,
		`INSERT INTO statement_movements(account_id,statement_id,movement_id,valor_cents,contato_id) VALUES ('acc-a',7,3,1234,9)`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	reader := New(db, nil)
	row, found, err := reader.Record(context.Background(), "acc-a", "extratos-bancarios", "7", false)
	if err != nil || !found || !reflect.DeepEqual(row.Fields["movimentacoes"], []any{map[string]any{"id": int64(3), "valor": 12.34, "contato": int64(9)}}) {
		t.Fatalf("movement: %#v, found=%v, err=%v", row.Fields, found, err)
	}
	row, found, err = reader.Record(context.Background(), "acc-a", "extratos-bancarios", "7", true)
	if err != nil || !found {
		t.Fatalf("expanded: %v %v", found, err)
	}
	movement := row.Fields["movimentacoes"].([]any)[0].(map[string]any)
	if contact, ok := movement["contato"].(map[string]any); !ok || contact["nome"] != "Alice" {
		t.Fatalf("expanded movement: %#v", movement)
	}
	other, found, err := reader.Record(context.Background(), "acc-b", "extratos-bancarios", "7", false)
	if err != nil || !found || other.Fields["movimentacoes"] != nil {
		t.Fatalf("cross-account movements: %#v %v %v", other.Fields, found, err)
	}
}
