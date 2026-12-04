//go:build integration

package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// seedOrderReplica gives one account two orders, with the contact and the
// product that the first order names.
func seedOrderReplica(t *testing.T, e *env, slug string, number int, name string) {
	t.Helper()
	ctx := t.Context()
	account := e.ids[slug]
	revision, err := replica.ReserveOrderRevision(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	detailRevision, err := replica.ReserveOrderRevision(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	list := fmt.Sprintf(`{"itens":[{"id":42,"numeroPedido":%d,"situacao":3,"valor":%d,"cliente":{"id":7}},
 {"id":43,"numeroPedido":%d,"situacao":1,"valor":1}],"paginacao":{"limit":100,"offset":0,"total":2}}`, number, number, number+1)
	page, err := replica.DecodeOrderPage([]byte(list), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		if _, err := replica.StartOrderSweep(ctx, tx, account, revision, false); err != nil {
			return err
		}
		if err := replica.StoreOrderPage(ctx, tx, account, page, revision, revision, false); err != nil {
			return err
		}
		if err := replica.CompleteOrderSweep(ctx, tx, account, revision, 2, false); err != nil {
			return err
		}
		for _, row := range []struct {
			resource replica.Resource
			data     string
		}{
			{replica.Contacts, fmt.Sprintf(`{"id":7,"nome":%q,"tipoPessoa":"J","situacao":"B"}`, name+" customer")},
			{replica.Products, fmt.Sprintf(`{"id":3,"sku":%q,"descricao":%q,"tipo":"S","situacao":"A","precos":{"preco":10}}`, name+" sku", name+" product")},
		} {
			body := fmt.Appendf(nil, `{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":1}}`, row.data)
			page, err := replica.DecodeContactProductPage(body, 100, 0)
			if err != nil {
				return err
			}
			if _, err := row.resource.StartSweep(ctx, tx, account, revision, false); err != nil {
				return err
			}
			if err := row.resource.StoreReferencePage(ctx, tx, account, page, revision, revision, false); err != nil {
				return err
			}
			if err := row.resource.CompleteSweep(ctx, tx, account, revision, 1, false); err != nil {
				return err
			}
			if err := row.resource.ObserveList(ctx, tx, account, time.Now().UTC(), nil); err != nil {
				return err
			}
			if _, err := replica.StoreRecord(ctx, tx, account, row.resource.Name, detailRevision, []byte(row.data), true); err != nil {
				return err
			}
		}
		detail := fmt.Sprintf(`{"id":42,"numeroPedido":%d,"situacao":3,"cliente":{"id":7,"nome":%q},"idNotaFiscal":9,"itens":[{"produto":{"id":3,"tipo":"P"},"quantidade":2},{"produto":{"id":3,"tipo":"P"},"quantidade":3}]}`, number, name+" customer")
		if err := replica.StoreOrderDetail(ctx, tx, account, 42, detailRevision, []byte(detail)); err != nil {
			return err
		}
		if err := replica.StoreOrderDetail(ctx, tx, account, 43, detailRevision, fmt.Appendf(nil, `{"id":43,"numeroPedido":%d,"situacao":1}`, number+1)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE replica_coverage SET initial_load_done=true,last_sync=statement_timestamp(),lag=interval '0',list_observed_at=statement_timestamp()
 WHERE account_id=$1 AND resource=$2`, account, replica.Orders.Name)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// listFreshAt applies the freshness rule of the replica reads at a given time,
// for tests that run the sync with a synthetic clock.
func listFreshAt(t *testing.T, pool *pgxpool.Pool, account string, resource replica.Resource, at time.Time) bool {
	t.Helper()
	var observed *time.Time
	err := pool.QueryRow(t.Context(), `SELECT list_observed_at FROM replica_coverage
 WHERE account_id=$1 AND resource=$2`, account, resource.Name).Scan(&observed)
	if err != nil {
		t.Fatal(err)
	}
	_, fresh := resource.Freshness(at, true, observed, nil)
	return fresh
}

// replicaListIDs returns one page of the live list rows of a resource, by ID.
func replicaListIDs(t *testing.T, pool *pgxpool.Pool, account string, resource replica.Resource, limit, offset int) []int64 {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT olist_id FROM `+resource.Table()+`
 WHERE account_id=$1 AND deleted_at IS NULL AND list_item IS NOT NULL ORDER BY olist_id LIMIT $2 OFFSET $3`, account, limit, offset)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatal(err)
	}
	return ids
}
