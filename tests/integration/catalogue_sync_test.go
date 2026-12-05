//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// TestCatalogueLookupSync loads parity group A from the fake Olist: four lists,
// the shipping method detail with the freight methods it lists, the lookups that
// only a parent response carries, two accounts that share an Olist ID, and the
// two-sweep tombstone.
func TestCatalogueLookupSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	var omit, renamed atomic.Bool
	var freightDetails atomic.Int32
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		first := account == firstReplicaAccount
		var body string
		switch req.Path {
		case "/contatos/tipos":
			body = `{"itens":[{"id":21,"nome":"Cliente","perfilContato":1}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		case "/formas-recebimento":
			switch {
			case !first:
				body = `{"itens":[{"id":5,"nome":"Pix of the second account","situacao":2,"forma":15}],"paginacao":{"limit":100,"offset":0,"total":1}}`
			case omit.Load():
				body = `{"itens":[{"id":5,"nome":"Pix","situacao":1,"forma":15}],"paginacao":{"limit":100,"offset":0,"total":1}}`
			default:
				body = `{"itens":[{"id":5,"nome":"Pix","situacao":1,"forma":15},{"id":6,"nome":"Boleto","situacao":2,"forma":5}],"paginacao":{"limit":100,"offset":0,"total":2}}`
			}
		case "/formas-recebimento/5":
			if first {
				body = `{"id":5,"nome":"Pix","situacao":1}`
			} else {
				body = `{"id":5,"nome":"Pix of the second account","situacao":2}`
			}
		case "/formas-pagamento":
			body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
		case "/formas-pagamento/6":
			return &olist.Response{Status: http.StatusNotFound}, nil
		case "/formas-recebimento/6":
			if first && omit.Load() {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			body = `{"id":6,"nome":"Boleto","situacao":2}`
		case "/meios-recebimento":
			// The contract documents no pagination for this list.
			if req.RawQuery != "" {
				return nil, fmt.Errorf("unexpected payment method query %q", req.RawQuery)
			}
			body = `{"itens":[{"id":11,"nome":"Cartao","tipo":"gateway","situacao":1,"formas":[7],"detalhes":{"tipo":"gateway","gateway":4,"descricao":"Olistpay"}}]}`
		case "/formas-envio":
			name := "SEDEX"
			if renamed.Load() {
				name = "SEDEX Expresso"
			}
			body = fmt.Sprintf(`{"itens":[{"id":9,"nome":%q,"tipo":2,"situacao":1,"gatewayLogistico":{"id":3,"nome":"Gateway"}}],"paginacao":{"limit":100,"offset":0,"total":1}}`, name)
		case "/formas-envio/9":
			freightDetails.Add(1)
			name := "SEDEX"
			freight := `[{"id":31,"nome":"SEDEX 10","codigo":"SEDEX10","codigoExterno":"EXT10","tipoEntrega":1},{"id":32,"nome":"SEDEX 12","codigo":"SEDEX12","tipoEntrega":1}]`
			if renamed.Load() {
				name, freight = "SEDEX Expresso", `[{"id":32,"nome":"SEDEX 12","codigo":"SEDEX12","tipoEntrega":1}]`
			}
			body = fmt.Sprintf(`{"id":9,"nome":%q,"tipo":2,"situacao":1,"gatewayLogistico":{"id":3,"nome":"Gateway"},"formasFrete":%s}`, name, freight)
		case "/pedidos":
			body = `{"itens":[{"id":42,"numeroPedido":11,"situacao":3,"cliente":{"id":7,"nome":"Customer"}}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		case "/contatos/41":
			return &olist.Response{Status: http.StatusNotFound}, nil
		case "/pedidos/42":
			body = `{"id":42,"numeroPedido":11,"situacao":3,"transportador":{"id":41,"nome":"Carrier","fretePorConta":"R","codigoRastreamento":"TRACK-42","urlRastreamento":"https://example.test/42","formaEnvio":{"id":9,"nome":"SEDEX"},"formaFrete":{"id":31,"nome":"SEDEX 10"}},"naturezaOperacao":{"id":51,"nome":"Venda"},"ecommerce":{"id":61,"nome":"Loja","canalVenda":"Site"}}`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	queue := newSyncQueue(t, pool, handlers)
	run := func(account, resource string, after time.Time) time.Time {
		t.Helper()
		return runResourceSync(t, ctx, pool, queue, account, replica.SyncedResource(resource), after)
	}

	run(firstReplicaAccount, "contact_types", time.Time{})
	formList := run(firstReplicaAccount, "payment_forms", time.Time{})
	run(secondReplicaAccount, "payment_forms", time.Time{})
	run(firstReplicaAccount, "payment_channels", time.Time{})
	shippingMethods := run(firstReplicaAccount, "shipping_methods", time.Time{})

	// Each list fills the identity and the typed columns of its documented fields.
	for _, test := range []struct{ query, want string }{
		{`SELECT contact_profile FROM replica.contact_types WHERE olist_id=21`, "1"},
		{`SELECT status FROM replica.payment_forms WHERE olist_id=5`, "1"},
		{`SELECT payment_form_code::text FROM replica.payment_forms WHERE olist_id=5`, "15"},
		{`SELECT type||' '||status||' '||coalesce(gateway_code::text,'-')||' '||coalesce(bank_code,'-')||' '||details_description
		  FROM replica.payment_channels WHERE olist_id=11`, "gateway 1 4 - Olistpay"},
		{`SELECT type||' '||status||' '||logistics_gateway_id||' '||logistics_gateway
		  FROM replica.shipping_methods WHERE olist_id=9`, "2 1 3 Gateway"},
	} {
		var got string
		if err := pool.QueryRow(ctx, test.query+" AND account_id=$1", firstReplicaAccount).Scan(&got); err != nil || got != test.want {
			t.Fatalf("%s gave %q: %v", test.query, got, err)
		}
	}
	// Two accounts keep their own row for the same Olist ID.
	var names string
	if err := pool.QueryRow(ctx, `SELECT string_agg(account_id::text||'='||name, ',' ORDER BY account_id)
 FROM replica.payment_forms WHERE olist_id=5`).Scan(&names); err != nil ||
		names != firstReplicaAccount+"=Pix,"+secondReplicaAccount+"=Pix of the second account" {
		t.Fatalf("payment type of both accounts = %q: %v", names, err)
	}
	// The shipping method detail stores the freight methods it lists.
	var shippingID int64
	var shippingDetailLoaded, detailPending bool
	if err := pool.QueryRow(ctx, `SELECT id,detail_loaded,detail_pending FROM replica.shipping_methods
 WHERE account_id=$1 AND olist_id=9`, firstReplicaAccount).Scan(&shippingID, &shippingDetailLoaded, &detailPending); err != nil {
		t.Fatal(err)
	}
	var freight string
	err := pool.QueryRow(ctx, `SELECT count(*)::text||' '||string_agg(code||':'||delivery_type||':'||shipping_method_id::text, ',' ORDER BY olist_id)
 FROM replica.freight_methods WHERE account_id=$1`, firstReplicaAccount).Scan(&freight)
	want := "2 SEDEX10:1:" + strconv.FormatInt(shippingID, 10) + ",SEDEX12:1:" + strconv.FormatInt(shippingID, 10)
	if err != nil || freight != want || !shippingDetailLoaded || detailPending {
		t.Fatalf("freight list %q, detail loaded %t, pending %t: %v", freight, shippingDetailLoaded, detailPending, err)
	}

	// An order fills the lookups that no route returns, and its embedded summary
	// cannot replace a standalone observation of a freight method.
	run(firstReplicaAccount, "orders", time.Time{})
	var carrierName, freightPayer, trackingCode, trackingURL, transactionType, ecommerceName, salesChannel, freightLink string
	err = pool.QueryRow(ctx, `SELECT c.name,o.freight_payer,o.tracking_code,o.tracking_url,t.name,e.name,e.sales_channel,
 (SELECT coalesce(shipping_method_id::text,'-') FROM replica.freight_methods WHERE account_id=$1 AND olist_id=31)
 FROM replica.orders o JOIN replica.contacts c ON (c.account_id,c.id)=(o.account_id,o.carrier_contact_id) JOIN replica.transaction_types t ON t.id=o.transaction_type_id
 JOIN replica.ecommerce_channels e ON e.id=o.ecommerce_channel_id WHERE o.account_id=$1 AND o.olist_id=42 AND c.reference_item='{"id":41,"nome":"Carrier"}'`,
		firstReplicaAccount).Scan(&carrierName, &freightPayer, &trackingCode, &trackingURL, &transactionType, &ecommerceName, &salesChannel, &freightLink)
	if err != nil || carrierName != "Carrier" || freightPayer != "R" || trackingCode != "TRACK-42" || trackingURL != "https://example.test/42" || transactionType != "Venda" ||
		ecommerceName != "Loja" || salesChannel != "Site" || freightLink != strconv.FormatInt(shippingID, 10) {
		t.Fatalf("order lookups %q %q %q %q %q %q %q %q: %v", carrierName, freightPayer, trackingCode, trackingURL, transactionType, ecommerceName, salesChannel, freightLink, err)
	}
	var keptCode string
	if err := pool.QueryRow(ctx, `SELECT code FROM replica.freight_methods WHERE account_id=$1 AND olist_id=31`,
		firstReplicaAccount).Scan(&keptCode); err != nil || keptCode != "SEDEX10" {
		t.Fatalf("an embedded summary replaced the freight detail: %q %v", keptCode, err)
	}

	// A changed list item asks for a new detail. The freight method that left the
	// list keeps its row and loses the link.
	renamed.Store(true)
	shippingMethods = run(firstReplicaAccount, "shipping_methods", shippingMethods)
	var shippingName string
	if err := pool.QueryRow(ctx, `SELECT name FROM replica.shipping_methods WHERE account_id=$1 AND olist_id=9`,
		firstReplicaAccount).Scan(&shippingName); err != nil || shippingName != "SEDEX Expresso" {
		t.Fatalf("shipping method name %q: %v", shippingName, err)
	}
	var link, code string
	if err := pool.QueryRow(ctx, `SELECT coalesce(shipping_method_id::text,'-'),coalesce(code,'-') FROM replica.freight_methods
 WHERE account_id=$1 AND olist_id=31`, firstReplicaAccount).Scan(&link, &code); err != nil || link != "-" || code != "SEDEX10" {
		t.Fatalf("freight method 31 after the change: %q %q %v", link, code, err)
	}
	var stillLinked int64
	if err := pool.QueryRow(ctx, `SELECT shipping_method_id FROM replica.freight_methods WHERE account_id=$1 AND olist_id=32`,
		firstReplicaAccount).Scan(&stillLinked); err != nil || stillLinked != shippingID || freightDetails.Load() != 2 {
		t.Fatalf("freight method 32 stays linked to %d, detail calls %d: %v", stillLinked, freightDetails.Load(), err)
	}

	// Only two complete sweeps tombstone a record that the list no longer returns.
	omit.Store(true)
	for wantMissed := 1; wantMissed <= 2; wantMissed++ {
		formList = run(firstReplicaAccount, "payment_forms", formList)
		var missed int
		var deleted bool
		err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.payment_forms
 WHERE account_id=$1 AND olist_id=6`, firstReplicaAccount).Scan(&missed, &deleted)
		if err != nil || missed != wantMissed || deleted != (wantMissed == 2) {
			t.Fatalf("sweep %d: missed %d, deleted %t: %v", wantMissed, missed, deleted, err)
		}
	}
}

// TestCatalogueLookupSchema checks the typed columns of the group and the four
// parts of D0067 for its one relation.
func TestCatalogueLookupSchema(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	for _, test := range []struct{ table, column, kind string }{
		{"contact_types", "contact_profile", "text"},
		{"payment_forms", "status", "text"},
		{"payment_channels", "type", "text"},
		{"payment_channels", "status", "text"},
		{"payment_channels", "bank_code", "text"},
		{"payment_channels", "gateway_code", "bigint"},
		{"payment_channels", "details_description", "text"},
		{"shipping_methods", "type", "text"},
		{"shipping_methods", "status", "text"},
		{"shipping_methods", "logistics_gateway_id", "bigint"},
		{"shipping_methods", "logistics_gateway", "text"},
		{"freight_methods", "code", "text"},
		{"freight_methods", "external_code", "text"},
		{"freight_methods", "delivery_type", "text"},
		{"freight_methods", "shipping_method_id", "bigint"},
		{"orders", "freight_payer", "text"},
		{"ecommerce_channels", "sales_channel", "text"},
	} {
		var kind string
		err := pool.QueryRow(ctx, `SELECT format_type(atttypid,NULL) FROM pg_attribute
 WHERE attrelid = ('replica.'||$1)::regclass AND attname = $2 AND attnum > 0 AND NOT attisdropped`, test.table, test.column).Scan(&kind)
		if err != nil || kind != test.kind {
			t.Errorf("%s.%s is %q, want %q: %v", test.table, test.column, kind, test.kind, err)
		}
	}
	relations := []replica.Relation{{
		SourceTable: "freight_methods", SourceColumn: "shipping_method_id", TargetTable: "shipping_methods",
		TargetFields: map[string]string{"name": "text", "type": "text", "status": "text",
			"logistics_gateway_id": "bigint", "logistics_gateway": "text"},
	}}
	if err := replica.CheckRelations(ctx, pool, relations); err != nil {
		t.Fatal(err)
	}
	// The registry declares the same relation, so the query surface can use it.
	spec, ok := replica.ResourceByName("freight_methods")
	if !ok || len(spec.Relations) != 1 || spec.Relations[0].Column != "shipping_method_id" ||
		spec.Relations[0].Target != replica.SyncedResource("shipping_methods") {
		t.Fatalf("freight method relations: %+v", spec.Relations)
	}
}
