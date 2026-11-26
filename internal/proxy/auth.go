package proxy

import (
	"context"
	"crypto/sha256"
	"net/url"
	"slices"
	"strings"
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

// OperationGrant is one catalog operation granted to a credential, with its
// fixed query filters.
type OperationGrant struct {
	OperationID  string
	Method       string
	FixedFilters map[string][]string
}

// Credential is the authenticated caller credential and its grants.
type Credential struct {
	ID            string
	Name          string
	TokenPrefix   string
	RatePerMinute int
	Accounts      map[string]struct{}
	Operations    map[string]OperationGrant
}

// AllowsAccount reports whether the credential is granted the account slug.
func (c *Credential) AllowsAccount(slug string) bool {
	if c == nil {
		return false
	}
	_, ok := c.Accounts[slug]
	return ok
}

// Operation returns the grant for the catalog operation ID, if any.
func (c *Credential) Operation(operationID string) (OperationGrant, bool) {
	if c == nil {
		return OperationGrant{}, false
	}
	grant, ok := c.Operations[operationID]
	return grant, ok
}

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

// applyFixedFilters refuses any caller query string that sets a fixed filter
// parameter, then appends all fixed filters to the query string.
func applyFixedFilters(rawQuery string, fixed map[string][]string) (string, *failure) {
	if len(fixed) == 0 {
		return rawQuery, nil
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", errQuery.because(err)
	}
	for name := range fixed {
		if values.Has(name) {
			return "", errFilterOverride.because(nil)
		}
	}
	for name, vals := range fixed {
		values[name] = slices.Clone(vals)
	}
	return values.Encode(), nil
}

func cloneFilters(in map[string][]string) map[string][]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string][]string, len(in))
	for k, v := range in {
		out[k] = slices.Clone(v)
	}
	return out
}
