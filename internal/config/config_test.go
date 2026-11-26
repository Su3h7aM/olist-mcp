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
	if err != nil || !c.PKCE || c.StateTTL != 10*time.Minute || c.ListenAddr != "127.0.0.1:8080" || c.CallbackListenAddr != "127.0.0.1:8787" || c.ServiceTokenFile != "" || c.MetricsTokenFile != "" || c.PoolMaxConns != 16 {
		t.Fatalf("invalid defaults: %+v %v", c, err)
	}
	for _, tc := range []struct{ name, value string }{{"GATEWAY_STATE_TTL", "0s"}, {"GATEWAY_PKCE", "maybe"}, {"GATEWAY_POOL_MAX_CONNS", "0"}, {"GATEWAY_POOL_MAX_CONNS", "bad"}, {"GATEWAY_REDIRECT_URL", "http://localhost/"}, {"GATEWAY_REDIRECT_URL", "http://localhost/callback?code=x"}} {
		t.Run(tc.name+tc.value, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)
			if _, err := Load(); err == nil {
				t.Fatal("invalid setting accepted")
			}
		})
	}
	t.Setenv("GATEWAY_POOL_MAX_CONNS", "24")
	t.Setenv("GATEWAY_PKCE", "false")
	t.Setenv("GATEWAY_STATE_TTL", "5m")
	t.Setenv("GATEWAY_LISTEN_ADDR", "0.0.0.0:9000")
	t.Setenv("GATEWAY_CALLBACK_LISTEN_ADDR", "0.0.0.0:9001")
	t.Setenv("GATEWAY_SERVICE_TOKEN_FILE", "/run/secrets/service")
	t.Setenv("GATEWAY_METRICS_TOKEN_FILE", "/run/secrets/metrics")
	c, err = Load()
	if err != nil || c.PKCE || c.StateTTL != 5*time.Minute || c.ListenAddr != "0.0.0.0:9000" || c.CallbackListenAddr != "0.0.0.0:9001" ||
		c.ServiceTokenFile != "/run/secrets/service" || c.MetricsTokenFile != "/run/secrets/metrics" || c.PoolMaxConns != 24 {
		t.Fatalf("invalid overrides: %+v %v", c, err)
	}
}

func TestReadSecretFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	if err := os.WriteFile(path, []byte("  fake-secret\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadSecretFile(path); err != nil || got != "fake-secret" {
		t.Fatalf("ReadSecretFile = %q, %v", got, err)
	}
	if err := os.WriteFile(path, []byte(" \n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{path, filepath.Join(dir, "none")} {
		if _, err := ReadSecretFile(path); err == nil {
			t.Errorf("%s: no error", path)
		}
	}
}
