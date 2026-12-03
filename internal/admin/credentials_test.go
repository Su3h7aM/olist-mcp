package admin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/netip"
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
	permOps       []storage.ModuleGrant
	scoped        bool
	removed       string
	rateID        string
	rateValue     *int
	events        []storage.AuditEvent
}

func (f *fakeCredentialStore) CreateCredential(_ context.Context, name, tokenPrefix string, tokenHash [sha256.Size]byte, event storage.AuditEvent) (storage.Credential, error) {
	f.createdName = name
	f.createdPrefix = tokenPrefix
	f.createdHash = tokenHash
	f.events = append(f.events, event)
	return storage.Credential{
		ID:          "cred-1",
		Name:        name,
		TokenPrefix: tokenPrefix,
		Status:      storage.CredentialStatusActive,
	}, nil
}

func (f *fakeCredentialStore) GetCredential(_ context.Context, id string) (storage.Credential, error) {
	for _, credential := range f.list {
		if credential.ID == id {
			return credential, nil
		}
	}
	return storage.Credential{}, storage.ErrNotFound
}

func (f *fakeCredentialStore) ListCredentials(_ context.Context) ([]storage.Credential, error) {
	return f.list, nil
}

func (f *fakeCredentialStore) RevokeCredential(_ context.Context, id string, event storage.AuditEvent) error {
	f.revokedID = id
	f.events = append(f.events, event)
	return nil
}

func (f *fakeCredentialStore) SetCredentialPermissions(_ context.Context, id string, accountSlugs []string, operations []storage.ModuleGrant, event storage.AuditEvent) error {
	f.permID, f.permAccounts, f.permOps, f.scoped = id, accountSlugs, operations, false
	f.events = append(f.events, event)
	return nil
}

func (f *fakeCredentialStore) SetCredentialAccountPermissions(_ context.Context, id string, accountSlugs []string, operations []storage.ModuleGrant, _ []string, event storage.AuditEvent) error {
	f.permID, f.permAccounts, f.permOps, f.scoped = id, accountSlugs, operations, true
	f.events = append(f.events, event)
	return nil
}

func (f *fakeCredentialStore) RemoveCredentialAccount(_ context.Context, _, slug string, event storage.AuditEvent) error {
	f.removed = slug
	f.events = append(f.events, event)
	return nil
}

func (f *fakeCredentialStore) SetCredentialRate(_ context.Context, id string, ratePerMinute *int, event storage.AuditEvent) error {
	f.rateID = id
	f.rateValue = ratePerMinute
	f.events = append(f.events, event)
	return nil
}

var testActor = Actor{ID: "user-1", ClientIP: netip.MustParseAddr("192.0.2.1")}

func TestCreateCredential(t *testing.T) {
	store := &fakeCredentialStore{}
	svc := NewCredentials(store)

	created, err := svc.Create(context.Background(), testActor, "  partner-collection  ")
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
	if _, err := svc.Create(context.Background(), testActor, "   "); err == nil {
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
	ctx := t.Context()
	grant := func(operation, name string, values ...string) storage.ModuleGrant {
		return storage.ModuleGrant{Module: "receivables", Level: catalog.Read, FixedFilters: map[string]map[string][]string{operation: {name: values}}}
	}
	valid := storage.ModuleGrant{Module: "receivables", Level: catalog.Read, FixedFilters: map[string]map[string][]string{
		receivables: {"situacao": {"atrasadas"}, "marcadores": {"cobranca", "vip"}},
	}}
	accounts := []string{"empresa_02", "empresa_01", "empresa_01"}
	if err := svc.SetPermissions(ctx, testActor, "cred-1", accounts, []storage.ModuleGrant{valid}); err != nil {
		t.Fatalf("valid permissions failed: %v", err)
	}
	if !reflect.DeepEqual(store.permAccounts, []string{"empresa_01", "empresa_02"}) {
		t.Fatalf("accounts = %v", store.permAccounts)
	}
	if len(store.permOps) != 2 || store.permOps[0].Level != catalog.Read ||
		store.permOps[0].AccountSlug != "empresa_01" || store.permOps[1].AccountSlug != "empresa_02" {
		t.Fatalf("grants = %+v", store.permOps)
	}
	for name, grants := range map[string][]storage.ModuleGrant{
		"unknown module":              {{Module: "missing", Level: catalog.Read}},
		"unsupported write":           {{Module: "deposits", Level: catalog.InsertEdit}},
		"absent capability":           {{Module: "receivables", Level: catalog.Delete}},
		"two levels of a module":      {valid, {Module: "receivables", Level: catalog.InsertEdit}},
		"outside scope":               {grant("ListarPedidosAction", "limit", "1")},
		"unknown filter":              {grant(receivables, "naoExiste", "1")},
		"empty values":                {grant(receivables, "situacao")},
		"invalid enum value":          {grant(receivables, "situacao", "invalida")},
		"invalid integer":             {grant(receivables, "limit", "abc")},
		"scalar with multiple values": {grant(receivables, "situacao", "atrasadas", "aberto")},
	} {
		t.Run(name, func(t *testing.T) {
			if err := svc.SetPermissions(ctx, testActor, "cred-1", accounts, grants); err == nil {
				t.Fatal("accepted an invalid grant")
			}
		})
	}
	if err := svc.SetPermissions(ctx, testActor, "cred-1", []string{"Empresa-01"}, nil); err == nil {
		t.Fatal("invalid account accepted")
	}
	if err := svc.SetPermissions(ctx, testActor, "cred-1", nil, []storage.ModuleGrant{valid}); err == nil {
		t.Fatal("unassigned grant accepted")
	}
}

func TestSetRateAndRevoke(t *testing.T) {
	store := &fakeCredentialStore{}
	svc := NewCredentials(store)

	zero := 0
	if err := svc.SetRate(context.Background(), testActor, "cred-1", &zero); err == nil {
		t.Fatal("zero rate accepted")
	}
	rpm := 15
	if err := svc.SetRate(context.Background(), testActor, "cred-1", &rpm); err != nil {
		t.Fatal(err)
	}
	if store.rateID != "cred-1" || store.rateValue == nil || *store.rateValue != 15 {
		t.Fatalf("rate = %q %v", store.rateID, store.rateValue)
	}
	if err := svc.SetRate(context.Background(), testActor, "cred-1", nil); err != nil {
		t.Fatal(err)
	}
	if store.rateValue != nil {
		t.Fatalf("rate not cleared: %v", store.rateValue)
	}

	if err := svc.Revoke(context.Background(), testActor, "cred-1"); err != nil {
		t.Fatal(err)
	}
	if store.revokedID != "cred-1" {
		t.Fatalf("revoked = %q", store.revokedID)
	}
}
