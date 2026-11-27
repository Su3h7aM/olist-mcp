package proxy

import (
	"context"
	"crypto/sha256"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

const (
	// TokenPrefix is the readable prefix of every gateway credential bearer token.
	TokenPrefix = "olgw_"
	// TokenRandomBytes is the number of random bytes in each generated token.
	TokenRandomBytes = 32
	// tokenPrefixDisplayChars is the number of encoded characters shown after TokenPrefix.
	tokenPrefixDisplayChars = 8
	// minPrefixExtractLen ensures short or non-gateway tokens never leak a prefix.
	minPrefixExtractLen = len(TokenPrefix) + 16
)

// HashToken returns the SHA-256 digest of a bearer token.
func HashToken(token string) [sha256.Size]byte {
	return sha256.Sum256([]byte(token))
}

// ExtractTokenPrefix returns the safe display prefix of a gateway token, or
// empty when the token does not match the gateway token format.
func ExtractTokenPrefix(token string) string {
	if !strings.HasPrefix(token, TokenPrefix) || len(token) < minPrefixExtractLen {
		return ""
	}
	return token[:len(TokenPrefix)+tokenPrefixDisplayChars]
}

type Credential = policy.Credential

type credentialKey struct{}

// WithCredential attaches an authenticated credential to ctx.
func WithCredential(ctx context.Context, cred *Credential) context.Context {
	return context.WithValue(ctx, credentialKey{}, cred)
}

// CredentialFromContext returns the credential attached to ctx, if any.
func CredentialFromContext(ctx context.Context) (*Credential, bool) {
	cred, ok := ctx.Value(credentialKey{}).(*Credential)
	return cred, ok && cred != nil
}
