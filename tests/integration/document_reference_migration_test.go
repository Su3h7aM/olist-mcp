//go:build integration

package integration

import (
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestDocumentReferenceMigration(t *testing.T) {
	pool := replicaDatabaseBefore(t, "074_correct_document_references.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, legacyDocumentReferences); err != nil {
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
		var categories, forms, sellers []int64
		var existingCategory, existingContact string
		err = tx.QueryRow(ctx, `SELECT
 (SELECT array_agg(c.olist_id ORDER BY p.olist_id) FROM replica.purchase_orders p
  JOIN replica.revenue_expense_categories c ON (c.account_id,c.id)=(p.account_id,p.revenue_expense_category_id)),
 (SELECT array_agg(payment_form_code ORDER BY olist_id) FROM replica.payables),
 (SELECT array_agg(c.olist_id ORDER BY s.olist_id) FROM replica.service_orders s
  JOIN replica.contacts c ON (c.account_id,c.id)=(s.account_id,s.seller_contact_id)),
 (SELECT description FROM replica.revenue_expense_categories WHERE olist_id=6 AND list_revision=2),
 (SELECT name FROM replica.contacts WHERE olist_id=6 AND list_revision=2)`).Scan(&categories, &forms, &sellers, &existingCategory, &existingContact)
		_ = tx.Rollback(ctx)
		want := []int64{5, 6, 7, 8}
		if err != nil || !slices.Equal(categories, want) || !slices.Equal(forms, want) || !slices.Equal(sellers, want) ||
			existingCategory != "Existing category" || existingContact != "Existing contact" {
			t.Fatalf("account %s: categories %v, forms %v, sellers %v, existing observations %q %q: %v",
				account, categories, forms, sellers, existingCategory, existingContact, err)
		}
		var oldCategories, oldPaymentForms, oldSellers []int64
		err = pool.QueryRow(ctx, `SELECT
 (SELECT array_agg(olist_id ORDER BY olist_id) FROM replica.product_categories WHERE account_id=$1),
 (SELECT array_agg(olist_id ORDER BY olist_id) FROM replica.payment_forms WHERE account_id=$1),
 (SELECT array_agg(olist_id ORDER BY olist_id) FROM replica.sellers WHERE account_id=$1)`, account).Scan(&oldCategories, &oldPaymentForms, &oldSellers)
		preserved := []int64{6, 7, 8}
		if err != nil || !slices.Equal(oldCategories, preserved) || !slices.Equal(oldPaymentForms, preserved) || !slices.Equal(oldSellers, preserved) {
			t.Fatalf("account %s: old categories %v, payment forms %v, sellers %v, want %v: %v", account, oldCategories, oldPaymentForms, oldSellers, preserved, err)
		}
	}

	var tracked int
	if err := pool.QueryRow(ctx, `WITH changed(table_id,column_name) AS (VALUES
 ('replica.purchase_orders'::regclass,'revenue_expense_category_id'),
 ('replica.payables'::regclass,'payment_form_code'),
 ('replica.service_orders'::regclass,'seller_contact_id'))
 SELECT count(*) FROM changed JOIN pg_trigger t ON t.tgrelid=changed.table_id
 WHERE t.tgname='track_value_change' AND t.tgenabled<>'D'
 AND position(changed.column_name IN pg_get_triggerdef(t.oid))>0`).Scan(&tracked); err != nil || tracked != 3 {
		t.Fatalf("changed columns with change triggers = %d, want 3: %v", tracked, err)
	}
}

// The old row for ID 5 comes from the wrong link. ID 6 was listed, ID 7 has a
// valid referrer, and the old raw value for ID 8 has no match in the document.
const legacyDocumentReferences = `
INSERT INTO replica.product_categories (account_id,olist_id,raw,revision,list_revision)
SELECT a.id,n,jsonb_build_object('id',n,'descricao','Category'),1,CASE WHEN n=6 THEN 1 END
  FROM accounts a CROSS JOIN generate_series(5,8) n;
INSERT INTO replica.payment_types (account_id,olist_id,raw,revision,list_revision)
SELECT a.id,n,jsonb_build_object('id',n,'nome','Payment form'),1,CASE WHEN n=6 THEN 1 END
  FROM accounts a CROSS JOIN generate_series(5,8) n;
INSERT INTO replica.sellers (account_id,olist_id,raw,revision,list_revision)
SELECT a.id,n,jsonb_build_object('id',n,'nome','Seller contact'),1,CASE WHEN n=6 THEN 1 END
  FROM accounts a CROSS JOIN generate_series(5,8) n;

INSERT INTO replica.revenue_expense_categories (account_id,olist_id,name,raw,revision,list_revision)
SELECT id,6,'Existing category','{"id":6}',2,2 FROM accounts;
INSERT INTO replica.contacts (account_id,olist_id,name,raw,revision,list_revision)
SELECT id,6,'Existing contact','{"id":6}',2,2 FROM accounts;

INSERT INTO replica.products (account_id,olist_id,product_category_id,raw,revision)
SELECT account_id,1,id,'{}',1 FROM replica.product_categories WHERE olist_id=7;
INSERT INTO replica.invoices (account_id,olist_id,payment_type_id,seller_id,raw,revision)
SELECT f.account_id,1,f.id,s.id,'{}',1 FROM replica.payment_types f JOIN replica.sellers s USING (account_id,olist_id)
 WHERE f.olist_id=7;

INSERT INTO replica.purchase_orders (account_id,olist_id,product_category_id,raw,list_item,revision)
SELECT account_id,olist_id,id,body,body,1 FROM replica.product_categories
 CROSS JOIN LATERAL (SELECT jsonb_build_object('id',olist_id,'categoria',
  CASE WHEN olist_id=8 THEN jsonb_build_object('id',olist_id) ELSE raw END)) payload(body);
INSERT INTO replica.payables (account_id,olist_id,payment_type_id,raw,detail,revision)
SELECT account_id,olist_id,id,body,body,1 FROM replica.payment_types
 CROSS JOIN LATERAL (SELECT jsonb_build_object('id',olist_id,'formaPagamento',
  CASE WHEN olist_id=8 THEN jsonb_build_object('id',olist_id) ELSE raw END)) payload(body);
INSERT INTO replica.service_orders (account_id,olist_id,seller_id,raw,detail,revision)
SELECT account_id,olist_id,id,body,body,1 FROM replica.sellers
 CROSS JOIN LATERAL (SELECT jsonb_build_object('id',olist_id,'vendedor',
  CASE WHEN olist_id=8 THEN jsonb_build_object('id',olist_id) ELSE raw END)) payload(body);`
