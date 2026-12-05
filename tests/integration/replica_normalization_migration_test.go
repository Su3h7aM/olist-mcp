//go:build integration

package integration

import (
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestReplicaNormalizationMigration(t *testing.T) {
	const migration = "077_normalize_carriers_variants_and_deposits.sql"
	pool := replicaDatabaseBefore(t, migration)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, normalizationBefore077); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct{ account, carrier, company string }{
		{firstReplicaAccount, "Listed carrier", "first"}, {secondReplicaAccount, "Carrier stub", "second"},
	} {
		tx, err := replica.BeginRead(ctx, pool, []string{test.account})
		if err != nil {
			t.Fatal(err)
		}
		var carriers, variants, costs []string
		var company, disregard, listDeposit, contact, fullPath, description string
		err = tx.QueryRow(ctx, `SELECT
 ARRAY(SELECT carrier.name FROM (
  SELECT account_id,carrier_contact_id FROM replica.orders UNION ALL
  SELECT account_id,carrier_contact_id FROM replica.quotes UNION ALL
  SELECT account_id,carrier_contact_id FROM replica.quote_templates UNION ALL
  SELECT account_id,carrier_contact_id FROM replica.shipment_packages
 ) AS d JOIN replica.contacts carrier ON (d.account_id,d.carrier_contact_id)=(carrier.account_id,carrier.id)),
 ARRAY(SELECT concat_ws(':',v.olist_id,v.description,COALESCE(p.olist_id,0),v.variant_grid->>0) FROM replica.products v
  LEFT JOIN replica.products p ON (v.account_id,v.parent_product_id)=(p.account_id,p.id) WHERE v.olist_id>20 ORDER BY v.olist_id),
 ARRAY(SELECT concat_ws(':',c.olist_id,p.olist_id,c.cost_price_amount) FROM replica.product_costs c
  JOIN replica.products p ON (c.account_id,c.product_id)=(p.account_id,p.id) ORDER BY c.olist_id,p.olist_id),
 (SELECT company FROM replica.deposits WHERE olist_id=30), (SELECT disregard::text FROM replica.deposits WHERE olist_id=30),
 (SELECT description||':'||company||':'||disregard FROM replica.deposits WHERE olist_id=31),
 (SELECT c.name FROM replica.cash_entries e JOIN replica.contacts c ON (e.account_id,e.contact_id)=(c.account_id,c.id)),
 (SELECT full_path FROM replica.product_categories WHERE olist_id=50),
 (SELECT description FROM replica.product_categories WHERE olist_id=50)`).
			Scan(&carriers, &variants, &costs, &company, &disregard, &listDeposit, &contact, &fullPath, &description)
		_ = tx.Rollback(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(carriers, []string{test.carrier, test.carrier, test.carrier, test.carrier}) || contact != test.carrier {
			t.Errorf("account %s: carrier links %v, cash contact %q", test.account, carriers, contact)
		}
		if !slices.Equal(variants, []string{"21:Direct description:20:own", "22:Stub description:20:second", "23:Self parent:0:third"}) ||
			!slices.Equal(costs, []string{"40:21:9", "41:20:8", "41:22:5"}) {
			t.Errorf("account %s: variants %v, costs %v", test.account, variants, costs)
		}
		if company != test.company || disregard != "true" || listDeposit != "List-only deposit:List company:false" || fullPath != "Root->Child" || description != "Child" {
			t.Errorf("account %s: deposit %q %q %q, category %q %q", test.account, company, disregard, listDeposit, fullPath, description)
		}
	}

	_, err := pool.Exec(ctx, `UPDATE replica.orders SET carrier_contact_id=(SELECT id FROM replica.contacts WHERE account_id=$2 AND olist_id=10)
 WHERE account_id=$1`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
	if err := replica.CheckRelations(ctx, pool, replicaRelations(t, pool)); err != nil {
		t.Fatal(err)
	}

	var preserved int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.product_costs WHERE (olist_id,raw->>'source') IN ((40,'direct'),(41,'nested'))`).Scan(&preserved); err != nil || preserved != 4 {
		t.Fatalf("preserved cost payloads = %d: %v", preserved, err)
	}
	var obsolete int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.change_count WHERE table_name IN ('carriers','product_variants','product_variant_costs')`).Scan(&obsolete); err != nil || obsolete != 0 {
		t.Fatalf("obsolete change counts = %d: %v", obsolete, err)
	}
	var resumed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind IN ('sync-products','sync-products-details')
 AND checkpoint='{"Stage":"detail","Sweep":11}'`).Scan(&resumed); err != nil || resumed != 4 {
		t.Fatalf("resumable product checkpoints = %d: %v", resumed, err)
	}

	var counts [2]int64
	for i := range counts {
		if i == 1 {
			if _, err := pool.Exec(ctx, `UPDATE replica.products SET variant_grid='["green"]' WHERE account_id=$1 AND olist_id=21`, firstReplicaAccount); err != nil {
				t.Fatal(err)
			}
		}
		if err := pool.QueryRow(ctx, `SELECT change_count FROM replica.change_count WHERE account_id=$1 AND table_name='products'`, firstReplicaAccount).Scan(&counts[i]); err != nil {
			t.Fatal(err)
		}
	}
	if counts[1] != counts[0]+1 {
		t.Errorf("change count after grid update = %d, want %d", counts[1], counts[0]+1)
	}
}

const normalizationBefore077 = `
INSERT INTO jobs (account_id,kind,idempotency_key,payload,checkpoint)
SELECT a.id,k.kind,k.kind,'{}','{"Stage":"detail","Sweep":11,"Related":{"ID":20,"Revision":3,"Reads":[{"Resource":"product_variant_costs"}]}}'
FROM accounts a CROSS JOIN (VALUES ('sync-products'),('sync-products-details')) k(kind);
INSERT INTO replica.carriers (account_id,olist_id,name,raw,revision)
SELECT id,10,'Carrier stub','{"id":10,"nome":"Carrier stub"}',1 FROM accounts;
INSERT INTO replica.contacts (account_id,olist_id,name,raw,revision,detail_loaded)
SELECT id,10,'Listed carrier','{"id":10,"nome":"Listed carrier"}',2,true FROM accounts WHERE slug='first';
INSERT INTO replica.orders (account_id,olist_id,carrier_id,raw,revision,tracking_code)
SELECT account_id,1,id,'{"id":1,"transportador":{"id":10,"codigoRastreamento":"ABC"}}',2,'ABC' FROM replica.carriers;
INSERT INTO replica.quotes (account_id,olist_id,carrier_id,raw,revision)
SELECT account_id,1,id,'{}',2 FROM replica.carriers;
INSERT INTO replica.quote_templates (account_id,olist_id,carrier_id,raw,revision)
SELECT account_id,1,id,'{}',2 FROM replica.carriers;
INSERT INTO replica.shipments (account_id,olist_id,raw,revision) SELECT id,1,'{}',2 FROM accounts;
INSERT INTO replica.shipment_packages (account_id,olist_id,shipment_id,carrier_id,raw,revision)
SELECT c.account_id,1,s.id,c.id,'{}',2 FROM replica.carriers c JOIN replica.shipments s USING (account_id);
INSERT INTO replica.cash_entries (account_id,olist_id,contact_id,name,raw,revision)
SELECT a.id,1,c.id,'Legacy contact','{"contato":{"id":10,"nome":"Legacy contact"}}',2 FROM accounts a
LEFT JOIN replica.contacts c ON c.account_id=a.id;
INSERT INTO replica.contacts (account_id,olist_id,raw,revision)
SELECT id,10,'{"id":10}',1 FROM accounts WHERE slug='second';
UPDATE replica.cash_entries e SET contact_id=c.id FROM replica.contacts c WHERE e.account_id=c.account_id AND e.contact_id IS NULL;

INSERT INTO replica.products (account_id,olist_id,name,raw,detail,revision,detail_loaded)
SELECT a.id,v.olist_id,v.name,v.body::jsonb,v.body::jsonb,2,true FROM accounts a CROSS JOIN (VALUES
 (20,'Parent','{"id":20}'), (21,'Direct description','{"id":21,"grade":["own"]}'),
 (23,'Self parent','{"id":23,"produtoPai":{"id":23}}')) v(olist_id,name,body);
INSERT INTO replica.product_variants (account_id,olist_id,product_id,name,raw,grid,revision)
SELECT p.account_id,v.olist_id,p.id,v.name,v.body::jsonb,v.body::jsonb->'grade',3 FROM replica.products p
 CROSS JOIN (VALUES (21,'Embedded description','{"id":21,"grade":["first"]}'),
 (22,'Stub description','{"id":22,"grade":["second"]}'), (23,'Self parent','{"id":23,"grade":["third"]}')) v(olist_id,name,body)
WHERE p.olist_id=20;
INSERT INTO replica.product_costs (account_id,olist_id,product_id,cost_price,raw,revision)
SELECT account_id,40,id,9,'{"id":40,"source":"direct"}'::jsonb,2 FROM replica.products WHERE olist_id=21
UNION ALL SELECT account_id,41,id,8,'{"id":41}',2 FROM replica.products WHERE olist_id=20;
INSERT INTO replica.product_variant_costs (account_id,olist_id,product_variant_id,cost_price,raw,revision)
SELECT account_id,olist_id+19,id,5,'{"source":"nested"}',3 FROM replica.product_variants WHERE olist_id IN (21,22);

INSERT INTO replica.deposits (account_id,olist_id,name,raw,revision)
SELECT id,30,'Deposit','{"id":30,"descricao":"Deposit"}',2 FROM accounts;
INSERT INTO replica.stock_items (account_id,olist_id,product_id,raw,revision)
SELECT account_id,olist_id,id,'{}',2 FROM replica.products WHERE olist_id IN (20,21);
UPDATE replica.stock_items SET list_revision=3,list_item='{"idProduto":21,"depositos":[{"id":31,"nome":"List-only deposit","empresa":"List company","desconsiderar":false}]}' WHERE olist_id=21;
INSERT INTO replica.stock_item_deposits (account_id,olist_id,stock_item_id,deposit_id,company,disregard,raw,revision)
SELECT a.id,30,s.id,d.id,CASE WHEN s.olist_id=21 THEN a.slug ELSE 'Older company' END,s.olist_id=21,'{}',s.olist_id
FROM accounts a JOIN replica.stock_items s ON s.account_id=a.id JOIN replica.deposits d ON d.account_id=a.id;
INSERT INTO replica.product_categories (account_id,olist_id,name,category_path,raw,revision)
SELECT id,50,'Child','Root / Child','{"id":50,"descricao":"Child"}',2 FROM accounts;`
