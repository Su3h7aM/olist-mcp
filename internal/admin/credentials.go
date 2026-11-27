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
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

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
	store CredentialStore
}

// NewCredentials creates a credential service backed by store.
func NewCredentials(store CredentialStore) *Credentials {
	return &Credentials{store: store}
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
// then replaces the credential's grants. An operation without AccountSlug
// applies to all supplied accounts. Without accounts it is stored unassigned.
func (c *Credentials) SetPermissions(ctx context.Context, id string, accountSlugs []string, operations []storage.OperationGrant) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("admin: credential ID is required")
	}
	slugs, err := normalizeSlugs(accountSlugs)
	if err != nil {
		return err
	}
	grants, err := validateOperations(slugs, operations)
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
	raw := make([]byte, policy.TokenRandomBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", [sha256.Size]byte{}, fmt.Errorf("admin: generate token: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	token = policy.TokenPrefix + encoded
	prefix = policy.ExtractTokenPrefix(token)
	hash = policy.HashToken(token)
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

func validateOperations(accounts []string, operations []storage.OperationGrant) ([]storage.OperationGrant, error) {
	type scope struct{ account, operation string }
	seen := make(map[scope]struct{}, len(operations))
	var out []storage.OperationGrant
	for _, grant := range operations {
		op, ok := catalog.ByID(grant.OperationID)
		if !ok {
			return nil, fmt.Errorf("admin: unknown catalog operation %q", grant.OperationID)
		}
		if op.Method != http.MethodGet {
			return nil, fmt.Errorf("admin: operation %q (%s) cannot be granted: only GET is allowed", op.ID, op.Method)
		}
		if !op.JSON {
			return nil, fmt.Errorf("admin: operation %q returns non-JSON and cannot be granted", op.ID)
		}
		if err := policy.ValidateParameters(op, grant.FixedFilters); err != nil {
			return nil, fmt.Errorf("admin: invalid fixed filters: %w", err)
		}
		slugs := accounts
		if grant.AccountSlug != "" {
			if _, ok := slices.BinarySearch(accounts, grant.AccountSlug); !ok {
				return nil, fmt.Errorf("admin: operation grant account %q is not selected", grant.AccountSlug)
			}
			slugs = []string{grant.AccountSlug}
		} else if len(slugs) == 0 {
			slugs = []string{""}
		}
		for _, slug := range slugs {
			key := scope{account: slug, operation: op.ID}
			if _, duplicate := seen[key]; duplicate {
				return nil, fmt.Errorf("admin: duplicate grant for operation %q and account %q", op.ID, slug)
			}
			seen[key] = struct{}{}
			out = append(out, storage.OperationGrant{
				AccountSlug: slug, OperationID: op.ID, Method: op.Method, FixedFilters: grant.FixedFilters,
			})
		}
	}
	return out, nil
}
