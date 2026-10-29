package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters for the owner password. They follow the OWASP
// recommendation for interactive logins: 64 MiB, 3 iterations, 4 lanes.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

// GenerateOwnerSecret returns a random owner password and its argon2id hash, in
// the PHC string format the owner package verifies. Print the password once,
// give it to the administrator, and put only the hash in the configuration file.
func GenerateOwnerSecret() (password, hash string, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", err
	}
	password = base64.RawURLEncoding.EncodeToString(raw)
	salt := make([]byte, argonSaltLen)
	if _, err = rand.Read(salt); err != nil {
		return "", "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return password, fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// parseSecret parses the argon2id PHC string without verifying a password. It
// exists so configuration can reject a hash the owner package would refuse at
// startup, rather than at the first login attempt.
func parseSecret(hash string) ([]byte, []byte, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return nil, nil, errors.New("not an argon2id PHC string")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return nil, nil, errors.New("unsupported argon2 version")
	}
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return nil, nil, errors.New("invalid argon2 parameters")
	}
	if memory < 8*1024 || memory > 1024*1024 || time < 1 || time > 10 || threads < 1 || threads > 16 {
		return nil, nil, errors.New("argon2 parameters out of range")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return nil, nil, errors.New("invalid argon2 salt")
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) < 16 || len(key) > 64 {
		return nil, nil, errors.New("invalid argon2 key")
	}
	return salt, key, nil
}

// validateOwnerHash refuses an unparseable hash: a server without a usable owner
// password would expose the admin pages to nobody, and an administrator locked
// out of their own daemon is worse than a loud startup failure.
func validateOwnerHash(hash string) []error {
	if strings.TrimSpace(hash) == "" {
		return []error{errors.New("owner_password_hash: required; generate one with the olist-mcp -generate-owner-secret flag")}
	}
	if _, _, err := parseSecret(hash); err != nil {
		return []error{fmt.Errorf("owner_password_hash: %v", err)}
	}
	return nil
}

// validateProxy keeps the forwarded-header trust explicit: the allowlist only
// applies together with the switch, so a leftover CIDR cannot silently widen
// client-address trust.
func validateProxy(trust bool, cidr string) []error {
	trimmed := strings.TrimSpace(cidr)
	switch {
	case trust && trimmed == "":
		return []error{errors.New("trusted_proxy_cidr: required when trust_proxy_headers is set")}
	case !trust && trimmed != "":
		return []error{errors.New("trusted_proxy_cidr: set trust_proxy_headers to use it")}
	case trimmed == "":
		return nil
	}
	_, network, err := net.ParseCIDR(trimmed)
	if err != nil || network == nil {
		return []error{errors.New("trusted_proxy_cidr: must be a CIDR block, for example 10.0.0.0/8")}
	}
	return nil
}

// isLoopbackHost reports whether a listen host binds only the loopback
// interface. An empty host means every interface, which is not loopback.
func isLoopbackHost(host string) bool {
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// constantTimeEqual compares two secrets without leaking their contents.
func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
