package admin

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const (
	receivables     = "ListarContasReceberAction"
	receivablesRead = "receivables:read"
)

func TestGrantScopesAccountsAndCleansFilters(t *testing.T) {
	store := &fakeCredentialStore{list: []storage.Credential{{ID: "cred-1", Status: storage.CredentialStatusActive}}}
	svc := NewCredentials(store)
	err := svc.Grant(context.Background(), testActor, "cred-1", PermissionDraft{
		Accounts: []string{"empresa_02", "empresa_01"},
		Scopes:   []string{receivablesRead, receivablesRead},
		Filters: map[string]map[string][]string{
			receivables:           {"situacao": {" atrasadas "}, "marcadores": {"vip", " ", "cobranca"}, "nomeCliente": {""}},
			"ListarPedidosAction": {"numero": {""}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !store.scoped || !reflect.DeepEqual(store.permAccounts, []string{"empresa_01", "empresa_02"}) || len(store.permOps) != 2 {
		t.Fatalf("scoped=%v accounts=%v operations=%+v", store.scoped, store.permAccounts, store.permOps)
	}
	want := map[string][]string{"situacao": {"atrasadas"}, "marcadores": {"vip", "cobranca"}}
	for _, grant := range store.permOps {
		if !reflect.DeepEqual(grant.FixedFilters[receivables], want) {
			t.Errorf("filters = %v, want %v", grant.FixedFilters, want)
		}
		if grant.Capability != catalog.Read || grant.AccountSlug == "" {
			t.Errorf("grant = %+v", grant)
		}
	}
	if event := store.events[0]; event.Action != "credential.permissions" || event.ActorID != testActor.ID || event.ClientIP != testActor.ClientIP {
		t.Errorf("audit event = %+v", event)
	}
}

func TestPermissionFormValidation(t *testing.T) {
	var write catalog.Operation
	for _, op := range catalog.Operations() {
		if op.Method != http.MethodGet && !op.MirrorWrite() {
			write = op
			break
		}
	}
	valid := []string{"empresa_01"}
	filter := func(name string, values ...string) map[string]map[string][]string {
		return map[string]map[string][]string{receivables: {name: values}}
	}
	for _, tc := range []struct {
		name           string
		draft          PermissionDraft
		field, message string
	}{
		{"no account", PermissionDraft{Scopes: []string{receivablesRead}}, FieldAccounts, "Choose at least one account."},
		{"bad account", PermissionDraft{Accounts: []string{"Bad Slug"}, Scopes: []string{receivablesRead}}, FieldAccounts, "Choose accounts from the list."},
		{"no operation", PermissionDraft{Accounts: valid}, FieldScopes, "Choose at least one module capability."},
		{"unknown operation", PermissionDraft{Accounts: valid, Scopes: []string{"Nope"}}, FieldScopes, "module capability is unavailable"},
		{"unsupported write operation", PermissionDraft{Accounts: valid, Scopes: []string{write.Scope().String()}}, FieldScopes, "module capability is unavailable"},
		{"filter without operation", PermissionDraft{Accounts: valid, Filters: filter("situacao", "pago")}, FilterField(receivables, "situacao"), "Select the module capability"},
		{"enum", PermissionDraft{Accounts: valid, Scopes: []string{receivablesRead}, Filters: filter("situacao", "late")}, FilterField(receivables, "situacao"), "listed values"},
		{"integer", PermissionDraft{Accounts: valid, Scopes: []string{receivablesRead}, Filters: filter("idVenda", "abc")}, FilterField(receivables, "idVenda"), "whole number"},
		{"two values", PermissionDraft{Accounts: valid, Scopes: []string{receivablesRead}, Filters: filter("situacao", "pago", "aberto")}, FilterField(receivables, "situacao"), "listed values"},
		{"unknown parameter", PermissionDraft{Accounts: valid, Scopes: []string{receivablesRead}, Filters: filter("naoExiste", "1")}, FilterField(receivables, "naoExiste"), UnknownFilter},
		{"long value", PermissionDraft{Accounts: valid, Scopes: []string{receivablesRead}, Filters: filter("nomeCliente", strings.Repeat("é", maxFilterLength+1))}, FilterField(receivables, "nomeCliente"), "at most 256"},
		{"control byte", PermissionDraft{Accounts: valid, Scopes: []string{receivablesRead}, Filters: filter("nomeCliente", "a\x00b")}, FilterField(receivables, "nomeCliente"), "not valid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeCredentialStore{}
			err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", tc.draft)
			var invalid FormError
			if !errors.As(err, &invalid) || invalid.Field != tc.field || !strings.Contains(invalid.Message, tc.message) {
				t.Fatalf("error = %#v, want field %q with %q", err, tc.field, tc.message)
			}
			if store.permID != "" {
				t.Fatal("an invalid draft was stored")
			}
		})
	}
}

func TestRemoveAccountAndCreateValidation(t *testing.T) {
	store := &fakeCredentialStore{}
	svc := NewCredentials(store)
	if err := svc.RemoveAccount(context.Background(), testActor, "cred-1", "empresa_01"); err != nil || store.removed != "empresa_01" || store.events[0].Action != "credential.account_remove" {
		t.Fatalf("remove = %v, %q, %+v", err, store.removed, store.events)
	}
	var invalid FormError
	_, err := svc.Create(context.Background(), testActor, strings.Repeat("a", MaxNameLength+1))
	if !errors.As(err, &invalid) || invalid.Field != "name" {
		t.Fatalf("long name = %v", err)
	}
}

func TestParseRate(t *testing.T) {
	if rate, err := ParseRate("  "); err != nil || rate != nil {
		t.Fatalf("empty rate = %v %v", rate, err)
	}
	if rate, err := ParseRate(" 30 "); err != nil || rate == nil || *rate != 30 {
		t.Fatalf("rate = %v %v", rate, err)
	}
	for _, text := range []string{"0", "-1", "1.5", "many", "2147483648"} {
		var invalid FormError
		if _, err := ParseRate(text); !errors.As(err, &invalid) || invalid.Field != "rate" {
			t.Errorf("rate %q = %v", text, err)
		}
	}
}

func TestUnfilteredRoutes(t *testing.T) {
	filtered := storage.ModuleGrant{Scope: catalog.ParseScope(receivablesRead), FixedFilters: map[string]map[string][]string{receivables: {"situacao": {"atrasadas"}}}}
	other := storage.ModuleGrant{Scope: catalog.ParseScope("payables:read")}
	var found []string
	for _, exposure := range UnfilteredRoutes([]storage.ModuleGrant{filtered, other}) {
		found = append(found, exposure.List.ID+">"+exposure.Route.ID)
	}
	slices.Sort(found)
	want := []string{receivables + ">ObterContaReceberAction", receivables + ">ObterMarcadoresContaReceberAction", receivables + ">ObterRecebimentosContaReceberAction"}
	if !reflect.DeepEqual(found, want) {
		t.Fatalf("exposures = %v, want %v", found, want)
	}
	filtered.FixedFilters = nil
	if got := UnfilteredRoutes([]storage.ModuleGrant{filtered, other}); got != nil {
		t.Errorf("a list without a filter warns: %v", got)
	}
}
