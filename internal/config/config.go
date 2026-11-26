// Package config loads gateway configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/oauth"
)

const (
	defaultAPIURL           = "https://api.tiny.com.br/public-api/v3"
	defaultAuthorizationURL = "https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/auth"
	defaultTokenURL         = "https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/token"
)

// Config holds gateway settings.
type Config struct {
	// RedirectURL is the public OAuth callback URL.
	RedirectURL string
	// ListenAddr is the listen address of the internal API: the proxy, the
	// probes and the metrics (D0038).
	ListenAddr string
	// CallbackListenAddr is the listen address of the OAuth callback.
	CallbackListenAddr string
	// ServiceTokenFile holds the bearer token of the proxy callers. Only the
	// serve command needs it.
	ServiceTokenFile string
	// MetricsTokenFile holds the bearer token of the metrics. With no file, the
	// metrics are not served.
	MetricsTokenFile string
	// StateTTL is the lifetime of an authorization state.
	StateTTL time.Duration
	// PKCE enables the S256 code challenge.
	PKCE bool
	// DatabaseURL is the PostgreSQL connection string.
	DatabaseURL string
	// PoolMaxConns is the maximum number of database connections.
	PoolMaxConns int32
	// KeyFile is the path to the keyring file.
	KeyFile string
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

// Load reads and validates gateway settings.
func Load() (Config, error) {
	var c Config
	c.RedirectURL = value("GATEWAY_REDIRECT_URL", "http://127.0.0.1:8787/oauth/callback")
	c.ListenAddr = value("GATEWAY_LISTEN_ADDR", "127.0.0.1:8080")
	c.CallbackListenAddr = value("GATEWAY_CALLBACK_LISTEN_ADDR", "127.0.0.1:8787")
	c.ServiceTokenFile = os.Getenv("GATEWAY_SERVICE_TOKEN_FILE")
	c.MetricsTokenFile = os.Getenv("GATEWAY_METRICS_TOKEN_FILE")
	var err error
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
	c.KeyFile = os.Getenv("GATEWAY_KEY_FILE")
	c.APIURL = value("GATEWAY_API_URL", defaultAPIURL)
	c.AuthorizationURL = value("GATEWAY_AUTHORIZATION_URL", defaultAuthorizationURL)
	c.TokenURL = value("GATEWAY_TOKEN_URL", defaultTokenURL)
	path := os.Getenv("GATEWAY_DATABASE_URL_FILE")
	if path == "" {
		return Config{}, errors.New("GATEWAY_DATABASE_URL_FILE is required")
	}
	if c.DatabaseURL, err = ReadSecretFile(path); err != nil {
		return Config{}, fmt.Errorf("database URL file: %w", err)
	}
	for name, raw := range map[string]string{
		"GATEWAY_REDIRECT_URL":      c.RedirectURL,
		"GATEWAY_API_URL":           c.APIURL,
		"GATEWAY_AUTHORIZATION_URL": c.AuthorizationURL,
		"GATEWAY_TOKEN_URL":         c.TokenURL,
	} {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return Config{}, fmt.Errorf("%s must be an HTTP URL without credentials", name)
		}
	}
	u, _ := url.Parse(c.RedirectURL)
	if u.Path == "" || u.Path == "/" || u.RawQuery != "" || u.Fragment != "" {
		return Config{}, errors.New("GATEWAY_REDIRECT_URL must have a callback path and no query or fragment")
	}
	if c.Proxy, err = loadProxy(); err != nil {
		return Config{}, err
	}
	if c.Refresh, err = loadRefresh(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// ReadSecretFile returns the content of a secret file, without the white space
// around it. A file with no content is an error. The error never holds content
// of the file.
func ReadSecretFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read secret file: %w", err)
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" {
		return "", errors.New("the secret file is empty")
	}
	return secret, nil
}

func value(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
