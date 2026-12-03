//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// A higher level includes the lower ones, and the HTTP mirror and MCP agree on
// what each level allows.
func TestModuleLevelsMatchOnTheMirrorAndMCP(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	account := companies[0]
	g := e.start()
	g.authorize(account)
	var reads []string
	for _, test := range []struct {
		level          catalog.Capability
		creates, drops bool
	}{
		{catalog.Read, false, false},
		{catalog.InsertEdit, true, false},
		{catalog.Delete, true, true},
	} {
		token := e.writer([]string{account}, storage.ModuleGrant{Module: "quotes", Level: test.level})
		e.assertData(g.getAs(token, account, "/orcamentos"), account, "/orcamentos")
		var readTools []string
		writeTools := map[string]bool{}
		for _, tool := range parseMCP(t, sendMCP(t, g, token, "tools/list", "", `{}`)).Tools {
			if tool.Annotations.ReadOnlyHint {
				readTools = append(readTools, tool.Name)
			} else {
				writeTools[tool.Name] = true
			}
		}
		slices.Sort(readTools)
		if reads == nil {
			reads = readTools
		}
		if len(readTools) == 0 || !slices.Equal(readTools, reads) {
			t.Errorf("%s: read tools = %v, read level lists %v", test.level, readTools, reads)
		}
		for _, write := range []struct {
			tool, method, route, body, arguments string
			allowed                              bool
		}{
			{"create_quote", http.MethodPost, "/orcamentos", `{}`, `"body":{}`, test.creates},
			{"delete_quote", http.MethodDelete, "/orcamentos/1", "", `"id":1`, test.drops},
		} {
			if writeTools[write.tool] != write.allowed {
				t.Errorf("%s: MCP lists %s = %v, want %v", test.level, write.tool, writeTools[write.tool], write.allowed)
			}
			key := fmt.Sprintf("levels-%s-%s", test.level, write.tool)
			response := g.send(g.writeRequest(token, account, write.method, write.route, key, write.body))
			if refused := response.status == http.StatusForbidden; refused == write.allowed {
				t.Errorf("%s: mirror %s %s = %d %s", test.level, write.method, write.route, response.status, response.body)
			}
			if !write.allowed {
				called := sendMCP(t, g, token, "tools/call", write.tool, fmt.Sprintf(`{"account":%q,"idempotency_key":%q,%s}`, account, key+"-mcp", write.arguments))
				if !parseMCP(t, called).IsError {
					t.Errorf("%s: MCP ran %s", test.level, write.tool)
				}
			}
		}
	}
}
