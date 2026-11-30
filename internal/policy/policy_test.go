package policy

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func TestAuthorize(t *testing.T) {
	const list = "ListarContasReceberAction"
	const detail = "ObterContaPagarAction"
	const write = "CriarPedidoAction"
	scope := catalog.Scope{Module: "receivables", Capability: catalog.Read}
	writeScope := catalog.Scope{Module: "orders", Capability: catalog.InsertEdit}
	credential := &Credential{ID: "credential", Accounts: map[string]map[catalog.Scope]Grant{
		"a": {scope: {list: {"situacao": {"atrasadas"}}}, writeScope: nil},
		"b": {scope: {list: {"situacao": {"pago"}}}, writeScope: nil},
	}}
	parameters := map[string][]string{"limit": {"2"}}
	got, err := Authorize(credential, Request{OperationID: list, Parameters: parameters})
	if err != nil {
		t.Fatal(err)
	}
	want := []Selection{
		{Account: "a", Parameters: map[string][]string{"limit": {"2"}, "situacao": {"atrasadas"}}, FixedFilters: map[string][]string{"situacao": {"atrasadas"}}},
		{Account: "b", Parameters: map[string][]string{"limit": {"2"}, "situacao": {"pago"}}, FixedFilters: map[string][]string{"situacao": {"pago"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selection = %+v, want %+v", got, want)
	}
	got[0].Parameters["limit"][0] = "1"
	got[0].Parameters["situacao"][0] = "pago"
	if parameters["limit"][0] != "2" || credential.Accounts["a"][scope][list]["situacao"][0] != "atrasadas" {
		t.Fatal("decision changed its inputs")
	}
	for _, test := range []struct {
		request Request
		want    Refusal
	}{
		{Request{OperationID: list, Accounts: []string{"a", "unknown"}}, UnknownAccount},
		{Request{OperationID: detail, Accounts: []string{"a"}}, DeniedOperation},
		{Request{OperationID: detail}, DeniedOperation},
		{Request{OperationID: write, Accounts: []string{"a", "b"}}, AccountCount},
		{Request{OperationID: list, Parameters: map[string][]string{"situacao": {"pago"}}}, FixedOverride},
		{Request{OperationID: list, Parameters: map[string][]string{"access_token": {"fake"}}}, InvalidParams},
	} {
		decision, err := Authorize(credential, test.request)
		if !errors.Is(err, test.want) || decision != nil {
			t.Errorf("Authorize(%+v) = %v, %v, want %v", test.request, decision, err, test.want)
		}
	}
}

func TestAuthorizeSelectsAccountsWithTheModule(t *testing.T) {
	const list = "ListarContasReceberAction"
	const detail = "ObterContaReceberAction"
	scope := catalog.Scope{Module: "receivables", Capability: catalog.Read}
	credential := &Credential{ID: "credential", Accounts: map[string]map[catalog.Scope]Grant{
		"a": {scope: nil},
		"b": {},
	}}
	got, err := Authorize(credential, Request{OperationID: list})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Account != "a" {
		t.Fatalf("selection = %+v, want only account a", got)
	}
	if _, err := Authorize(credential, Request{OperationID: detail}); err != nil {
		t.Fatalf("read scope must also grant detail: %v", err)
	}
	credential.Accounts["b"][scope] = nil
	if _, err := Authorize(credential, Request{OperationID: detail}); !errors.Is(err, AccountCount) {
		t.Fatalf("detail on two granted accounts = %v, want %v", err, AccountCount)
	}
	delete(credential.Accounts["b"], scope)
	if _, err := Authorize(credential, Request{OperationID: list, Accounts: []string{"b"}}); !errors.Is(err, DeniedOperation) {
		t.Fatalf("explicit account without the grant = %v, want %v", err, DeniedOperation)
	}
}

func TestAuthorizeChecksAccountGrantsBeforeParameters(t *testing.T) {
	const list = "ListarContasReceberAction"
	scope := catalog.Scope{Module: "receivables", Capability: catalog.Read}
	credential := &Credential{ID: "credential", Accounts: map[string]map[catalog.Scope]Grant{
		"a": {scope: nil},
		"b": {},
	}}
	for _, tt := range []struct {
		accounts []string
		want     Refusal
	}{
		{[]string{"b"}, DeniedOperation},
		{[]string{"a", "b"}, DeniedOperation},
		{[]string{"unknown"}, UnknownAccount},
	} {
		for _, limit := range []string{"2", "bad"} {
			got, err := Authorize(credential, Request{
				OperationID: list, Accounts: tt.accounts, Parameters: map[string][]string{"limit": {limit}},
			})
			if got != nil || !errors.Is(err, tt.want) {
				t.Errorf("accounts %v, limit %q: got %v, %v, want %v", tt.accounts, limit, got, err, tt.want)
			}
		}
	}
}
