package catalog

import "testing"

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
