package replicasync

import (
	"context"
	"testing"
)

func TestNestedChildrenUseAccountScopedIDs(t *testing.T) {
	ctx := context.Background()
	s := childrenNewTestServer()
	defer s.testServer.Close()
	s.raw = map[string]string{"/expedicao/5/expedicao/7/etiquetas": `{"urls":["https://example.test/label"]}`, "/notas/6/itens/8": `{"id":8,"descricao":"Item"}`}
	db := engineOpenTestDB(t)
	for _, q := range []string{`INSERT INTO accounts(id) VALUES('other')`, `INSERT INTO shipment_groups(account_id,id) VALUES('acc-test',5),('other',5)`, `INSERT INTO shipment_items(account_id,group_id,expedition_id) VALUES('acc-test',5,7),('other',5,99)`, `INSERT INTO invoices(account_id,id) VALUES('acc-test',6)`, `INSERT INTO invoice_items(account_id,invoice_id,position,item_id) VALUES('acc-test',6,1,8)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	engine := engineTestEngine(t, db, s.testServer)
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "shipment_labels"), []int64{5}); err != nil {
		t.Fatal(err)
	}
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "invoice_item_detail"), []int64{6}); err != nil {
		t.Fatal(err)
	}
	if s.childrenCallCount("/expedicao/5/expedicao/7/etiquetas") != 1 || s.childrenCallCount("/notas/6/itens/8") != 1 || s.childrenCallCount("/expedicao/5/expedicao/99/etiquetas") != 0 {
		t.Fatal("nested child calls incorrect")
	}
}
