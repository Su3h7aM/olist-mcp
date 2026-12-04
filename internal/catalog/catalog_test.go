package catalog

import (
	"os"
	"strings"
	"testing"
)

func TestCatalog(t *testing.T) {
	if doc, err := os.ReadFile("../../docs/olist-api.md"); err == nil {
		if !strings.Contains(string(doc), "`"+SpecSHA256+"`") {
			t.Fatal("catalog hash is not documented")
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	ops := Operations()
	if len(ops) != 232 {
		t.Fatalf("got %d operations", len(ops))
	}
	op, ok := Find("GET", "/contas-receber")
	if !ok || !op.JSON {
		t.Fatal("missing receivables operation")
	}
	p, ok := op.QueryParameter("situacao")
	if !ok || p.Type != "string" || !p.Valid("atrasadas") || p.Valid("unknown") {
		t.Fatalf("unexpected parameter: %+v", p)
	}
	p, ok = op.QueryParameter("marcadores")
	if !ok || !p.Array || p.Type != "string" {
		t.Fatalf("unexpected array: %+v", p)
	}
	op.Query[0].Name = "changed"
	ops[0].Path = "changed"
	again, _ := Find("GET", "/contas-receber")
	if again.Query[0].Name == "changed" {
		t.Fatal("catalog is mutable")
	}
	for _, v := range []struct {
		path string
		want bool
	}{{"/pedidos/123", true}, {"/pedidos/", false}, {"/pedidos/%31", false}, {"/pedidos/123456789012345678901", false}, {"/pedidos/../info", false}} {
		_, got := Find("GET", v.path)
		if got != v.want {
			t.Errorf("Find(%q) = %v", v.path, got)
		}
	}
}

func TestParameterValid(t *testing.T) {
	for _, tc := range []struct {
		p     Parameter
		value string
		want  bool
	}{
		{Parameter{Type: "integer"}, "12", true}, {Parameter{Type: "integer"}, "1.2", false},
		{Parameter{Type: "number"}, "1.2", true}, {Parameter{Type: "number"}, "NaN", false},
		{Parameter{Type: "boolean"}, "true", true}, {Parameter{Type: "boolean"}, "1", false},
		{Parameter{Type: "string", Enum: []string{"a"}}, "b", false}, {Parameter{Type: "unknown"}, "x", false},
	} {
		if got := tc.p.Valid(tc.value); got != tc.want {
			t.Errorf("%+v.Valid(%q) = %v", tc.p, tc.value, got)
		}
	}
}

func TestMCPQueryParameterDescriptions(t *testing.T) {
	for _, operation := range Operations() {
		if _, document := operation.Document(); !document && !operation.MirrorWrite() {
			continue
		}
		for _, parameter := range operation.Query {
			english := operation.EnglishQueryDescription(parameter.Name)
			if parameter.Description != "" && (english == "" || english == parameter.Description) {
				t.Errorf("%s.%s needs a reviewed English description", operation.ID, parameter.Name)
			}
		}
	}
}
