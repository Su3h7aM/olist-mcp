package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(path, []byte("postgres://localhost/test"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_DATABASE_URL_FILE", path)
	t.Setenv("GATEWAY_KEY_FILE", "/run/secrets/keyring")
	c, err := Load()
	if err != nil || c.APIURL != "https://api.tiny.com.br/public-api/v3" {
		t.Fatalf("Load: %+v %v", c, err)
	}
	t.Setenv("GATEWAY_TOKEN_URL", "https://user:password@example.com")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid URL")
	}
}
