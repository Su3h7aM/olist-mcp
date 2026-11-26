package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestOAuthSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(path, []byte("postgres://localhost/test"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_DATABASE_URL_FILE", path)
	c, err := Load()
	if err != nil || !c.PKCE || c.StateTTL != 10*time.Minute || c.ListenAddr != "127.0.0.1:8787" {
		t.Fatalf("invalid defaults: %+v %v", c, err)
	}
	for _, tc := range []struct{ name, value string }{{"GATEWAY_STATE_TTL", "0s"}, {"GATEWAY_PKCE", "maybe"}, {"GATEWAY_REDIRECT_URL", "http://localhost/"}, {"GATEWAY_REDIRECT_URL", "http://localhost/callback?code=x"}} {
		t.Run(tc.name+tc.value, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)
			if _, err := Load(); err == nil {
				t.Fatal("invalid setting accepted")
			}
		})
	}
	t.Setenv("GATEWAY_PKCE", "false")
	t.Setenv("GATEWAY_STATE_TTL", "5m")
	c, err = Load()
	if err != nil || c.PKCE || c.StateTTL != 5*time.Minute {
		t.Fatalf("invalid overrides: %+v %v", c, err)
	}
}
