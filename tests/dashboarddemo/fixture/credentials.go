package fixture

import (
	"context"
	"errors"
	"slices"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// seedCredentials creates a credential in every state through the use cases, so
// that the audit page shows what an operator does. It returns the token of each
// credential by name, for the demo traffic.
func seedCredentials(ctx context.Context, store *storage.Store, operator admin.Actor) (map[string]string, error) {
	credentials := admin.NewCredentials(store)
	const receivables = "ListarContasReceberAction"
	overdue := map[string]map[string][]string{receivables: {"situacao": {"atrasadas"}}}
	partnerReads := []string{"receivables.read"}
	// Read in all modules and permit changes to orders and quotes.
	reads := slices.DeleteFunc(admin.EveryModule(admin.LevelRead), func(level string) bool {
		return level == "orders.read" || level == "quotes.read"
	})
	levels := append(reads, "orders.insert_edit", "quotes.delete")
	tokens := map[string]string{}
	for _, example := range []struct {
		name     string
		accounts []string
		levels   []string
		filters  map[string]map[string][]string
		// also grants other accounts their own access.
		also    []admin.PermissionDraft
		rate    string
		revoked bool
	}{
		{
			name: "Collection partner", accounts: []string{"central", "east", "riverside"}, rate: "30",
			levels: partnerReads, filters: overdue,
		},
		{
			name: "Operations agent", accounts: []string{"central", "east"}, levels: levels, filters: overdue,
			also: []admin.PermissionDraft{{Accounts: []string{"riverside"}, Levels: partnerReads, Filters: overdue}},
		},
		{
			name: "Reporting agent", accounts: []string{"central"},
			levels: []string{"products.read", "contacts.read", "account_information.read", "orders.insert_edit", "quotes.delete"},
		},
		{name: "Warehouse integration for the northern distribution centre", accounts: []string{"north"}, levels: []string{"products.read"}},
		{name: "Sales agent", accounts: []string{"east"}, levels: []string{"orders.read"}},
		{name: "Sales agent"},
		{name: "Old integration", accounts: []string{"central"}, levels: []string{"orders.read"}, revoked: true},
	} {
		created, err := credentials.Create(ctx, operator, example.name)
		if err != nil {
			return nil, err
		}
		id := created.Credential.ID
		tokens[example.name] = created.Token
		if len(example.accounts) > 0 {
			draft := admin.PermissionDraft{Accounts: example.accounts, Levels: example.levels, Filters: example.filters}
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
