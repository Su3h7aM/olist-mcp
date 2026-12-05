package vocabulary

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/labels"
)

func TestReviewedCoverage(t *testing.T) {
	missing, err := Coverage()
	if err != nil {
		t.Fatal(err)
	}
	pending := make(map[string]bool)
	for _, key := range missing {
		pending[key.String()] = true
	}
	labelRows, err := labels.ReviewCoverage()
	if err != nil {
		t.Fatal(err)
	}
	for _, label := range labelRows {
		pending[(Key{Kind: LabelReview, Olist: label}).String()] = true
	}
	if len(pending) > 0 {
		for _, name := range slices.Sorted(maps.Keys(pending)) {
			t.Log(name)
		}
		t.Fatalf("%d translations need review. Run scripts/labels --list-missing", len(pending))
	}
}

func TestReviewedRoundTrip(t *testing.T) {
	cases := []struct {
		key     Key
		english string
	}{
		{Key{Resource, "", "pedidos"}, "orders"},
		{Key{Path, "", "/pedidos/{idPedido}/itens"}, "/orders/{order_id}/items"},
		{Key{Operation, "", "ListarPedidosAction"}, "list_orders"},
		{Key{Query, "ListarPedidosAction", "situacao"}, "status"},
		{Key{PathParameter, "/pedidos/{idPedido}", "idPedido"}, "order_id"},
		{Key{Field, "#/components/schemas/ObterPedidoModelResponse", "situacao"}, "status"},
		{Key{Enum, "#/components/schemas/ObterPedidoModelResponse/properties/situacao", "0"}, "open"},
		{Key{Enum, "query/ListarContasReceberAction/situacao", "aberto"}, "open"},
		{Key{Enum, "query/ListarContatosAction/situacao", "A"}, "active_with_access"},
		{Key{Enum, "query/ListarContatosAction/situacao", "B"}, "active"},
		{Key{Relation, "pedidos", "cliente"}, "customer"},
		{Key{Filter, "", "in"}, "in"},
	}
	for _, tc := range cases {
		if got, ok := English(tc.key.Kind, tc.key.Scope, tc.key.Olist); !ok || got != tc.english {
			t.Errorf("%s translates to %q, want %q", tc.key, got, tc.english)
		}
		if got, ok := Olist(tc.key.Kind, tc.key.Scope, tc.english); !ok || got != tc.key.Olist {
			t.Errorf("%s %q reverse lookup = %q, want %q", tc.key.Kind, tc.english, got, tc.key.Olist)
		}
	}
	for source, want := range map[string]string{
		"pedidos":                    "orders",
		"pedidos/itens":              "order_items",
		"pedidos/pagamento.parcelas": "order_installments",
		"contatos/tipos":             "contact_types",
		"produtos/variacoes/custos":  "product_costs",
		"formas-pagamento":           "payment_forms",
		"formas-recebimento":         "payment_forms",
		"meios-recebimento":          "payment_channels",
	} {
		if got, ok := TableOf(source); !ok || got != want {
			t.Errorf("table of %q = %q, %t, want %q", source, got, ok, want)
		}
	}
	if _, ok := TableOf("pedidos/baixar"); ok {
		t.Fatal("a route that names no table resolved to one")
	}
	if _, ok := English(Enum, "query/ListarContatosAction/situacao", "0"); ok {
		t.Fatal("order status resolved in contact status scope")
	}
	if _, ok := Olist(Enum, "query/ListarContatosAction/situacao", "open"); ok {
		t.Fatal("open resolved in contact status scope")
	}
}

func TestAllReviewedEntriesRoundTrip(t *testing.T) {
	d := dictionary()
	for key, english := range d.forward {
		if key.Kind == Module {
			continue
		}
		upstream, ok := d.Olist(key.Kind, key.Scope, english)
		if key.Kind == Table && key.Scope == "" && (english == "payment_forms" || english == "contacts") {
			if ok {
				t.Errorf("%s must have no unique upstream source, got %q", english, upstream)
			}
			continue
		}
		if !ok || upstream != key.Olist {
			t.Errorf("%s round trip = %q", key, upstream)
		}
	}
}

func TestReviewRejectsInvalidNamesAndCollisions(t *testing.T) {
	order := Key{Resource, "", "pedidos"}
	child := Key{Resource, "", "pedidos/itens"}
	param := Key{Query, "ListarPedidosAction", "dataInicial"}
	orderStatus := "#/components/schemas/Order/properties/situacao"
	a := Key{Enum, orderStatus, ""}
	b := Key{Enum, orderStatus, "1"}
	tests := []struct {
		name  string
		items []Item
		rows  map[Key]string
		want  string
	}{
		{"ASCII", []Item{{Key: order}}, map[Key]string{order: "órders"}, "invalid Gateway name"},
		{"snake_case", []Item{{Key: order}}, map[Key]string{order: "SalesOrders"}, "invalid Gateway name"},
		{"plural", []Item{{Key: order}}, map[Key]string{order: "order"}, "invalid Gateway name"},
		{"nested collection", []Item{{Key: child, Collection: true}}, map[Key]string{child: "orders/item"}, "invalid Gateway name"},
		{"parent prefix", []Item{{Key: order}, {Key: child}}, map[Key]string{order: "orders", child: "sales/items"}, "outside its parent"},
		{"range", []Item{{Key: param, Suffix: "_from"}}, map[Key]string{param: "initial_date"}, "suffix"},
		{"enum collision", []Item{{Key: a}, {Key: b}}, map[Key]string{a: "open", b: "open"}, "both map"},
		{"stale", []Item{{Key: a}}, map[Key]string{a: "open", b: "paid"}, "stale vocabulary override"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var data strings.Builder
			for key, name := range tc.rows {
				data.WriteString(ReviewRow(key, name) + "\n")
			}
			if _, _, err := ReviewInventory(tc.items, data.String()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestReviewScopesParameterAliases(t *testing.T) {
	const review = `query	-	"dataInicial"	date_from
query	-	"dataInicio"	date_from
`
	a := Key{Query, "A", "dataInicial"}
	b := Key{Query, "B", "dataInicio"}
	items := []Item{{Key: a, Suffix: "_from"}, {Key: b, Suffix: "_from"}}
	d, missing, err := ReviewInventory(items, review)
	if err != nil || len(missing) != 0 {
		t.Fatalf("review in separate scopes = %v, %v", missing, err)
	}
	if got, ok := d.Olist(Query, "B", "date_from"); !ok || got != b.Olist {
		t.Fatalf("reverse alias in scope B = %q, %t", got, ok)
	}
	items[1].Scope = a.Scope
	if _, _, err := ReviewInventory(items, review); err == nil || !strings.Contains(err.Error(), "both map") {
		t.Fatalf("alias in same scope: %v", err)
	}
}

func TestReviewedCodesComplete(t *testing.T) {
	missing, err := labels.ReviewCodeCoverage()
	if err != nil || len(missing) != 0 {
		t.Fatalf("unlabeled enum nodes = %v, %v", missing, err)
	}
	data, err := os.ReadFile("../labels/unlabeled.md")
	if err != nil || len(data) != 0 {
		t.Fatalf("unlabeled report = %q, %v", data, err)
	}
}

func TestReviewRejectsAmbiguousPathTemplates(t *testing.T) {
	const review = `resource	-	"pedidos"	orders
path_parameter	-	"idPedido"	order_id
path_parameter	-	"numeroPedido"	order_number
`
	items := []Item{
		{Key: Key{Resource, "", "pedidos"}},
		{Key: Key{Path, "", "/pedidos/{idPedido}"}, PathResource: "pedidos"},
		{Key: Key{Path, "", "/pedidos/{numeroPedido}"}, PathResource: "pedidos"},
		{Key: Key{PathParameter, "/pedidos/{idPedido}", "idPedido"}},
		{Key: Key{PathParameter, "/pedidos/{numeroPedido}", "numeroPedido"}},
	}
	if _, _, err := ReviewInventory(items, review); err == nil || !strings.Contains(err.Error(), "same Gateway template") {
		t.Fatalf("path ambiguity: %v", err)
	}
}

func TestOnlyAllowedSourcesShareATable(t *testing.T) {
	d := &Dictionary{forward: map[Key]string{}, reverse: map[Key]string{}}
	for _, source := range sharedTables["payment_forms"] {
		if err := d.add(Key{Table, "", source}, "payment_forms"); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.add(Key{Table, "", "contatos"}, "payment_forms"); err == nil {
		t.Error("a third source shares payment_forms")
	}
	if err := d.add(Key{Table, "", "vendedores"}, "sellers"); err != nil {
		t.Fatal(err)
	}
	if err := d.add(Key{Table, "", "usuarios"}, "sellers"); err == nil {
		t.Error("two sources share sellers")
	}
}
