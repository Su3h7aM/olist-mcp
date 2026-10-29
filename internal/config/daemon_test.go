package config

import (
	"crypto/rand"
	"encoding/base64"
	"net"
	"strings"
	"testing"
)

// TestValidFillsOwnerAndTrustedProxy checks that the new daemon fields are
// validated and that the generated owner password and hash are usable.
func TestValidFillsOwnerAndTrustedProxy(t *testing.T) {
	password, hash, err := GenerateOwnerSecret()
	if err != nil {
		t.Fatalf("GenerateOwnerSecret: %v", err)
	}
	if len(password) < 32 || !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("generated secret looks wrong: %q %q", password, hash)
	}
	if _, _, err := parseSecret(hash); err != nil {
		t.Fatalf("generated hash does not parse: %v", err)
	}

	c := validConfig()
	c.OwnerPasswordHash = hash
	c.TrustProxyHeaders = true
	c.TrustedProxyCIDR = "10.0.0.0/8"
	if _, err := Parse(toJSON(t, c)); err != nil {
		t.Fatalf("Parse: %v", err)
	}
}

// TestOwnerHashRequired checks that a server cannot start without an owner
// password, so the admin pages are never reachable unauthenticated.
func TestOwnerHashRequired(t *testing.T) {
	c := validConfig()
	c.OwnerPasswordHash = ""
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "owner_password_hash: required") {
		t.Fatalf("Validate without owner hash: %v", err)
	}
}

// TestOwnerHashMustBeArgon2id rejects hashes that another algorithm produced,
// because the owner package only verifies argon2id.
func TestOwnerHashMustBeArgon2id(t *testing.T) {
	for _, bad := range []string{"plaintext", "$2y$10$abcdefghijklmnopqrstuv", "$argon2i$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA"} {
		c := validConfig()
		c.OwnerPasswordHash = bad
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "owner_password_hash") {
			t.Fatalf("Validate with %q: %v", bad, err)
		}
	}
}

// TestTrustedProxyRequiresCIDR checks the proxy allowlist is only meaningful
// with a parseable CIDR range.
func TestTrustedProxyRequiresCIDR(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"headers without cidr", func(c *Config) { c.TrustProxyHeaders = true }, "trusted_proxy_cidr"},
		{"cidr without headers", func(c *Config) { c.TrustedProxyCIDR = "10.0.0.0/8" }, "trusted_proxy_cidr"},
		{"bad cidr", func(c *Config) { c.TrustProxyHeaders = true; c.TrustedProxyCIDR = "10.0.0.1" }, "trusted_proxy_cidr"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, hash, err := GenerateOwnerSecret()
			if err != nil {
				t.Fatal(err)
			}
			c := validConfig()
			c.OwnerPasswordHash = hash
			tc.mutate(&c)
			if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate: %v", err)
			}
		})
	}
}

// TestPublicURLMustBeOrigin checks the public URL is an origin: the issuer, the
// audience and the redirect targets all derive from it.
func TestPublicURLMustBeOrigin(t *testing.T) {
	for _, bad := range []string{"https://olist.example.com/admin", "https://olist.example.com?a=b", "http://olist.example.com", "https://user@olist.example.com"} {
		c := validConfig()
		c.PublicURL = bad
		if err := c.Validate(); err == nil {
			t.Fatalf("Validate accepted public_url %q", bad)
		}
	}
}

// TestListenRejectsPublicBindWithoutProxy keeps the default safe: an address
// that is not loopback must be explicitly allowed.
func TestListenRejectsPublicBindWithoutProxy(t *testing.T) {
	c := validConfig()
	c.Listen = "0.0.0.0:8080"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "listen: ") {
		t.Fatalf("Validate: %v", err)
	}
	c.AllowPublicListen = true
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate with AllowPublicListen: %v", err)
	}
}

// TestGenerateOwnerSecretIsRandom makes sure two calls differ and both verify.
func TestGenerateOwnerSecretIsRandom(t *testing.T) {
	first, firstHash, err := GenerateOwnerSecret()
	if err != nil {
		t.Fatal(err)
	}
	second, secondHash, err := GenerateOwnerSecret()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || firstHash == secondHash {
		t.Fatal("GenerateOwnerSecret returned the same values twice")
	}
	for _, hash := range []string{firstHash, secondHash} {
		if _, _, err := parseSecret(hash); err != nil {
			t.Fatalf("parseSecret: %v", err)
		}
	}
	if raw, err := base64.RawURLEncoding.DecodeString(first); err != nil || len(raw) != 32 {
		t.Fatalf("password is not 32 random bytes: %v", err)
	}
	if _, err := rand.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
}

// TestLoopbackListenAccepts verifies the loopback forms the daemon allows.
func TestLoopbackListenAccepts(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", "localhost:8080"} {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		if !isLoopbackHost(host) {
			t.Fatalf("%s should be loopback", addr)
		}
	}
	for _, addr := range []string{"0.0.0.0:8080", ":8080", "10.1.2.3:8080"} {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		if isLoopbackHost(host) {
			t.Fatalf("%s should not be loopback", addr)
		}
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	_, hash, err := GenerateOwnerSecret()
	if err != nil {
		t.Fatal(err)
	}
	c := validConfig()
	c.OwnerPasswordHash = hash
	body := strings.Replace(string(toJSON(t, c)), `"listen"`, `"listen_typo"`, 1)
	if _, err := Parse([]byte(body)); err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("Parse: %v", err)
	}
}
