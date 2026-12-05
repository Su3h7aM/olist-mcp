//go:build integration

package integration

import (
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const rawJSONMigration = "081_drop_duplicate_raw_json.sql"

func TestDropDuplicateRawJSONUpgradeFrom080(t *testing.T) {
	pool := replicaDatabaseBefore(t, "081")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`,
		firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, rawJSONBefore081); err != nil {
		t.Fatal(err)
	}
	applyReplicaMigration(t, pool, rawJSONMigration)

	var duplicated []string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(array_agg(DISTINCT table_name::text ORDER BY table_name::text), '{}')
 FROM information_schema.columns c WHERE table_schema='replica' AND column_name='raw'
  AND EXISTS (SELECT FROM information_schema.columns j WHERE j.table_schema='replica' AND j.table_name=c.table_name
   AND j.column_name IN ('list_item','detail','reference_item'))`).Scan(&duplicated); err != nil || len(duplicated) != 0 {
		t.Fatalf("tables that keep raw beside another JSON copy = %v: %v", duplicated, err)
	}
	var generated []string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(array_agg(table_name||'.'||column_name), '{}') FROM information_schema.columns
 WHERE table_schema='replica' AND is_generated='ALWAYS' AND generation_expression ~ '\mraw\M'`).Scan(&generated); err != nil || len(generated) != 0 {
		t.Fatalf("generated columns that read raw = %v: %v", generated, err)
	}

	// Each record keeps its JSON once: a stub its embedded object, a listed or a
	// detailed row its observations, and reference_item only what raw held beyond them.
	for _, check := range []struct{ statement, want string }{
		{`SELECT string_agg(olist_id||':'||COALESCE(reference_item::text,'-')||':'||COALESCE(list_item->>'nome','-')||':'||COALESCE(detail->>'nome','-'),',' ORDER BY olist_id)
 FROM replica.contacts WHERE account_id=$1`, `10:{"id": 10, "nome": "Stub"}:-:-,11:-:Listed:-,12:-:Listed:Detailed`},
		{`SELECT string_agg(olist_id||':'||COALESCE(reference_item::text,'-'),',' ORDER BY olist_id) FROM replica.orders WHERE account_id=$1`,
			`40:-,41:{"id": 41, "numeroPedido": 7}`},
		{`SELECT string_agg(olist_id||':'||COALESCE(detail->>'descricao','-')||':'||COALESCE(list_item->>'descricao','-')||':'||COALESCE(reference_item->>'descricao','-'),',' ORDER BY olist_id)
 FROM replica.deposits WHERE account_id=$1`, `20:Detail:List:-,21:-:List:-,22:-:-:Stub`},
		// A record from before list_item existed keeps its JSON.
		{`SELECT string_agg(olist_id||':'||COALESCE(reference_item::text,'-'),',' ORDER BY olist_id) FROM replica.receivables WHERE account_id=$1`,
			`1:-,2:{"id": 2, "situacao": "pago"}`},
		// A value that only raw held stays.
		{`SELECT string_agg(olist_id||':'||COALESCE(reference_item::text,'-'),',' ORDER BY olist_id) FROM replica.service_orders WHERE account_id=$1`,
			`1:-,2:{"idForma": 12}`},
		{`SELECT string_agg(olist_id||':'||COALESCE(reference_item::text,'-'),',' ORDER BY olist_id) FROM replica.payment_forms WHERE account_id=$1`,
			`5:{"receivingField": true}`},
	} {
		var got string
		if err := pool.QueryRow(ctx, check.statement, firstReplicaAccount).Scan(&got); err != nil || got != check.want {
			t.Errorf("%s = %q, want %q: %v", check.statement, got, check.want, err)
		}
	}

	// The reader role reads the generated columns of its own account: the
	// detail, else the list item, else the embedded reference.
	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, check := range []struct{ statement, want string }{
		{`SELECT string_agg(olist_id||':'||code,',' ORDER BY olist_id) FROM replica.services`, "30:detail,31:list,32:stub"},
		{`SELECT string_agg(olist_id||':'||bank_code,',' ORDER BY olist_id) FROM replica.bank_accounts`, "50:001,51:237"},
		{`SELECT string_agg(olist_id||':'||email,',' ORDER BY olist_id) FROM replica.users`, "60:list@example.test,61:stub@example.test"},
		{`SELECT string_agg(olist_id||':'||"order",',' ORDER BY olist_id) FROM replica.crm_stages`, "70:3"},
		{`SELECT trade_name||':'||address_municipality FROM replica.company_details`, "Trade:City"},
	} {
		var got string
		if err := tx.QueryRow(ctx, check.statement).Scan(&got); err != nil || got != check.want {
			t.Errorf("%s = %q, want %q: %v", check.statement, got, check.want, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// reference_item stays internal like raw, and the reader sees no row of
	// another account.
	for _, statement := range []string{`SELECT reference_item FROM replica.contacts LIMIT 1`, `SELECT detail FROM replica.deposits LIMIT 1`} {
		tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
		if err != nil {
			t.Fatal(err)
		}
		var body []byte
		requireReplicaSQLState(t, tx.QueryRow(ctx, statement).Scan(&body), "42501")
		_ = tx.Rollback(ctx)
	}
	tx, err = replica.BeginRead(ctx, pool, []string{secondReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var visible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM replica.services WHERE account_id=$1`, firstReplicaAccount).Scan(&visible); err != nil || visible != 0 {
		t.Fatalf("rows of another account = %d: %v", visible, err)
	}
}

// The migrated schema follows the registry: a listed resource keeps its record
// in list_item, detail and reference_item, and no raw copy. Some unlisted
// children have no JSON column at all.
func TestReplicaJSONColumnsFollowRegistry(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	for _, spec := range replica.Registry() {
		var raw, referenceItem, detail bool
		if err := pool.QueryRow(ctx, `SELECT
 EXISTS (SELECT FROM information_schema.columns WHERE table_schema='replica' AND table_name=$1 AND column_name='raw'),
 EXISTS (SELECT FROM information_schema.columns WHERE table_schema='replica' AND table_name=$1 AND column_name='reference_item'),
 EXISTS (SELECT FROM information_schema.columns WHERE table_schema='replica' AND table_name=$1 AND column_name='detail')`,
			spec.Name).Scan(&raw, &referenceItem, &detail); err != nil {
			t.Fatal(err)
		}
		if raw && !spec.StoresRaw() || referenceItem == spec.StoresRaw() {
			t.Errorf("%s: raw=%t reference_item=%t, registry wants raw=%t", spec.Name, raw, referenceItem, spec.StoresRaw())
		}
		if !spec.StoresRaw() && spec.Detail.Operation != "" && spec.Parent.Name == "" && !detail {
			t.Errorf("%s has a detail route but no detail column", spec.Name)
		}
	}
}

const rawJSONBefore081 = `
INSERT INTO replica.contacts (account_id,olist_id,raw,list_item,detail,detail_loaded,revision)
SELECT id,10,'{"id":10,"nome":"Stub"}'::jsonb,NULL::jsonb,NULL,false,1 FROM accounts
UNION ALL SELECT id,11,'{"id":11,"nome":"Listed"}'::jsonb,'{"id":11,"nome":"Listed"}'::jsonb,NULL::jsonb,false,1 FROM accounts
UNION ALL SELECT id,12,'{"id":12,"nome":"Detailed"}'::jsonb,'{"id":12,"nome":"Listed"}'::jsonb,'{"id":12,"nome":"Detailed"}'::jsonb,true,2 FROM accounts;
INSERT INTO replica.orders (account_id,olist_id,raw,revision)
SELECT id,40,'{}'::jsonb,1 FROM accounts UNION ALL SELECT id,41,'{"id":41,"numeroPedido":7}'::jsonb,1 FROM accounts;
INSERT INTO replica.deposits (account_id,olist_id,raw,list_item,detail_loaded,revision)
SELECT id,20,'{"id":20,"descricao":"Detail"}'::jsonb,'{"id":20,"descricao":"List"}'::jsonb,true,2 FROM accounts
UNION ALL SELECT id,21,'{"id":21,"descricao":"List"}'::jsonb,'{"id":21,"descricao":"List"}'::jsonb,false,1 FROM accounts
UNION ALL SELECT id,22,'{"id":22,"descricao":"Stub"}'::jsonb,NULL::jsonb,false,1 FROM accounts;
INSERT INTO replica.services (account_id,olist_id,raw,list_item,detail,detail_loaded,revision)
SELECT id,30,'{"id":30,"codigo":"detail"}'::jsonb,'{"id":30,"codigo":"list"}'::jsonb,'{"id":30,"codigo":"detail"}'::jsonb,true,2 FROM accounts
UNION ALL SELECT id,31,'{"id":31,"codigo":"list"}'::jsonb,'{"id":31,"codigo":"list"}'::jsonb,NULL::jsonb,false,1 FROM accounts
UNION ALL SELECT id,32,'{"id":32,"codigo":"stub"}'::jsonb,NULL::jsonb,NULL,false,1 FROM accounts;
INSERT INTO replica.bank_accounts (account_id,olist_id,raw,list_item,revision)
SELECT id,50,'{"id":50,"banco":{"codigo":"001"}}'::jsonb,'{"id":50,"banco":{"codigo":"001"}}'::jsonb,1 FROM accounts
UNION ALL SELECT id,51,'{"id":51,"banco":{"codigo":"237"}}'::jsonb,NULL::jsonb,1 FROM accounts;
INSERT INTO replica.users (account_id,olist_id,raw,list_item,revision)
SELECT id,60,'{"id":60,"email":"list@example.test"}'::jsonb,'{"id":60,"email":"list@example.test"}'::jsonb,1 FROM accounts
UNION ALL SELECT id,61,'{"id":61,"email":"stub@example.test"}'::jsonb,NULL::jsonb,1 FROM accounts;
INSERT INTO replica.crm_stages (account_id,olist_id,raw,list_item,detail,detail_loaded,revision)
SELECT id,70,'{"id":70,"ordem":3}'::jsonb,'{"id":70,"ordem":2}'::jsonb,'{"id":70,"ordem":3}'::jsonb,true,2 FROM accounts;
INSERT INTO replica.company_details (account_id,olist_id,raw,list_item,revision)
SELECT id,1,j,j,1 FROM accounts, (SELECT '{"fantasia":"Trade","enderecoEmpresa":{"municipio":"City"}}'::jsonb j) s;
INSERT INTO replica.receivables (account_id,olist_id,raw,revision)
SELECT id,1,'{}'::jsonb,1 FROM accounts UNION ALL SELECT id,2,'{"id":2,"situacao":"pago"}'::jsonb,1 FROM accounts;
INSERT INTO replica.service_orders (account_id,olist_id,raw,list_item,detail,revision)
SELECT id,1,'{"id":1,"numeroOrdemServico":"7"}'::jsonb,'{"id":1}'::jsonb,'{"id":1,"numeroOrdemServico":"7"}'::jsonb,2 FROM accounts
UNION ALL SELECT id,2,'{"id":2,"idForma":12}'::jsonb,NULL::jsonb,'{"id":2}'::jsonb,2 FROM accounts;
INSERT INTO replica.payment_forms (account_id,olist_id,raw,list_item,detail,detail_loaded,revision)
SELECT id,5,'{"id":5,"forma":15,"nome":"Pix","receivingField":true}'::jsonb,'{"id":5,"forma":15}'::jsonb,'{"id":5,"nome":"Pix"}'::jsonb,true,2 FROM accounts;
`
