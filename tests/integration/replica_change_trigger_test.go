//go:build integration

package integration

import "testing"

func TestReplicaChangeTriggersCoverReadableColumns(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `SELECT replica.refresh_change_triggers()`); err != nil {
		t.Fatal(err)
	}
	var privateTracked bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.change_trigger_conditions
 WHERE value_name='detail_pending_at')`).Scan(&privateTracked); err != nil {
		t.Fatal(err)
	}
	if privateTracked {
		t.Fatal("private pending time must not affect change counts")
	}
	rows, err := pool.Query(ctx, `
 SELECT a.table_id::regclass::text, COALESCE(a.value_name::text,'')
 FROM replica.change_trigger_conditions a
 LEFT JOIN pg_trigger ins ON ins.tgrelid=a.table_id AND ins.tgname='track_table_change' AND ins.tgenabled <> 'D'
 LEFT JOIN pg_trigger upd ON upd.tgrelid=a.table_id AND upd.tgname='track_value_change' AND upd.tgenabled <> 'D'
 WHERE ins.oid IS NULL OR (a.value_name IS NOT NULL AND (upd.oid IS NULL OR position(a.value_name IN pg_get_triggerdef(upd.oid))=0))`)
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
	rows.Close()
	if _, err := pool.Exec(ctx, `INSERT INTO replica.list_items (account_id,table_name,olist_id,list_item,list_revision)
 VALUES ($1,'orders',1,'{}',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	var resourceChanges, otherChanges, scanTriggers int
	if err := pool.QueryRow(ctx, `SELECT
  (SELECT count(*) FROM replica.change_count WHERE account_id=$1 AND table_name='orders'),
  (SELECT count(*) FROM replica.change_count WHERE account_id=$1 AND table_name='list_items'),
  (SELECT count(*) FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid
   WHERE c.relnamespace='replica'::regnamespace AND right(c.relname,5)='_scan'
    AND t.tgname IN ('track_table_change','track_value_change'))`, firstReplicaAccount).Scan(&resourceChanges, &otherChanges, &scanTriggers); err != nil {
		t.Fatal(err)
	}
	if resourceChanges != 1 || otherChanges != 0 || scanTriggers != 0 {
		t.Fatalf("after refresh: orders counters = %d, list_items counters = %d, scan change triggers = %d", resourceChanges, otherChanges, scanTriggers)
	}
}
