//go:build integration

package integration

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestReplicaBatch4UpgradeFrom079(t *testing.T) {
	pool := replicaDatabaseBefore(t, "080")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, batch4Before080); err != nil {
		t.Fatal(err)
	}
	applyReplicaMigration(t, pool, "080_replica_batch4_normalization.sql")

	if err := replica.CheckRelations(ctx, pool, replicaRelations(t, pool)); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(ctx, `UPDATE replica.product_suppliers SET supplier_contact_id=(
 SELECT c.id FROM replica.contacts c JOIN accounts a ON a.id=c.account_id WHERE a.slug='second' AND c.olist_id=10)
 WHERE account_id=$1`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
	_, err = pool.Exec(ctx, `UPDATE replica.product_manufacturing_stages SET product_id=(
 SELECT p.id FROM replica.products p JOIN accounts a ON a.id=p.account_id WHERE a.slug='second' AND p.olist_id=20)
 WHERE account_id=$1 AND ordinal=1`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
	_, err = pool.Exec(ctx, `UPDATE replica.payment_channel_form_codes SET payment_channel_id=(
 SELECT p.id FROM replica.payment_channels p JOIN accounts a ON a.id=p.account_id WHERE a.slug='second' AND p.olist_id=30)
 WHERE account_id=$1`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
	_, err = pool.Exec(ctx, `UPDATE replica.quote_markers SET quote_id=(
 SELECT p.id FROM replica.quotes p JOIN accounts a ON a.id=p.account_id WHERE a.slug='second' AND p.olist_id=40)
 WHERE account_id=$1`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23503")

	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	checks := []struct{ statement, want string }{
		{`SELECT string_agg(concat_ws(':',s.ordinal,COALESCE(c.olist_id,0),s.supplier_product_code),',' ORDER BY s.ordinal)
 FROM replica.product_suppliers s LEFT JOIN replica.contacts c ON (c.account_id,c.id)=(s.account_id,s.supplier_contact_id)`, "0:10:A,1:0:B,2:11:C"},
		{`SELECT string_agg(p.olist_id||':'||s.description,',' ORDER BY p.olist_id,s.ordinal) FROM replica.product_manufacturing_stages s
 JOIN replica.products p ON (p.account_id,p.id)=(s.account_id,s.product_id)`, "20:cut,20:paint,21:legacy"},
		{`SELECT string_agg(s.form_code||':'||c.slug,',' ORDER BY s.ordinal) FROM replica.payment_channel_form_codes s
 JOIN replica.payment_form_codes c ON c.code=s.form_code`, "15:pix,85:unknown_85,0:not_defined"},
		{`SELECT i.customer_name||':'||i.shipping_address_municipality||':'||i.carrier_name||':'||m.color
 FROM replica.invoices i JOIN replica.invoice_markers m ON (m.account_id,m.invoice_id)=(i.account_id,i.id)
 WHERE m.deleted_at IS NULL`, "Fiscal customer:Fiscal city:Fiscal carrier:blue"},
		{`SELECT COUNT(*)::text FROM replica.product_manufacturing`, "0"},
		{`SELECT tg.name FROM replica.product_tags pt JOIN replica.tags t ON (t.account_id,t.id)=(pt.account_id,pt.tag_id)
 JOIN replica.tag_groups tg ON (tg.account_id,tg.id)=(t.account_id,t.tag_group_id)`, "Legacy group"},
		{`SELECT count(*)::text FROM replica.products WHERE detail#>>'{fornecedores,0,codigoProdutoNoFornecedor}'='A'`, "1"},
	}
	for _, table := range []string{"order_markers", "invoice_markers", "quote_markers", "purchase_order_markers", "service_order_markers",
		"receivable_markers", "payable_markers", "crm_subject_markers", "cash_entry_markers"} {
		checks = append(checks, struct{ statement, want string }{`SELECT string_agg(description,',' ORDER BY description) FROM replica.` + table + ` WHERE deleted_at IS NULL`, "first"})
	}
	for _, check := range checks {
		var got string
		if err := tx.QueryRow(ctx, check.statement).Scan(&got); err != nil || got != check.want {
			t.Errorf("%s = %q, want %q: %v", check.statement, got, check.want, err)
		}
	}
	var foreignMarkers []byte
	if err := tx.QueryRow(ctx, `SELECT replica.read_markers('orders',$1,1,2)`, secondReplicaAccount).Scan(&foreignMarkers); err != nil || foreignMarkers != nil {
		t.Fatalf("reader recovered cross-account markers %s: %v", foreignMarkers, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	mirror := query.NewMirror(pool)
	for _, check := range []struct{ operation, want string }{
		{replica.GetOrderMarkers, `[{"descricao": "first", "extra": true}]`},
		{replica.GetPayableMarkers, `[{"descricao": "first", "extra": true}]`},
		{replica.GetReceivableMarkers, `[{"descricao": "first", "extra": true}]`},
	} {
		body, err := mirror.Read(ctx, firstReplicaAccount, check.operation, 40, nil)
		var got, want []map[string]any
		if err != nil || json.Unmarshal(body, &got) != nil || json.Unmarshal([]byte(check.want), &want) != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %s, want %s: %v", check.operation, body, check.want, err)
		}
	}
	for _, check := range []struct {
		id   int64
		want string
	}{{41, "[]"}, {42, ""}} {
		body, err := mirror.Read(ctx, firstReplicaAccount, replica.GetOrderMarkers, check.id, nil)
		if err != nil || string(body) != check.want {
			t.Errorf("order %d markers = %s, want %q: %v", check.id, body, check.want, err)
		}
	}

	for _, update := range []string{"deleted_at=statement_timestamp()", "deleted_at=NULL"} {
		if _, err := pool.Exec(ctx, `UPDATE replica.orders SET `+update+` WHERE account_id=$1 AND olist_id=40`, firstReplicaAccount); err != nil {
			t.Fatal(err)
		}
	}
	body, err := mirror.Read(ctx, firstReplicaAccount, replica.GetOrderMarkers, 40, nil)
	if err != nil || body != nil {
		t.Fatalf("revived order returned retired markers %s: %v", body, err)
	}

	var before, after int64
	readChanges := func(out *int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT change_count FROM replica.change_count
 WHERE account_id=$1 AND table_name='product_suppliers'`, firstReplicaAccount).Scan(out); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE replica.product_suppliers SET supplier_product_code='Updated'
 WHERE account_id=$1 AND ordinal=0`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	readChanges(&before)
	if _, err := pool.Exec(ctx, `UPDATE replica.product_suppliers SET supplier_product_code='Updated again'
 WHERE account_id=$1 AND ordinal=0`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	readChanges(&after)
	if after != before+1 {
		t.Fatalf("supplier changes = %d, want %d", after, before+1)
	}
}

const batch4Before080 = `
INSERT INTO replica.contacts (account_id,olist_id,name,raw,revision)
SELECT id,10,slug,'{}',1 FROM accounts;
INSERT INTO replica.products (account_id,olist_id,detail,raw,revision)
SELECT id,20,'{"fornecedores":[{"id":10,"codigoProdutoNoFornecedor":"A"},{"id":0,"codigoProdutoNoFornecedor":"B"},
 {"id":"11","nome":"Supplier stub","codigoProdutoNoFornecedor":"C"}],"producao":{"etapas":["cut","paint"]}}'::jsonb,'{}'::jsonb,2 FROM accounts
UNION ALL SELECT id,21,'{}','{}',2 FROM accounts;
INSERT INTO replica.product_manufacturing (account_id,parent_product_id,ordinal,stages,raw,revision)
SELECT account_id,id,0,'["legacy"]','{}',1 FROM replica.products WHERE olist_id=21;
INSERT INTO replica.payment_channels (account_id,olist_id,raw,revision)
SELECT id,30,'{"formas":[15,85,0]}',2 FROM accounts;
INSERT INTO replica.tag_groups (account_id,olist_id,raw,revision) SELECT id,31,'{}',1 FROM accounts;
INSERT INTO replica.tags (account_id,olist_id,name,raw,revision) SELECT id,32,'Tag','{}',1 FROM accounts;
INSERT INTO replica.product_tags (account_id,product_id,ordinal,tag_id,tag_group_id,tag_group_name,raw,revision)
SELECT p.account_id,p.id,0,t.id,g.id,'Legacy group','{}',2 FROM replica.products p
 JOIN replica.tags t USING (account_id) JOIN replica.tag_groups g USING (account_id) WHERE p.olist_id=20;
DO $$
DECLARE target text;
BEGIN
 FOREACH target IN ARRAY ARRAY['orders', 'invoices', 'quotes', 'purchase_orders', 'service_orders',
  'receivables', 'payables', 'crm_subjects', 'cash_entries']
 LOOP
  EXECUTE format('INSERT INTO replica.%I (account_id,olist_id,markers,raw,revision)
   SELECT id,40,jsonb_build_array(jsonb_build_object(''descricao'',slug,''extra'',true)),''{}'',2 FROM accounts', target);
 END LOOP;
END $$;
INSERT INTO replica.orders (account_id,olist_id,markers,raw,revision)
SELECT id,41,'[]'::jsonb,'{}'::jsonb,2 FROM accounts UNION ALL SELECT id,42,NULL,'{}',2 FROM accounts;
UPDATE replica.invoices SET customer_name='Fiscal customer',shipping_address_municipality='Fiscal city',carrier_name='Fiscal carrier';
INSERT INTO replica.invoice_markers (account_id,invoice_id,ordinal,description,color,raw,revision)
SELECT i.account_id,i.id,0,a.slug,'blue',jsonb_build_object('descricao',a.slug,'cor','blue'),1
FROM replica.invoices i JOIN accounts a ON a.id=i.account_id;
`

func TestReplicaBatch4CollectionWriters(t *testing.T) {
	pool := newOrderReplicaPool(t)
	w := childWriters{t: t, pool: pool}
	product := `{"id":20,"fornecedores":[{"id":10,"nome":"Supplier","codigoProdutoNoFornecedor":"A"},
 {"id":10,"codigoProdutoNoFornecedor":"B"},{"id":0,"codigoProdutoNoFornecedor":"C"}],"producao":{"etapas":["cut","paint"]}}`
	older := w.revision()
	w.detail(w.revision(), "products", 20, product)
	w.detail(older, "products", 20, `{"id":20,"fornecedores":[],"producao":{"etapas":[]}}`)
	w.detail(w.revision(), "products", 20, `{"id":20,"fornecedores":null,"producao":{"produtos":[]}}`)
	w.page(w.revision(), "payment_channels", `{"id":30,"formas":[15,85,0]}`)
	w.page(w.revision(), "payment_channels", `{"id":30,"formas":null}`)
	for _, check := range []struct{ statement, want string }{
		{`SELECT string_agg(s.supplier_product_code||':'||COALESCE(c.name,'none'),',' ORDER BY s.ordinal)
 FROM replica.product_suppliers s LEFT JOIN replica.contacts c ON (c.account_id,c.id)=(s.account_id,s.supplier_contact_id)
 WHERE s.account_id=$1 AND s.deleted_at IS NULL`, "A:Supplier,B:Supplier,C:none"},
		{`SELECT string_agg(description,',' ORDER BY ordinal) FROM replica.product_manufacturing_stages
 WHERE account_id=$1 AND deleted_at IS NULL`, "cut,paint"},
		{`SELECT string_agg(form_code::text,',' ORDER BY ordinal) FROM replica.payment_channel_form_codes
 WHERE account_id=$1 AND deleted_at IS NULL`, "15,85,0"},
	} {
		var got string
		if err := pool.QueryRow(t.Context(), check.statement, firstReplicaAccount).Scan(&got); err != nil || got != check.want {
			t.Errorf("%s = %q, want %q: %v", check.statement, got, check.want, err)
		}
	}
	w.detail(w.revision(), "products", 20, `{"id":20,"fornecedores":[],"producao":{"etapas":[]}}`)
	w.page(w.revision(), "payment_channels", `{"id":30,"formas":[]}`)
	for _, table := range []string{"product_suppliers", "product_manufacturing_stages", "payment_channel_form_codes"} {
		if live := w.count(`SELECT count(*) FROM replica.` + table + ` WHERE account_id=$1 AND deleted_at IS NULL`); live != 0 {
			t.Errorf("%s has %d live rows after an empty array", table, live)
		}
	}
	w.detail(w.revision(), "products", 20, product)
	w.page(w.revision(), "services", `{"id":20,"nome":"Service"}`)
	for _, table := range []string{"product_suppliers", "product_manufacturing_stages"} {
		if count := w.count(`SELECT count(*) FROM replica.` + table + ` WHERE account_id=$1`); count != 0 {
			t.Errorf("%s has %d rows after the product moved to services", table, count)
		}
	}
}
