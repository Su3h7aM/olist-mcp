package main

import "testing"

// TestDaemonWiresAgentReadsThroughTheGateway checks the composition that the
// sync-priority guarantee depends on: the MCP endpoint is built on a gateway
// with an on-demand reader for every account, and the registry the dashboard
// and status line read is the one the runtime reports to. Behaviour of each
// piece is covered in its own package; this guards against a missing link.
func TestDaemonWiresAgentReadsThroughTheGateway(t *testing.T) {
	fake := newFakeOlist(t, "code", "secret", testOrigin+"/oauth/olist/callback")
	d := startDaemonWith(t, fake.options)
	if d.app.gateway == nil {
		t.Fatal("the MCP endpoint has no gateway")
	}
	if d.app.events == nil || d.app.events != d.app.runtime.Events() {
		t.Fatal("the daemon and the runtime report to different registries")
	}
	if _, ok := d.app.runtime.OnDemandReader("acc-a"); !ok {
		t.Fatal("the account has no agent-facing reader")
	}
	// The status line must render for a quiet account without panicking.
	d.app.logStatus()
}
