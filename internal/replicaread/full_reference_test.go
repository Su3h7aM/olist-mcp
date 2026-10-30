package replicaread

import (
	"context"
	"reflect"
	"testing"
)

func TestReferenceProjections(t *testing.T) {
	cases := []struct {
		resource     string
		statements   []string
		detail, list map[string]any
	}{
		{"depositos", []string{`INSERT INTO deposits(account_id,id,descricao,tipo,desconsidera_saldo,padrao,possui_reserva) VALUES('acc-a',1,'principal','P',1,0,1),('acc-b',1,'other','E',0,1,0)`}, map[string]any{"id": int64(1), "descricao": "principal", "tipo": "P", "desconsideraSaldo": true, "padrao": false, "possuiReserva": true}, nil},
		{"servicos", []string{`INSERT INTO services(account_id,id,nome,codigo,preco_cents,situacao,descricao_complementar,observacoes,unidade,tipo_item_sped,nbs,codigo_lista_servicos) VALUES('acc-a',1,'service','S',1234,'A','detail','obs','un','09','nbs','code'),('acc-b',1,'other','X',100,'I','x','x','x','x','x','x')`}, map[string]any{"id": int64(1), "nome": "service", "codigo": "S", "preco": 12.34, "situacao": "A", "descricaoComplementar": "detail", "observacoes": "obs", "unidade": "un", "tipoItemSped": "09", "nbs": "nbs", "codigoListaServicos": "code"}, nil},
		{"crm/estagios", []string{`INSERT INTO crm_stages(account_id,id,descricao,ordem) VALUES('acc-a',1,'stage',2),('acc-b',1,'other',3)`}, map[string]any{"id": int64(1), "descricao": "stage", "ordem": int64(2)}, nil},
		{"categorias/todas", []string{`INSERT INTO categories(account_id,id,descricao) VALUES('acc-a',2,'parent'),('acc-b',2,'other parent')`, `INSERT INTO categories(account_id,id,descricao,parent_id) VALUES('acc-a',1,'category',2),('acc-b',1,'other',2)`, `INSERT INTO categories(account_id,id,descricao,parent_id) VALUES('acc-a',3,'child',1),('acc-b',3,'other child',1)`}, map[string]any{"id": int64(1), "descricao": "category", "categoriaPai": map[string]any{"id": int64(2), "descricao": "parent"}, "filhas": []any{map[string]any{"id": int64(3), "descricao": "child"}}}, map[string]any{"id": int64(1), "descricao": "category", "filhas": []any{map[string]any{"id": int64(3), "descricao": "child"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.resource, func(t *testing.T) {
			db := openReaderDB(t)
			for _, stmt := range tc.statements {
				if _, err := db.Exec(stmt); err != nil {
					t.Fatal(err)
				}
			}
			r := New(db, nil)
			ctx := context.Background()
			row, found, err := r.Record(ctx, "acc-a", tc.resource, "1", false)
			if err != nil || !found {
				t.Fatalf("record found=%v err=%v", found, err)
			}
			if !reflect.DeepEqual(row.Fields, tc.detail) {
				t.Errorf("detail got %#v want %#v", row.Fields, tc.detail)
			}
			want := tc.list
			if want == nil {
				want = tc.detail
			}
			page, err := r.Page(ctx, "acc-a", tc.resource, false, 1, 0)
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("page %#v err=%v", page, err)
			}
			if !reflect.DeepEqual(page.Items[0].Fields, want) {
				t.Errorf("list got %#v want %#v", page.Items[0].Fields, want)
			}
			other, found, err := r.Record(ctx, "acc-b", tc.resource, "1", false)
			if err != nil || !found || reflect.DeepEqual(other.Fields, row.Fields) {
				t.Errorf("isolation %#v found=%v err=%v", other.Fields, found, err)
			}
			if tc.resource == "categorias/todas" {
				expanded, found, err := r.Record(ctx, "acc-a", tc.resource, "1", true)
				if err != nil || !found {
					t.Fatalf("expand found=%v err=%v", found, err)
				}
				parent := expanded.Fields["categoriaPai"].(map[string]any)
				if parent["descricao"] != "parent" || parent["filhas"] == nil {
					t.Errorf("expanded parent %#v", parent)
				}
			}
		})
	}
}

func TestReferenceCategoryExpansionIsolation(t *testing.T) {
	db := openReaderDB(t)
	if _, err := db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{`INSERT INTO categories(account_id,id,descricao,parent_id) VALUES('acc-a',1,'child',9)`, `INSERT INTO categories(account_id,id,descricao) VALUES('acc-b',9,'secret')`} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	r := New(db, nil)
	plain, found, err := r.Record(context.Background(), "acc-a", "categorias/todas", "1", false)
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(plain.Fields["categoriaPai"], map[string]any{"id": int64(9)}) {
		t.Fatalf("plain parent %#v", plain.Fields["categoriaPai"])
	}
	row, found, err := r.Record(context.Background(), "acc-a", "categorias/todas", "1", true)
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(row.Fields["categoriaPai"], map[string]any{"id": int64(9), "resolved": false}) {
		t.Fatalf("cross-account parent %#v", row.Fields["categoriaPai"])
	}
}
