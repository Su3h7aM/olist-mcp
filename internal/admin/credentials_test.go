package admin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type fakeCredentialStore struct {
	createdName   string
	createdPrefix string
	createdHash   [sha256.Size]byte
	list          []storage.Credential
	revokedID     string
	permID        string
	permAccounts  []string
	permOps       []storage.OperationGrant
	rateID        string
	rateValue     *int
}

func (f *fakeCredentialStore) CreateCredential(_ context.Context, name, tokenPrefix string, tokenHash [sha256.Size]byte) (storage.Credential, error) {
	f.createdName = name
	f.createdPrefix = tokenPrefix
	f.createdHash = tokenHash
	return storage.Credential{
		ID:          "cred-1",
		Name:        name,
		TokenPrefix: tokenPrefix,
		Status:      storage.CredentialStatusActive,
	}, nil
}

func (f *fakeCredentialStore) ListCredentials(_ context.Context) ([]storage.Credential, error) {
	return f.list, nil
}

func (f *fakeCredentialStore) RevokeCredential(_ context.Context, id string) error {
	f.revokedID = id
	return nil
}

func (f *fakeCredentialStore) SetCredentialPermissions(_ context.Context, id string, accountSlugs []string, operations []storage.OperationGrant) error {
	f.permID = id
	f.permAccounts = accountSlugs
	f.permOps = operations
	return nil
}

func (f *fakeCredentialStore) SetCredentialRate(_ context.Context, id string, ratePerMinute *int) error {
	f.rateID = id
	f.rateValue = ratePerMinute
	return nil
}

func TestCreateCredential(t *testing.T) {
	store := &fakeCredentialStore{}
	svc := NewCredentials(store)

	created, err := svc.Create(context.Background(), "  partner-collection  ")
	if err != nil {
		t.Fatal(err)
	}
	if store.createdName != "partner-collection" {
		t.Fatalf("name = %q, want partner-collection", store.createdName)
	}
	if !strings.HasPrefix(created.Token, policy.TokenPrefix) {
		t.Fatalf("token missing prefix: %q", created.Token)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(created.Token, policy.TokenPrefix))
	if err != nil || len(raw) < policy.TokenRandomBytes {
		t.Fatalf("decoded token bytes = %d, err = %v", len(raw), err)
	}
	if store.createdHash != policy.HashToken(created.Token) {
		t.Fatal("stored hash does not match token")
	}
	if store.createdPrefix != policy.ExtractTokenPrefix(created.Token) {
		t.Fatalf("prefix = %q, want %q", store.createdPrefix, policy.ExtractTokenPrefix(created.Token))
	}
	if _, err := svc.Create(context.Background(), "   "); err == nil {
		t.Fatal("blank name accepted")
	}
}

func TestExtractTokenPrefix(t *testing.T) {
	if got := policy.ExtractTokenPrefix("short"); got != "" {
		t.Fatalf("short token prefix = %q, want empty", got)
	}
	if got := policy.ExtractTokenPrefix("olgw_short"); got != "" {
		t.Fatalf("short gateway prefix = %q, want empty", got)
	}
	if got := policy.ExtractTokenPrefix("other_12345678901234567890"); got != "" {
		t.Fatalf("non-gateway prefix = %q, want empty", got)
	}
	token := "olgw_1234567890abcdef1234567890abcdef"
	if got := policy.ExtractTokenPrefix(token); got != "olgw_12345678" {
		t.Fatalf("gateway prefix = %q, want olgw_12345678", got)
	}
}

func TestSetPermissionsValidatesCatalog(t *testing.T) {
	store := &fakeCredentialStore{}
	svc := NewCredentials(store)

	// Find one write operation and one non-JSON GET operation from the catalog
	// without hard-coding names that might change if the spec updates.
	var writeOpID, nonJSONGetID string
	for _, op := range catalog.Operations() {
		if op.Method != http.MethodGet && writeOpID == "" {
			writeOpID = op.ID
		}
		if op.Method == http.MethodGet && !op.JSON && nonJSONGetID == "" {
			nonJSONGetID = op.ID
		}
	}
	if writeOpID == "" {
		t.Fatal("catalog has no write operation")
	}

	// Valid grant with enum fixed filter and array fixed filter.
	err := svc.SetPermissions(context.Background(), "cred-1", []string{"empresa_02", "empresa_01", "empresa_01"}, []storage.OperationGrant{
		{
			OperationID: "ListarContasReceberAction",
			FixedFilters: map[string][]string{
				"situacao":   {"atrasadas"},
				"marcadores": {"cobranca", "vip"},
			},
		},
	})
	if err != nil {
		t.Fatalf("valid permissions failed: %v", err)
	}
	if !reflect.DeepEqual(store.permAccounts, []string{"empresa_01", "empresa_02"}) {
		t.Fatalf("accounts = %v", store.permAccounts)
	}
	if len(store.permOps) != 2 || store.permOps[0].Method != http.MethodGet ||
		store.permOps[0].AccountSlug != "empresa_01" || store.permOps[1].AccountSlug != "empresa_02" {
		t.Fatalf("ops = %+v", store.permOps)
	}

	cases := []struct {
		name     string
		accounts []string
		ops      []storage.OperationGrant
	}{
		{
			name:     "invalid slug",
			accounts: []string{"Empresa-01"},
		},
		{
			name: "unknown operation",
			ops:  []storage.OperationGrant{{OperationID: "NoSuchOperation"}},
		},
		{
			name: "write operation refused",
			ops:  []storage.OperationGrant{{OperationID: writeOpID}},
		},
		{
			name: "duplicate operation refused",
			ops: []storage.OperationGrant{
				{OperationID: "ListarContasReceberAction"},
				{OperationID: "ListarContasReceberAction"},
			},
		},
		{
			name: "unknown filter parameter",
			ops: []storage.OperationGrant{{
				OperationID:  "ListarContasReceberAction",
				FixedFilters: map[string][]string{"naoExiste": {"1"}},
			}},
		},
		{
			name: "empty filter values",
			ops: []storage.OperationGrant{{
				OperationID:  "ListarContasReceberAction",
				FixedFilters: map[string][]string{"situacao": {}},
			}},
		},
		{
			name: "invalid enum value",
			ops: []storage.OperationGrant{{
				OperationID:  "ListarContasReceberAction",
				FixedFilters: map[string][]string{"situacao": {"invalida"}},
			}},
		},
		{
			name: "invalid integer value",
			ops: []storage.OperationGrant{{
				OperationID:  "ListarContasReceberAction",
				FixedFilters: map[string][]string{"limit": {"abc"}},
			}},
		},
		{
			name: "scalar parameter with multiple values",
			ops: []storage.OperationGrant{{
				OperationID:  "ListarContasReceberAction",
				FixedFilters: map[string][]string{"situacao": {"atrasadas", "aberto"}},
			}},
		},
	}
	if nonJSONGetID != "" {
		cases = append(cases, struct {
			name     string
			accounts []string
			ops      []storage.OperationGrant
		}{
			name: "non-JSON GET operation refused",
			ops:  []storage.OperationGrant{{OperationID: nonJSONGetID}},
		})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := svc.SetPermissions(context.Background(), "cred-1", tc.accounts, tc.ops); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestSetRateAndRevoke(t *testing.T) {
	store := &fakeCredentialStore{}
	svc := NewCredentials(store)

	zero := 0
	if err := svc.SetRate(context.Background(), "cred-1", &zero); err == nil {
		t.Fatal("zero rate accepted")
	}
	rpm := 15
	if err := svc.SetRate(context.Background(), "cred-1", &rpm); err != nil {
		t.Fatal(err)
	}
	if store.rateID != "cred-1" || store.rateValue == nil || *store.rateValue != 15 {
		t.Fatalf("rate = %q %v", store.rateID, store.rateValue)
	}
	if err := svc.SetRate(context.Background(), "cred-1", nil); err != nil {
		t.Fatal(err)
	}
	if store.rateValue != nil {
		t.Fatalf("rate not cleared: %v", store.rateValue)
	}

	if err := svc.Revoke(context.Background(), "cred-1"); err != nil {
		t.Fatal(err)
	}
	if store.revokedID != "cred-1" {
		t.Fatalf("revoked = %q", store.revokedID)
	}
}
