package fixture

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// seedAccessLog writes past requests of each kind, spread over the periods of
// the usage page, so that the log and usage pages have older data.
func seedAccessLog(ctx context.Context, store *storage.Store) error {
	list, err := store.ListCredentials(ctx)
	if err != nil {
		return err
	}
	ids := make(map[string]storage.Credential, len(list))
	for _, credential := range list {
		ids[credential.Name] = credential
	}
	examples := []struct {
		credential, account, operation, path, query, code string
		status                                            int
		filters                                           map[string][]string
	}{
		{"Collection partner", "central,east", "ListarContasReceberAction", "/v1/contas-receber", "limit=20&offset=0", "", 200, map[string][]string{"central.situacao": {"atrasadas"}, "east.situacao": {"atrasadas"}}},
		{"Collection partner", "riverside", "ListarContasReceberAction", "/v1/contas-receber", "", "account_not_authorized", 409, nil},
		{"Collection partner", "central", "ListarContasReceberAction", "/v1/contas-receber", "situacao=pago", "filter_not_allowed", 403, nil},
		{"Reporting agent", "central", "ListarPedidosAction", "/v1/pedidos", "dataInicial=2026-11-01&numero=1042", "", 200, nil},
		{"Reporting agent", "central", "ObterPedidoAction", "/v1/pedidos/900000000000000123", "", "rate_limited", 429, nil},
		{"Reporting agent", "central", "ListarProdutosAction", "/v1/produtos", "nome=Caixa+organizadora+transparente+com+tampa", "upstream_unavailable", 502, nil},
		{"Warehouse integration for the northern distribution centre", "north", "ListarProdutosAction", "/v1/produtos", "", "account_not_authorized", 409, nil},
		{"Old integration", "", "", "/v1/pedidos", "", "unauthorized", 401, nil},
		{"", "", "", "/v1/pedidos", "", "unauthorized", 401, nil},
	}
	now := time.Now()
	var entries []storage.AccessLogEntry
	for age := range 70 {
		example := examples[age%len(examples)]
		entry := storage.AccessLogEntry{
			// Further apart the older they are: minutes first, then days.
			OccurredAt: now.Add(-time.Duration(age*age*age/12+age+1) * time.Minute),
			RequestID:  "demo-request-" + strconv.Itoa(age),
			ClientIP:   "192.0.2." + strconv.Itoa(10+age%5), AccountSlug: example.account, OperationID: example.operation,
			Method: http.MethodGet, Path: example.path, QueryString: example.query, FixedFilters: example.filters,
			Status: example.status, ErrorCode: example.code, DurationMs: float64(12 + age*37%1900), ResponseBytes: int64(180 + age*911%40000),
		}
		if credential, ok := ids[example.credential]; ok && example.status != http.StatusUnauthorized {
			entry.CredentialID, entry.CredentialName, entry.TokenPrefix = &credential.ID, credential.Name, credential.TokenPrefix
			if example.status == http.StatusOK {
				entry.Attempts = 1
				entry.ReadSource, entry.ReadThroughs = proxy.SourceReadThrough, 1
			}
		} else if ok {
			entry.TokenPrefix = credential.TokenPrefix
		}
		entries = append(entries, entry)
	}
	writer := ids["Reporting agent"]
	entries = append(entries, storage.AccessLogEntry{
		OccurredAt: now.Add(-time.Minute), RequestID: "demo-order-denied", CredentialID: &writer.ID,
		CredentialName: writer.Name, TokenPrefix: writer.TokenPrefix, AccountSlug: "central", OperationID: "CriarPedidoAction",
		Method: http.MethodPost, Path: "/v1/pedidos", Status: http.StatusForbidden, Attempts: 1,
	})
	return store.InsertAccessLogs(ctx, entries)
}
