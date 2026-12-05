package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "GATEWAY_") {
			unsetForTest(t, name)
		}
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "GATEWAY_DATABASE_URL") {
		t.Fatal("expected a missing database URL error")
	}
	const dsn = "postgres://localhost/test"
	t.Setenv("GATEWAY_DATABASE_URL_FILE", secretFile(t, dsn+"\n"))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != dsn || c.APIURL != "https://api.tiny.com.br/public-api/v3" || !c.PKCE || c.StateTTL != 10*time.Minute ||
		c.PublicURL != "http://127.0.0.1:8787" || c.RedirectURL() != "http://127.0.0.1:8787/oauth/callback" ||
		c.ListenAddr != "127.0.0.1:8080" || c.CallbackListenAddr != "127.0.0.1:8787" || c.MetricsToken != "" ||
		c.AccessLogRetention != 90*24*time.Hour || c.EncryptionKeys != nil || c.PoolMaxConns != 16 || c.LogLevel != slog.LevelInfo {
		t.Fatal("invalid defaults")
	}
	for _, test := range []struct {
		name  string
		value string
	}{
		{"GATEWAY_LOG_LEVEL", "trace"},
		{"GATEWAY_LOG_LEVEL", "info+2"},
		{"GATEWAY_STATE_TTL", "0s"},
		{"GATEWAY_PKCE", "maybe"},
		{"GATEWAY_POOL_MAX_CONNS", "0"},
		{"GATEWAY_POOL_MAX_CONNS", "bad"},
		{"GATEWAY_PUBLIC_URL", "http://localhost?code=x"},
		{"GATEWAY_PUBLIC_URL", "http://localhost#fragment"},
		{"GATEWAY_TOKEN_URL", "https://fake-user:fake-password@example.test"},
		{"GATEWAY_ENCRYPTION_KEYS", "invalid"},
		{"GATEWAY_ACCESS_LOG_RETENTION", "0d"},
		{"GATEWAY_ACCESS_LOG_RETENTION", "-5m"},
		{"GATEWAY_ACCESS_LOG_RETENTION", "bad"},
	} {
		t.Run(test.name+"="+test.value, func(t *testing.T) {
			t.Setenv(test.name, test.value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), test.name) {
				t.Fatal("expected an error that names the variable")
			}
		})
	}
	unsetForTest(t, "GATEWAY_DATABASE_URL_FILE")
	for name, value := range map[string]string{
		"GATEWAY_DATABASE_URL":         dsn,
		"GATEWAY_PUBLIC_URL":           "https://web.example.test/prefix/",
		"GATEWAY_POOL_MAX_CONNS":       "24",
		"GATEWAY_PKCE":                 "false",
		"GATEWAY_STATE_TTL":            "5m",
		"GATEWAY_LISTEN_ADDR":          "127.0.0.1:9000",
		"GATEWAY_CALLBACK_LISTEN_ADDR": "127.0.0.1:9001",
		"GATEWAY_METRICS_TOKEN_FILE":   secretFile(t, "fake-metrics\n"),
		"GATEWAY_ENCRYPTION_KEYS":      "one:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"GATEWAY_ACCESS_LOG_RETENTION": "30d",
	} {
		t.Setenv(name, value)
	}
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != dsn || c.PKCE || c.StateTTL != 5*time.Minute || c.PoolMaxConns != 24 || c.ListenAddr != "127.0.0.1:9000" ||
		c.CallbackListenAddr != "127.0.0.1:9001" || c.MetricsToken != "fake-metrics" || c.AccessLogRetention != 30*24*time.Hour ||
		c.EncryptionKeys == nil || c.RedirectURL() != "https://web.example.test/prefix/oauth/callback" {
		t.Fatal("invalid overrides")
	}
}

func TestParseLogLevel(t *testing.T) {
	for raw, want := range map[string]slog.Level{
		"debug": slog.LevelDebug, "INFO": slog.LevelInfo, "warn": slog.LevelWarn, "Error": slog.LevelError,
	} {
		if got, err := parseLogLevel(raw); err != nil || got != want {
			t.Errorf("%q = %v, %v", raw, got, err)
		}
	}
}

func TestReadSecret(t *testing.T) {
	const name = "TEST_GATEWAY_SECRET"
	const fileName = name + "_FILE"
	const secret = "fake-secret"
	path := secretFile(t, "  "+secret+"\r\n")
	emptyPath := secretFile(t, " \n")
	missingPath := filepath.Join(t.TempDir(), "missing")
	for _, test := range []struct {
		label string
		env   map[string]string
		want  string
		fail  bool
	}{
		{label: "unset"},
		{label: "direct", env: map[string]string{name: secret}, want: secret},
		{label: "file", env: map[string]string{fileName: path}, want: secret},
		{label: "both", env: map[string]string{name: secret, fileName: path}, fail: true},
		{label: "both with an empty value", env: map[string]string{name: "", fileName: path}, fail: true},
		{label: "empty direct", env: map[string]string{name: " "}, fail: true},
		{label: "empty file", env: map[string]string{fileName: emptyPath}, fail: true},
		{label: "missing file", env: map[string]string{fileName: missingPath}, fail: true},
		{label: "empty file name", env: map[string]string{fileName: ""}, fail: true},
	} {
		t.Run(test.label, func(t *testing.T) {
			unsetForTest(t, name)
			unsetForTest(t, fileName)
			for name, value := range test.env {
				t.Setenv(name, value)
			}
			got, err := readSecret(name)
			if (err != nil) != test.fail || got != test.want {
				t.Fatal("unexpected secret or error")
			}
			if err != nil && (!strings.Contains(err.Error(), name) || strings.Contains(err.Error(), secret)) {
				t.Fatal("error must name the variable and omit the secret")
			}
		})
	}
}

func secretFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func unsetForTest(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}
