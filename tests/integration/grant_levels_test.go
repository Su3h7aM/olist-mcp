//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// A higher level includes the lower ones.
func TestModuleLevelsOnTheMirror(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	g := e.start()
	g.authorize(account)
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
		for _, write := range []struct {
			name, method, route, body string
			allowed                   bool
		}{
			{"create", http.MethodPost, "/orcamentos", `{}`, test.creates},
			{"delete", http.MethodDelete, "/orcamentos/1", "", test.drops},
		} {
			before := len(e.olist.writesOf(account))
			key := fmt.Sprintf("levels-%s-%s", test.level, write.name)
			response := g.send(g.writeRequest(token, account, write.method, write.route, key, write.body))
			if refused := response.status == http.StatusForbidden; refused == write.allowed {
				t.Errorf("%s: mirror %s %s = %d %s", test.level, write.method, write.route, response.status, response.body)
			}
			if sent := len(e.olist.writesOf(account)) - before; !write.allowed && sent != 0 {
				t.Errorf("%s: a refused %s sent %d writes to Olist", test.level, write.name, sent)
			}
		}
	}
}
