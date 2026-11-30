//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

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
			query, args := replicasync.PendingDetailQuery(spec, db.accounts[0], false, time.Time{})
			var plan []byte
			if err := db.pool.QueryRow(db.ctx, `EXPLAIN (FORMAT JSON) `+query, args...).Scan(&plan); err != nil {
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
			wantIndex := name + "_pending_detail_" + spec.Detail.PendingDate
			if hasSort || !slices.Contains(indexes, wantIndex) {
				t.Fatalf("pending query does not use %s without a sort: indexes %v, sort %t\n%s",
					wantIndex, indexes, hasSort, plan)
			}
		})
	}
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
