package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func TestDecodePickingOrderPage(t *testing.T) {
	record := `{"id":42,"situacao":"1","dataCriacao":"2026-11-20 08:00:00","dataSeparacao":"2026-11-21 09:00:00","dataCheckout":"2026-11-22 10:00:00","dataEmissao":"2026-11-20","idOrigemVinc":99,"objOrigemVinc":"external","cliente":{"id":7,"nome":"Customer"},"venda":{"id":11,"numero":123,"data":"2026-11-19","situacao":3},"notaFiscal":{"id":21,"numero":55,"dataEmissao":"2026-11-19","situacao":2},"ecommerce":{"id":3,"nome":"Marketplace","numeroPedidoEcommerce":"E-1","numeroPedidoCanalVenda":"C-1","canalVenda":"Channel"},"formaEnvio":{"id":5,"nome":"Carrier"},"campoNovo":true}`
	pageBody := []byte(`{"itens":[` + record + `],"paginacao":{"limit":100,"offset":0,"total":1}}`)
	page, err := DecodePickingOrderPage(pageBody, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Page.Limit != 100 || page.Page.Offset != 0 || page.Page.Total != 1 || !bytes.Equal(page.Items[0], []byte(record)) {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestDecodePickingOrderPageRejectsInvalidShapes(t *testing.T) {
	for _, body := range []string{
		`null`,
		`{}`,
		`[]`,
		`{"id":0}`,
		`{"itens":[{"id":42},{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2},"extra":true}`,
	} {
		if _, err := DecodePickingOrderPage([]byte(body), 100, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	// Extra top-level keys are accepted, but the page checks still apply.
	page, err := DecodePickingOrderPage([]byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0},"extra":true}`), 100, 0)
	if err != nil || len(page.Items) != 0 || page.Page.Total != 0 {
		t.Fatalf("extra key: %+v, %v", page, err)
	}
	if _, err := DecodePickingOrderPage([]byte(`{"id":42}`), 100, 1); err == nil {
		t.Error("accepted a single record at a nonzero offset")
	}
}

// Olist sends fields that the contract does not document; the decoder keeps
// them in raw and must not refuse the record.
func TestPickingOrderAcceptsUndocumentedFields(t *testing.T) {
	body := []byte(`{"id":42,"situacao":"1","campoNovo":{"a":1}}`)
	if _, id, err := pickingOrderFields(body); err != nil || id != 42 {
		t.Fatalf("detail with undocumented fields: id %d, err %v", id, err)
	}
}

func TestParityGroupPRegistry(t *testing.T) {
	spec, ok := ResourceByName(PickingOrders.Name)
	if !ok {
		t.Fatal("picking orders are not registered")
	}
	if spec.Resource != PickingOrders || spec.ListOperation != ListPickingOrders || spec.Detail.Operation != GetPickingOrder {
		t.Fatalf("unexpected picking order spec: %+v", spec)
	}
	if spec.Reference || spec.Unpaginated || spec.UpdateFilter != "" || spec.PartitionFilter != "" || spec.MarkerOperation != "" {
		t.Fatalf("unexpected picking order flags: %+v", spec)
	}
	wantRelations := []ResourceRelation{
		{"contact_id", Contacts}, {"order_id", Orders}, {"invoice_id", invoices},
		{"shipping_method_id", shippingMethods}, {"ecommerce_channel_id", ecommerce},
		{"user_id", users},
	}
	if len(spec.Relations) != len(wantRelations) {
		t.Fatalf("relations = %+v, want %+v", spec.Relations, wantRelations)
	}
	for i, want := range wantRelations {
		if spec.Relations[i] != want {
			t.Fatalf("relation %d = %+v, want %+v", i, spec.Relations[i], want)
		}
	}
	wantFields := []string{
		"status", "checkout_status", "freight_method", "source_object", "source_status", "volumes",
		"created_at", "separated_at", "checkout_at", "issue_date", "linked_source_id", "linked_source_object",
		"order_number", "order_date", "order_status", "invoice_number", "invoice_issue_date", "invoice_status",
		"ecommerce_name", "ecommerce_order_number", "sales_channel_order_number", "sales_channel", "shipping_method_name",
	}
	if len(spec.typedFields) != len(wantFields) {
		t.Fatalf("typed fields = %+v", spec.typedFields)
	}
	for i, want := range wantFields {
		if spec.typedFields[i].column != want {
			t.Fatalf("typed field %d = %q, want %q", i, spec.typedFields[i].column, want)
		}
	}

	items, ok := ResourceByName(pickingOrderItems.Name)
	if !ok {
		t.Fatal("picking order items are not registered")
	}
	if items.Parent != PickingOrders || items.ListOperation != "" || items.Detail.Operation != "" || items.Reference {
		t.Fatalf("unexpected picking item spec: %+v", items)
	}
	wantItemRelations := []ResourceRelation{{"picking_order_id", PickingOrders}, {"product_id", Products}, {"service_id", Services}}
	if len(items.Relations) != len(wantItemRelations) {
		t.Fatalf("item relations = %+v", items.Relations)
	}
	for i, want := range wantItemRelations {
		if items.Relations[i] != want {
			t.Fatalf("item relation %d = %+v, want %+v", i, items.Relations[i], want)
		}
	}
	if column, ok := items.ParentColumn(); !ok || column != "picking_order_id" {
		t.Fatalf("item parent column = %q, %t", column, ok)
	}
}

func TestParityGroupPTableNames(t *testing.T) {
	for source, want := range map[string]string{
		"separacao":       PickingOrders.Name,
		"separacao/itens": pickingOrderItems.Name,
	} {
		table, ok := vocabulary.TableOf(source)
		if !ok || table != want {
			t.Fatalf("table of %q = %q, %t, want %q", source, table, ok, want)
		}
	}
	for _, id := range []string{ListPickingOrders, GetPickingOrder} {
		op, ok := catalog.ByID(id)
		if !ok || op.Method != http.MethodGet {
			t.Fatalf("%s is not a catalog GET", id)
		}
	}
}

// An integer reference of 0 is unset (0097). The order is a full resource, so a
// missing row leaves the key unset too and the next sweep fills it. The rule is
// the shared decoder's (0109).
func TestPickingOrderReferenceRules(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name    string
		raw     string
		present bool
		id      int64
		err     bool
	}{
		{name: "absent", raw: ""},
		{name: "null", raw: "null", present: true},
		{name: "zero", raw: "0", present: true},
		{name: "zero text", raw: `"0"`, present: true},
		{name: "zero record", raw: `{"id":0}`, present: true},
		{name: "zero text record", raw: `{"id":"0"}`, present: true},
		{name: "null id", raw: `{"id":null}`, present: true},
		{name: "no id", raw: `{}`, err: true},
		{name: "id text", raw: `"7"`, present: true, id: 7},
		{name: "id", raw: "7", present: true, id: 7},
		{name: "record", raw: `{"id":7}`, present: true, id: 7},
		{name: "record text id", raw: `{"id":"7"}`, present: true, id: 7},
		{name: "negative", raw: "-1", err: true},
		{name: "negative record", raw: `{"id":-1}`, err: true},
		{name: "text", raw: `"abc"`, err: true},
		{name: "record text", raw: `{"id":"abc"}`, err: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			value, err := olistReference(json.RawMessage(test.raw))
			if (err != nil) != test.err {
				t.Fatalf("%q: error %v, want error %t", test.raw, err, test.err)
			}
			if test.err {
				return
			}
			if value.Present() != test.present || value.ID() != test.id {
				t.Fatalf("%q: present %t id %d, want %t and %d", test.raw, value.Present(), value.ID(), test.present, test.id)
			}
		})
	}

	reference := func(raw string) decoded.Reference {
		t.Helper()
		value, err := olistReference(json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	missing := &fakePickingTx{row: fakePickingRow{err: pgx.ErrNoRows}}
	key, err := storePickingReference(ctx, missing, "account", Orders.Name, 1, reference(`{"id":7}`))
	if err != nil || key != nil || len(missing.queries) != 1 {
		t.Fatalf("missing order: key %v, err %v, queries %d", key, err, len(missing.queries))
	}
	found := &fakePickingTx{row: fakePickingRow{id: 77}}
	key, err = storePickingReference(ctx, found, "account", Orders.Name, 1, reference(`{"id":7}`))
	if err != nil || key == nil || *key != 77 {
		t.Fatalf("stored order: key %v, err %v", key, err)
	}
	zero := &fakePickingTx{}
	if key, err := storePickingReference(ctx, zero, "account", Orders.Name, 1, reference(`{"id":0}`)); err != nil || key != nil || len(zero.queries) != 0 {
		t.Fatalf("zero order: key %v, err %v, queries %d", key, err, len(zero.queries))
	}
}

// Both write paths read a nested object and a bare ID with the same parser:
// null, 0 and "0" clear the key, a positive number or numeric text sets it, and
// a negative or unparseable value is an error.
func TestPickingOrderTextReferences(t *testing.T) {
	ctx := context.Background()
	for _, value := range []string{"null", "0", `"0"`} {
		parent := &fakePickingTx{}
		if _, err := storePickingReferences(ctx, parent, "account", pickingReferences, 1, fields{"cliente": json.RawMessage(value)}); err != nil {
			t.Errorf("parent did not accept %s: %v", value, err)
		}
		if len(parent.queries) != 0 {
			t.Errorf("parent %s used %d queries", value, len(parent.queries))
		}
		tx := &fakePickingTx{}
		if _, err := storePickingOrderItem(ctx, tx, "account", 1, 0, 1, []byte(`{"produto":`+value+`,"quantidade":1}`)); err != nil {
			t.Errorf("item did not accept %s: %v", value, err)
		}
		if len(tx.queries) != 0 {
			t.Errorf("item %s used %d queries", value, len(tx.queries))
		}
	}
	for _, value := range []string{"7", `"7"`} {
		parent := &fakePickingTx{row: fakePickingRow{id: 21}}
		if _, err := storePickingReferences(ctx, parent, "account", pickingReferences, 1, fields{"cliente": json.RawMessage(value)}); err != nil {
			t.Errorf("parent did not accept %s: %v", value, err)
		}
		if len(parent.queries) != 1 {
			t.Errorf("parent %s used %d queries", value, len(parent.queries))
		}
		tx := &fakePickingTx{row: fakePickingRow{id: 21}}
		if _, err := storePickingOrderItem(ctx, tx, "account", 1, 0, 1, []byte(`{"produto":`+value+`,"quantidade":1}`)); err != nil {
			t.Errorf("item did not accept %s: %v", value, err)
		}
		// The product store checks for a service before it writes the row.
		if len(tx.queries) != 2 {
			t.Errorf("item %s used %d queries", value, len(tx.queries))
		}
	}
	for _, value := range []string{`{"id":"-1"}`, `{"id":"abc"}`, `"-1"`, `"abc"`, "-1", "1.5"} {
		item := fields{"cliente": json.RawMessage(value)}
		if _, err := storePickingReferences(ctx, &fakePickingTx{}, "account", pickingReferences, 1, item); err == nil {
			t.Errorf("parent accepted %s", value)
		}
		tx := &fakePickingTx{}
		body := []byte(`{"produto":` + value + `,"quantidade":1}`)
		if _, err := storePickingOrderItem(ctx, tx, "account", 1, 0, 1, body); err == nil {
			t.Errorf("item accepted %s", value)
		}
		if len(tx.queries) != 0 {
			t.Errorf("item %s used %d queries", value, len(tx.queries))
		}
	}
}

type fakePickingRow struct {
	id  int64
	err error
}

func (r fakePickingRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	switch value := dest[0].(type) {
	case *int64:
		*value = r.id
	case *bool:
		*value = false
	}
	return nil
}

type fakePickingTx struct {
	queries []string
	row     pgx.Row
}

func (tx *fakePickingTx) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (tx *fakePickingTx) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	tx.queries = append(tx.queries, sql)
	return tx.row
}
