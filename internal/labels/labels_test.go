package labels_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/labels"
)

func TestSpecHashMatchesCatalogAndDocs(t *testing.T) {
	if labels.SpecSHA256 == "" {
		t.Fatal("labels.SpecSHA256 is empty")
	}
	if labels.SpecSHA256 != catalog.SpecSHA256 {
		t.Fatalf("labels.SpecSHA256 = %q, catalog.SpecSHA256 = %q", labels.SpecSHA256, catalog.SpecSHA256)
	}
	doc, err := os.ReadFile("../../docs/olist-api.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), "`"+labels.SpecSHA256+"`") {
		t.Fatal("docs/olist-api.md does not document labels.SpecSHA256")
	}
}

func TestDefaultLookupKnownCodes(t *testing.T) {
	cases := []struct {
		resource string
		field    string
		code     string
		want     string
		source   labels.Source
	}{
		// Direct x-enumDescriptions on schema
		{"pedidos", "situacao", "0", "open", labels.SourceEnumDescription},
		{"pedidos", "situacao", "3", "approved", labels.SourceEnumDescription},
		{"/pedidos", "situacao", "2", "cancelled", labels.SourceEnumDescription},
		{"contatos", "situacao", "B", "active", labels.SourceEnumDescription},
		{"contatos", "tipoPessoa", "J", "legal_entity", labels.SourceEnumDescription},
		{"produtos", "tipo", "S", "simple", labels.SourceEnumDescription},
		{"produtos", "tipo", "K", "kit", labels.SourceEnumDescription},
		{"notas", "tipo", "S", "outgoing", labels.SourceEnumDescription},
		{"notas/itens", "tipo", "S", "service", labels.SourceEnumDescription},
		{"formas-envio", "situacao", "1", "enabled", labels.SourceEnumDescription},
		{"formas-envio", "situacao", "2", "disabled", labels.SourceEnumDescription},
		// Parent parameter x-enumDescriptions
		{"caixa", "tipo", "D", "outgoing", labels.SourceEnumDescription},
		{"contas-bancarias", "banco", "001", "bank_of_brazil", labels.SourceEnumDescription},
		{"contas-bancarias", "banco", "OUTRO", "other", labels.SourceEnumDescription},
		{"contas-receber", "situacao", "aberto", "open", labels.SourceEnumDescription},
		// Field/parameter description parsing
		{"pedidos", "origemPedido", "0", "sales_order", labels.SourceEnumDescription},
		{"pedidos", "origemPedido", "1", "point_of_sale", labels.SourceEnumDescription},
		{"usuarios", "tipo", "", "standard_user", labels.SourceDescription},
		{"usuarios", "tipo", "vendedor", "salesperson", labels.SourceDescription},
		{"estoque/logs-movimentacao", "tipo", "E", "incoming", labels.SourceDescription},
		{"notas/comprovante", "layout", "P", "standard", labels.SourceDescription},
		{"crm/assuntos", "situacao", "pendente", "pending_actions", labels.SourceDescription},
	}

	for _, tc := range cases {
		got := labels.Lookup(tc.resource, tc.field, tc.code)
		if !got.Known || got.Code != tc.code || got.Label != tc.want || got.Source != tc.source {
			t.Errorf("Lookup(%q, %q, %q) = %+v, want Known=true Label=%q Source=%q",
				tc.resource, tc.field, tc.code, got, tc.want, tc.source)
		}
		if got.String() != tc.want {
			t.Errorf("Result.String() = %q, want %q", got.String(), tc.want)
		}
	}

	gotInt := labels.LookupInt("pedidos", "situacao", 3)
	if !gotInt.Known || gotInt.Code != "3" || gotInt.Label != "approved" {
		t.Errorf("LookupInt(pedidos, situacao, 3) = %+v", gotInt)
	}

	gotSchema := labels.LookupSchema("ObterPedidoModelResponse", "situacao", "0")
	if !gotSchema.Known || gotSchema.Label != "open" || gotSchema.Source != labels.SourceEnumDescription {
		t.Errorf("LookupSchema(ObterPedidoModelResponse, situacao, 0) = %+v", gotSchema)
	}
}

func TestLookupUnknownReturnsExplicitUnknownWithCode(t *testing.T) {
	cases := []struct {
		name     string
		resource string
		field    string
		code     string
	}{
		{"unknown code", "pedidos", "situacao", "999"},
		{"unknown field", "pedidos", "doesNotExist", "abc"},
		{"unknown resource", "does-not-exist", "situacao", "1"},
		{"unknown enum code", "notas/comprovante", "format", "docx"},
		{"empty unknown code", "pedidos", "situacao", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := labels.Lookup(tc.resource, tc.field, tc.code)
			wantLabel := "unknown (" + tc.code + ")"
			if got.Known {
				t.Fatalf("expected Known=false, got %+v", got)
			}
			if got.Source != labels.SourceUnknown {
				t.Fatalf("expected Source=%q, got %q", labels.SourceUnknown, got.Source)
			}
			if got.Code != tc.code {
				t.Fatalf("expected Code=%q, got %q", tc.code, got.Code)
			}
			if got.Label != wantLabel || got.String() != wantLabel {
				t.Fatalf("expected Label=%q, got %q", wantLabel, got.Label)
			}
		})
	}
}

func TestOverridesValidationAndPrecedence(t *testing.T) {
	validJSON := []byte(`{
  "entries": [
    {
      "resource": "notas/comprovante",
      "field": "format",
      "code": "pdf",
      "label": "PDF",
      "source": "docs/olist-api.md"
    }
  ]
}
`)
	overrides, err := labels.ParseOverrides(validJSON)
	if err != nil {
		t.Fatalf("ParseOverrides valid: %v", err)
	}
	cat, err := labels.New(overrides)
	if err != nil {
		t.Fatalf("New with valid override: %v", err)
	}
	got := cat.Lookup("notas/comprovante", "format", "pdf")
	if !got.Known || got.Label != "PDF" || got.Source != labels.SourceOverride {
		t.Fatalf("Lookup overridden code = %+v", got)
	}
	// Other unlabeled codes in the same field stay unknown.
	other := cat.Lookup("notas/comprovante", "format", "png")
	if other.Known || other.Label != "unknown (png)" {
		t.Fatalf("Lookup non-overridden code = %+v", other)
	}

	// Unlabeled report reflects the override.
	unlabeled := cat.Unlabeled()
	for _, u := range unlabeled {
		if u.Resource == "notas/comprovante" && u.Field == "format" {
			for _, c := range u.UnlabeledCodes {
				if c == "pdf" {
					t.Fatal("overridden code pdf still listed as unlabeled")
				}
			}
		}
	}

	// Reject missing source, missing label, missing scope, duplicates, unsorted, and OpenAPI shadowing.
	badInputs := []struct {
		name string
		raw  string
	}{
		{"missing source", `{"entries":[{"resource":"notas/comprovante","field":"format","code":"pdf","label":"PDF","source":""}]}`},
		{"missing label", `{"entries":[{"resource":"notas/comprovante","field":"format","code":"pdf","label":"","source":"doc"}]}`},
		{"missing scope", `{"entries":[{"field":"format","code":"pdf","label":"PDF","source":"doc"}]}`},
		{"leading slash", `{"entries":[{"resource":"/notas/comprovante","field":"format","code":"pdf","label":"PDF","source":"doc"}]}`},
		{"duplicate", `{"entries":[{"resource":"notas/comprovante","field":"format","code":"pdf","label":"PDF","source":"doc"},{"resource":"notas/comprovante","field":"format","code":"pdf","label":"PDF","source":"doc"}]}`},
		{"unsorted", `{"entries":[{"resource":"notas/comprovante","field":"format","code":"png","label":"PNG","source":"doc"},{"resource":"notas/comprovante","field":"format","code":"pdf","label":"PDF","source":"doc"}]}`},
		{"unknown field", `{"entries":[{"resource":"notas/comprovante","field":"format","code":"pdf","label":"PDF","source":"doc","extra":1}]}`},
	}
	for _, tc := range badInputs {
		if _, err := labels.ParseOverrides([]byte(tc.raw)); err == nil {
			t.Errorf("ParseOverrides(%s) succeeded, want error", tc.name)
		}
	}

	// Shadowing an already-documented OpenAPI code must fail in New.
	_, err = labels.New([]labels.Override{{
		Resource: "pedidos",
		Field:    "situacao",
		Code:     "0",
		Label:    "Custom",
		Source:   "test",
	}})
	if err == nil {
		t.Fatal("New accepted override shadowing documented OpenAPI label")
	}
}

func TestImmutabilityAndUnlabeledReport(t *testing.T) {
	cat := labels.Default()
	fields := cat.Fields("pedidos")
	if len(fields) == 0 {
		t.Fatal("expected fields for pedidos")
	}
	fields[0].Entries[0].Label = "mutated"
	again := cat.Fields("pedidos")
	if again[0].Entries[0].Label == "mutated" {
		t.Fatal("catalog fields are mutable")
	}

	audit := labels.AuditEntries()
	if len(audit) != 190 {
		t.Fatalf("got %d audit entries, want 190", len(audit))
	}
	if len(cat.Unlabeled()) != 0 {
		t.Fatalf("got %d unlabeled enums, want 0", len(cat.Unlabeled()))
	}

	data, err := os.ReadFile("overrides.json")
	if err != nil {
		t.Fatal(err)
	}
	overrides, err := labels.ParseOverrides(data)
	if err != nil {
		t.Fatal(err)
	}
	report, err := labels.RenderUnlabeledReport(labels.SpecSHA256, audit, overrides)
	if err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile("unlabeled.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(committed) != report {
		t.Fatal("committed unlabeled.md does not match RenderUnlabeledReport")
	}
}
