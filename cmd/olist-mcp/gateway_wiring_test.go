package main

import (
	"context"
	"testing"
)

// TestDaemonWiresAgentReadsThroughTheGateway checks the composition that the
// sync-priority guarantee depends on: the MCP endpoint is built on a gateway
// with an on-demand reader for every account. Behaviour of each
// piece is covered in its own package; this guards against a missing link.
func TestDaemonWiresAgentReadsThroughTheGateway(t *testing.T) {
	fake := newFakeOlist(t, "code", "secret", testOrigin+"/oauth/olist/callback")
	d := startDaemonWith(t, fake.options)
	if d.app.gateway == nil {
		t.Fatal("the MCP endpoint has no gateway")
	}
	if _, ok := d.app.runtime.OnDemandReader("acc-a"); !ok {
		t.Fatal("the account has no agent-facing reader")
	}
	// The status line must render for a quiet account without panicking.
	d.app.logStatus()
}

func TestSyncStatusIsAccountScoped(t *testing.T) {
	fake := newFakeOlist(t, "code", "secret", testOrigin+"/oauth/olist/callback")
	d := startDaemonWith(t, fake.options)
	db := d.app.runtime.ReplicaWriter()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `INSERT INTO accounts(id) VALUES ('other')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sync_progress(account_id, endpoint, state, rows_done) VALUES ('acc-a', 'test-a', 'done', 3), ('other', 'test-b', 'error', 7)`); err != nil {
		t.Fatal(err)
	}
	got, err := d.app.syncStatus(ctx, "acc-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range got {
		if row.Endpoint == "test-b" {
			t.Fatal("another account's status was returned")
		}
		if row.Endpoint == "test-a" {
			if row.RowsDone != 3 {
				t.Fatalf("rows done = %d", row.RowsDone)
			}
			return
		}
	}
	t.Fatal("own account status missing")
}
