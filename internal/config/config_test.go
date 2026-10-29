package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// testOwnerHash builds a valid argon2id PHC string once per test binary. Hashing
// is deliberately expensive, so the fixture shares one result.
func testOwnerHash() string {
	hashOnce.Do(func() {
		_, hash, err := GenerateOwnerSecret()
		if err != nil {
			panic(err)
		}
		hashValue = hash
	})
	return hashValue
}

var (
	hashOnce  sync.Once
	hashValue string
)

func validConfig() Config {
	hash := testOwnerHash()
	return Config{
		Listen:              "127.0.0.1:8080",
		PublicURL:           "https://olist.example.com",
		DataDir:             "/var/lib/olist-mcp",
		OwnerPasswordHash:   hash,
		TokenKeyFile:        "/run/secrets/token-key",
		SyncIntervalMinutes: 15,
		Accounts: []Account{
			{ID: "primary", DisplayName: "Primary", ClientID: "cid-1", ClientSecretFile: "/run/secrets/primary", ReadsPerMinute: 140, RateLimitPercentDay: 45, RateLimitPercentNight: 85},
			// retail_2 omits the rate fields to exercise the documented defaults.
			{ID: "retail_2", DisplayName: "Retail 2", ClientID: "cid-2", ClientSecretFile: "/run/secrets/retail_2"},
		},
	}
}

func toJSON(t *testing.T, c Config) []byte {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseValidMultiAccount(t *testing.T) {
	cfg, err := Parse(toJSON(t, validConfig()))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Listen != "127.0.0.1:8080" || cfg.PublicURL != "https://olist.example.com" || cfg.DataDir != "/var/lib/olist-mcp" {
		t.Fatalf("top-level fields = %+v", cfg)
	}
	if len(cfg.Accounts) != 2 {
		t.Fatalf("accounts = %d, want 2", len(cfg.Accounts))
	}
	if got := cfg.Accounts[0]; got.ReadsPerMinute != 140 || got.RateLimitPercentDay != 45 || got.RateLimitPercentNight != 85 {
		t.Fatalf("first account = %+v, want reads 140, day 45 and night 85", got)
	}
	// Omitted rate fields default: 60 reads per minute, day 50, night 80.
	if got := cfg.Accounts[1]; got.ID != "retail_2" || got.ReadsPerMinute != 60 || got.RateLimitPercentDay != 50 || got.RateLimitPercentNight != 80 || got.ClientSecretFile != "/run/secrets/retail_2" {
		t.Fatalf("second account = %+v", got)
	}
}

func TestParseAppliesRateDefaults(t *testing.T) {
	c := validConfig()
	c.Accounts[0].ReadsPerMinute = 0
	c.Accounts[0].RateLimitPercentDay = 0
	c.Accounts[0].RateLimitPercentNight = 0
	cfg, err := Parse(toJSON(t, c))
	if err != nil {
		t.Fatalf("Parse with omitted rate fields: %v", err)
	}
	if got := cfg.Accounts[0]; got.ReadsPerMinute != 60 || got.RateLimitPercentDay != 50 || got.RateLimitPercentNight != 80 {
		t.Fatalf("first account = %+v, want defaults 60, 50 and 80", got)
	}
}

func TestParseAcceptsRateLimitPercentRange(t *testing.T) {
	for _, percent := range []int{10, 50, 60} {
		c := validConfig()
		c.Accounts[0].RateLimitPercentDay = percent
		if _, err := Parse(toJSON(t, c)); err != nil {
			t.Errorf("Parse with rate_limit_percent_day %d: %v", percent, err)
		}
	}
	for _, percent := range []int{10, 80, 90} {
		c := validConfig()
		c.Accounts[0].RateLimitPercentNight = percent
		if _, err := Parse(toJSON(t, c)); err != nil {
			t.Errorf("Parse with rate_limit_percent_night %d: %v", percent, err)
		}
	}
}

func TestParseIgnoresLegacyRateLimitPercent(t *testing.T) {
	// The old single share is deprecated and has no effect, but old files
	// still load: the schedule below replaced it.
	c := validConfig()
	c.Accounts[0].RateLimitPercent = 5
	cfg, err := Parse(toJSON(t, c))
	if err != nil {
		t.Fatalf("Parse with legacy rate_limit_percent: %v", err)
	}
	if got := cfg.Accounts[0]; got.RateLimitPercentDay != 45 || got.RateLimitPercentNight != 85 {
		t.Fatalf("schedule = %+v, want day 45 and night 85 untouched by the legacy share", got)
	}
}

func TestParseAcceptsManyAccounts(t *testing.T) {
	c := validConfig()
	c.Accounts = nil
	for i := 0; i < 25; i++ {
		c.Accounts = append(c.Accounts, Account{
			ID:               fmt.Sprintf("acc-%02d", i),
			DisplayName:      "Account",
			ClientID:         "cid",
			ClientSecretFile: "/run/secrets/x",
			ReadsPerMinute:   60,
		})
	}
	if _, err := Parse(toJSON(t, c)); err != nil {
		t.Fatalf("Parse with 25 accounts: %v", err)
	}
}

func TestValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(c *Config)
		want   string
	}{
		{"missing listen", func(c *Config) { c.Listen = "" }, "listen: required"},
		{"listen without port", func(c *Config) { c.Listen = "127.0.0.1" }, "listen: must be host:port"},
		{"missing public_url", func(c *Config) { c.PublicURL = "" }, "public_url: required"},
		{"public_url http", func(c *Config) { c.PublicURL = "http://olist.example.com" }, "scheme must be https"},
		{"public_url no host", func(c *Config) { c.PublicURL = "https:///path" }, "host is required"},
		{"public_url with user", func(c *Config) { c.PublicURL = "https://user:pw@olist.example.com" }, "user information"},
		{"public_url with query", func(c *Config) { c.PublicURL = "https://olist.example.com/?x=1" }, "query or fragment"},
		{"public_url unparsable", func(c *Config) { c.PublicURL = "https://[::1" }, "invalid URL"},
		{"missing data_dir", func(c *Config) { c.DataDir = "  " }, "data_dir: required"},
		{"no accounts", func(c *Config) { c.Accounts = nil }, "at least one account"},
		{"missing account id", func(c *Config) { c.Accounts[0].ID = "" }, "id: required"},
		{"malformed account id space", func(c *Config) { c.Accounts[0].ID = "bad id" }, "only ASCII letters"},
		{"malformed account id dot", func(c *Config) { c.Accounts[0].ID = "a.b" }, "only ASCII letters"},
		{"non-ASCII account id", func(c *Config) { c.Accounts[0].ID = "conta-ção" }, "only ASCII letters"},
		{"duplicate account id", func(c *Config) { c.Accounts[1].ID = c.Accounts[0].ID }, "duplicates accounts[0]"},
		{"missing display_name", func(c *Config) { c.Accounts[0].DisplayName = " " }, "display_name: required"},
		{"missing client_id", func(c *Config) { c.Accounts[0].ClientID = "" }, "client_id: required"},
		{"missing client_secret_file", func(c *Config) { c.Accounts[0].ClientSecretFile = "" }, "client_secret_file: required"},
		{"relative client_secret_file", func(c *Config) { c.Accounts[0].ClientSecretFile = "secrets/primary" }, "must be an absolute path"},
		{"negative reads_per_minute", func(c *Config) { c.Accounts[0].ReadsPerMinute = -5 }, "reads_per_minute: must be positive"},
		{"rate_limit_percent_day too small", func(c *Config) { c.Accounts[0].RateLimitPercentDay = 9 }, "rate_limit_percent_day: must be between 10 and 60"},
		{"rate_limit_percent_day too large", func(c *Config) { c.Accounts[0].RateLimitPercentDay = 61 }, "rate_limit_percent_day: must be between 10 and 60"},
		{"rate_limit_percent_night too small", func(c *Config) { c.Accounts[0].RateLimitPercentNight = 9 }, "rate_limit_percent_night: must be between 10 and 90"},
		{"rate_limit_percent_night too large", func(c *Config) { c.Accounts[0].RateLimitPercentNight = 91 }, "rate_limit_percent_night: must be between 10 and 90"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validConfig()
			tc.mutate(&c)
			_, err := Parse(toJSON(t, c))
			if err == nil {
				t.Fatalf("Parse accepted invalid config; want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestValidationReportsAllProblemsTogether(t *testing.T) {
	c := Config{Accounts: []Account{{}}}
	err := c.Validate()
	if err == nil {
		t.Fatal("empty config accepted")
	}
	// reads_per_minute and rate_limit_percent are optional (zero means the
	// documented default), so a bare account reports no rate error.
	for _, want := range []string{"listen", "public_url", "data_dir", "id: required", "client_secret_file"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("combined error missing %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "reads_per_minute") || strings.Contains(err.Error(), "rate_limit_percent") {
		t.Fatalf("bare account reported a rate error: %v", err)
	}
}

func TestValidateAcceptsOmittedRateFields(t *testing.T) {
	c := validConfig()
	c.Accounts[0].ReadsPerMinute = 0
	c.Accounts[0].RateLimitPercentDay = 0
	c.Accounts[0].RateLimitPercentNight = 0
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate with omitted rate fields: %v", err)
	}
}

func TestParseRejectsUnknownFieldsAndTrailingData(t *testing.T) {
	valid := toJSON(t, validConfig())

	withUnknown := strings.Replace(string(valid), `"listen"`, `"listn_addr":"x","listen"`, 1)
	if _, err := Parse([]byte(withUnknown)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown field: err = %v", err)
	}

	trailing := string(valid) + ` {}`
	if _, err := Parse([]byte(trailing)); err == nil || !strings.Contains(err.Error(), "unexpected data") {
		t.Fatalf("trailing data: err = %v", err)
	}

	if _, err := Parse([]byte(`{"listen":`)); err == nil {
		t.Fatal("truncated JSON accepted")
	}
}

func TestLoadReadsFileWithoutReadingSecrets(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "primary.secret")
	const secretValue = "super-secret-value-do-not-leak"
	if err := os.WriteFile(secret, []byte(secretValue), 0o600); err != nil {
		t.Fatal(err)
	}

	c := validConfig()
	c.Accounts[0].ClientSecretFile = secret
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, toJSON(t, c), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Accounts[0].ClientSecretFile != secret {
		t.Fatalf("secret path = %q", cfg.Accounts[0].ClientSecretFile)
	}

	// A missing secret file is not an error at load time: only the path is checked.
	c.Accounts[0].ClientSecretFile = filepath.Join(dir, "does-not-exist")
	if _, err := Parse(toJSON(t, c)); err != nil {
		t.Fatalf("Parse with absent secret file: %v", err)
	}

	// Errors must not echo secret contents.
	c.Accounts[0].ClientSecretFile = secret
	c.Accounts[0].ReadsPerMinute = -1
	_, err = Load(writeTemp(t, c))
	if err == nil {
		t.Fatal("invalid config accepted")
	}
	if strings.Contains(err.Error(), secretValue) {
		t.Fatal("error leaked secret contents")
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.json")); err == nil {
		t.Fatal("missing file accepted")
	}
}

func writeTemp(t *testing.T, c Config) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, toJSON(t, c), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
