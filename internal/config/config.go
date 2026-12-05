// Package config loads gateway configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/keyring"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
)

const (
	defaultAPIURL           = "https://api.tiny.com.br/public-api/v3"
	defaultAuthorizationURL = "https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/auth"
	defaultTokenURL         = "https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/token"
)

// Config holds gateway settings.
type Config struct {
	// LogLevel is the lowest level that "gateway serve" writes to the log.
	LogLevel slog.Level
	// PublicURL is the public base URL of the web listener.
	PublicURL string
	// ListenAddr is the listen address of the internal API: the proxy, the
	// probes and the metrics (D0038).
	ListenAddr string
	// CallbackListenAddr is the listen address of the OAuth callback.
	CallbackListenAddr string
	// MetricsToken holds the bearer token for metrics. An empty token disables metrics.
	MetricsToken string
	// AccessLogRetention is how long rows stay in access_log before purge (D0046).
	AccessLogRetention time.Duration
	// StateTTL is the lifetime of an authorization state.
	StateTTL time.Duration
	// PKCE enables the S256 code challenge.
	PKCE bool
	// DatabaseURL is the PostgreSQL connection string.
	DatabaseURL string
	// PoolMaxConns is the maximum number of database connections.
	PoolMaxConns int32
	// EncryptionKeys holds the keyring used to seal and open stored secrets.
	EncryptionKeys *keyring.Keyring
	// APIURL is the Olist API endpoint.
	APIURL string
	// AuthorizationURL is the OAuth authorization endpoint.
	AuthorizationURL string
	// TokenURL is the OAuth token endpoint.
	TokenURL string
	// Proxy holds the settings of the read proxy.
	Proxy Proxy
	// Refresh holds the settings of the token refresh.
	Refresh oauth.RefreshConfig
}

// RedirectURL returns the public OAuth callback URL.
func (c Config) RedirectURL() string {
	return strings.TrimRight(c.PublicURL, "/") + "/oauth/callback"
}

// Load reads and validates gateway settings.
func Load() (Config, error) {
	var c Config
	c.PublicURL = value("GATEWAY_PUBLIC_URL", "http://127.0.0.1:8787")
	c.ListenAddr = value("GATEWAY_LISTEN_ADDR", "127.0.0.1:8080")
	c.CallbackListenAddr = value("GATEWAY_CALLBACK_LISTEN_ADDR", "127.0.0.1:8787")
	var err error
	if c.LogLevel, err = parseLogLevel(value("GATEWAY_LOG_LEVEL", "info")); err != nil {
		return Config{}, errors.New("GATEWAY_LOG_LEVEL must be debug, info, warn or error")
	}
	c.StateTTL, err = time.ParseDuration(value("GATEWAY_STATE_TTL", "10m"))
	if err != nil || c.StateTTL <= 0 {
		return Config{}, errors.New("GATEWAY_STATE_TTL must be a positive duration")
	}
	c.PKCE, err = strconv.ParseBool(value("GATEWAY_PKCE", "true"))
	if err != nil {
		return Config{}, errors.New("GATEWAY_PKCE must be a boolean")
	}
	maxConns, parseErr := strconv.ParseInt(value("GATEWAY_POOL_MAX_CONNS", "16"), 10, 32)
	if parseErr != nil || maxConns < 1 {
		return Config{}, errors.New("GATEWAY_POOL_MAX_CONNS must be a positive integer")
	}
	c.PoolMaxConns = int32(maxConns)
	c.APIURL = value("GATEWAY_API_URL", defaultAPIURL)
	c.AuthorizationURL = value("GATEWAY_AUTHORIZATION_URL", defaultAuthorizationURL)
	c.TokenURL = value("GATEWAY_TOKEN_URL", defaultTokenURL)
	if c.DatabaseURL, err = readSecret("GATEWAY_DATABASE_URL"); err != nil {
		return Config{}, err
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("GATEWAY_DATABASE_URL or GATEWAY_DATABASE_URL_FILE is required")
	}
	keys, err := readSecret("GATEWAY_ENCRYPTION_KEYS")
	if err != nil {
		return Config{}, err
	}
	if keys != "" {
		if c.EncryptionKeys, err = keyring.Parse(keys); err != nil {
			return Config{}, fmt.Errorf("GATEWAY_ENCRYPTION_KEYS: %w", err)
		}
	}
	if c.MetricsToken, err = readSecret("GATEWAY_METRICS_TOKEN"); err != nil {
		return Config{}, err
	}
	c.AccessLogRetention, err = parseRetention(value("GATEWAY_ACCESS_LOG_RETENTION", "90d"))
	if err != nil {
		return Config{}, errors.New("GATEWAY_ACCESS_LOG_RETENTION must be a positive duration (for example 90d or 24h)")
	}
	for _, endpoint := range []struct {
		name string
		raw  string
	}{
		{"GATEWAY_PUBLIC_URL", c.PublicURL},
		{"GATEWAY_API_URL", c.APIURL},
		{"GATEWAY_AUTHORIZATION_URL", c.AuthorizationURL},
		{"GATEWAY_TOKEN_URL", c.TokenURL},
	} {
		u, err := url.Parse(endpoint.raw)
		if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return Config{}, fmt.Errorf("%s must be an HTTP URL without credentials", endpoint.name)
		}
	}
	if strings.ContainsAny(c.PublicURL, "?#") {
		return Config{}, errors.New("GATEWAY_PUBLIC_URL must have no query or fragment")
	}
	if c.Proxy, err = loadProxy(); err != nil {
		return Config{}, err
	}
	if c.Refresh, err = loadRefresh(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// readSecret reads one environment value or a file, and removes surrounding
// white space. An empty return value with no error means both variables are unset.
func readSecret(name string) (string, error) {
	secret, direct := os.LookupEnv(name)
	fileName := name + "_FILE"
	path, fromFile := os.LookupEnv(fileName)
	if direct && fromFile {
		return "", fmt.Errorf("set only one of %s and %s", name, fileName)
	}
	if fromFile {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("cannot read the file named by %s", fileName)
		}
		name = fileName
		secret = string(data)
	}
	secret = strings.TrimSpace(secret)
	if (direct || fromFile) && secret == "" {
		return "", fmt.Errorf("%s supplies an empty secret", name)
	}
	return secret, nil
}

func value(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// parseLogLevel accepts the four level names only, without the numeric offsets
// that slog also reads.
func parseLogLevel(raw string) (slog.Level, error) {
	for _, level := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
		if strings.EqualFold(raw, level.String()) {
			return level, nil
		}
	}
	return 0, errors.New("invalid log level")
}

func parseRetention(raw string) (time.Duration, error) {
	if strings.HasSuffix(raw, "d") {
		days, err := strconv.ParseInt(strings.TrimSuffix(raw, "d"), 10, 64)
		if err != nil || days <= 0 || days > 36500 {
			return 0, errors.New("invalid day count")
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, errors.New("invalid duration")
	}
	return d, nil
}
