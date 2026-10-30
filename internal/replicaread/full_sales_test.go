package replicaread

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

func TestSalesProjectionResources(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		resource, fixture, ref string
		list, detail           []string
	}{
		{"notas", `{"id":42,"numero":"7","valor":12.5,"cliente":{"id":8},"itens":[{"idItem":5,"descricao":"Widget"}]}`, "cliente", []string{"id", "numero", "valor", "cliente"}, []string{"id", "numero", "valor", "cliente", "itens"}},
		{"orcamentos", `{"id":42,"numeroProposta":"7","valorTotal":12.5,"contato":{"id":8},"itens":[{"quantidade":2}]}`, "contato", []string{"id", "numeroProposta", "valorTotal", "contato"}, []string{"id", "numeroProposta", "valorTotal", "contato", "itens"}},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			db := openReaderDB(t)
			write := replicaingest.WriteInvoiceDetail
			if tc.resource == "orcamentos" {
				write = replicaingest.WriteQuoteDetail
			}
			mustWrite(t, mustResult(write(ctx, db, "acc-a", json.RawMessage(tc.fixture), time.Now())))
			mustWrite(t, mustResult(replicaingest.WriteContactList(ctx, db, "acc-a", json.RawMessage(`{"id":8,"nome":"Alice"}`), time.Now())))
			if _, err := db.Exec(`UPDATE contacts SET nome = 'Alice' WHERE account_id = 'acc-a' AND id = 8`); err != nil {
				t.Fatal(err)
			}
			reader := New(db, nil)
			page, err := reader.Page(ctx, "acc-a", tc.resource, false, 10, 0)
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("page: %#v %v", page, err)
			}
			row, ok, err := reader.Record(ctx, "acc-a", tc.resource, "42", false)
			if err != nil || !ok {
				t.Fatalf("record: %v %v", ok, err)
			}
			check := func(fields map[string]any, keys []string) {
				t.Helper()
				if len(fields) != len(keys) {
					t.Fatalf("keys: %#v", fields)
				}
				for _, k := range keys {
					if _, ok := fields[k]; !ok {
						t.Fatalf("missing %s: %#v", k, fields)
					}
				}
				ref, ok := fields[tc.ref].(map[string]any)
				if !ok || ref["id"] != int64(8) || len(ref) != 1 {
					t.Fatalf("reference: %#v", fields[tc.ref])
				}
			}
			check(page.Items[0].Fields, tc.list)
			check(row.Fields, tc.detail)
			for _, detail := range []bool{false, true} {
				var fields map[string]any
				if detail {
					row, _, err = reader.Record(ctx, "acc-a", tc.resource, "42", true)
					fields = row.Fields
				} else {
					page, err = reader.Page(ctx, "acc-a", tc.resource, true, 10, 0)
					fields = page.Items[0].Fields
				}
				if err != nil {
					t.Fatal(err)
				}
				ref := fields[tc.ref].(map[string]any)
				if ref["nome"] != "Alice" {
					t.Fatalf("expanded: %#v", ref)
				}
			}
		})
	}
}

func TestSalesProjectionIsolation(t *testing.T) {
	ctx := context.Background()
	db := openReaderDB(t)
	mustWrite(t, mustResult(replicaingest.WriteInvoiceDetail(ctx, db, "acc-a", json.RawMessage(`{"id":42,"cliente":{"id":8}}`), time.Now())))
	if _, err := db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM contacts WHERE account_id='acc-a' AND id=8`); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, mustResult(replicaingest.WriteContactList(ctx, db, "acc-b", json.RawMessage(`{"id":8,"nome":"Other"}`), time.Now())))
	row, ok, err := New(db, nil).Record(ctx, "acc-a", "notas", "42", true)
	if err != nil || !ok {
		t.Fatalf("record: %v %v", ok, err)
	}
	ref := row.Fields["cliente"].(map[string]any)
	if ref["resolved"] != false || ref["id"] != int64(8) {
		t.Fatalf("isolation: %#v", ref)
	}
}
