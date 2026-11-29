package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func TestVocabularyInventoryFindsUnreviewedContractNames(t *testing.T) {
	const review = `resource	-	"orders"	orders
operation	-	"ListOrders"	list_orders
query	-	"limit"	limit
path_parameter	-	"id"	id
field	-	"id"	id
`
	const spec = `{
	  "paths": {
	    "/orders/{id}": {
	      "parameters": [{"$ref":"#/components/parameters/id"}],
	      "get": {"operationId":"ListOrders", "parameters":[{"name":"limit","in":"query"}]}
	    },
	    "/orders/{id}/notes": {"post": {
	      "operationId":"AddNote",
	      "parameters":[{"name":"from_id","in":"query"}],
	      "requestBody":{"content":{"application/json":{"schema":{"type":"array","items":{
	        "properties":{"message":{"type":"string"}}
	      }}}}},
	      "responses":{"201":{"content":{"application/json":{"schema":{"properties":{
	        "level":{"type":"integer","enum":[1],"x-enumDescriptions":["1 - New label"]}
	      }}}}}}
	    }}
	  },
	  "components":{
	    "schemas":{"Order":{"properties":{"id":{"type":"integer"}}}},
	    "parameters":{"id":{"name":"id","in":"path","schema":{"type":"integer"}}}
	  }
	}`
	doc, hash, err := parseDocument([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}
	items, err := vocabularyItems(doc, review)
	if err != nil {
		t.Fatal(err)
	}
	_, missing, err := vocabulary.ReviewInventory(items, review)
	if err != nil {
		t.Fatal(err)
	}
	want := []vocabulary.Key{
		{Kind: vocabulary.Field, Olist: "level"},
		{Kind: vocabulary.Field, Olist: "message"},
		{Kind: vocabulary.LabelReview, Olist: "New label"},
		{Kind: vocabulary.Operation, Olist: "AddNote"},
		{Kind: vocabulary.Query, Olist: "from_id"},
		{Kind: vocabulary.Resource, Olist: "orders/notes"},
	}
	if !slices.Equal(missing, want) {
		t.Fatalf("missing = %v, want %v", missing, want)
	}
	drifted, err := vocabularyItems(doc, review)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(items, drifted) {
		t.Fatal("inventory generation is not deterministic")
	}
	src, err := renderVocabulary(hash, items)
	if err != nil || !strings.Contains(string(src), hash) {
		t.Fatalf("generation did not pin %q: %v", hash, err)
	}
}

func TestVocabularyInventoryChecksInheritedFieldCollisions(t *testing.T) {
	const review = `resource	-	"orders"	orders
operation	-	"ListOrders"	list_orders
field	-	"nome"	name
field	-	"nomeCliente"	name
`
	const spec = `{
	  "paths":{"/orders":{"get":{"operationId":"ListOrders"}}},
	  "components":{"schemas":{
	    "Base":{"properties":{"nome":{"type":"string"}}},
	    "Order":{"allOf":[{"$ref":"#/components/schemas/Base"},{"properties":{"nomeCliente":{"type":"string"}}}]}
	  }}
	}`
	doc, _, err := parseDocument([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}
	items, err := vocabularyItems(doc, review)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := vocabulary.ReviewInventory(items, review); err == nil || !strings.Contains(err.Error(), "#/components/schemas/Order") {
		t.Fatalf("expected inherited field collision, got %v", err)
	}
}

func TestVocabularyOfflineInventoryAndPin(t *testing.T) {
	if err := checkSpecHash("vocabulary", vocabulary.SpecSHA256, "../../../docs/olist-api.md"); err != nil {
		t.Fatal(err)
	}
	if err := checkSpecHash("vocabulary", "a different hash", ""); err == nil {
		t.Fatal("hash check accepted a different spec")
	}
	items := vocabulary.Inventory()
	if err := checkOperationInventory(items); err != nil {
		t.Fatal(err)
	}
	operation := catalog.Operations()[0]
	items = slices.DeleteFunc(items, func(item vocabulary.Item) bool {
		return item.Kind == vocabulary.Operation && item.Olist == operation.ID
	})
	if err := checkOperationInventory(items); err == nil || !strings.Contains(err.Error(), operation.ID) {
		t.Fatalf("missing operation not reported: %v", err)
	}
}
