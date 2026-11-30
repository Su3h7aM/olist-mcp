// Package testsupport provides helpers shared by test packages.
package testsupport

import (
	"os"
	"testing"
)

// ContractPath returns the path that scripts/test verifies against the catalog pin.
func ContractPath(t testing.TB) string {
	t.Helper()
	path := os.Getenv("OLIST_SPEC")
	if path == "" {
		t.Skip("set OLIST_SPEC to the pinned contract or run scripts/test")
	}
	return path
}
