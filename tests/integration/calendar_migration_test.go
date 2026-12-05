//go:build integration

package integration

import (
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestDropCalendarWindowsKeepsOtherJobs(t *testing.T) {
	pool := replicaDatabaseBefore(t, "062_drop_calendar_windows.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO jobs (kind,account_id,idempotency_key,payload) VALUES
 ('sync-orders-windows',$1,'sync-orders-windows','null'), ('sync-orders',$1,'sync-orders','null')`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var jobs, objects, triggers int
	err := pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM jobs WHERE kind='sync-orders'),
 (SELECT count(*) FROM pg_class WHERE relname IN ('replica_window_members','replica_window_coverage','replica_window_seen','replica_window_write_fences')),
 (SELECT count(*) FROM pg_trigger WHERE tgname='track_window_membership' AND NOT tgisinternal)`).Scan(&jobs, &objects, &triggers)
	if err != nil {
		t.Fatal(err)
	}
	if jobs != 1 || objects != 0 || triggers != 0 {
		t.Fatalf("jobs=%d, window tables=%d, window triggers=%d", jobs, objects, triggers)
	}
	var obsolete bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM jobs WHERE kind='sync-orders-windows')`).Scan(&obsolete); err != nil || obsolete {
		t.Fatalf("window job remains=%t: %v", obsolete, err)
	}
}
