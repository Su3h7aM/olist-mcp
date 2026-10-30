// Package config loads and validates the server configuration.
//
// The file holds no secrets. Each account names a client-secret file, which
// Load checks only by path; the secret contents are never read here and
// never appear in errors.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Config is the top-level server configuration. Every field is required;
// nothing defaults to a listening or exposed state.
type Config struct {
	// Listen is the address the HTTP server binds.
	Listen string `json:"listen"`
	// PublicURL is the canonical https origin clients reach. The OAuth issuer,
	// the token audience and the Olist redirect URI all derive from it, so it
	// must not contain a path, query or fragment.
	PublicURL string `json:"public_url"`
	// DataDir holds the mirror and control databases. It must be absolute.
	DataDir string `json:"data_dir"`
	// OwnerPasswordHash is the argon2id PHC string for the single administrator.
	// Generate one with GenerateOwnerSecret; never store the password here.
	OwnerPasswordHash string `json:"owner_password_hash"`
	// TokenKeyFile holds the 32-byte key that encrypts stored Olist tokens. It
	// must live outside the data directory, so a database copy is useless alone.
	TokenKeyFile string `json:"token_key_file"`
	// SyncIntervalMinutes is how often each account's mirror is refreshed.
	SyncIntervalMinutes int `json:"sync_interval_minutes"`
	// TrustProxyHeaders makes the server read the client address from
	// X-Forwarded-For. Enable it only behind a proxy listed in TrustedProxyCIDR.
	TrustProxyHeaders bool `json:"trust_proxy_headers"`
	// TrustedProxyCIDR is the network the proxy connects from, for example
	// 10.0.0.0/8. Required when TrustProxyHeaders is set and refused otherwise.
	TrustedProxyCIDR string `json:"trusted_proxy_cidr"`
	// AllowPublicListen permits a listen address that is not loopback. Off by
	// default so a misconfiguration cannot expose the server directly.
	AllowPublicListen bool      `json:"allow_public_listen"`
	Accounts          []Account `json:"accounts"`
}

// Account describes one Olist account, an independent tenant.
type Account struct {
	ID               string `json:"id"`
	DisplayName      string `json:"display_name"`
	ClientID         string `json:"client_id"`
	ClientSecretFile string `json:"client_secret_file"`
	ReadsPerMinute   int    `json:"reads_per_minute"`
	// RateLimitPercent is the daemon's share of the advertised per-minute
	// limit. It is deprecated and ignored: the day/night schedule below
	// replaced the single share. It is still parsed so old configuration
	// files load, but it has no effect. ReadsPerMinute is optional: it is
	// only the fallback budget used before Olist's first quota report, and
	// defaults to defaultReadsPerMinute.
	RateLimitPercent int `json:"rate_limit_percent"`
	// RateLimitPercentDay is the daemon's background share of the advertised
	// per-minute limit from 06:00 to 18:00 in America/Sao_Paulo. It is
	// optional and defaults to defaultRateLimitPercentDay, and must be
	// between 10 and 60 when set. Agent-driven reads may use the fixed day
	// ceiling of 60 percent.
	RateLimitPercentDay int `json:"rate_limit_percent_day"`
	// RateLimitPercentNight is the daemon's background share of the
	// advertised per-minute limit from 18:00 to 06:00 in
	// America/Sao_Paulo. It is optional and defaults to
	// defaultRateLimitPercentNight, and must be between 10 and 90 when set.
	// Agent-driven reads may use the fixed night ceiling of 90 percent.
	RateLimitPercentNight int `json:"rate_limit_percent_night"`
}

const (
	// defaultReadsPerMinute applies when reads_per_minute is omitted.
	defaultReadsPerMinute = 60
	// defaultRateLimitPercentDay applies when rate_limit_percent_day is omitted.
	defaultRateLimitPercentDay = 50
	// defaultRateLimitPercentNight applies when rate_limit_percent_night is omitted.
	defaultRateLimitPercentNight = 80
)

var accountIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Load reads and validates the configuration file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return Parse(data)
}

// Parse validates configuration JSON. Unknown fields and trailing data are
// rejected so that misspelled keys fail loudly. All validation problems are
// reported together.
func Parse(data []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("parse config: unexpected data after the JSON object")
	}
	for i := range cfg.Accounts {
		if cfg.Accounts[i].ReadsPerMinute == 0 {
			cfg.Accounts[i].ReadsPerMinute = defaultReadsPerMinute
		}
		if cfg.Accounts[i].RateLimitPercentDay == 0 {
			cfg.Accounts[i].RateLimitPercentDay = defaultRateLimitPercentDay
		}
		if cfg.Accounts[i].RateLimitPercentNight == 0 {
			cfg.Accounts[i].RateLimitPercentNight = defaultRateLimitPercentNight
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Validate checks every field and returns all problems joined together.
func (c *Config) Validate() error {
	errs := append(c.ValidateReplica(), c.validateDaemon()...)
	return errors.Join(errs...)
}

// ValidateReplica checks only what the mirror needs: where to listen, the public
// origin, the data directory and the accounts. The daemon validates the rest of
// the configuration before it builds a runtime, so a caller that only mirrors
// data is not forced to supply owner credentials.
func (c *Config) ValidateReplica() []error {
	var errs []error

	if c.Listen == "" {
		errs = append(errs, errors.New("listen: required"))
	} else if host, _, err := net.SplitHostPort(c.Listen); err != nil {
		errs = append(errs, fmt.Errorf("listen: must be host:port: %v", err))
	} else if !c.AllowPublicListen && !isLoopbackHost(host) {
		errs = append(errs, errors.New("listen: must be a loopback address unless allow_public_listen is set"))
	}

	errs = append(errs, validatePublicURL(c.PublicURL)...)

	if strings.TrimSpace(c.DataDir) == "" {
		errs = append(errs, errors.New("data_dir: required"))
	}

	if len(c.Accounts) == 0 {
		errs = append(errs, errors.New("accounts: at least one account is required"))
	}
	seen := make(map[string]int, len(c.Accounts))
	for i := range c.Accounts {
		a := &c.Accounts[i]
		label := fmt.Sprintf("accounts[%d]", i)
		if a.ID != "" {
			label = fmt.Sprintf("accounts[%d] (%s)", i, a.ID)
		}
		errs = append(errs, validateAccount(label, a)...)
		if a.ID != "" && accountIDPattern.MatchString(a.ID) {
			if first, dup := seen[a.ID]; dup {
				errs = append(errs, fmt.Errorf("%s: id %q duplicates accounts[%d]", label, a.ID, first))
			} else {
				seen[a.ID] = i
			}
		}
	}

	return errs
}

// validateDaemon checks the fields only the long-running server needs: the owner
// password, the token key, the proxy trust and the sync cadence.
func (c *Config) validateDaemon() []error {
	var errs []error
	errs = append(errs, validateOwnerHash(c.OwnerPasswordHash)...)
	errs = append(errs, validateProxy(c.TrustProxyHeaders, c.TrustedProxyCIDR)...)

	if strings.TrimSpace(c.TokenKeyFile) == "" {
		errs = append(errs, errors.New("token_key_file: required"))
	} else if !filepath.IsAbs(c.TokenKeyFile) {
		errs = append(errs, errors.New("token_key_file: must be an absolute path"))
	} else if info, err := os.Stat(c.TokenKeyFile); err == nil && info.Mode().Perm()&0o077 != 0 {
		errs = append(errs, errors.New("token_key_file: must not be readable by group or other users"))
	}
	if c.SyncIntervalMinutes <= 0 {
		errs = append(errs, errors.New("sync_interval_minutes: must be positive"))
	} else if c.SyncIntervalMinutes > 24*60 {
		errs = append(errs, errors.New("sync_interval_minutes: must be at most 1440"))
	}
	return errs
}

func validatePublicURL(raw string) []error {
	if raw == "" {
		return []error{errors.New("public_url: required")}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return []error{fmt.Errorf("public_url: invalid URL: %v", err)}
	}
	var errs []error
	// https is required for a public host, but a loopback origin may use http: the
	// browser and the daemon then both live on this machine, and Olist accepts a
	// same-machine redirect URI. This is the documented local trial setup.
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		errs = append(errs, errors.New("public_url: scheme must be https, or http on a loopback host"))
	}
	if u.Host == "" || u.Hostname() == "" {
		errs = append(errs, errors.New("public_url: host is required"))
	}
	if u.User != nil {
		errs = append(errs, errors.New("public_url: must not contain user information"))
	}
	if u.RawQuery != "" || u.Fragment != "" {
		errs = append(errs, errors.New("public_url: must not contain a query or fragment"))
	}
	if u.Path != "" && u.Path != "/" {
		errs = append(errs, errors.New("public_url: must be an origin without a path; the OAuth issuer and redirect URI derive from it"))
	}
	return errs
}

func validateAccount(label string, a *Account) []error {
	var errs []error
	if a.ID == "" {
		errs = append(errs, fmt.Errorf("%s: id: required", label))
	} else if !accountIDPattern.MatchString(a.ID) {
		errs = append(errs, fmt.Errorf("%s: id: only ASCII letters, digits, '-' and '_' are allowed", label))
	}
	if strings.TrimSpace(a.DisplayName) == "" {
		errs = append(errs, fmt.Errorf("%s: display_name: required", label))
	}
	if a.ClientID == "" {
		errs = append(errs, fmt.Errorf("%s: client_id: required", label))
	}
	if a.ClientSecretFile == "" {
		errs = append(errs, fmt.Errorf("%s: client_secret_file: required", label))
	} else if !filepath.IsAbs(a.ClientSecretFile) {
		errs = append(errs, fmt.Errorf("%s: client_secret_file: must be an absolute path", label))
	}
	// ReadsPerMinute is optional: zero means the default. A negative budget
	// is never valid.
	if a.ReadsPerMinute < 0 {
		errs = append(errs, fmt.Errorf("%s: reads_per_minute: must be positive", label))
	}
	// rate_limit_percent is deprecated and ignored, so any value parses.
	if a.RateLimitPercentDay != 0 && (a.RateLimitPercentDay < 10 || a.RateLimitPercentDay > 60) {
		errs = append(errs, fmt.Errorf("%s: rate_limit_percent_day: must be between 10 and 60", label))
	}
	if a.RateLimitPercentNight != 0 && (a.RateLimitPercentNight < 10 || a.RateLimitPercentNight > 90) {
		errs = append(errs, fmt.Errorf("%s: rate_limit_percent_night: must be between 10 and 90", label))
	}
	return errs
}
