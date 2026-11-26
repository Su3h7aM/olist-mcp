// Package config loads gateway configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

const (
	defaultAPIURL           = "https://api.tiny.com.br/public-api/v3"
	defaultAuthorizationURL = "https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/auth"
	defaultTokenURL         = "https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/token"
)

// Config holds gateway settings.
type Config struct {
	// DatabaseURL is the PostgreSQL connection string.
	DatabaseURL string
	// KeyFile is the path to the keyring file.
	KeyFile string
	// APIURL is the Olist API endpoint.
	APIURL string
	// AuthorizationURL is the OAuth authorization endpoint.
	AuthorizationURL string
	// TokenURL is the OAuth token endpoint.
	TokenURL string
}

// Load reads and validates gateway settings.
func Load() (Config, error) {
	var c Config
	c.KeyFile = os.Getenv("GATEWAY_KEY_FILE")
	c.APIURL = value("GATEWAY_API_URL", defaultAPIURL)
	c.AuthorizationURL = value("GATEWAY_AUTHORIZATION_URL", defaultAuthorizationURL)
	c.TokenURL = value("GATEWAY_TOKEN_URL", defaultTokenURL)
	path := os.Getenv("GATEWAY_DATABASE_URL_FILE")
	if path == "" {
		return Config{}, errors.New("GATEWAY_DATABASE_URL_FILE is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read database URL file: %w", err)
	}
	c.DatabaseURL = strings.TrimSpace(string(data))
	if c.DatabaseURL == "" {
		return Config{}, errors.New("database URL file is empty")
	}
	for name, raw := range map[string]string{
		"GATEWAY_API_URL":           c.APIURL,
		"GATEWAY_AUTHORIZATION_URL": c.AuthorizationURL,
		"GATEWAY_TOKEN_URL":         c.TokenURL,
	} {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return Config{}, fmt.Errorf("%s must be an HTTP URL without credentials", name)
		}
	}
	return c, nil
}

func value(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
