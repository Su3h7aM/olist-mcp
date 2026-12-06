//go:build integration

package integration

import (
	"testing"
)

func TestRejectedTokenRefresh(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	e.provider.revokeAccess("empresa_01")
	e.assertData(g.get("empresa_01", "/pedidos"), "empresa_01", "/pedidos")
	if got := e.provider.refreshCount(); got != 1 {
		t.Errorf("refresh calls = %d, want 1", got)
	}
}
