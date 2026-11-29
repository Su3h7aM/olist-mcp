package web

import (
	"strconv"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// grants gives every operation to each account, with the filter on the
// receivables list.
func grants(accounts []string, operations []string, filter bool) []storage.OperationGrant {
	var list []storage.OperationGrant
	for _, account := range accounts {
		for _, id := range operations {
			grant := storage.OperationGrant{AccountSlug: account, OperationID: id}
			if filter && id == listReceivables {
				grant.FixedFilters = map[string][]string{"situacao": {"atrasadas"}}
			}
			list = append(list, grant)
		}
	}
	return list
}

func TestCredentialDetailGroupsAccountsByAccess(t *testing.T) {
	f := newCredentialsFixture(t)
	partner := &f.store.list[0]
	partner.Accounts = []string{"north", "south"}
	// Every read and every write of one resource, one delete.
	operations := admin.BulkChange{Mode: admin.BulkSelect, Levels: []admin.Level{admin.LevelRead}}.Apply(admin.Resources(), nil)
	operations = admin.BulkChange{Mode: admin.BulkSelect, Levels: []admin.Level{admin.LevelWrite}, Resource: "Pedidos"}.Apply(admin.Resources(), operations)
	operations = append(operations, "ExcluirOrcamentoAction")
	partner.Operations = grants(partner.Accounts, operations, true)

	body := openRow(t, f.handler, "/credentials/partner", f.session)
	reads := strconv.Itoa(grantable(admin.LevelRead))
	mustContain(t, "equal access", body,
		"2 accounts with the same access", `aria-label="Edit access to North Store and South Store"`,
		`/permissions?account=north&amp;account=south"`, `aria-label="Edit only South Store"`, `/permissions?account=south"`,
		"Everything", reads+" of "+reads+" reads", "Pedidos:</span> all 13", "Orcamentos:</span> Excluir orçamento",
		"situacao=atrasadas", "All granted operations, by resource", "Obter conta a receber")
	if got := strings.Count(body, "<dl"); got != 1 {
		t.Errorf("blocks of equal access = %d, want 1", got)
	}

	// One account with another access gets its own block.
	partner.Operations = append(grants([]string{"north"}, []string{getReceivable}, false), grants([]string{"south"}, []string{"CriarPedidoAction", "GoneAction"}, false)...)
	body = openRow(t, f.handler, "/credentials/partner", f.session)
	mustContain(t, "different access", body,
		"1 of "+reads+" reads", "Contas a receber:</span> Obter conta a receber", "Nothing", "Pedidos:</span> Criar pedido",
		"These grants no longer work", "GoneAction (not in the Olist catalog)")
	mustNotContain(t, "different access", body, "with the same access", "Edit only", "All granted operations", "Filters</dt>")
	if got := strings.Count(body, "<dl"); got != 2 {
		t.Errorf("blocks = %d, want 2", got)
	}

	// A revoked credential shows its access and offers no change.
	partner.Status = storage.CredentialStatusRevoked
	body = openRow(t, f.handler, "/credentials/partner", f.session)
	mustContain(t, "revoked access", body, "Criar pedido")
	mustNotContain(t, "revoked access", body, "/permissions", "Edit access to")
}
