package replica

import (
	"slices"
	"testing"
)

func TestPayableDependenciesUseContactOnly(t *testing.T) {
	body := []byte(`{"id":42,"contato":{"id":7},"formaPagamento":{"id":5,"nome":"Payment form"}}`)
	deps, err := PayableAccount.Dependencies(body)
	want := []Dependency{{Resource: Contacts.Name, ID: 7}}
	if err != nil || !slices.Equal(deps, want) {
		t.Fatalf("dependencies = %+v, want %+v: %v", deps, want, err)
	}
}
