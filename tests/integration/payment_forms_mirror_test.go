//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestPaymentFormsMirror(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	writer := replicasync.NewReadThrough(pool)
	mirror := query.NewMirror(pool)
	reserve := func() int64 {
		t.Helper()
		revision, err := writer.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	record := func(revision int64, account, operation string, id int64, body string) {
		t.Helper()
		if err := writer.Record(ctx, account, operation, id, revision, nil, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(account, operation string, id int64, params url.Values, want string) {
		t.Helper()
		body, err := mirror.Read(ctx, account, operation, id, params)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if body != nil {
				t.Fatalf("%s: mirror returned %s", operation, body)
			}
			return
		}
		var got, expected any
		if json.Unmarshal(body, &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("%s: got %s, want %s", operation, body, want)
		}
	}

	// The alternate list can complete while the receiving list is in flight.
	// The receiving observation still publishes and fills its list-only code.
	const receiving = `{"itens":[{"id":5,"nome":"Pix","situacao":1,"forma":15}],"paginacao":{"limit":100,"offset":0,"total":1}}`
	const payment = `{"itens":[{"id":5,"nome":"Pix","situacao":1}],"paginacao":{"limit":100,"offset":0,"total":1}}`
	const detail = `{"id":5,"nome":"Pix","situacao":1}`
	older := reserve()
	record(reserve(), firstReplicaAccount, replica.ListPaymentForms, 0, payment)
	read(firstReplicaAccount, replica.ListReceivingForms, 0, nil, "")
	record(older, firstReplicaAccount, replica.ListReceivingForms, 0, receiving)
	read(firstReplicaAccount, replica.ListReceivingForms, 0, nil, receiving)
	read(firstReplicaAccount, replica.ListPaymentForms, 0, nil, payment)
	read(firstReplicaAccount, replica.ListPaymentForms, 0, url.Values{"offset": {"1"}}, `{"itens":[],"paginacao":{"limit":100,"offset":1,"total":1}}`)
	read(firstReplicaAccount, replica.ListReceivingForms, 0, url.Values{"nome": {"Pix"}}, "")
	read(secondReplicaAccount, replica.ListPaymentForms, 0, nil, "")

	record(reserve(), firstReplicaAccount, replica.ListPaymentForms, 0, payment)
	record(reserve(), firstReplicaAccount, replica.GetPaymentForm, 5, detail)
	read(firstReplicaAccount, replica.GetPaymentForm, 5, nil, detail)
	read(firstReplicaAccount, replica.GetReceivingForm, 5, nil, detail)
	read(secondReplicaAccount, replica.GetReceivingForm, 5, nil, "")

	var id, code int64
	var rawForm string
	err := pool.QueryRow(ctx, `SELECT id,payment_form_code,COALESCE(detail->>'forma',list_item->>'forma',alternate_list_item->>'forma',reference_item->>'forma') FROM replica.payment_forms
 WHERE account_id=$1 AND olist_id=5`, firstReplicaAccount).Scan(&id, &code, &rawForm)
	if err != nil || code != 15 || rawForm != "15" {
		t.Fatalf("form after observations: ID %d, code %d, raw code %q: %v", id, code, rawForm, err)
	}
	record(reserve(), firstReplicaAccount, replica.GetReceivingForm, 5, `{"id":5,"nome":"Pix updated","situacao":2}`)
	read(firstReplicaAccount, replica.GetPaymentForm, 5, nil, `{"id":5,"nome":"Pix updated","situacao":2}`)
	var count, kept int
	if err := pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE id=$2 AND payment_form_code=15)
 FROM replica.payment_forms WHERE account_id=$1`, firstReplicaAccount, id).Scan(&count, &kept); err != nil || count != 1 || kept != 1 {
		t.Fatalf("forms %d, original row with code %d: %v", count, kept, err)
	}
	// A positive alternate list observation can revive a deleted form. Its
	// earlier detail must be checked again before the mirror serves it.
	if _, err := pool.Exec(ctx, `UPDATE replica.payment_forms SET deleted_at=statement_timestamp(),missed_scans=2 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	record(reserve(), firstReplicaAccount, replica.ListPaymentForms, 0, payment)
	read(firstReplicaAccount, replica.GetPaymentForm, 5, nil, "")
	record(reserve(), firstReplicaAccount, replica.GetPaymentForm, 5, detail)
	read(firstReplicaAccount, replica.GetReceivingForm, 5, nil, detail)
}

func TestPaymentFormHTTPRoutes(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.reply("/formas-pagamento", `{"itens":[{"id":5,"nome":"Pix","situacao":1}],"paginacao":{"limit":100,"offset":0,"total":1}}`)
	e.olist.reply("/formas-recebimento", `{"itens":[{"id":5,"nome":"Pix","situacao":1,"forma":15}],"paginacao":{"limit":100,"offset":0,"total":1}}`)
	e.olist.reply("/formas-pagamento/5", `{"id":5,"nome":"Pix","situacao":1}`)
	g := e.start()
	account := companies[0]
	g.authorize(account)

	check := func(path string, wantCalls int, list, hasForm bool) {
		t.Helper()
		before := e.olist.callCount()
		response := g.get(account, path)
		if response.status != http.StatusOK || e.olist.callCount()-before != wantCalls {
			t.Fatalf("GET %s: HTTP %d, Olist requests %d, want %d: %s", path, response.status, e.olist.callCount()-before, wantCalls, response.body)
		}
		var item map[string]any
		if list {
			var envelope struct {
				Items []map[string]any `json:"itens"`
			}
			if json.Unmarshal([]byte(response.body), &envelope) != nil || len(envelope.Items) != 1 {
				t.Fatalf("GET %s: invalid list %s", path, response.body)
			}
			item = envelope.Items[0]
		} else if err := json.Unmarshal([]byte(response.body), &item); err != nil {
			t.Fatal(err)
		}
		form, present := item["forma"]
		if item["id"] != float64(5) || item["nome"] != "Pix" || present != hasForm || hasForm && form != float64(15) {
			t.Fatalf("GET %s: unexpected item %+v", path, item)
		}
	}
	check("/formas-pagamento", 1, true, false)
	check("/formas-recebimento", 1, true, true)
	check("/formas-pagamento", 0, true, false)
	check("/formas-recebimento", 0, true, true)
	check("/formas-pagamento/5", 1, false, false)
	check("/formas-recebimento/5", 0, false, false)
}
