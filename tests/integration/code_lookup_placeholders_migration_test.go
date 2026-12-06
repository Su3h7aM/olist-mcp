//go:build integration

package integration

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestCodeLookupPlaceholderMigration(t *testing.T) {
	pool := replicaDatabaseBefore(t, "085_clean_code_lookup_placeholders.sql")
	ctx := t.Context()
	_, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name,status) VALUES ($1,'first','First','active');
INSERT INTO replica.contacts (account_id,olist_id,person_type,crm_status,sex,tax_regime,marital_status,revision)
VALUES ($1,1,'','','',0,0,1),($1,2,'F','X','F',1,1,1);
INSERT INTO replica.products (account_id,olist_id,type,revision) VALUES ($1,1,'',1);
INSERT INTO replica.users (account_id,olist_id,type,revision) VALUES ($1,1,'',1);
INSERT INTO replica.orders (account_id,olist_id,status,revision) VALUES ($1,1,0,1);
INSERT INTO replica.contact_types (account_id,olist_id,contact_profile,revision) VALUES ($1,1,'0',1);
INSERT INTO replica.payment_forms (account_id,olist_id,payment_form_code,revision) VALUES ($1,1,0,1);
INSERT INTO replica.purchase_orders (account_id,olist_id,freight_payer,revision)
SELECT $1,n,value,1 FROM (VALUES (1,'Contratação do Frete por conta do Remetente (CIF)'),
(2,'Contratação do Frete por conta do Destinatário (FOB)'), (3,'Transporte Próprio por conta do Destinatário'),
(4,'Sem Ocorrência de Transporte'), (5,'X'), (6,'R')) x(n,value)`, pgx.QueryExecModeSimpleProtocol, firstReplicaAccount)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		query string
		want  int
	}{
		{`SELECT count(*) FROM replica.contacts WHERE olist_id=1 AND person_type IS NULL AND crm_status IS NULL AND sex IS NULL AND tax_regime IS NULL AND marital_status IS NULL`, 1},
		{`SELECT count(*) FROM replica.contacts WHERE olist_id=2 AND person_type='F' AND crm_status='X' AND tax_regime=1 AND marital_status=1`, 1},
		{`SELECT count(*) FROM replica.products WHERE type IS NULL`, 1},
		{`SELECT count(*) FROM replica.purchase_orders WHERE (olist_id,freight_payer) IN ((1,'R'),(2,'D'),(3,'4'),(4,'S'),(5,'X'),(6,'R'))`, 6},
		{`SELECT count(*) FROM replica.freight_payer_codes WHERE slug LIKE 'unknown_%' AND code <> 'X'`, 0},
		{`SELECT count(*) FROM replica.crm_status_codes WHERE code=''`, 0},
		{`SELECT count(*) FROM replica.tax_regime_codes WHERE code=0`, 0},
		{`SELECT count(*) FROM replica.marital_status_codes WHERE code=0`, 0},
		{`SELECT count(*) FROM replica.user_type_codes WHERE code='' AND slug='standard_user'`, 1},
		{`SELECT count(*) FROM replica.users WHERE olist_id=1 AND type=''`, 1},
		{`SELECT count(*) FROM pg_constraint WHERE contype='f' AND NOT convalidated AND connamespace='replica'::regnamespace`, 0},
		{`SELECT count(*) FROM pg_class WHERE oid='replica.freight_payer_codes'::regclass AND relrowsecurity`, 1},
		{`SELECT count(*) FROM pg_policies WHERE schemaname='replica' AND tablename='freight_payer_codes' AND policyname='global_read'`, 1},
		{`SELECT count(*) FROM replica.orders WHERE status=0`, 1},
		{`SELECT count(*) FROM replica.contact_types WHERE contact_profile='0'`, 1},
		{`SELECT count(*) FROM replica.payment_forms WHERE payment_form_code=0`, 1},
	}
	for _, c := range checks {
		var got int
		if err := pool.QueryRow(ctx, c.query).Scan(&got); err != nil || got != c.want {
			t.Errorf("%s: got %d, want %d: %v", c.query, got, c.want, err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.products (account_id,olist_id,type,revision) VALUES ($1,2,'   ',1)`, firstReplicaAccount); err == nil {
		t.Error("whitespace lookup code passed its foreign key")
	}
	var blankRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.product_type_codes WHERE btrim(code)=''`).Scan(&blankRows); err != nil || blankRows != 0 {
		t.Errorf("blank lookup rows = %d: %v", blankRows, err)
	}
	cases := []struct{ input, want string }{{"Contratação do Frete por conta do Remetente (CIF)", "R"}, {"Contratação do Frete por conta do Destinatário (FOB)", "D"}, {"Transporte Próprio por conta do Destinatário", "4"}, {"Sem Ocorrência de Transporte", "S"}, {"R", "R"}, {"X", "X"}, {"   ", "NULL"}}
	for _, c := range cases {
		var got string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(replica.freight_payer_code($1),'NULL')`, c.input).Scan(&got); err != nil || got != c.want {
			t.Errorf("freight %q = %q, want %q: %v", c.input, got, c.want, err)
		}
	}
}
