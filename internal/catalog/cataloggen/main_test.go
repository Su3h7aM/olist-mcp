package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/labels"
)

func TestGenerateReferencesAndDeterminism(t *testing.T) {
	spec := []byte(`{"paths":{"/things/{id}":{"parameters":[{"$ref":"#/components/parameters/id"}],"get":{"operationId":"list","parameters":[{"parameter":"status","name":"status","in":"query","schema":{"enum":["open","closed"]},"x-enumDescriptions":["Open","Closed"]}],"responses":{"200":{"content":{"application/json":{}}}}}}},"components":{"parameters":{"id":{"name":"id","in":"path","schema":{"type":"integer"}}}}}`)
	a, err := generate(spec)
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("output differs")
	}
	for _, part := range []string{`Name: "id"`, `Name: "status"`, `"open"`, `JSON: true`} {
		if !strings.Contains(string(a), part) {
			t.Errorf("output lacks %s", part)
		}
	}
}

func TestGenerateRejectsUnknownReference(t *testing.T) {
	_, err := generate([]byte(`{"paths":{"/x":{"get":{"operationId":"x","parameters":[{"$ref":"#/components/parameters/missing"}]}}}}`))
	if err == nil {
		t.Fatal("accepted unknown reference")
	}
}

func TestGenerateLabelsDeterminismAndSources(t *testing.T) {
	spec := []byte(`{
		"paths": {
			"/orders": {
				"get": {
					"operationId": "listOrders",
					"parameters": [
						{
							"name": "status",
							"in": "query",
							"schema": {"type": "integer", "enum": [0, 1]},
							"x-enumDescriptions": ["0 - WrongParamLabel", "1 - WrongParamLabel2"]
						},
						{
							"name": "origin",
							"in": "query",
							"description": "Filter by origin (0 = Web, 1 = POS)",
							"schema": {"type": "integer", "enum": [0, 1]}
						},
						{
							"name": "format",
							"in": "query",
							"description": "Output format.",
							"schema": {"type": "string", "enum": ["pdf", "png"]}
						}
					],
					"responses": {
						"200": {
							"content": {
								"application/json": {
									"schema": {"$ref": "#/components/schemas/OrderList"}
								}
							}
						}
					}
				}
			}
		},
		"components": {
			"schemas": {
				"BaseOrder": {
					"type": "object",
					"properties": {
						"status": {
							"type": "integer",
							"enum": [0, 1],
							"x-enumDescriptions": ["0 - BaseOpen", "1 - BaseClosed"]
						}
					}
				},
				"Order": {
					"allOf": [
						{"$ref": "#/components/schemas/BaseOrder"},
						{
							"properties": {
								"status": {
									"type": "integer",
									"enum": [0, 1],
									"x-enumDescriptions": ["0 - Open", "1 - Closed"]
								},
								"kind": {
									"type": "string",
									"description": "Kind: E (entry), S (exit)",
									"enum": ["E", "S"]
								},
								"role": {
									"type": "string",
									"description": "User role\n- \"admin\" - Admin\n- \"\" (vazio) - Default",
									"enum": ["admin", ""]
								}
							}
						}
					]
				},
				"OrderList": {
					"type": "object",
					"properties": {
						"itens": {
							"type": "array",
							"items": {"$ref": "#/components/schemas/Order"}
						},
						"paginacao": {"type": "object"}
					}
				}
			}
		}
	}`)

	a, auditA, hashA, err := generateLabels(spec)
	if err != nil {
		t.Fatal(err)
	}
	b, auditB, hashB, err := generateLabels(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) || hashA != hashB || len(auditA) != len(auditB) {
		t.Fatal("label generation is not deterministic")
	}

	src := string(a)
	// Response schema wins over query parameter; later allOf overrides BaseOrder.
	for _, want := range []string{
		`{Code: "0", Label: "Open", Source: "x-enumDescriptions"}`,
		`{Code: "0", Label: "Web", Source: "description"}`,
		`{Code: "E", Label: "entry", Source: "description"}`,
		`{Code: "", Label: "Default", Source: "description"}`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated source missing %s", want)
		}
	}
	_, fieldMaps, _ := strings.Cut(src, "var resourceFields")
	if strings.Contains(fieldMaps, "WrongParamLabel") {
		t.Error("query parameter overwrote response schema label")
	}

	report, err := labels.RenderUnlabeledReport(hashA, auditA, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report, `"pdf", "png"`) {
		t.Errorf("report missing unlabeled format enum:\n%s", report)
	}
}

func TestRunLabelsCheckDetectsDrift(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "spec.json")
	ovPath := filepath.Join(dir, "overrides.json")
	outPath := filepath.Join(dir, "labels_gen.go")
	repPath := filepath.Join(dir, "unlabeled.md")

	spec := []byte(`{"paths":{"/x":{"get":{"operationId":"x","parameters":[{"name":"s","in":"query","schema":{"type":"string","enum":["a"]}}],"responses":{"200":{"content":{"application/json":{}}}}}}}}`)
	if err := os.WriteFile(specPath, spec, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ovPath, []byte("{\n  \"entries\": []\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runLabels(specPath, ovPath, outPath, repPath, "", false); err != nil {
		t.Fatalf("runLabels write: %v", err)
	}
	if err := runLabels(specPath, ovPath, outPath, repPath, "", true); err != nil {
		t.Fatalf("runLabels check clean: %v", err)
	}
	if err := os.WriteFile(repPath, []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runLabels(specPath, ovPath, outPath, repPath, "", true); err == nil {
		t.Fatal("runLabels check did not detect drifted report")
	}
}

func TestWriteMedia(t *testing.T) {
	for _, tc := range []struct {
		raw, media string
		ok         bool
	}{
		{`{}`, "", true},
		{`{"requestBody":{"content":{"application/json":{}}}}`, "application/json", true},
		{`{"requestBody":{"content":{"multipart/form-data":{}}}}`, "multipart/form-data", true},
		{`{"requestBody":{"content":{"text/plain":{}}}}`, "", false},
		{`{"requestBody":{"content":{"application/json":{},"multipart/form-data":{}}}}`, "", false},
		{`{"requestBody":{"content":{}}}`, "", false},
	} {
		media, err := writeMedia(json.RawMessage(tc.raw))
		if media != tc.media || (err == nil) != tc.ok {
			t.Errorf("writeMedia(%s) = %q, %v", tc.raw, media, err)
		}
	}
}

func TestGenerateCategoryTreeIsList(t *testing.T) {
	spec := []byte(`{"paths":{"/categorias/todas":{"get":{"operationId":"ListarArvoreCategoriasAction","responses":{"200":{"content":{"application/json":{"schema":{"type":"object"}}}}}}}}}`)
	output, err := generate(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(output), "List: true") {
		t.Fatalf("category tree is not a list: %s", output)
	}
}
