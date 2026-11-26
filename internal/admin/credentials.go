// Package admin implements gateway administrative use cases.
package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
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

// CredentialStore is the persistence contract used by Credentials.
type CredentialStore interface {
	CreateCredential(ctx context.Context, name, tokenPrefix string, tokenHash [sha256.Size]byte) (storage.Credential, error)
	ListCredentials(ctx context.Context) ([]storage.Credential, error)
	RevokeCredential(ctx context.Context, id string) error
	SetCredentialPermissions(ctx context.Context, id string, accountSlugs []string, operations []storage.OperationGrant) error
	SetCredentialRate(ctx context.Context, id string, ratePerMinute *int) error
}

// CreatedCredential is returned once when a credential is created. Token is
// never stored or returned again.
type CreatedCredential struct {
	Credential storage.Credential
	Token      string
}

// Credentials implements credential management use cases (D0041, D0045).
type Credentials struct {
	store   CredentialStore
	catalog map[string]catalog.Operation
}

// NewCredentials creates a credential service backed by store.
func NewCredentials(store CredentialStore) *Credentials {
	ops := catalog.Operations()
	byID := make(map[string]catalog.Operation, len(ops))
	for _, op := range ops {
		byID[op.ID] = op
	}
	return &Credentials{
		store:   store,
		catalog: byID,
	}
}

// Create generates a new random credential token, persists its hash and prefix,
// and returns the plaintext token once.
func (c *Credentials) Create(ctx context.Context, name string) (CreatedCredential, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return CreatedCredential{}, errors.New("admin: credential name is required")
	}
	token, prefix, hash, err := generateToken()
	if err != nil {
		return CreatedCredential{}, err
	}
	cred, err := c.store.CreateCredential(ctx, name, prefix, hash)
	if err != nil {
		return CreatedCredential{}, err
	}
	return CreatedCredential{
		Credential: cred,
		Token:      token,
	}, nil
}

// List returns all credentials with their grants, without token hashes.
func (c *Credentials) List(ctx context.Context) ([]storage.Credential, error) {
	return c.store.ListCredentials(ctx)
}

// Revoke disables a credential so its bearer token is rejected.
func (c *Credentials) Revoke(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("admin: credential ID is required")
	}
	return c.store.RevokeCredential(ctx, id)
}

// SetPermissions validates accounts, catalog operations, and fixed filters,
// then replaces the credential's grants.
func (c *Credentials) SetPermissions(ctx context.Context, id string, accountSlugs []string, operations []storage.OperationGrant) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("admin: credential ID is required")
	}
	slugs, err := normalizeSlugs(accountSlugs)
	if err != nil {
		return err
	}
	grants, err := c.validateOperations(operations)
	if err != nil {
		return err
	}
	return c.store.SetCredentialPermissions(ctx, id, slugs, grants)
}

// SetRate sets or clears (when ratePerMinute is nil) the optional per-credential
// request rate per account.
func (c *Credentials) SetRate(ctx context.Context, id string, ratePerMinute *int) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("admin: credential ID is required")
	}
	if ratePerMinute != nil && *ratePerMinute < 1 {
		return errors.New("admin: rate per minute must be at least 1")
	}
	return c.store.SetCredentialRate(ctx, id, ratePerMinute)
}

func generateToken() (token, prefix string, hash [sha256.Size]byte, err error) {
	raw := make([]byte, TokenRandomBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", [sha256.Size]byte{}, fmt.Errorf("admin: generate token: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	token = TokenPrefix + encoded
	prefix = TokenPrefix + encoded[:tokenPrefixDisplayChars]
	hash = HashToken(token)
	return token, prefix, hash, nil
}

func normalizeSlugs(slugs []string) ([]string, error) {
	if len(slugs) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(slugs))
	out := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		if err := accounts.ValidateSlug(slug); err != nil {
			return nil, fmt.Errorf("admin: invalid account slug %q: %w", slug, err)
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}
		out = append(out, slug)
	}
	slices.Sort(out)
	return out, nil
}

func (c *Credentials) validateOperations(operations []storage.OperationGrant) ([]storage.OperationGrant, error) {
	if len(operations) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(operations))
	out := make([]storage.OperationGrant, 0, len(operations))
	for _, grant := range operations {
		op, ok := c.catalog[grant.OperationID]
		if !ok {
			return nil, fmt.Errorf("admin: unknown catalog operation %q", grant.OperationID)
		}
		if op.Method != http.MethodGet {
			return nil, fmt.Errorf("admin: operation %q (%s) cannot be granted: only GET is allowed", op.ID, op.Method)
		}
		if !op.JSON {
			return nil, fmt.Errorf("admin: operation %q returns non-JSON and cannot be granted", op.ID)
		}
		if _, dup := seen[op.ID]; dup {
			return nil, fmt.Errorf("admin: duplicate operation grant %q", op.ID)
		}
		seen[op.ID] = struct{}{}

		filters, err := validateFixedFilters(op, grant.FixedFilters)
		if err != nil {
			return nil, err
		}
		out = append(out, storage.OperationGrant{
			OperationID:  op.ID,
			Method:       op.Method,
			FixedFilters: filters,
		})
	}
	slices.SortFunc(out, func(a, b storage.OperationGrant) int {
		return strings.Compare(a.OperationID, b.OperationID)
	})
	return out, nil
}

func validateFixedFilters(op catalog.Operation, filters map[string][]string) (map[string][]string, error) {
	if len(filters) == 0 {
		return nil, nil
	}
	out := make(map[string][]string, len(filters))
	for name, values := range filters {
		param, ok := op.QueryParameter(name)
		if !ok {
			return nil, fmt.Errorf("admin: operation %q has no query parameter %q", op.ID, name)
		}
		if len(values) == 0 {
			return nil, fmt.Errorf("admin: fixed filter %q on %q requires at least one value", name, op.ID)
		}
		if !param.Array && len(values) > 1 {
			return nil, fmt.Errorf("admin: query parameter %q on %q does not accept multiple values", name, op.ID)
		}
		cloned := make([]string, len(values))
		for i, v := range values {
			if !param.Valid(v) {
				return nil, fmt.Errorf("admin: invalid value %q for parameter %q on %q", v, name, op.ID)
			}
			cloned[i] = v
		}
		out[name] = cloned
	}
	return out, nil
}
