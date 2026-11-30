package mcp

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

func TestDescribeHidesUngrantedWrite(t *testing.T) {
	writes := writeTools()
	granted := writes[0]
	for _, ungranted := range writes[1:] {
		if ungranted.op.Scope() == granted.op.Scope() {
			continue
		}
		credential := &policy.Credential{ID: "test", Accounts: map[string]map[catalog.Scope]policy.Grant{
			"test": {granted.op.Scope(): nil},
		}}
		granted.spec.fullSchema = describeWriteSchema(granted.schema())
		ungranted.spec.fullSchema = describeWriteSchema(ungranted.schema())
		service := tools{byName: map[string]tool{granted.spec.name: granted.spec, ungranted.spec.name: ungranted.spec}}
		ctx := proxy.WithCredential(t.Context(), credential)
		if result := service.describe(ctx, json.RawMessage(`{"tool":"`+granted.spec.name+`"}`)); result.IsError {
			t.Fatal("describe rejected a granted write")
		}
		unknown := service.describe(ctx, json.RawMessage(`{"tool":"unknown_write"}`))
		hidden := service.describe(ctx, json.RawMessage(`{"tool":"`+ungranted.spec.name+`"}`))
		if !unknown.IsError || !reflect.DeepEqual(unknown, hidden) {
			t.Errorf("unknown and ungranted results differ: %#v and %#v", unknown, hidden)
		}
		return
	}
	t.Fatal("write catalog must have at least two scopes")
}
