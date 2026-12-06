//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestReplicaDirectLinks(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	account := firstReplicaAccount
	detail := func(resource, body string, id int64) {
		t.Helper()
		store := storeDetail(t, resource)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
			return store(ctx, tx, account, id, rev, []byte(body))
		})
	}
	page := func(resource, body string) {
		t.Helper()
		spec, ok := replica.ResourceByName(resource)
		if !ok || spec.StorePage == nil {
			t.Fatalf("no page store for %s", resource)
		}
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
			return spec.StorePage(ctx, tx, account, replica.ListPage{Items: []json.RawMessage{json.RawMessage(body)}}, rev, 0, false)
		})
	}
	count := func(query string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, query, account).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	page("contacts", `{"id":1,"tipos":[{"id":9},{"id":9}]}`)
	if n := count(`SELECT count(*) FROM replica.contacts WHERE account_id=$1 AND olist_id=1 AND jsonb_array_length(list_item->'tipos')=2`); n != 1 {
		t.Fatalf("contact list payloads with both types: %d", n)
	}
	if n := count(`SELECT count(*) FROM replica.contact_type_memberships m JOIN replica.contact_types t ON t.id=m.contact_type_id WHERE m.account_id=$1 AND t.olist_id=9`); n != 1 {
		t.Fatalf("memberships: %d", n)
	}
	staleContact, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	page("contacts", `{"id":1,"tipos":[{"id":9}]}`)
	contactSpec, _ := replica.ResourceByName("contacts")
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return contactSpec.StorePage(ctx, tx, account, replica.ListPage{Items: []json.RawMessage{json.RawMessage(`{"id":1,"tipos":[{"id":99}]}`)}}, staleContact, 0, false)
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM replica.contact_type_memberships m JOIN replica.contact_types t ON t.id=m.contact_type_id WHERE m.account_id=$1 AND t.olist_id=9`); n != 1 {
		t.Fatalf("stale contact list changed types: %d", n)
	}
	page("contact_types", `{"id":9,"descricao":"Type"}`)
	if n := count(`SELECT count(*) FROM replica.contact_type_memberships m JOIN replica.contact_types t ON t.id=m.contact_type_id WHERE m.account_id=$1 AND t.olist_id=9 AND t.list_item IS NOT NULL`); n != 1 {
		t.Fatalf("type enrichment: %d", n)
	}
	oldRevision, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	detail("contacts", `{"id":1,"tipos":[{"id":10},{"id":10}]}`, 1)
	if n := count(`SELECT count(*) FROM replica.contacts WHERE account_id=$1 AND olist_id=1 AND jsonb_array_length(detail->'tipos')=2`); n != 1 {
		t.Fatalf("contact detail payloads with both types: %d", n)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return replica.StoreContactDetail(ctx, tx, account, 1, oldRevision, []byte(`{"id":1,"tipos":[{"id":11}]}`))
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM replica.contact_type_memberships m JOIN replica.contact_types t ON t.id=m.contact_type_id WHERE m.account_id=$1 AND t.olist_id=10`); n != 1 {
		t.Fatalf("stale detail changed types: %d", n)
	}
	detail("contacts", `{"id":1}`, 1)
	if n := count(`SELECT count(*) FROM replica.contact_type_memberships WHERE account_id=$1`); n != 1 {
		t.Fatalf("omitted types lost membership: %d", n)
	}
	detail("contacts", `{"id":1,"tipos":null}`, 1)
	if n := count(`SELECT count(*) FROM replica.contact_type_memberships WHERE account_id=$1`); n != 1 {
		t.Fatalf("null types lost membership: %d", n)
	}
	staleSeller, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	page("sellers", `{"id":2,"contato":{"id":3}}`)
	sellerSpec, _ := replica.ResourceByName("sellers")
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return sellerSpec.StorePage(ctx, tx, account, replica.ListPage{Items: []json.RawMessage{json.RawMessage(`{"id":2,"contato":{"id":99}}`)}}, staleSeller, 0, false)
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM replica.sellers s JOIN replica.contacts c ON c.id=s.contact_id WHERE s.account_id=$1 AND c.olist_id=3 AND NOT c.detail_loaded`); n != 1 {
		t.Fatalf("seller stub: %d", n)
	}
	detail("contacts", `{"id":3,"nome":"Contact"}`, 3)
	if n := count(`SELECT count(*) FROM replica.sellers s JOIN replica.contacts c ON c.id=s.contact_id WHERE s.account_id=$1 AND c.olist_id=3 AND c.detail_loaded`); n != 1 {
		t.Fatalf("contact enrichment: %d", n)
	}
	page("sellers", `{"id":2}`)
	if n := count(`SELECT count(*) FROM replica.sellers WHERE account_id=$1 AND contact_id IS NOT NULL`); n != 1 {
		t.Fatalf("omitted contact lost link: %d", n)
	}
	page("sellers", `{"id":2,"contato":null}`)
	if n := count(`SELECT count(*) FROM replica.sellers WHERE account_id=$1 AND contact_id IS NOT NULL`); n != 0 {
		t.Fatalf("null contact kept link: %d", n)
	}
	detail("products", `{"id":4,"produtoPai":{"id":5}}`, 4)
	if n := count(`SELECT count(*) FROM replica.products p JOIN replica.products parent ON parent.id=p.parent_product_id WHERE p.account_id=$1 AND p.olist_id=4 AND parent.olist_id=5`); n != 1 {
		t.Fatalf("product parent: %d", n)
	}
	detail("products", `{"id":5,"descricao":"Parent"}`, 5)
	if n := count(`SELECT count(*) FROM replica.products p JOIN replica.products parent ON parent.id=p.parent_product_id WHERE p.account_id=$1 AND p.olist_id=4 AND parent.detail_loaded`); n != 1 {
		t.Fatalf("product enrichment: %d", n)
	}
	detail("products", `{"id":4}`, 4)
	if n := count(`SELECT count(*) FROM replica.products WHERE account_id=$1 AND olist_id=4 AND parent_product_id IS NOT NULL`); n != 1 {
		t.Fatalf("omitted product parent lost link: %d", n)
	}
	_, selfErr := pool.Exec(ctx, `UPDATE replica.products SET parent_product_id=id WHERE account_id=$1 AND olist_id=4`, account)
	var selfCheck *pgconn.PgError
	if !errors.As(selfErr, &selfCheck) || selfCheck.Code != "23514" {
		t.Fatalf("product self-reference error: %v", selfErr)
	}
	detail("products", `{"id":4,"produtoPai":0}`, 4)
	if n := count(`SELECT count(*) FROM replica.products WHERE account_id=$1 AND olist_id=4 AND parent_product_id IS NOT NULL`); n != 0 {
		t.Fatalf("zero product parent kept link: %d", n)
	}
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
		_, err := tx.Exec(ctx, `INSERT INTO replica.crm_subjects (account_id,olist_id,revision) VALUES ($1,1,$2)`, account, rev)
		return err
	})
	spec, _ := replica.ResourceByName("crm_annotations")
	annotation := func(body string) {
		t.Helper()
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
			return spec.StoreParentPage(ctx, tx, account, 1, rev, replica.ListPage{Items: []json.RawMessage{json.RawMessage(body)}}, true)
		})
	}
	staleAnnotation, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	annotation(`{"id":7,"usuario":{"id":8}}`)
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return spec.StoreParentPage(ctx, tx, account, 1, staleAnnotation, replica.ListPage{Items: []json.RawMessage{json.RawMessage(`{"id":7,"usuario":{"id":99}}`)}}, true)
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM replica.crm_annotations a JOIN replica.users u ON u.id=a.user_id WHERE a.account_id=$1 AND u.olist_id=8`); n != 1 {
		t.Fatalf("annotation author: %d", n)
	}
	page("users", `{"id":8,"nome":"Author"}`)
	if n := count(`SELECT count(*) FROM replica.crm_annotations a JOIN replica.users u ON u.id=a.user_id WHERE a.account_id=$1 AND u.olist_id=8 AND u.list_item IS NOT NULL`); n != 1 {
		t.Fatalf("author enrichment: %d", n)
	}
	annotation(`{"id":7}`)
	if n := count(`SELECT count(*) FROM replica.crm_annotations WHERE account_id=$1 AND user_id IS NOT NULL`); n != 1 {
		t.Fatalf("omitted author lost link: %d", n)
	}
	annotation(`{"id":7,"usuario":null}`)
	if n := count(`SELECT count(*) FROM replica.crm_annotations WHERE account_id=$1 AND user_id IS NOT NULL`); n != 0 {
		t.Fatalf("null author kept link: %d", n)
	}
	detail2 := storeDetail(t, "contacts")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
		return detail2(ctx, tx, secondReplicaAccount, 3, rev, []byte(`{"id":3}`))
	})
	for _, resource := range []string{"contact_types", "users", "products"} {
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
			ref, err := decoded.ReferenceOf([]byte(`{"id":99}`))
			if err != nil {
				return err
			}
			_, err = replica.StoreReference(ctx, tx, secondReplicaAccount, resource, rev, ref, false)
			return err
		})
	}
	for _, query := range []string{
		`INSERT INTO replica.contact_type_memberships (account_id,contact_id,contact_type_id) SELECT $1,c.id,t.id FROM replica.contacts c,replica.contact_types t WHERE c.account_id=$1 AND c.olist_id=1 AND t.account_id=$2 AND t.olist_id=99`,
		`UPDATE replica.crm_annotations SET user_id=(SELECT id FROM replica.users WHERE account_id=$2 AND olist_id=99) WHERE account_id=$1 AND olist_id=7`,
		`UPDATE replica.products SET parent_product_id=(SELECT id FROM replica.products WHERE account_id=$2 AND olist_id=99) WHERE account_id=$1 AND olist_id=4`,
	} {
		_, err := pool.Exec(ctx, query, account, secondReplicaAccount)
		var pgerr *pgconn.PgError
		if !errors.As(err, &pgerr) || pgerr.Code != "23503" {
			t.Fatalf("cross-account FK error: %v", err)
		}
	}
	_, err = pool.Exec(ctx, `UPDATE replica.sellers SET contact_id=(SELECT id FROM replica.contacts WHERE account_id=$2 AND olist_id=3) WHERE account_id=$1 AND olist_id=2`, account, secondReplicaAccount)
	var pgerr *pgconn.PgError
	if !errors.As(err, &pgerr) || pgerr.Code != "23503" {
		t.Fatalf("cross-account FK error: %v", err)
	}
}

func TestProductDetailDuplicateReferences(t *testing.T) {
	pool := newOrderReplicaPool(t)
	account := firstReplicaAccount
	store := storeDetail(t, replica.Products.Name)
	for _, test := range []struct {
		name  string
		body  string
		query string
	}{
		{"tags", `{"id":1,"tags":[{"id":7,"descricao":"Tag"},{"id":7,"descricao":"Tag"}]}`, `SELECT count(*) FROM replica.product_tags pt JOIN replica.products p ON p.account_id=pt.account_id AND p.id=pt.product_id
 WHERE pt.account_id=$1 AND p.olist_id=1 AND pt.deleted_at IS NULL AND jsonb_array_length(p.detail->'tags')=2`},
		{"variations", `{"id":1,"variacoes":[{"id":8,"grade":{"cor":"Blue"}},{"id":8,"grade":{"cor":"Blue"}}]}`, `SELECT count(*) FROM replica.products v JOIN replica.products p ON p.account_id=v.account_id AND p.id=v.parent_product_id
 WHERE v.account_id=$1 AND p.olist_id=1 AND v.olist_id=8 AND v.deleted_at IS NULL AND jsonb_array_length(p.detail->'variacoes')=2`},
		{"attachments", `{"id":1,"anexos":[{"id":9,"url":"https://example.test/a","externo":true},{"externo":true,"url":"https://example.test/a","id":9}]}`, `SELECT count(*) FROM replica.product_attachments a JOIN replica.products p ON p.account_id=a.account_id AND p.id=a.product_id
 WHERE a.account_id=$1 AND p.olist_id=1 AND a.olist_id=9 AND a.deleted_at IS NULL AND jsonb_array_length(p.detail->'anexos')=2`},
	} {
		t.Run(test.name, func(t *testing.T) {
			observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
				return store(ctx, tx, account, 1, rev, []byte(test.body))
			})
			var n int
			if err := pool.QueryRow(t.Context(), test.query, account).Scan(&n); err != nil || n != 1 {
				t.Fatalf("live links with both references in the payload: %d, error: %v", n, err)
			}
		})
	}
}

// A rejected attachment list stores neither the detail nor a part of the list.
func TestProductDetailRejectsInvalidAttachments(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	account := firstReplicaAccount
	store := storeDetail(t, replica.Products.Name)
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
		return store(ctx, tx, account, 1, rev, []byte(`{"id":1,"anexos":[{"id":9,"url":"https://example.test/a"}]}`))
	})
	for _, test := range []struct{ name, attachments, cause string }{
		{"conflicting duplicate", `[{"id":10},{"id":9,"url":"https://example.test/a"},{"id":9,"url":"https://example.test/b"}]`, "conflicting duplicate reference identity"},
		{"missing identity", `[{"id":10},{"url":"https://example.test/a"}]`, "invalid or missing reference identity"},
		{"zero identity", `[{"id":10},{"id":0}]`, "invalid or missing reference identity"},
		{"negative identity", `[{"id":10},{"id":-1}]`, "invalid or missing reference identity"},
		{"no record", `[{"id":10},9]`, "invalid child identity"},
	} {
		t.Run(test.name, func(t *testing.T) {
			revision, err := replica.ReserveRevision(ctx, pool)
			if err != nil {
				t.Fatal(err)
			}
			err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
				return store(ctx, tx, account, 1, revision, []byte(`{"id":1,"anexos":`+test.attachments+`}`))
			})
			if err == nil || !strings.Contains(err.Error(), test.cause) {
				t.Fatalf("error = %v, want %q", err, test.cause)
			}
			var live []int64
			if err := pool.QueryRow(ctx, `SELECT array_agg(olist_id) FROM replica.product_attachments WHERE account_id=$1 AND deleted_at IS NULL`,
				account).Scan(&live); err != nil || !slices.Equal(live, []int64{9}) {
				t.Fatalf("live attachments %v, error %v", live, err)
			}
		})
	}
}

func TestContactDetailOlderTimestamp(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	account := firstReplicaAccount
	spec, _ := replica.ResourceByName(replica.Contacts.Name)
	listRevision := observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
		return spec.StorePage(ctx, tx, account, replica.ListPage{Items: []json.RawMessage{
			json.RawMessage(`{"id":1,"dataAtualizacao":"2026-05-19T00:00:00Z"}`),
		}}, rev, 0, false)
	})
	olderRevision, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	store := storeDetail(t, spec.Name)
	const body = `{"id":1,"dataAtualizacao":"2026-05-16T00:00:00Z"}`
	detailRevision := observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
		return store(ctx, tx, account, 1, rev, []byte(body))
	})
	assertDetail := func() {
		t.Helper()
		var loaded, pending, matches, newerTimestamp bool
		var gotListRevision, gotRevision int64
		err := pool.QueryRow(ctx, `SELECT detail_loaded,detail_pending,COALESCE(detail=$2::jsonb,false),
 COALESCE(olist_updated_at='2026-05-19T00:00:00Z'::timestamptz,false),list_revision,revision
 FROM replica.contacts WHERE account_id=$1 AND olist_id=1`, account, []byte(body)).Scan(
			&loaded, &pending, &matches, &newerTimestamp, &gotListRevision, &gotRevision)
		if err != nil || !loaded || pending || !matches || !newerTimestamp || gotListRevision != listRevision || gotRevision != detailRevision {
			t.Fatalf("loaded %t, pending %t, detail matches %t, newer timestamp kept %t, list revision %d, revision %d, error %v",
				loaded, pending, matches, newerTimestamp, gotListRevision, gotRevision, err)
		}
	}
	assertDetail()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return store(ctx, tx, account, 1, olderRevision, []byte(`{"id":1,"dataAtualizacao":"2026-05-20T00:00:00Z"}`))
	}); err != nil {
		t.Fatal(err)
	}
	assertDetail()
}
