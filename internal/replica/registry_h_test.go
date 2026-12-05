package replica

import (
	"bytes"
	"slices"
	"testing"
	"time"
)

// The stock list item names the product instead of itself, so its identity is
// idProduto.
func TestDecodeStockItemPage(t *testing.T) {
	record := []byte(`{"idProduto":800,"sku":"K","nome":"Kit","saldo":12.5,"reservado":2,"disponivel":10.5,"localizacao":"A1","depositos":[{"id":9,"nome":"Main","saldo":12.5}]}`)
	page, err := DecodeStockItemPage([]byte(`{"itens":[`+string(record)+`],"paginacao":{"limit":100,"offset":0,"total":1}}`), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Page.Total != 1 || !bytes.Equal(page.Items[0], record) || !slices.Equal(page.IDs(), []int64{800}) {
		t.Fatalf("unexpected page: %+v", page)
	}
	if _, err := DecodeStockItemPage([]byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`), 100, 0); err != nil {
		t.Fatalf("empty page refused: %v", err)
	}
}

func TestDecodeStockItemPageRejectsInvalidShapes(t *testing.T) {
	for _, body := range []string{
		`null`,
		`{}`,
		`[]`,
		`{"idProduto":800}`,
		`{"itens":[{"id":800}],"paginacao":{"limit":100,"offset":0,"total":1}}`,
		`{"itens":[{"idProduto":0}],"paginacao":{"limit":100,"offset":0,"total":1}}`,
		`{"itens":[{"idProduto":800},{"idProduto":800}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"idProduto":800}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
	} {
		if _, err := DecodeStockItemPage([]byte(body), 100, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

// Olist sends fields that the contract does not document; the decoder keeps
// them in raw and must not refuse the record or the page (0096).
func TestStockItemAcceptsUndocumentedFields(t *testing.T) {
	page, err := DecodeStockItemPage([]byte(`{"itens":[{"idProduto":800,"saldoTotal":3,"unlisted":{"a":1}}],"paginacao":{"limit":100,"offset":0,"total":1},"total_pages":1}`), 100, 0)
	if err != nil || len(page.Items) != 1 || page.Page.Total != 1 {
		t.Fatalf("undocumented fields refused: %+v, %v", page, err)
	}
}

// A child route that the contract reads with pagination must answer a page whose
// paging and count match the request, so a partial page is never read as one
// complete collection. The whole collection that the sync assembled proves its
// total instead.
func TestDecodeChildPageShapes(t *testing.T) {
	if page, err := DecodeChildPage([]byte(`{"itens":[{"id":1}],"paginacao":{"limit":100,"offset":0,"total":1}}`), 100, 0); err != nil || len(page.Items) != 1 {
		t.Fatalf("a page is refused: %+v, %v", page, err)
	}
	if page, err := DecodeChildPage([]byte(`{"itens":[{"id":1},{"id":2}],"paginacao":{"limit":2,"offset":0,"total":2}}`), 0, 0); err != nil || page.Page.Total != 2 {
		t.Fatalf("a whole collection is refused: %+v, %v", page, err)
	}
	if _, err := DecodeChildPage([]byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`), 100, 0); err != nil {
		t.Fatalf("an empty page is refused: %v", err)
	}
	for _, body := range []string{
		`null`,
		`{}`,
		// A body without paginacao hides a partial answer: a page must prove its
		// paging, and an array is only a route documented without pagination.
		`{"itens":[{"id":1}]}`,
		`{"itens":[{"id":1}],"total":200}`,
		`[{"id":1}]`,
		`{"itens":[{"id":1}],"paginacao":{}}`,
		`{"itens":[{"id":1}],"paginacao":null}`,
		// A page whose paging or count does not match the request is not a
		// collection: it must fail, not fall back to one unpaged answer.
		`{"itens":[{"id":1}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"id":1}],"paginacao":{"limit":50,"offset":0,"total":1}}`,
		`{"itens":[{"id":1},{"id":1}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		// A whole collection whose total does not match its rows is partial.
		`{"itens":[{"id":1}],"paginacao":{"limit":1,"offset":0,"total":200}}`,
	} {
		if _, err := DecodeChildPage([]byte(body), 100, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	if _, err := DecodeChildPage([]byte(`[{"id":1}]`), 0, 100); err == nil {
		t.Error("an array at an offset is accepted")
	}
}

func TestParityGroupHRegistry(t *testing.T) {
	want := []struct {
		resource  Resource
		parent    Resource
		relations []ResourceRelation
		columns   []string
	}{
		{StockItems, Resource{}, []ResourceRelation{{"product_id", Products}, {"service_id", Services}},
			[]string{"name", "sku", "code", "unit", "balance", "reserved", "available", "location"}},
		{StockItemDeposits, StockItems, []ResourceRelation{{"stock_item_id", StockItems}, {"deposit_id", deposits}},
			[]string{"balance", "reserved", "available"}},
		{StockMovementLogs, StockItems, []ResourceRelation{
			{"stock_item_id", StockItems}, {"product_id", Products}, {"service_id", Services}, {"deposit_id", deposits}},
			[]string{"type", "quantity", "price", "date_time", "note", "user_name", "origin", "origin_description", "origin_type", "origin_id"}},
	}
	for _, item := range want {
		spec, ok := ResourceByName(item.resource.Name)
		if !ok {
			t.Fatalf("%s is not registered", item.resource.Name)
		}
		if spec.Resource != item.resource || spec.Parent != item.parent {
			t.Fatalf("%s spec: %+v", item.resource.Name, spec)
		}
		if len(spec.Relations) != len(item.relations) {
			t.Fatalf("%s relations = %+v, want %+v", item.resource.Name, spec.Relations, item.relations)
		}
		for i, relation := range item.relations {
			if spec.Relations[i] != relation {
				t.Fatalf("%s relation %d = %+v, want %+v", item.resource.Name, i, spec.Relations[i], relation)
			}
		}
		if len(spec.typedFields) != len(item.columns) {
			t.Fatalf("%s typed fields = %+v", item.resource.Name, spec.typedFields)
		}
		for i, column := range item.columns {
			if spec.typedFields[i].column != column {
				t.Fatalf("%s typed field %d = %q, want %q", item.resource.Name, i, spec.typedFields[i].column, column)
			}
		}
	}
	stock, _ := ResourceByName(StockItems.Name)
	if stock.ListOperation != ListStockItems || stock.Detail.Operation != GetStockItem || stock.UpdateFilter != "" {
		t.Fatalf("unexpected stock spec: %+v", stock)
	}
	if len(stock.Detail.Children) != 1 || stock.Detail.Children[0] != StockMovementLogs.Name {
		t.Fatalf("stock detail children = %v", stock.Detail.Children)
	}
	if column, ok := stock.ParentColumn(); ok || column != "" {
		t.Fatalf("a top-level table has a parent column %q", column)
	}
	movements, _ := ResourceByName(StockMovementLogs.Name)
	if column, ok := movements.ParentColumn(); !ok || column != "stock_item_id" {
		t.Fatalf("movement log parent column = %q", column)
	}
	deposits, _ := ResourceByName(StockItemDeposits.Name)
	if column, ok := deposits.ParentColumn(); !ok || column != "stock_item_id" {
		t.Fatalf("deposit parent column = %q", column)
	}
	// The movement type is an enum column, so the projection writes its slug.
	enums := movements.ReadEnums()
	if enums["type"].Scope != stockMovementTypeScope || !enums["type"].Slug {
		t.Fatalf("movement type enum = %+v", enums["type"])
	}
}

// The movement log is history: the first observation reads the whole history
// from the reviewed start date, and a later one reads only the recent range.
func TestStockMovementWindow(t *testing.T) {
	now := time.Date(2026, 11, 30, 23, 30, 0, 0, time.UTC)
	from, to := stockMovementWindow.Range(now, false)
	if from != stockMovementStart || to != "2026-12-01" {
		t.Fatalf("the first window is %s to %s", from, to)
	}
	from, to = stockMovementWindow.Range(now, true)
	if from != "2026-10-31" || to != "2026-12-01" {
		t.Fatalf("the recent window is %s to %s", from, to)
	}
	// The business time zone decides the end of the range: 02:00 UTC is still
	// the evening of the day before in Brasília.
	if _, to := stockMovementWindow.Range(time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC), false); to != "2026-12-01" {
		t.Fatalf("the end of the range in Brasília time is %s", to)
	}
	// A window that is not the whole history never starts at the reviewed date.
	if from, _ := stockMovementWindow.Range(now, true); from == stockMovementStart {
		t.Fatalf("the recent window starts at the reviewed date %s", from)
	}
}
