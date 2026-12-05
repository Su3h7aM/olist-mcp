//go:build integration

package integration

import (
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestPurchaseOrderInstallmentPositionUpgradeFrom082(t *testing.T) {
	const migration = "083_purchase_order_installment_position.sql"
	for _, test := range []struct {
		name string
		seed bool
	}{
		{"empty", false},
		{"populated", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			pool := replicaDatabaseBefore(t, migration)
			if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO replica.purchase_orders (account_id,olist_id,revision)
 VALUES ($1,1,1),($1,2,1),($2,1,1)`, firstReplicaAccount, secondReplicaAccount); err != nil {
				t.Fatal(err)
			}
			if test.seed {
				if _, err := pool.Exec(ctx, `INSERT INTO replica.purchase_order_installments
 (account_id,purchase_order_id,olist_id,number,raw,revision,deleted_at)
 SELECT p.account_id,p.id,i.olist_id,i.number,'{}',1,CASE WHEN i.olist_id=25 THEN now() END
 FROM (VALUES ($1::uuid,1,30,NULL),($1,1,25,2),($1,1,20,2),($1,1,10,1),($1,2,40,1),($2,1,10,1))
 AS i(account_id,parent,olist_id,number)
 JOIN replica.purchase_orders p ON (p.account_id,p.olist_id)=(i.account_id,i.parent)`, firstReplicaAccount, secondReplicaAccount); err != nil {
					t.Fatal(err)
				}
			}

			applyReplicaMigration(t, pool, migration)
			tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			var ids []int64
			var ordinals []int32
			if err := tx.QueryRow(ctx, `SELECT array_agg(olist_id ORDER BY purchase_order_id,ordinal),
 array_agg(ordinal ORDER BY purchase_order_id,ordinal) FROM replica.purchase_order_installments`).Scan(&ids, &ordinals); err != nil {
				t.Fatal(err)
			}
			var wantIDs []int64
			var wantOrdinals []int32
			if test.seed {
				wantIDs = []int64{10, 20, 25, 30, 40}
				wantOrdinals = []int32{0, 1, 2, 3, 0}
			}
			if !slices.Equal(ids, wantIDs) || !slices.Equal(ordinals, wantOrdinals) {
				t.Fatalf("reader sees IDs %v and ordinals %v, want %v and %v", ids, ordinals, wantIDs, wantOrdinals)
			}
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}

			const table = "purchase_order_installments"
			const insert = `INSERT INTO replica.purchase_order_installments (account_id,purchase_order_id,ordinal,olist_id,raw,revision)
 SELECT $1,p.id,$3,$4,'{}',2 FROM replica.purchase_orders p WHERE p.account_id=$2 AND p.olist_id=1 RETURNING id`
			var rowID int64
			if err := pool.QueryRow(ctx, insert, firstReplicaAccount, firstReplicaAccount, 4, nil).Scan(&rowID); err != nil {
				t.Fatal(err)
			}
			_, err = pool.Exec(ctx, insert, firstReplicaAccount, secondReplicaAccount, 5, nil)
			requireReplicaSQLState(t, err, "23503")
			_, err = pool.Exec(ctx, insert, firstReplicaAccount, firstReplicaAccount, 4, nil)
			requireReplicaSQLState(t, err, "23505")
			_, err = pool.Exec(ctx, insert, firstReplicaAccount, firstReplicaAccount, nil, nil)
			requireReplicaSQLState(t, err, "23502")
			_, err = pool.Exec(ctx, insert, firstReplicaAccount, firstReplicaAccount, -1, nil)
			requireReplicaSQLState(t, err, "23514")
			_, err = pool.Exec(ctx, insert, firstReplicaAccount, firstReplicaAccount, 5, 0)
			requireReplicaSQLState(t, err, "23514")

			before := namingChangeCount(t, pool, table)
			if _, err := pool.Exec(ctx, `UPDATE replica.purchase_order_installments SET ordinal=5 WHERE id=$1`, rowID); err != nil {
				t.Fatal(err)
			}
			if after := namingChangeCount(t, pool, table); after != before+1 {
				t.Errorf("change count after ordinal update = %d, want %d", after, before+1)
			}
		})
	}
}
