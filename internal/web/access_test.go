package web

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// grants gives each account the levels, one for each module; a later level of a
// module replaces an earlier one. filter puts a filter on the receivables list.
func grants(accounts []string, scopes []string, filter bool) []storage.ModuleGrant {
	var list []storage.ModuleGrant
	for _, account := range accounts {
		first := len(list)
		for _, id := range scopes {
			scope := catalog.ParseScope(id)
			grant := storage.ModuleGrant{AccountSlug: account, Module: scope.Module, Level: scope.Capability}
			if filter && scope.Module == "receivables" {
				grant.FixedFilters = map[string]map[string][]string{listReceivables: {"situacao": {"atrasadas"}}}
			}
			if i := slices.IndexFunc(list[first:], func(held storage.ModuleGrant) bool { return held.Module == scope.Module }); i >= 0 {
				list[first+i] = grant
			} else {
				list = append(list, grant)
			}
		}
	}
	return list
}

func TestCredentialDetailGroupsAccountsByAccess(t *testing.T) {
	f := newCredentialsFixture(t)
	partner := &f.store.list[0]
	partner.Accounts = []string{"north", "south"}
	// Read in every module, writes in one, and deletes in one, which include
	// its writes.
	levels := append(admin.EveryModule(admin.LevelRead), "orders.insert_edit", "quotes.delete")
	partner.Grants = grants(partner.Accounts, levels, true)

	body := openRow(t, f.handler, "/credentials/partner", f.session)
	reads := strconv.Itoa(grantable(admin.LevelRead))
	mustContain(t, "equal access", body,
		`aria-label="Edit access to North Store and South Store"`, `/permissions?account=north&amp;account=south"`,
		"Edit only South Store", `/permissions?account=south"`,
		">All "+reads+"<", "2 of "+strconv.Itoa(grantable(admin.LevelWrite)), ">Orders and Quotes<", "1 of "+strconv.Itoa(grantable(admin.LevelDelete)), ">Quotes<",
		"situacao=atrasadas", "Details", "A filter leaves 3 routes open.", "Excluir orçamento", "Obter conta a receber")
	if got := strings.Count(body, "<dl"); got != 1 {
		t.Errorf("blocks of equal access = %d, want 1", got)
	}

	// One account with another access gets its own block.
	partner.Grants = append(grants([]string{"north"}, []string{receivablesRead}, false), grants([]string{"south"}, []string{"orders.insert_edit", "gone.read"}, false)...)
	body = openRow(t, f.handler, "/credentials/partner", f.session)
	mustContain(t, "different access", body,
		"1 of "+reads, "Receivables", "Obter conta a receber", ">None<", "Criar pedido",
		"1 level is no longer offered.", "gone.read")
	mustNotContain(t, "different access", body, "Edit only", "situacao=", "A filter leaves")
	if got := strings.Count(body, "<dl"); got != 2 {
		t.Errorf("blocks = %d, want 2", got)
	}

	// An account that needs action says so in its own column; an active one
	// shows no state.
	body = openRow(t, f.handler, "/credentials/partner", f.session)
	mustContain(t, "account states", body, "Disabled")
	mustNotContain(t, "account states", body, ">Active</span></span></li>")

	// A revoked credential shows its access and offers no change.
	partner.Status = storage.CredentialStatusRevoked
	body = openRow(t, f.handler, "/credentials/partner", f.session)
	mustContain(t, "revoked access", body, "Criar pedido")
	mustNotContain(t, "revoked access", body, "/permissions", "Edit access to")
}
