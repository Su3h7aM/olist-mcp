//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestPaymentFormsMigration(t *testing.T) {
	pool := replicaDatabaseBefore(t, "076_payment_forms_and_document_freight.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, paymentFormsBefore076); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	relations := replicaRelations(t, pool)
	checkRegistryRelations(t, relations, replicaSchema(t, pool))
	if err := replica.CheckRelations(ctx, pool, relations); err != nil {
		t.Fatal(err)
	}

	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		tx, err := replica.BeginRead(ctx, pool, []string{account})
		if err != nil {
			t.Fatal(err)
		}
		var forms, links, channels []int64
		var freight, codes, urls []string
		var birthplace, formName string
		err = tx.QueryRow(ctx, `SELECT
 (SELECT array_agg(olist_id ORDER BY olist_id) FROM replica.payment_forms),
 ARRAY(SELECT f.olist_id FROM (
  SELECT account_id,payment_form_id FROM replica.orders UNION ALL
  SELECT account_id,payment_form_id FROM replica.order_installments UNION ALL
  SELECT account_id,payment_form_id FROM replica.invoices UNION ALL
  SELECT account_id,payment_form_id FROM replica.invoice_installments UNION ALL
  SELECT account_id,payment_form_id FROM replica.receivables UNION ALL
  SELECT account_id,payment_form_id FROM replica.service_orders
 ) AS d JOIN replica.payment_forms f ON (f.account_id,f.id)=(d.account_id,d.payment_form_id) ORDER BY f.olist_id),
 ARRAY(SELECT c.olist_id FROM (
  SELECT account_id,payment_channel_id FROM replica.orders UNION ALL
  SELECT account_id,payment_channel_id FROM replica.order_installments UNION ALL
  SELECT account_id,payment_channel_id FROM replica.invoices UNION ALL
  SELECT account_id,payment_channel_id FROM replica.invoice_installments
 ) AS d JOIN replica.payment_channels c ON (c.account_id,c.id)=(d.account_id,d.payment_channel_id) ORDER BY c.olist_id),
 (SELECT array_agg(freight_payer ORDER BY olist_id) FROM replica.orders),
 (SELECT array_agg(tracking_code ORDER BY olist_id) FROM replica.orders),
 (SELECT array_agg(tracking_url ORDER BY olist_id) FROM replica.orders),
 (SELECT birthplace FROM replica.contacts WHERE olist_id=1),
 (SELECT name FROM replica.payment_forms WHERE olist_id=5 AND payment_form_code=15)`).
			Scan(&forms, &links, &channels, &freight, &codes, &urls, &birthplace, &formName)
		_ = tx.Rollback(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(forms, []int64{1, 5, 9, 12}) || !slices.Equal(links, []int64{1, 5, 5, 5, 5, 5, 9, 12}) ||
			!slices.Equal(channels, []int64{7, 7, 7, 7, 7}) || formName != "New name" {
			t.Fatalf("account %s: forms %v, form links %v, channel links %v, form name %q", account, forms, links, channels, formName)
		}
		if !slices.Equal(freight, []string{"R", "D"}) || !slices.Equal(codes, []string{"ORDER-1", "ORDER-2"}) ||
			!slices.Equal(urls, []string{"https://example.test/1", "https://example.test/2"}) || birthplace != "Curitiba" {
			t.Fatalf("account %s: freight %v, tracking codes %v, URLs %v, birthplace %q", account, freight, codes, urls, birthplace)
		}
	}

	var keptPayloads, cleanedCarriers, legacyFormIDs, channelJobs int
	var oldState bool
	if err := pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM replica.payment_forms WHERE olist_id=5 AND list_item || detail || reference_item @> '{"forma":15,"paymentField":true,"receivingField":true}'),
 (SELECT count(*) FROM replica.contacts WHERE reference_item = '{"id":3,"nome":"Carrier"}'),
 (SELECT count(*) FROM replica.service_orders WHERE olist_id=2 AND reference_item->>'idForma'='12'),
 (SELECT count(*) FROM jobs WHERE kind='sync-payment_channels' AND idempotency_key=kind AND checkpoint='{"Sweep":8}'),
 EXISTS (SELECT FROM jobs WHERE kind='sync-receiving_methods') OR
 EXISTS (SELECT FROM replica_coverage WHERE resource IN ('payment_types','receiving_methods','payment_methods')) OR
 EXISTS (SELECT FROM replica.change_count WHERE table_name IN ('payment_types','receiving_methods','payment_methods')) OR
 to_regclass('replica.receiving_methods_scan') IS NOT NULL OR to_regclass('replica.payment_types_scan') IS NOT NULL`).
		Scan(&keptPayloads, &cleanedCarriers, &legacyFormIDs, &channelJobs, &oldState); err != nil || keptPayloads != 2 || cleanedCarriers != 2 || legacyFormIDs != 2 || channelJobs != 2 || oldState {
		t.Fatalf("preserved payloads %d, carrier identities %d, legacy form IDs %d, channel jobs %d, old state %t: %v", keptPayloads, cleanedCarriers, legacyFormIDs, channelJobs, oldState, err)
	}

	_, err := pool.Exec(ctx, `UPDATE replica.invoices SET payment_form_id=(SELECT id FROM replica.payment_forms WHERE account_id=$2 AND olist_id=5)
 WHERE account_id=$1`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
}

func TestPaymentFormsMigrationMergeConflicts(t *testing.T) {
	const migration = "076_payment_forms_and_document_freight.sql"
	pool := replicaDatabaseBefore(t, migration)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, paymentFormConflictsBefore076); err != nil {
		t.Fatal(err)
	}
	version := func() (value string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT xmin::text FROM replica.orders WHERE olist_id=1`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := version()
	body, err := os.ReadFile(filepath.Join("..", "..", "internal", "storage", "migrations", migration))
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, string(body))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if after := version(); after != before {
		t.Errorf("the migration rewrote an order with no freight or tracking value: %s to %s", before, after)
	}

	for id, want := range map[int]string{
		// The newer list gives the name and status, and the older detail loads again.
		5: "New|2|alive|pending|waiting|20",
		// A newer delete stays over an older stub, on both sides.
		6: "Gone|1|deleted|current|idle|30",
		7: "Kept|1|alive|current|idle|30",
		8: "Gone|1|deleted|current|idle|30",
		// A detail newer than the list stays current.
		9: "Detailed|1|alive|current|idle|30",
		// An older delete does not remove a newer observation.
		10: "Back|1|alive|current|idle|30",
	} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT concat_ws('|',name,status,
 CASE WHEN deleted_at IS NULL THEN 'alive' ELSE 'deleted' END,
 CASE WHEN detail_pending THEN 'pending' ELSE 'current' END,
 CASE WHEN detail_pending_at IS NULL THEN 'idle' ELSE 'waiting' END,revision)
 FROM replica.payment_forms WHERE olist_id=$1`, id).Scan(&got); err != nil || got != want {
			t.Errorf("form %d = %q, want %q: %v", id, got, want, err)
		}
	}
}

const paymentFormConflictsBefore076 = `
INSERT INTO replica.receiving_methods (account_id,olist_id,name,status,raw,revision,list_item,list_revision,deleted_at)
SELECT a.id,v.id,v.name,v.status,jsonb_build_object('id',v.id),v.revision,
 CASE WHEN v.listed THEN jsonb_build_object('id',v.id,'nome',v.name) END,CASE WHEN v.listed THEN v.revision END,
 CASE WHEN v.deleted THEN statement_timestamp() END
FROM accounts a CROSS JOIN (VALUES (5,'New','2',20,true,false),(6,'Gone','1',30,true,true),(7,'Old','2',5,false,true),
 (8,'Old','2',5,false,false),(9,'Listed','2',20,true,false),(10,'Old','2',5,false,true)) v(id,name,status,revision,listed,deleted);
INSERT INTO replica.payment_types (account_id,olist_id,name,status,raw,revision,detail_loaded,deleted_at)
SELECT a.id,v.id,v.name,v.status,jsonb_build_object('id',v.id,'nome',v.name),v.revision,v.detailed,
 CASE WHEN v.deleted THEN statement_timestamp() END
FROM accounts a CROSS JOIN (VALUES (5,'Old','1',10,true,false),(6,'Old','2',5,false,false),(7,'Kept','1',30,true,false),
 (8,'Gone','1',30,false,true),(9,'Detailed','1',30,true,false),(10,'Back','1',30,false,false)) v(id,name,status,revision,detailed,deleted);
INSERT INTO replica.orders (account_id,olist_id,raw,list_item,revision)
SELECT id,1,'{"id":1,"transportador":{"id":3}}','{"id":1,"transportador":{"id":3}}',5 FROM accounts;`

const paymentFormsBefore076 = `
INSERT INTO replica.receiving_methods (account_id,olist_id,name,raw,revision,list_item,list_revision,payment_form_code)
SELECT id,5,'Old name','{"id":5,"forma":15,"receivingField":true}',3,'{"id":5,"forma":15}',3,15 FROM accounts;
INSERT INTO replica.receiving_methods (account_id,olist_id,name,raw,revision)
SELECT id,1,'Múltiplas','{"id":1}',1 FROM accounts;
INSERT INTO replica.payment_types (id,account_id,olist_id,name,raw,revision,detail_loaded) OVERRIDING SYSTEM VALUE
SELECT 100+row_number() OVER (),a.id,v.olist_id,v.name,v.raw::jsonb,4,true FROM accounts a CROSS JOIN
 (VALUES (5,'New name','{"id":5,"nome":"New name","paymentField":true}'),(9,'Bank slip','{"id":9,"nome":"Bank slip"}')) v(olist_id,name,raw);
INSERT INTO replica.payment_methods (account_id,olist_id,name,raw,revision)
SELECT id,7,'Bank','{"id":7}',3 FROM accounts;
INSERT INTO replica.carriers (account_id,olist_id,name,raw,freight_payer,revision)
SELECT id,3,'Carrier','{"id":3,"nome":"Carrier","fretePorConta":"D","codigoRastreamento":"ORDER-2"}','D',3 FROM accounts;
INSERT INTO replica.contacts (account_id,olist_id,nationality,raw,revision)
SELECT id,1,'Curitiba','{"id":1,"naturalidade":"Curitiba"}',3 FROM accounts;

INSERT INTO replica.orders (account_id,olist_id,carrier_id,receiving_method_id,payment_method_id,detail,raw,revision)
SELECT c.account_id,n,c.id,f.id,ch.id,v.doc,v.doc,5
 FROM replica.carriers c JOIN replica.payment_methods ch USING (account_id)
 CROSS JOIN generate_series(1,2) n
 JOIN replica.receiving_methods f ON f.olist_id=CASE n WHEN 1 THEN 5 ELSE 1 END AND f.account_id=c.account_id
 CROSS JOIN LATERAL (SELECT jsonb_build_object('id',n,'transportador',jsonb_build_object(
  'id',3,'fretePorConta',CASE n WHEN 1 THEN 'R' ELSE 'D' END,'codigoRastreamento','ORDER-'||n,'urlRastreamento','https://example.test/'||n))) v(doc);
INSERT INTO replica.order_installments (account_id,order_id,ordinal,receiving_method_id,payment_method_id,raw,revision)
SELECT account_id,id,0,receiving_method_id,payment_method_id,'{}',5 FROM replica.orders WHERE olist_id=1;
INSERT INTO replica.invoices (account_id,olist_id,payment_type_id,payment_method_id,raw,revision)
SELECT f.account_id,1,f.id,c.id,'{}',5 FROM replica.payment_types f JOIN replica.payment_methods c USING (account_id) WHERE f.olist_id=5;
INSERT INTO replica.invoice_installments (account_id,invoice_id,ordinal,payment_type_id,payment_method_id,raw,revision)
SELECT d.account_id,d.id,0,f.id,d.payment_method_id,'{}',5 FROM replica.invoices d JOIN replica.payment_types f USING (account_id) WHERE f.olist_id=9;
INSERT INTO replica.receivables (account_id,olist_id,receiving_method_id,raw,revision)
SELECT account_id,1,id,'{}',5 FROM replica.receiving_methods WHERE olist_id=5;
INSERT INTO replica.service_orders (account_id,olist_id,receiving_method_id,form_id,detail,raw,revision)
SELECT account_id,1,id,5,'{"idForma":5}'::jsonb,'{"idForma":5}'::jsonb,5 FROM replica.receiving_methods WHERE olist_id=5
UNION ALL SELECT id,2,NULL,12,'{}','{}',5 FROM accounts;

INSERT INTO jobs (kind,account_id,idempotency_key,payload,checkpoint)
SELECT k.kind,a.id,k.kind,'{}','{"Sweep":8}' FROM accounts a CROSS JOIN (VALUES ('sync-payment_methods'),('sync-receiving_methods')) k(kind);
INSERT INTO replica.payment_methods_scan (account_id,revision) SELECT id,8 FROM accounts;
INSERT INTO replica.receiving_methods_scan (account_id,revision) SELECT id,8 FROM accounts;
INSERT INTO replica_coverage (account_id,resource,list_revision,list_observed_at)
SELECT a.id,r.resource,3,statement_timestamp() FROM accounts a CROSS JOIN (VALUES ('payment_methods'),('receiving_methods')) r(resource);`
