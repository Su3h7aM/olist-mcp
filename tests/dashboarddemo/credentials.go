package main

import (
	"context"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/tests/demo"
)

// seedCredentials creates a credential in every state through the use cases, so
// that the audit page shows what an operator does. It returns the token of the
// credential that the demo traffic uses.
func seedCredentials(ctx context.Context, env *demo.Env, operator admin.Actor) (string, error) {
	credentials := admin.NewCredentials(env.Store)
	const receivables = "ListarContasReceberAction"
	partnerToken := ""
	for _, example := range []struct {
		name       string
		accounts   []string
		operations []string
		filters    map[string]map[string][]string
		rate       string
		revoked    bool
	}{
		{
			name: "Collection partner", accounts: []string{"central", "east", "riverside"}, rate: "30",
			operations: []string{receivables, "ObterContaReceberAction", "ObterRecebimentosContaReceberAction"},
			filters:    map[string]map[string][]string{receivables: {"situacao": {"atrasadas"}}},
		},
		{
			name: "Reporting agent", accounts: []string{"central"},
			operations: []string{"ListarPedidosAction", "ObterPedidoAction", "ListarProdutosAction", "ListarContatosAction"},
		},
		{name: "Warehouse integration for the northern distribution centre", accounts: []string{"north"}, operations: []string{"ListarProdutosAction"}},
		{name: "Sales agent", accounts: []string{"east"}, operations: []string{"ListarPedidosAction"}},
		{name: "Sales agent"},
		{name: "Old integration", accounts: []string{"central"}, operations: []string{"ListarPedidosAction"}, revoked: true},
	} {
		created, err := credentials.Create(ctx, operator, example.name)
		if err != nil {
			return "", err
		}
		id := created.Credential.ID
		if partnerToken == "" {
			partnerToken = created.Token
		}
		if len(example.accounts) > 0 {
			draft := admin.PermissionDraft{Accounts: example.accounts, Operations: example.operations, Filters: example.filters}
			if err := credentials.Grant(ctx, operator, id, draft); err != nil {
				return "", err
			}
		}
		if example.rate != "" {
			rate, err := admin.ParseRate(example.rate)
			if err != nil {
				return "", err
			}
			if err := credentials.SetRate(ctx, operator, id, rate); err != nil {
				return "", err
			}
		}
		if example.revoked {
			if err := credentials.Revoke(ctx, operator, id); err != nil {
				return "", err
			}
		}
	}
	return partnerToken, nil
}
