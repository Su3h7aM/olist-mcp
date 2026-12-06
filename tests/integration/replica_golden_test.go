//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/internal/testsupport"
)

func TestReplicaSnapshotGolden(t *testing.T) {
	contract := must1(olistfake.LoadContract(testsupport.ContractPath(t)))(t)
	seed := olistfake.Seed{Access: "test-access", Refresh: "test-refresh"}
	must(t, json.Unmarshal([]byte(`{"Records":{"/pedidos/42":{"id":42,"numeroPedido":11,"cliente":{"id":7,"nome":"Embedded"},"itens":[{"produto":{"id":3,"sku":"sku"},"quantidade":2}]},"/contatos/7":{"id":7,"nome":"Standalone"},"/produtos/3":{"id":3,"sku":"full-sku"}},"Lists":{"/pedidos":{"42":{"id":42,"numeroPedido":11,"situacao":3,"cliente":{"id":7,"nome":"Listed"}}}}}`), &seed))
	fake := must1(olistfake.NewServer(contract, seed))(t)
	server := httptest.NewServer(fake)
	defer server.Close()
	client := must1(olist.New(olist.Config{BaseURL: server.URL + olistfake.APIPath, Timeout: 5 * time.Second, MaxResponseBytes: 1 << 20}))(t)
	pool := newOrderReplicaPool(t)
	enqueueSync(t, pool, replica.Orders, firstReplicaAccount)
	handlers := syncTestHandlers(pool, func(ctx context.Context, account string, request olist.Request) (*olist.Response, error) {
		request.Token = seed.Access
		return client.Get(ctx, request)
	})
	runBackoffSteps(t, pool, handlers, replicasync.JobKind(replica.Orders), 2)
	runBackoffSteps(t, pool, handlers, replicasync.DetailJobKind(replica.Orders), 2)

	rows := must1(pool.Query(t.Context(), `SELECT table_name FROM information_schema.columns
 WHERE table_schema='replica' AND column_name='account_id' ORDER BY table_name`))(t)
	tables := must1(pgx.CollectRows(rows, pgx.RowTo[string]))(t)
	actual := make(map[string]string)
	for _, table := range tables {
		var snapshot []byte
		query := `SELECT COALESCE(jsonb_agg(value ORDER BY value), '[]'::jsonb) FROM
 (SELECT jsonb_build_array(to_jsonb(r)->'raw', to_jsonb(r)->'detail', to_jsonb(r)->'list_item',
 to_jsonb(r)->'markers', to_jsonb(r)->'deleted_at') AS value FROM ` + pgx.Identifier{"replica", table}.Sanitize() + ` r WHERE account_id=$1) rows`
		must(t, pool.QueryRow(t.Context(), query, firstReplicaAccount).Scan(&snapshot))
		if string(snapshot) != "[]" {
			hash := sha256.Sum256(snapshot)
			actual[table] = hex.EncodeToString(hash[:])
		}
	}
	data := must1(os.ReadFile("testdata/replica_golden.json"))(t)
	var expected map[string]string
	must(t, json.Unmarshal(data, &expected))
	if !reflect.DeepEqual(actual, expected) {
		data, _ := json.MarshalIndent(actual, "", "  ")
		t.Fatalf("replica snapshot differs:\n%s", data)
	}
}

// Olist writes numbers with a decimal comma or point, grouping dots and a percent
// suffix. A text that is none of these is refused.
func TestReplicaReadsOlistNumbers(t *testing.T) {
	pool := newOrderReplicaPool(t)
	store := storeDetail(t, replica.Receivables.Name)
	for i, test := range []struct {
		input, want string
		refused     bool
	}{
		{input: "10%", want: "10"},
		{input: "10.5%", want: "10.5"},
		{input: "10,5%", want: "10.5"},
		{input: "1.234,56", want: "1234.56"},
		{input: "-1.234,56%", want: "-1234.56"},
		{input: "0,00", want: "0"},
		{input: "10.5", want: "10.5"},
		{input: ""},
		{input: "%", refused: true},
		{input: "10%%", refused: true},
	} {
		id, revision := int64(i+1), reserve(t, pool)
		err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
			return store(t.Context(), tx, firstReplicaAccount, id, revision, fmt.Appendf(nil, `{"id":%d,"valor":%q}`, id, test.input))
		})
		if test.refused {
			requireReplicaSQLState(t, err, "22P02")
			continue
		}
		must(t, err)
		got := queryValue[string](t, pool, `SELECT COALESCE(trim_scale(amount)::text,'') FROM replica.receivables
 WHERE account_id=$1 AND olist_id=$2`, firstReplicaAccount, id)
		if got != test.want {
			t.Errorf("amount of %q = %q, want %q", test.input, got, test.want)
		}
	}
}

// A collection can be an array or one object. Only a whole collection retires the
// rows that it omits, and an absent or null one is no observation.
func TestReplicaCollectionForms(t *testing.T) {
	pool := newOrderReplicaPool(t)
	spec, ok := replica.ResourceByName(replica.ReceivableReceipts.Name)
	if !ok || spec.Detail.StoreChild == nil {
		t.Fatal("receipts have no collection store")
	}
	parent := storeDetail(t, replica.Receivables.Name)
	// Each case starts with the receipts 1 and 2 of its own receivable.
	for i, test := range []struct {
		name, body string
		live       []int64
		fails      bool
	}{
		{name: "array", body: `{"itens":[{"id":%[1]d1},{"id":%[1]d3}]}`, live: []int64{1, 3}},
		{name: "empty array", body: `{"itens":[]}`},
		{name: "one object", body: `{"itens":{"id":%[1]d1}}`, live: []int64{1}},
		{name: "null", body: `{"itens":null}`, live: []int64{1, 2}},
		{name: "null body", body: `null`, live: []int64{1, 2}},
		{name: "absent", body: `{}`, live: []int64{1, 2}},
		{name: "page", body: `{"itens":[{"id":%[1]d3}],"paginacao":{"offset":0,"total":1}}`, live: []int64{3}},
		{name: "partial page", body: `{"itens":[{"id":%[1]d3}],"paginacao":{"offset":1,"total":null}}`, live: []int64{1, 2, 3}},
		{name: "short page", body: `{"itens":[{"id":%[1]d3}],"paginacao":{"offset":0,"total":3}}`, live: []int64{1, 2, 3}},
		{name: "text", body: `{"itens":"text"}`, live: []int64{1, 2}, fails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := int64(i + 1)
			observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
				return parent(ctx, tx, firstReplicaAccount, id, revision, fmt.Appendf(nil, `{"id":%d}`, id))
			})
			apply := func(body string) error {
				revision := reserve(t, pool)
				return pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
					return spec.Detail.StoreChild(t.Context(), tx, firstReplicaAccount, id, 0, revision, []byte(body))
				})
			}
			must(t, apply(fmt.Sprintf(`[{"id":%[1]d1},{"id":%[1]d2}]`, id)))
			body := test.body
			if strings.Contains(body, "%") {
				body = fmt.Sprintf(body, id)
			}
			if err := apply(body); (err != nil) != test.fails {
				t.Fatalf("store %s: %v", body, err)
			}
			var want []int64
			for _, receipt := range test.live {
				want = append(want, id*10+receipt)
			}
			got := queryValue[[]int64](t, pool, `SELECT array_agg(r.olist_id ORDER BY r.olist_id) FROM replica.receivable_receipts r
 JOIN replica.receivables p ON (p.account_id,p.id)=(r.account_id,r.receivable_id)
 WHERE p.account_id=$1 AND p.olist_id=$2 AND r.deleted_at IS NULL`, firstReplicaAccount, id)
			if !slices.Equal(got, want) {
				t.Fatalf("live receipts = %v, want %v", got, want)
			}
		})
	}
}

// A new snapshot of a child row replaces every typed column. The one exception is
// the color of an invoice marker: its route omits the color of a label that the
// detail gave, so a live row with the same description keeps it.
func TestReplicaSnapshotReplacesTypedColumns(t *testing.T) {
	pool := newOrderReplicaPool(t)
	order := func(payment string) {
		t.Helper()
		recordDetail(t, pool, firstReplicaAccount, replica.GetOrder, 1,
			`{"id":1,"numeroPedido":1,"pagamentosIntegrados":[`+payment+`]}`)
	}
	order(`{"valor":10,"tipoPagamento":1,"cnpjIntermediador":"00000000000000","codigoAutorizacao":"fictional","codigoBandeira":1}`)
	const payment = `SELECT amount=%d AND num_nonnulls(payment_instrument_code,intermediary_tax_id,authorization_code,card_brand_code)=%d
 FROM replica.order_integrated_payments WHERE account_id=$1 AND deleted_at IS NULL`
	if !queryValue[bool](t, pool, fmt.Sprintf(payment, 10, 4), firstReplicaAccount) {
		t.Fatal("the payment columns were not stored")
	}
	order(`{"valor":20}`)
	if !queryValue[bool](t, pool, fmt.Sprintf(payment, 20, 0), firstReplicaAccount) {
		t.Fatal("the new snapshot kept columns that it omits")
	}

	invoices, ok := replica.ResourceByName("invoices")
	if !ok || invoices.StoreMarkers == nil {
		t.Fatal("invoices have no marker store")
	}
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return invoices.Detail.Store(ctx, tx, firstReplicaAccount, 1, revision, []byte(`{"id":1,"marcadores":[{"descricao":"A","cor":"red"}]}`))
	})
	for _, step := range []struct{ markers, color string }{
		{`[{"descricao":"A"}]`, "red"},
		{`[{"descricao":"B"}]`, ""},
		{`[{"descricao":"B","cor":"blue"}]`, "blue"},
		{`[]`, "blue"},
		// A deleted row gives no color to the row that takes its place.
		{`[{"descricao":"B"}]`, ""},
	} {
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return invoices.StoreMarkers(ctx, tx, firstReplicaAccount, 1, revision, []byte(step.markers))
		})
		got := queryValue[string](t, pool, `SELECT COALESCE(color,'') FROM replica.invoice_markers WHERE account_id=$1`, firstReplicaAccount)
		if got != step.color {
			t.Fatalf("color after %s = %q, want %q", step.markers, got, step.color)
		}
	}
}
