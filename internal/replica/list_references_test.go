package replica

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

type referenceSchema struct {
	Ref        string `json:"$ref"`
	Properties map[string]*referenceSchema
	Items      *referenceSchema
	AllOf      []*referenceSchema
}

type referenceContract struct {
	Paths map[string]struct {
		Get struct {
			Responses map[string]struct {
				Content map[string]struct{ Schema *referenceSchema }
			}
		}
	}
	Components struct{ Schemas map[string]*referenceSchema }
}

func (c referenceContract) property(schema *referenceSchema, key string) *referenceSchema {
	if schema == nil {
		return nil
	}
	if schema.Ref != "" {
		return c.property(c.Components.Schemas[strings.TrimPrefix(schema.Ref, schemaProperties)], key)
	}
	if field := schema.Properties[key]; field != nil {
		return field
	}
	for _, part := range schema.AllOf {
		if field := c.property(part, key); field != nil {
			return field
		}
	}
	return nil
}

func (c referenceContract) listRow(op catalog.Operation) *referenceSchema {
	response := c.Paths[op.Path].Get.Responses["200"].Content["application/json"].Schema
	if page := c.property(response, "itens"); page != nil {
		response = page
	}
	if response != nil && response.Items != nil {
		return response.Items
	}
	return response
}

func TestListReferencePathsMatchContract(t *testing.T) {
	path := os.Getenv("OLIST_SPEC")
	if path == "" {
		path = "../../.refs/olist-api-v3/swagger.json"
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skip("set OLIST_SPEC to the pinned Olist contract")
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != catalog.SpecSHA256 {
		t.Fatalf("contract hash = %s, want %s", got, catalog.SpecSHA256)
	}
	var contract referenceContract
	if err := json.Unmarshal(data, &contract); err != nil {
		t.Fatal(err)
	}
	for _, spec := range Registry() {
		if len(spec.listReferencePaths) == 0 {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			op, ok := catalog.ByID(spec.ListOperation)
			if !ok || op.Method != "GET" || spec.StorePage == nil && spec.StoreParentPage == nil {
				t.Fatalf("missing list operation or store for %s", spec.ListOperation)
			}
			row := contract.listRow(op)
			for column, key := range spec.listReferencePaths {
				if !slices.ContainsFunc(spec.Relations, func(ref ResourceRelation) bool { return ref.Column == column }) {
					t.Errorf("%s is not a registered reference", column)
				}
				if contract.property(row, key) == nil {
					t.Errorf("%s reads %q, which is absent from the %s list record", column, key, op.ID)
				}
			}
		})
	}
}
