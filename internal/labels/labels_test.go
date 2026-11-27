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
		{"pedidos", "situacao", "0", "Aberta", labels.SourceEnumDescription},
		{"pedidos", "situacao", "3", "Aprovada", labels.SourceEnumDescription},
		{"/pedidos", "situacao", "2", "Cancelada", labels.SourceEnumDescription},
		{"contatos", "situacao", "B", "Ativo", labels.SourceEnumDescription},
		{"contatos", "tipoPessoa", "J", "Juridica", labels.SourceEnumDescription},
		{"produtos", "tipo", "S", "Simples", labels.SourceEnumDescription},
		{"produtos", "tipo", "K", "Kit", labels.SourceEnumDescription},
		{"notas", "tipo", "S", "Saida", labels.SourceEnumDescription},
		{"notas/itens", "tipo", "S", "Servico", labels.SourceEnumDescription},
		{"formas-envio", "situacao", "1", "Habilitada", labels.SourceEnumDescription},
		{"formas-envio", "situacao", "2", "Desabilitada", labels.SourceEnumDescription},
		// Parent parameter x-enumDescriptions
		{"caixa", "tipo", "D", "Saida", labels.SourceEnumDescription},
		{"contas-bancarias", "banco", "001", "Banco Brasil", labels.SourceEnumDescription},
		{"contas-bancarias", "banco", "OUTRO", "Outro", labels.SourceEnumDescription},
		{"contas-receber", "situacao", "aberto", "Aberto", labels.SourceEnumDescription},
		// Field/parameter description parsing
		{"pedidos", "origemPedido", "0", "Pedido Venda", labels.SourceEnumDescription},
		{"pedidos", "origemPedido", "1", "Pdv", labels.SourceEnumDescription},
		{"usuarios", "tipo", "", "Usuário padrão", labels.SourceDescription},
		{"usuarios", "tipo", "vendedor", "Vendedor", labels.SourceDescription},
		{"estoque/logs-movimentacao", "tipo", "E", "entrada", labels.SourceDescription},
		{"notas/comprovante", "layout", "P", "Padrão", labels.SourceDescription},
		{"crm/assuntos", "situacao", "pendente", "Com ações pendentes", labels.SourceDescription},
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
	if !gotInt.Known || gotInt.Code != "3" || gotInt.Label != "Aprovada" {
		t.Errorf("LookupInt(pedidos, situacao, 3) = %+v", gotInt)
	}

	gotSchema := labels.LookupSchema("ObterPedidoModelResponse", "situacao", "0")
	if !gotSchema.Known || gotSchema.Label != "Aberta" || gotSchema.Source != labels.SourceEnumDescription {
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
		{"unlabeled enum code", "notas/comprovante", "format", "pdf"},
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
	if len(cat.Unlabeled()) != 4 {
		t.Fatalf("got %d unlabeled enums, want 4", len(cat.Unlabeled()))
	}

	report, err := labels.RenderUnlabeledReport(labels.SpecSHA256, audit, nil)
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
