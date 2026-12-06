//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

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
