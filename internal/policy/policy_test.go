package policy

import (
	"errors"
	"reflect"
	"testing"
)

func TestAuthorize(t *testing.T) {
	const list = "ListarContasReceberAction"
	const detail = "ObterContaReceberAction"
	const write = "CriarPedidoAction"
	credential := &Credential{ID: "credential", Accounts: map[string]map[string]Grant{
		"a": {list: {Method: "GET", FixedFilters: map[string][]string{"situacao": {"atrasadas"}}}},
		"b": {list: {Method: "GET", FixedFilters: map[string][]string{"situacao": {"pago"}}}},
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
	if parameters["limit"][0] != "2" || credential.Accounts["a"][list].FixedFilters["situacao"][0] != "atrasadas" {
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

func TestAuthorizeWithoutContasSelectsGrantedAccounts(t *testing.T) {
	const list = "ListarContasReceberAction"
	const detail = "ObterContaReceberAction"
	credential := &Credential{ID: "credential", Accounts: map[string]map[string]Grant{
		"a": {list: {Method: "GET"}, detail: {Method: "GET"}},
		"b": {detail: {Method: "GET"}},
	}}
	got, err := Authorize(credential, Request{OperationID: list})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Account != "a" {
		t.Fatalf("selection = %+v, want only account a", got)
	}
	if _, err := Authorize(credential, Request{OperationID: detail}); !errors.Is(err, AccountCount) {
		t.Fatalf("detail without contas over two granted accounts = %v, want %v", err, AccountCount)
	}
	if _, err := Authorize(credential, Request{OperationID: list, Accounts: []string{"b"}}); !errors.Is(err, DeniedOperation) {
		t.Fatalf("explicit account without the grant = %v, want %v", err, DeniedOperation)
	}
}
