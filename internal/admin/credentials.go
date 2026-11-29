// Package admin implements gateway administrative use cases.
package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// CredentialStore is the persistence contract used by Credentials.
type CredentialStore interface {
	CreateCredential(ctx context.Context, name, tokenPrefix string, tokenHash [sha256.Size]byte, event storage.AuditEvent) (storage.Credential, error)
	GetCredential(ctx context.Context, id string) (storage.Credential, error)
	ListCredentials(ctx context.Context) ([]storage.Credential, error)
	RevokeCredential(ctx context.Context, id string, event storage.AuditEvent) error
	SetCredentialPermissions(ctx context.Context, id string, accountSlugs []string, operations []storage.OperationGrant, event storage.AuditEvent) error
	SetCredentialAccountPermissions(ctx context.Context, id string, accountSlugs []string, operations []storage.OperationGrant, reviewed []string, event storage.AuditEvent) error
	RemoveCredentialAccount(ctx context.Context, id, accountSlug string, event storage.AuditEvent) error
	SetCredentialRate(ctx context.Context, id string, ratePerMinute *int, event storage.AuditEvent) error
}

// ErrCredentialRevoked refuses a change of a revoked credential.
var ErrCredentialRevoked = storage.ErrCredentialRevoked

// MissingCredentialName and RateRule are the texts of the credential forms.
const (
	MissingCredentialName = "Enter a credential name."
	RateRule              = "Enter a whole number, 1 or more, or leave it empty for no limit."
)

// maxRate is the largest rate that the database column holds.
const maxRate = math.MaxInt32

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
// and returns the plaintext token once. The credential has no permission.
func (c *Credentials) Create(ctx context.Context, actor Actor, name string) (CreatedCredential, error) {
	name, err := formText("name", name, MaxNameLength, MissingCredentialName)
	if err != nil {
		return CreatedCredential{}, err
	}
	token, prefix, hash, err := generateToken()
	if err != nil {
		return CreatedCredential{}, err
	}
	cred, err := c.store.CreateCredential(ctx, name, prefix, hash, actor.audit("credential.create"))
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

// Get returns one credential with its grants. The error is storage.ErrNotFound
// when there is none.
func (c *Credentials) Get(ctx context.Context, id string) (storage.Credential, error) {
	if err := requireID(id); err != nil {
		return storage.Credential{}, err
	}
	return c.store.GetCredential(ctx, id)
}

// Revoke disables a credential so its bearer token is rejected.
func (c *Credentials) Revoke(ctx context.Context, actor Actor, id string) error {
	if err := requireID(id); err != nil {
		return err
	}
	return c.store.RevokeCredential(ctx, id, actor.audit("credential.revoke"))
}

// SetPermissions validates accounts, catalog operations, and fixed filters,
// then replaces the credential's grants. An operation without AccountSlug
// applies to all supplied accounts. Without accounts it is stored unassigned.
func (c *Credentials) SetPermissions(ctx context.Context, actor Actor, id string, accountSlugs []string, operations []storage.OperationGrant) error {
	if err := requireID(id); err != nil {
		return err
	}
	slugs, err := normalizeSlugs(accountSlugs)
	if err != nil {
		return err
	}
	grants, err := validateOperations(slugs, operations)
	if err != nil {
		return err
	}
	return c.store.SetCredentialPermissions(ctx, id, slugs, grants, actor.audit("credential.permissions"))
}

// Grant sets the operations of the drafted accounts to the drafted ones, with
// their fixed filters. Other accounts keep their grants. An invalid draft is a
// FormError. A sensitive change waits for the operator: the error is a
// *ConfirmationError until the draft holds the token of its plan.
func (c *Credentials) Grant(ctx context.Context, actor Actor, id string, draft PermissionDraft) error {
	if err := requireID(id); err != nil {
		return err
	}
	slugs, err := normalizeSlugs(draft.Accounts)
	if err != nil {
		return FormError{FieldAccounts, "Choose accounts from the list."}
	}
	if len(slugs) == 0 {
		return FormError{FieldAccounts, "Choose at least one account."}
	}
	operations, err := draft.Grants()
	if err != nil {
		return err
	}
	if len(operations) == 0 {
		return FormError{FieldOperations, "Choose at least one operation."}
	}
	grants, err := validateOperations(slugs, operations)
	if err != nil {
		return err
	}
	plan, err := c.plan(ctx, id, slugs, operations, draft.Loaded)
	if err != nil {
		return err
	}
	reviewed := draft.ReviewedFilters
	switch {
	case draft.Confirmed == plan.Token:
		reviewed = append(slices.Clone(reviewed), plan.filterRevisions(id)...)
	case plan.NeedsConfirmation():
		return &ConfirmationError{plan}
	}
	err = c.store.SetCredentialAccountPermissions(ctx, id, slugs, grants, reviewed, actor.audit("credential.permissions"))
	if !errors.Is(err, storage.ErrUnreviewedFixedFilter) {
		return err
	}
	// The store found a change of a filter that nobody showed, for example one
	// saved after the plan. The operator confirms the plan of the grants as they
	// are now.
	if plan, err = c.plan(ctx, id, slugs, operations, draft.Loaded); err != nil {
		return err
	}
	return &ConfirmationError{plan}
}

// plan reads the credential and compares its grants with the drafted ones.
func (c *Credentials) plan(ctx context.Context, id string, slugs []string, operations []storage.OperationGrant, loaded []string) (SavePlan, error) {
	credential, err := c.store.GetCredential(ctx, id)
	switch {
	case err != nil:
		return SavePlan{}, err
	case credential.Status == storage.CredentialStatusRevoked:
		return SavePlan{}, ErrCredentialRevoked
	}
	return planSave(credential, slugs, operations, loaded), nil
}

// RemoveAccount takes all access to one account away from a credential.
func (c *Credentials) RemoveAccount(ctx context.Context, actor Actor, id, slug string) error {
	if err := requireID(id); err != nil {
		return err
	}
	if err := validateSlug(slug); err != nil {
		return err
	}
	return c.store.RemoveCredentialAccount(ctx, id, slug, actor.audit("credential.account_remove"))
}

// ParseRate reads the rate field of a form. An empty field means no limit.
func ParseRate(text string) (*int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	rate, err := strconv.Atoi(text)
	if err != nil || rate < 1 || rate > maxRate {
		return nil, FormError{"rate", RateRule}
	}
	return &rate, nil
}

// SetRate sets or clears (when ratePerMinute is nil) the optional per-credential
// request rate per account.
func (c *Credentials) SetRate(ctx context.Context, actor Actor, id string, ratePerMinute *int) error {
	if err := requireID(id); err != nil {
		return err
	}
	if ratePerMinute != nil && (*ratePerMinute < 1 || *ratePerMinute > maxRate) {
		return FormError{"rate", RateRule}
	}
	return c.store.SetCredentialRate(ctx, id, ratePerMinute, actor.audit("credential.rate"))
}

func requireID(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("admin: credential ID is required")
	}
	return nil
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
		if reason := Ungrantable(op); reason != "" {
			return nil, fmt.Errorf("admin: operation %q (%s) cannot be granted: %s", op.ID, op.Method, reason)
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
