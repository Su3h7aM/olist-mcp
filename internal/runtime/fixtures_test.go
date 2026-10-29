package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/su3h7am/olist-mcp/internal/config"
)

// testOwnerHash returns a valid argon2id hash the configuration accepts.
func testOwnerHash(t *testing.T) string {
	t.Helper()
	_, hash, err := config.GenerateOwnerSecret()
	if err != nil {
		t.Fatalf("GenerateOwnerSecret: %v", err)
	}
	return hash
}

// testTokenKeyFile writes a 32-byte key file with owner-only permissions.
func testTokenKeyFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token-key")
	if err := os.WriteFile(path, []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
