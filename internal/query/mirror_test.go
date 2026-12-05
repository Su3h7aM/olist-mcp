package query

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const testAccount = "00000000-0000-0000-0000-000000000001"

func TestPageArgs(t *testing.T) {
	op, ok := catalog.ByID(replica.ListOrders)
	if !ok {
		t.Fatal("missing order list operation")
	}
	for _, tc := range []struct {
		query         string
		limit, offset int64
		recognized    int
		ok            bool
	}{
		{"", 100, 0, 0, true},
		{"limit=1", 1, 0, 1, true},
		{"limit=100&offset=250", 100, 250, 2, true},
		{"situacao=3", 100, 0, 0, true},
		{"limit=0", 0, 0, 1, false},
		{"limit=101", 0, 0, 1, false},
		{"offset=-1", 0, 0, 1, false},
		{"limit=many", 0, 0, 0, false},
		{"offset=1.5", 0, 0, 0, false},
		{"limit=1&limit=2", 0, 0, 0, false},
		{"offset=99999999999999999999", 0, 0, 0, false},
	} {
		args, recognized, valid := pageArgs(testAccount, op, parseQuery(t, tc.query))
		if valid != tc.ok {
			t.Errorf("pageArgs(%q) valid = %t, want %t", tc.query, valid, tc.ok)
			continue
		}
		if want := []any{testAccount, tc.limit, tc.offset}; tc.ok && (recognized != tc.recognized || !reflect.DeepEqual(args, want)) {
			t.Errorf("pageArgs(%q) = %v, %d, want %v, %d", tc.query, args, recognized, want, tc.recognized)
		}
	}
}

// listCase is one list request. A nil args means that the replica cannot answer
// the request, so that the caller must read through to Olist.
type listCase struct {
	query     string
	args      []any
	fragments []string
}

func checkListCases(t *testing.T, build func(url.Values) (string, []any, bool), cases []listCase) {
	t.Helper()
	for _, tc := range cases {
		statement, args, ok := build(parseQuery(t, tc.query))
		if ok != (tc.args != nil) {
			t.Errorf("%q: answered = %t", tc.query, ok)
			continue
		}
		if !reflect.DeepEqual(args, tc.args) {
			t.Errorf("%q: args = %#v, want %#v", tc.query, args, tc.args)
		}
		for _, fragment := range tc.fragments {
			if !strings.Contains(statement, fragment) {
				t.Errorf("%q: statement lacks %q", tc.query, fragment)
			}
		}
	}
}

func page(limit, offset int64, filters ...any) []any {
	return append([]any{testAccount, limit, offset}, filters...)
}

func TestOrderList(t *testing.T) {
	checkListCases(t, func(params url.Values) (string, []any, bool) { return orderList(testAccount, params) }, []listCase{
		{"", page(100, 0), []string{"FROM " + replica.PublishedListTable, "ORDER BY CASE WHEN list_position IS NULL"}},
		{"limit=10&offset=20", page(10, 20), nil},
		{"numero=7", page(100, 0, int64(7)), []string{"p.list_item->>'numeroPedido','')::bigint=$4::bigint"}},
		{"situacao=0", page(100, 0, int64(0)), []string{"p.list_item->>'situacao','')::bigint=$4::bigint"}},
		{"origemPedido=1", page(100, 0, int64(1)), []string{"p.list_item->>'origemPedido','')::bigint=$4::bigint"}},
		{"idVendedor=9", page(100, 0, int64(9)), []string{"to_jsonb($4::bigint)"}},
		{"numero=7&situacao=3&idVendedor=9", page(100, 0, int64(7), int64(3), int64(9)), []string{"$4::bigint", "$5::bigint", "$6::bigint"}},
		{"numero=0", nil, nil},
		{"idVendedor=-1", nil, nil},
		{"situacao=99", nil, nil},
		{"origemPedido=first", nil, nil},
		{"numero=1&numero=2", nil, nil},
		{"limit=101", nil, nil},
		{"orderBy=asc", nil, nil},
		{"nomeCliente=Fictional", nil, nil},
		{"situacao=3&unknown=1", nil, nil},
	})
}

func TestContactProductList(t *testing.T) {
	list := func(operation string, resource replica.Resource) func(url.Values) (string, []any, bool) {
		return func(params url.Values) (string, []any, bool) {
			return contactProductList(testAccount, operation, resource, params)
		}
	}
	// A status filter holds only when the list gave a status for every row.
	const everyStatusKnown = "list_item->>'situacao' IS NULL"
	checkListCases(t, list(replica.ListContacts, replica.Contacts), []listCase{
		{"", page(100, 0), []string{"FROM " + replica.PublishedListTable}},
		{"limit=5&offset=10", page(5, 10), nil},
		{"situacao=B", page(100, 0, "B"), []string{"p.list_item->>'situacao'=$4", everyStatusKnown}},
		{"idVendedor=9", page(100, 0, int64(9)), []string{"to_jsonb($4::bigint)"}},
		{"situacao=B&idVendedor=9", page(100, 0, "B", int64(9)), []string{"=$4", "to_jsonb($5::bigint)", everyStatusKnown}},
		{"idVendedor=0", nil, nil},
		{"situacao=X", nil, nil},
		{"situacao=A&situacao=B", nil, nil},
		{"offset=-1", nil, nil},
		{"nome=Fictional", nil, nil},
		{"orderBy=asc", nil, nil},
	})
	checkListCases(t, list(replica.ListProducts, replica.Products), []listCase{
		{"", page(100, 0), []string{"FROM " + replica.PublishedListTable}},
		{"situacao=A", page(100, 0, "A"), []string{everyStatusKnown}},
		{"situacao=B", nil, nil},
		{"idVendedor=9", nil, nil},
		{"idListaPreco=1", nil, nil},
	})
}

func TestFinancialAccountList(t *testing.T) {
	list := func(resource replica.FinancialAccount) func(url.Values) (string, []any, bool) {
		return func(params url.Values) (string, []any, bool) {
			return financialAccountList(testAccount, params, resource)
		}
	}
	checkListCases(t, list(replica.ReceivableAccount), []listCase{
		{"", page(100, 0), []string{"FROM " + replica.PublishedListTable}},
		{"limit=1&offset=2", page(1, 2), nil},
		{"situacao=aberto", page(100, 0, "aberto"), []string{"p.list_item->>'situacao'=$4"}},
		// The contract gives no rule to select overdue records.
		{"situacao=atrasadas", nil, nil},
		{"situacao=unknown", nil, nil},
		{"situacao=aberto&situacao=pago", nil, nil},
		{"limit=0", nil, nil},
		{"idContato=7", nil, nil},
		{"nomeCliente=Fictional", nil, nil},
	})
	checkListCases(t, list(replica.PayableAccount), []listCase{
		{"", page(100, 0), []string{"FROM " + replica.PublishedListTable}},
		{"idContato=7", page(100, 0, int64(7)), []string{"to_jsonb($4::bigint)"}},
		{"situacao=pago&idContato=7", page(100, 0, "pago", int64(7)), []string{"p.list_item->>'situacao'=$4", "to_jsonb($5::bigint)"}},
		{"situacao=atrasadas", nil, nil},
		{"idContato=0", nil, nil},
		{"idContato=seven", nil, nil},
		{"idContato=7&idContato=8", nil, nil},
		{"orderBy=desc", nil, nil},
	})
}

// A request that the replica cannot answer must not reach the database.
func TestMirrorReadsThroughWithoutADatabase(t *testing.T) {
	mirror := NewMirror(nil)
	for _, tc := range []struct {
		operation string
		id        int64
		query     string
	}{
		{replica.ListOrders, 0, "unknown=1"},
		{replica.ListContacts, 0, "nome=Fictional"},
		{replica.ListProducts, 0, "limit=101"},
		{replica.ListReceivables, 0, "situacao=atrasadas"},
		{replica.ListPayables, 0, "unknown=1"},
		{replica.GetOrder, 0, ""},
		{replica.GetOrderMarkers, 1, "unknown=1"},
		{replica.GetContact, -1, ""},
		{replica.GetProduct, 1, "unknown=1"},
		{replica.GetReceivable, 0, ""},
		{replica.GetPayableMarkers, 1, "unknown=1"},
		{"UnknownAction", 1, ""},
	} {
		body, err := mirror.Read(t.Context(), testAccount, tc.operation, tc.id, parseQuery(t, tc.query))
		if body != nil || err != nil {
			t.Errorf("%s %d %q = %s, %v", tc.operation, tc.id, tc.query, body, err)
		}
	}
}

func parseQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	values, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatal(err)
	}
	return values
}
