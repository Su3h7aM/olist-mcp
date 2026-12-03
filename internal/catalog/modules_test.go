package catalog

import (
	"slices"
	"testing"
)

func TestModuleCoverage(t *testing.T) {
	for _, op := range Operations() {
		if !op.Scope().Supported() {
			t.Errorf("%s (%s %s, tag %q) has no supported module capability", op.ID, op.Method, op.Path, op.Tag)
		}
	}
}

func TestDeleteThatEditsAParentUsesInsertEdit(t *testing.T) {
	for id, module := range map[string]string{
		"ExcluirMarcadoresContaPagarAction":   "payables",
		"ExcluirMarcadoresContaReceberAction": "receivables",
		"ExcluirProdutoListaDePrecosAction":   "price_lists",
		"ExcluirMarcadoresOrdemCompraAction":  "purchase_orders",
		"ExcluirMarcadoresOrdemServicoAction": "service_orders",
	} {
		op, ok := ByID(id)
		want := Scope{Module: module, Capability: InsertEdit}
		if !ok || op.Method != "DELETE" || op.Scope() != want {
			t.Errorf("%s has scope %s, want %s", id, op.Scope(), want)
		}
	}
}

func TestLoadModulesRejectsInvalidCapabilities(t *testing.T) {
	for name, data := range map[string]string{
		"missing": `{"modules":[{"id":"contacts","label":"Contacts"}]}`,
		"empty":   `{"modules":[{"id":"contacts","label":"Contacts","capabilities":[]}]}`,
		"unknown": `{"modules":[{"id":"contacts","label":"Contacts","capabilities":["read","write"]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("accepted an invalid module")
				}
			}()
			loadModules([]byte(data))
		})
	}
}

func TestLevelIncludesLowerLevels(t *testing.T) {
	levels := []Capability{Read, InsertEdit, Delete}
	for i, level := range levels {
		for j, capability := range levels {
			if got := level.Includes(capability); got != (i >= j) {
				t.Errorf("%s includes %s = %t", level, capability, got)
			}
		}
		for _, unknown := range []Capability{"", "write"} {
			if level.Includes(unknown) || unknown.Includes(level) {
				t.Errorf("%s and %q include each other", level, unknown)
			}
		}
	}
}

func TestOfferedLevels(t *testing.T) {
	for module, want := range map[string][]Capability{
		"orders":   {Read, InsertEdit, Delete},
		"payables": {Read, InsertEdit},
		"users":    {Read},
		// Olist offers delete on shipping, but no operation uses it.
		"shipping": {Read, InsertEdit},
		"ads":      nil,
		"triggers": nil,
		"missing":  nil,
	} {
		if got := OfferedLevels(module); !slices.Equal(got, want) {
			t.Errorf("OfferedLevels(%s) = %v, want %v", module, got, want)
		}
	}
	// Every offered level covers an operation, and every served operation has
	// its level offered.
	for _, module := range Modules() {
		for _, level := range OfferedLevels(module) {
			if len(ScopeOperations(Scope{module, level})) == 0 {
				t.Errorf("%s offers %s without an operation", module, level)
			}
		}
	}
	for _, op := range Operations() {
		if op.Served() && !op.Scope().Offered() {
			t.Errorf("%s needs %s, which is not offered", op.ID, op.Scope())
		}
	}
	for _, document := range Documents() {
		op, _ := ByID(document.OperationID)
		if scope := op.Scope(); scope.Capability != Read || !scope.Offered() {
			t.Errorf("document %s has no offered read module: %s", document.Kind, scope)
		}
	}
}

func TestCapLevel(t *testing.T) {
	for _, tt := range []struct {
		module      string
		level, want Capability
	}{
		{"orders", Delete, Delete},
		{"shipping", Delete, InsertEdit},
		{"users", Delete, Read},
		{"payables", Read, Read},
		{"ads", Delete, ""},
		{"missing", Read, ""},
		{"orders", "", ""},
	} {
		if got := CapLevel(tt.module, tt.level); got != tt.want {
			t.Errorf("CapLevel(%s, %s) = %q, want %q", tt.module, tt.level, got, tt.want)
		}
	}
}
