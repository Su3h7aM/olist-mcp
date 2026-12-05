//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestPendingDetailIndexesMatchQueryOrder(t *testing.T) {
	db := newJobsDB(t)
	for _, name := range []string{
		replica.Orders.Name,
		replica.Receivables.Name,
		replica.Payables.Name,
		replica.Contacts.Name,
		replica.Products.Name,
	} {
		t.Run(name, func(t *testing.T) {
			spec, ok := replica.ResourceByName(name)
			if !ok || spec.Detail.PendingDate == "" {
				t.Fatalf("missing pending date for %s", name)
			}
			date := pgx.Identifier{spec.Detail.PendingDate}.Sanitize()
			_, err := db.pool.Exec(db.ctx, fmt.Sprintf(`INSERT INTO %s
 (account_id, olist_id, %s, raw, revision, detail_pending)
 SELECT $1, n, CASE WHEN n %% 11 = 0 THEN NULL ELSE DATE '2026-01-01' + n END, '{}', 1, true
 FROM generate_series(1, 4096) n`, spec.Resource.Table(), date), db.accounts[0])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.pool.Exec(db.ctx, `ANALYZE `+spec.Resource.Table()); err != nil {
				t.Fatal(err)
			}
			query, args := replicasync.PendingDetailQuery(spec, db.accounts[0], false)
			indexes, hasSort, plan := detailExplain(t, db.ctx, db.pool, query, args)
			wantIndex := name + "_pending_detail_" + spec.Detail.PendingDate
			if hasSort || !slices.Contains(indexes, wantIndex) {
				t.Fatalf("pending query does not use %s without a sort: indexes %v, sort %t\n%s",
					wantIndex, indexes, hasSort, plan)
			}
		})
	}
}

func TestDueDetailIndexMatchesQueryOrder(t *testing.T) {
	db := newJobsDB(t)
	spec, _ := replica.ResourceByName(replica.Orders.Name)
	db.exec(t, `INSERT INTO replica.orders
 (account_id,olist_id,raw,list_item,detail,revision,detail_checked_at)
 SELECT $1,n,'{}','{}','{}',1,statement_timestamp()-n*interval '1 second'
 FROM generate_series(1,100000) n`, db.accounts[0])
	db.exec(t, `ANALYZE replica.orders`)
	query, args := replicasync.PendingDetailQuery(spec, db.accounts[0], true)
	indexes, hasSort, plan := detailExplain(t, db.ctx, db.pool, query, args)
	want := spec.Name + "_detail_refresh"
	if hasSort || !slices.Contains(indexes, want) {
		t.Fatalf("rolling query does not use %s without a sort: indexes %v, sort %t\n%s", want, indexes, hasSort, plan)
	}
}

// Every resource that refreshes details has the index of the rolling selector,
// and no other table pays for one. A new resource of that kind fails here until
// a migration gives it the index.
func TestDueDetailIndexesCoverRefreshResources(t *testing.T) {
	db := newJobsDB(t)
	var want, got []string
	tx, err := db.pool.Begin(db.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(db.ctx) }()
	// The tables are empty: a plan shows only whether the index can serve.
	if _, err := tx.Exec(db.ctx, `SET LOCAL enable_seqscan=off; SET LOCAL enable_bitmapscan=off`); err != nil {
		t.Fatal(err)
	}
	for _, resource := range replica.SyncedResources() {
		spec, _ := replica.ResourceByName(resource.Name)
		if !spec.RefreshesDetails() {
			continue
		}
		index := spec.Name + "_detail_refresh"
		want = append(want, index)
		query, args := replicasync.PendingDetailQuery(spec, db.accounts[0], true)
		indexes, hasSort, plan := detailExplain(t, db.ctx, tx, query, args)
		if hasSort || !slices.Contains(indexes, index) {
			t.Errorf("%s: rolling query does not use %s without a sort: indexes %v, sort %t\n%s", spec.Name, index, indexes, hasSort, plan)
		}
	}
	if err := tx.QueryRow(db.ctx, `SELECT array_agg(indexname::text) FROM pg_indexes
 WHERE schemaname='replica' AND right(indexname,15)='_detail_refresh'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("refresh indexes = %v, want %v", got, want)
	}
}

func detailExplain(t *testing.T, ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, query string, args []any) ([]string, bool, []byte) {
	t.Helper()
	var plan []byte
	if err := db.QueryRow(ctx, `EXPLAIN (FORMAT JSON) `+query, args...).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	var documents []struct {
		Plan explainPlan `json:"Plan"`
	}
	if err := json.Unmarshal(plan, &documents); err != nil {
		t.Fatal(err)
	}
	if len(documents) != 1 {
		t.Fatalf("EXPLAIN returned %d plans", len(documents))
	}
	indexes, hasSort := documents[0].Plan.indexes()
	return indexes, hasSort, plan
}

type explainPlan struct {
	NodeType  string        `json:"Node Type"`
	IndexName string        `json:"Index Name"`
	Plans     []explainPlan `json:"Plans"`
}

func (p explainPlan) indexes() ([]string, bool) {
	var indexes []string
	hasSort := p.NodeType == "Sort" || p.NodeType == "Incremental Sort"
	if p.IndexName != "" {
		indexes = append(indexes, p.IndexName)
	}
	for _, child := range p.Plans {
		childIndexes, childSort := child.indexes()
		indexes = append(indexes, childIndexes...)
		hasSort = hasSort || childSort
	}
	return indexes, hasSort
}
