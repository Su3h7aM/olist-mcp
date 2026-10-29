package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/su3h7am/olist-mcp/internal/config"
)

// TestRunRejectsPartialDaemonConfig checks that the daemon refuses to start when
// the owner password, token key or sync cadence is missing, so the admin pages
// are never reachable without authentication.
func TestRunRejectsPartialDaemonConfig(t *testing.T) {
	base := func() *config.Config {
		return &config.Config{
			Listen:              "127.0.0.1:0",
			PublicURL:           "https://olist.example.com",
			DataDir:             t.TempDir(),
			OwnerPasswordHash:   testOwnerHash(t),
			TokenKeyFile:        testTokenKey(t),
			SyncIntervalMinutes: 15,
			Accounts: []config.Account{{
				ID: "acc-a", DisplayName: "A", ClientID: "cid",
				ClientSecretFile: testSecretFile(t), ReadsPerMinute: 30,
			}},
		}
	}
	cases := map[string]func(*config.Config){
		"no owner hash":     func(c *config.Config) { c.OwnerPasswordHash = "" },
		"no token key file": func(c *config.Config) { c.TokenKeyFile = "" },
		"no sync interval":  func(c *config.Config) { c.SyncIntervalMinutes = 0 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := base()
			mutate(cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("invalid daemon configuration accepted")
			}
			if err := run(context.Background(), cfg); err == nil {
				t.Fatal("run accepted an invalid configuration")
			}
		})
	}
}

// TestRunRefusesShortTokenKey checks the encryption key length is enforced when
// the key file exists but holds the wrong amount of data.
func TestRunRefusesShortTokenKey(t *testing.T) {
	cfg := &config.Config{
		Listen:              "127.0.0.1:0",
		PublicURL:           "https://olist.example.com",
		DataDir:             t.TempDir(),
		OwnerPasswordHash:   testOwnerHash(t),
		TokenKeyFile:        writeFile(t, "short-key", 0o600),
		SyncIntervalMinutes: 15,
		Accounts: []config.Account{{
			ID: "acc-a", DisplayName: "A", ClientID: "cid",
			ClientSecretFile: testSecretFile(t), ReadsPerMinute: 30,
		}},
	}
	if err := run(context.Background(), cfg); err == nil {
		t.Fatal("run accepted a short token key")
	} else if strings.Contains(err.Error(), "short-key") {
		t.Fatalf("error leaked the key path: %v", err)
	}

	// A key path that does not exist passes configuration validation, because
	// only the daemon reads the file. run must still refuse to start.
	cfg.TokenKeyFile = filepath.Join(t.TempDir(), "absent")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := run(context.Background(), cfg); err == nil {
		t.Fatal("run accepted a missing key file")
	}
}

// TestGenerateHelpersProduceUsableSecrets covers the two flags an operator runs
// before the first start.
func TestGenerateHelpersProduceUsableSecrets(t *testing.T) {
	password, hash, err := config.GenerateOwnerSecret()
	if err != nil {
		t.Fatal(err)
	}
	if password == "" || !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("GenerateOwnerSecret = %q, %q", password, hash)
	}
	key, encoded, err := newTokenKey()
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != tokenKeyBytes || encoded == "" {
		t.Fatalf("newTokenKey = %d bytes, %q", len(key), encoded)
	}
	path := writeFile(t, encoded, 0o600)
	loaded, err := readTokenKey(path)
	if err != nil {
		t.Fatalf("readTokenKey: %v", err)
	}
	if string(loaded) != string(key) {
		t.Fatal("round trip changed the key")
	}
}

// TestReadTokenKeyAcceptsRawBytes covers a key file produced by hand.
func TestReadTokenKeyAcceptsRawBytes(t *testing.T) {
	raw := strings.Repeat("a", tokenKeyBytes)
	loaded, err := readTokenKey(writeFile(t, raw, 0o600))
	if err != nil {
		t.Fatalf("readTokenKey: %v", err)
	}
	if string(loaded) != raw {
		t.Fatal("raw key was altered")
	}
	if _, err := readTokenKey(writeFile(t, "too-short", 0o600)); err == nil {
		t.Fatal("short key accepted")
	}
}

// TestSecurityHeadersApplyToEveryResponse checks the headers are unconditional,
// including on a 404.
func TestSecurityHeadersApplyToEveryResponse(t *testing.T) {
	h := securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("missing HSTS header")
	}
}

// TestTrustForwardedOnlyFromProxy checks a client cannot pick its own address by
// sending the header from an untrusted peer, and that a trusted peer's header is
// applied.
func TestTrustForwardedOnlyFromProxy(t *testing.T) {
	seen := make(chan string, 2)
	handler := trustForwarded(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.RemoteAddr
	}), "10.0.0.0/8")

	untrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	untrusted.RemoteAddr = "203.0.113.9:1234"
	untrusted.Header.Set("X-Forwarded-For", "198.51.100.7")
	handler.ServeHTTP(httptest.NewRecorder(), untrusted)
	if got := <-seen; got != "203.0.113.9:1234" {
		t.Fatalf("untrusted peer address was rewritten to %q", got)
	}

	trusted := httptest.NewRequest(http.MethodGet, "/", nil)
	trusted.RemoteAddr = "10.1.2.3:5555"
	trusted.Header.Set("X-Forwarded-For", "198.51.100.7")
	handler.ServeHTTP(httptest.NewRecorder(), trusted)
	if got := <-seen; !strings.HasPrefix(got, "198.51.100.7:") {
		t.Fatalf("trusted peer address = %q", got)
	}

	// A nonsense value from the proxy is ignored rather than trusted.
	broken := httptest.NewRequest(http.MethodGet, "/", nil)
	broken.RemoteAddr = "10.1.2.3:5555"
	broken.Header.Set("X-Forwarded-For", "not-an-ip")
	handler.ServeHTTP(httptest.NewRecorder(), broken)
	if got := <-seen; got != "10.1.2.3:5555" {
		t.Fatalf("malformed header produced %q", got)
	}
}
