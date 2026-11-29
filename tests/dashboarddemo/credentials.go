package main

import (
	"context"
	"errors"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/tests/demo"
)

// seedCredentials creates a credential in every state through the use cases, so
// that the audit page shows what an operator does. It returns the token of each
// credential by name, for the demo traffic.
func seedCredentials(ctx context.Context, env *demo.Env, operator admin.Actor) (map[string]string, error) {
	credentials := admin.NewCredentials(env.Store)
	const receivables = "ListarContasReceberAction"
	overdue := map[string]map[string][]string{receivables: {"situacao": {"atrasadas"}}}
	partnerReads := []string{receivables, "ObterContaReceberAction", "ObterRecebimentosContaReceberAction"}
	// Every read, some writes of two resources and one delete.
	allReads := admin.BulkChange{Mode: admin.BulkSelect, Levels: []admin.Level{admin.LevelRead}}.Apply(admin.Resources(), nil)
	operations := append(allReads, "CriarPedidoAction", "AtualizarSituacaoPedidoAction", "CriarMarcadoresPedidoAction", "CriarOrcamentoAction", "ExcluirOrcamentoAction")
	tokens := map[string]string{}
	for _, example := range []struct {
		name       string
		accounts   []string
		operations []string
		filters    map[string]map[string][]string
		// also grants other accounts their own access.
		also    []admin.PermissionDraft
		rate    string
		revoked bool
	}{
		{
			name: "Collection partner", accounts: []string{"central", "east", "riverside"}, rate: "30",
			operations: partnerReads, filters: overdue,
		},
		{
			name: "Operations agent", accounts: []string{"central", "east"}, operations: operations, filters: overdue,
			also: []admin.PermissionDraft{{Accounts: []string{"riverside"}, Operations: partnerReads, Filters: overdue}},
		},
		{
			name: "Reporting agent", accounts: []string{"central"},
			operations: []string{"ListarPedidosAction", "ObterPedidoAction", "ListarProdutosAction", "ListarContatosAction", "ObterInfoContaAction", "CriarPedidoAction", "ExcluirOrcamentoAction"},
		},
		{name: "Warehouse integration for the northern distribution centre", accounts: []string{"north"}, operations: []string{"ListarProdutosAction"}},
		{name: "Sales agent", accounts: []string{"east"}, operations: []string{"ListarPedidosAction"}},
		{name: "Sales agent"},
		{name: "Old integration", accounts: []string{"central"}, operations: []string{"ListarPedidosAction"}, revoked: true},
	} {
		created, err := credentials.Create(ctx, operator, example.name)
		if err != nil {
			return nil, err
		}
		id := created.Credential.ID
		tokens[example.name] = created.Token
		if len(example.accounts) > 0 {
			draft := admin.PermissionDraft{Accounts: example.accounts, Operations: example.operations, Filters: example.filters}
			for _, draft := range append([]admin.PermissionDraft{draft}, example.also...) {
				if err := grant(ctx, credentials, operator, id, draft); err != nil {
					return nil, err
				}
			}
		}
		if example.rate != "" {
			rate, err := admin.ParseRate(example.rate)
			if err != nil {
				return nil, err
			}
			if err := credentials.SetRate(ctx, operator, id, rate); err != nil {
				return nil, err
			}
		}
		if example.revoked {
			if err := credentials.Revoke(ctx, operator, id); err != nil {
				return nil, err
			}
		}
	}
	return tokens, nil
}

// grant saves a draft and confirms it when the use case asks, as the operator
// does in the dashboard.
func grant(ctx context.Context, credentials *admin.Credentials, operator admin.Actor, id string, draft admin.PermissionDraft) error {
	err := credentials.Grant(ctx, operator, id, draft)
	var pending *admin.ConfirmationError
	if errors.As(err, &pending) {
		draft.Confirmed = pending.Plan.Token
		return credentials.Grant(ctx, operator, id, draft)
	}
	return err
}
