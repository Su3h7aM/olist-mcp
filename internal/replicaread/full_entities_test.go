package replicaread

import (
	"context"
	"reflect"
	"testing"
)

func TestEntityContactProjection(t *testing.T) {
	db := openReaderDB(t)
	for _, q := range []string{
		`INSERT INTO sellers(account_id,id,situacao,is_stub) VALUES ('acc-a',7,'A',0),('acc-a',8,'A',1),('acc-b',8,'I',0)`,
		`INSERT INTO contacts(account_id,id,nome,codigo,endereco_logradouro,seller_id,limite_credito_cents) VALUES ('acc-a',1,'Ada','X','Rua',7,1234),('acc-a',2,'Isolated','Y','Rua',8,100)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	r := New(db, nil)
	ctx := context.Background()
	p, err := r.Page(ctx, "acc-a", "contatos", false, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"id": true, "nome": true, "codigo": true, "endereco": true, "vendedor": true}
	if got := fieldKeys(p.Items[0].Fields); !reflect.DeepEqual(got, want) {
		t.Fatalf("list keys: %v", got)
	}
	if got := p.Items[0].Fields["vendedor"]; !reflect.DeepEqual(got, map[string]any{"id": int64(7)}) {
		t.Fatalf("list seller: %#v", got)
	}
	d, found, err := r.Record(ctx, "acc-a", "contatos", "1", false)
	if err != nil || !found {
		t.Fatalf("detail: %v %v", found, err)
	}
	want["limiteCredito"] = true
	if got := fieldKeys(d.Fields); !reflect.DeepEqual(got, want) {
		t.Fatalf("detail keys: %v", got)
	}
	if d.Fields["limiteCredito"] != 12.34 {
		t.Fatalf("credit: %v", d.Fields["limiteCredito"])
	}
	for _, detail := range []bool{false, true} {
		var fields map[string]any
		if detail {
			row, _, e := r.Record(ctx, "acc-a", "contatos", "1", true)
			if e != nil {
				t.Fatal(e)
			}
			fields = row.Fields
		} else {
			page, e := r.Page(ctx, "acc-a", "contatos", true, 10, 0)
			if e != nil {
				t.Fatal(e)
			}
			fields = page.Items[0].Fields
		}
		seller := fields["vendedor"].(map[string]any)
		if seller["situacao"] != "A" {
			t.Fatalf("seller not resolved: %#v", seller)
		}
	}
	d, _, err = r.Record(ctx, "acc-a", "contatos", "2", true)
	if err != nil {
		t.Fatal(err)
	}
	seller := d.Fields["vendedor"].(map[string]any)
	if seller["resolved"] != false || seller["situacao"] != nil {
		t.Fatalf("cross-account seller leaked: %#v", seller)
	}
}
