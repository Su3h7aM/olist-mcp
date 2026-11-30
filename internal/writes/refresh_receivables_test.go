package writes

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestReceivablesFilter(t *testing.T) {
	for _, test := range []struct{ operation, path, want string }{
		{"LancarContasPedidoAction", "/pedidos/42/lancar-contas", "idVenda=42&limit=100&offset=0"},
		{"EstornarContasPedidoAction", "/pedidos/42/estornar-contas", "idVenda=42&limit=100&offset=0"},
		{"LancarContasNotaFiscalAction", "/notas/23/lancar-contas", "idNota=23&limit=100&offset=0"},
		{"EstornarContasNotaFiscalAction", "/notas/23/estornar-contas", "idNota=23&limit=100&offset=0"},
		{"LancarContasOrdemCompraAction", "/ordem-compra/42/lancar-contas", ""},
		{"LancarContasPedidoAction", "/pedidos/0/lancar-contas", ""},
	} {
		t.Run(test.path, func(t *testing.T) {
			if got := receivablesFilter(Intent{OperationID: test.operation, Path: test.path}).Encode(); got != test.want {
				t.Fatalf("filter = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRefreshPostedReceivables(t *testing.T) {
	const list = "/contas-receber"
	const fullPage = `{"itens":[{"id":7}],"paginacao":{"limit":100,"offset":0,"total":1}}`
	const emptyPage = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
	for _, test := range []struct {
		name, operation, path, filter, page string
		before                              map[int64]bool
		want                                []int64
		pending                             bool
	}{
		{"post", "LancarContasPedidoAction", "/pedidos/42/lancar-contas", "idVenda=42", fullPage, nil, []int64{7}, false},
		{"post without receivables", "LancarContasPedidoAction", "/pedidos/42/lancar-contas", "idVenda=42", emptyPage, nil, nil, true},
		{"reversal refreshes a receivable that left the filtered list", "EstornarContasNotaFiscalAction", "/notas/23/estornar-contas", "idNota=23", fullPage, map[int64]bool{7: true, 8: true}, []int64{7, 8}, false},
		{"reversal without a prior observation", "EstornarContasNotaFiscalAction", "/notas/23/estornar-contas", "idNota=23", emptyPage, nil, nil, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests []string
			recorder := new(receivableRecorder)
			s := Service{routes: replicaRefreshRoutes(replica.Registry()), recorder: recorder}
			s.fetch = func(_ context.Context, account string, req olist.Request, attempts *int) *olist.Response {
				if account != "sandbox" {
					t.Fatalf("account = %q, want sandbox", account)
				}
				(*attempts)++
				requests = append(requests, req.Path)
				body := "{}"
				if req.Path == list {
					want := test.filter + "&limit=100&offset=0"
					if req.RawQuery != want {
						t.Fatalf("list query = %q, want %q", req.RawQuery, want)
					}
					body = test.page
				}
				return &olist.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(body)}
			}
			intent := Intent{Key: Key{AccountID: "sandbox"}, OperationID: test.operation, Path: test.path}
			var result Result
			s.refreshPostedReceivables(t.Context(), intent, test.before, &result)
			if len(requests) == 0 || requests[0] != list || result.Attempts != 1+len(test.want) || !slices.Equal(recorder.ids, test.want) {
				t.Fatalf("requests = %v, attempts = %d, recorded IDs = %v, want %v", requests, result.Attempts, recorder.ids, test.want)
			}
			if (result.Warning == "write_replica_pending") != test.pending {
				t.Fatalf("warning = %q, want pending = %v", result.Warning, test.pending)
			}
		})
	}
}

type receivableRecorder struct{ ids []int64 }

func (r *receivableRecorder) Reserve(context.Context) (int64, error) { return 1, nil }

func (r *receivableRecorder) Record(_ context.Context, _, _ string, id, _ int64, _ url.Values, _ []byte) error {
	r.ids = append(r.ids, id)
	return nil
}
