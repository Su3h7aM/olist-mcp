//go:build integration

package integration

import "testing"

func TestReplicaChangeTriggersCoverReadableColumns(t *testing.T) {
	pool := newOrderReplicaPool(t)
	rows, err := pool.Query(t.Context(), `
 SELECT c.relname, a.attname
 FROM pg_class c
 JOIN pg_attribute account ON account.attrelid=c.oid AND account.attname='account_id' AND NOT account.attisdropped
 JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
 LEFT JOIN pg_trigger ins ON ins.tgrelid=c.oid AND ins.tgname='track_table_change' AND ins.tgenabled <> 'D'
 LEFT JOIN pg_trigger upd ON upd.tgrelid=c.oid AND upd.tgname='track_value_change' AND upd.tgenabled <> 'D'
 WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r' AND c.oid <> 'replica.change_count'::regclass
 AND has_column_privilege('gateway_replica_reader', c.oid, account.attnum, 'SELECT')
 AND a.attname NOT IN ('account_id','revision','synced_at','olist_updated_at','list_position')
 AND right(a.attname,9)<>'_revision' AND (a.atttypid <> 'jsonb'::regtype OR a.attname='detail')
 AND (ins.oid IS NULL OR upd.oid IS NULL OR position(a.attname IN pg_get_triggerdef(upd.oid))=0)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			t.Fatal(err)
		}
		t.Errorf("missing change trigger coverage: %s.%s", table, column)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
