package main

import (
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestWriteGrantCutover(t *testing.T) {
	ref := storage.GrantRef{CredentialID: "c1", Credential: "bot", Account: "shop", Module: "shipping"}
	changes := storage.GrantCutover{
		Rows: 1, Accounts: []string{"shop"},
		Gains:   []storage.GrantGain{{GrantRef: ref, Capability: catalog.Read}},
		Caps:    []storage.GrantCap{{GrantRef: ref, From: catalog.Delete, To: catalog.InsertEdit}},
		Filters: []storage.GrantFilter{{GrantRef: ref, Operation: "ListarAction", Parameters: []string{"situacao"}}},
		Digest:  "abc123",
	}
	blocked := storage.GrantCutover{Rows: 1, Blocked: []storage.GrantProblem{{GrantRef: ref, Operation: "ListarAction", Reason: "competing values"}}}
	for name, tc := range map[string]struct {
		plan          storage.GrantCutover
		shows, hidden []string
	}{
		"changes": {changes, []string{`credential "bot" (c1), account "shop", module "shipping": gains read`, "delete becomes insert_edit", `operation "ListarAction", parameters situacao`, "GATEWAY_GRANT_SNAPSHOT=abc123"}, nil},
		"blocked": {blocked, []string{"competing values", "No approval digest"}, []string{"GATEWAY_GRANT_SNAPSHOT="}},
		"empty":   {storage.GrantCutover{Digest: "abc123"}, []string{"without GATEWAY_GRANT_SNAPSHOT"}, []string{"abc123"}},
		"applied": {storage.GrantCutover{Applied: true}, []string{"already uses one level per module"}, []string{"Grant rows"}},
	} {
		var out strings.Builder
		writeGrantCutover(&out, tc.plan)
		for _, want := range tc.shows {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: missing %q in\n%s", name, want, out.String())
			}
		}
		for _, unwanted := range tc.hidden {
			if strings.Contains(out.String(), unwanted) {
				t.Errorf("%s: shows %q", name, unwanted)
			}
		}
	}
}
