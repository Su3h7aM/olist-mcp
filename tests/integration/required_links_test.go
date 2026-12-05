//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestRequiredLinks(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	w := childWriters{t: t, pool: pool}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.deposits (account_id,olist_id,raw,revision) VALUES ($1,10,'{}',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	w.detail(w.revision(), "stock_items", 800, `{"id":800,"depositos":[{"id":10},{"id":11}]}`)
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.stock_item_deposits d JOIN replica.deposits p ON (p.account_id,p.id)=(d.account_id,d.deposit_id) WHERE d.account_id=$1 AND p.olist_id IN (10,11)`, firstReplicaAccount).Scan(&count); err != nil || count != 2 {
		t.Fatalf("linked deposits = %d: %v", count, err)
	}
	_, err := pool.Exec(ctx, `UPDATE replica.stock_item_deposits SET deposit_id=NULL WHERE account_id=$1`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23502")
	_, err = pool.Exec(ctx, `INSERT INTO replica.stock_items (account_id,olist_id,product_id,raw,revision) SELECT account_id,999,product_id,'{}',1 FROM replica.stock_items WHERE account_id=$1 AND olist_id=800`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23505")
	_, err = pool.Exec(ctx, `INSERT INTO replica.stock_item_deposits (account_id,olist_id,stock_item_id,deposit_id,raw,revision) SELECT account_id,999,stock_item_id,deposit_id,'{}',1 FROM replica.stock_item_deposits WHERE account_id=$1 AND olist_id=10`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23505")
}

func TestRequiredLinksUpgradeError(t *testing.T) {
	pool := replicaDatabaseBefore(t, "069_required_links.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.stock_items (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.stock_item_deposits (account_id,olist_id,stock_item_id,raw,revision) SELECT account_id,1,id,'{}',1 FROM replica.stock_items WHERE account_id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	err := storage.Migrate(ctx, pool)
	pgerr := requireReplicaSQLState(t, err, "23502")
	if !strings.Contains(pgerr.Message, "replica.stock_item_deposits has rows without deposit_id") {
		t.Fatalf("upgrade error = %v", err)
	}
}
