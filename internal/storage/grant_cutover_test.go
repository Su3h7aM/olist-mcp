package storage

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

const (
	listFilters  = `{"ListarContasReceberAction": {"situacao": ["fictional-open"]}}`
	otherFilters = `{"ListarContasReceberAction": {"situacao": ["fictional-paid"]}}`
	writeFilters = `{"AtualizarContaReceberAction": {}, "CriarContaReceberAction": {"origem": ["fictional-origin"]}}`
	orderFilters = `{"ListarPedidosAction": {"situacao": ["fictional-state"]}}`
)

func oldRow(module string, capability catalog.Capability, filters string) capabilityGrant {
	return capabilityGrant{CredentialID: "c1", AccountID: "a1", Module: module, Capability: capability, Filters: filters, credential: "bot", account: "shop"}
}

func TestGrantCutoverPlanConvertsToOneLevel(t *testing.T) {
	rows := []capabilityGrant{
		oldRow("receivables", catalog.Read, listFilters),
		oldRow("receivables", catalog.InsertEdit, writeFilters),
		oldRow("orders", catalog.InsertEdit, "{}"),
		oldRow("shipping", catalog.Delete, "{}"),
		oldRow("ads", catalog.Read, "{}"),
	}
	plan, output := planGrantCutover(rows, catalogInputs())
	if len(plan.Blocked) != 0 || plan.Digest == "" {
		t.Fatalf("plan = %+v", plan)
	}
	ref := func(module string) GrantRef {
		return GrantRef{CredentialID: "c1", Credential: "bot", Account: "shop", Module: module}
	}
	wantOutput := []levelGrant{
		{"c1", "a1", "orders", catalog.InsertEdit, map[string]map[string][]string{}},
		{"c1", "a1", "receivables", catalog.InsertEdit, map[string]map[string][]string{
			"ListarContasReceberAction": {"situacao": {"fictional-open"}},
			"CriarContaReceberAction":   {"origem": {"fictional-origin"}},
		}},
		{"c1", "a1", "shipping", catalog.InsertEdit, map[string]map[string][]string{}},
	}
	if !reflect.DeepEqual(output, wantOutput) {
		t.Errorf("output = %+v, want %+v", output, wantOutput)
	}
	wantCaps := []GrantCap{{ref("ads"), catalog.Read, ""}, {ref("shipping"), catalog.Delete, catalog.InsertEdit}}
	if !reflect.DeepEqual(plan.Caps, wantCaps) {
		t.Errorf("caps = %+v, want %+v", plan.Caps, wantCaps)
	}
	// A write-only grant gains read.
	wantGains := []GrantGain{{ref("orders"), catalog.Read}, {ref("shipping"), catalog.Read}, {ref("shipping"), catalog.InsertEdit}}
	if !reflect.DeepEqual(plan.Gains, wantGains) {
		t.Errorf("gains = %+v, want %+v", plan.Gains, wantGains)
	}
	wantFilters := []GrantFilter{
		{ref("receivables"), "CriarContaReceberAction", []string{"origem"}},
		{ref("receivables"), "ListarContasReceberAction", []string{"situacao"}},
	}
	if !reflect.DeepEqual(plan.Filters, wantFilters) {
		t.Errorf("filters = %+v, want %+v", plan.Filters, wantFilters)
	}
	if plan.Rows != len(rows) || !slices.Equal(plan.Accounts, []string{"shop"}) {
		t.Errorf("rows = %d, accounts = %v", plan.Rows, plan.Accounts)
	}
	// The report names filters but never holds a value.
	if printed := fmt.Sprintf("%+v", plan); strings.Contains(printed, "fictional-") {
		t.Errorf("plan holds filter values: %s", printed)
	}
}

func TestGrantCutoverPlanBlocksUnrepresentableRows(t *testing.T) {
	for name, tc := range map[string]struct {
		rows              []capabilityGrant
		module, operation string
	}{
		"competing values": {
			rows:   []capabilityGrant{oldRow("receivables", catalog.Read, listFilters), oldRow("receivables", catalog.InsertEdit, otherFilters)},
			module: "receivables", operation: "ListarContasReceberAction",
		},
		"filter of another module": {
			rows:   []capabilityGrant{oldRow("receivables", catalog.Read, orderFilters)},
			module: "receivables", operation: "ListarPedidosAction",
		},
		"filter above the stored level": {
			rows:   []capabilityGrant{oldRow("receivables", catalog.Read, writeFilters)},
			module: "receivables", operation: "CriarContaReceberAction",
		},
		"unknown operation": {
			rows:   []capabilityGrant{oldRow("orders", catalog.Read, `{"GoneAction": {"x": ["1"]}}`)},
			module: "orders", operation: "GoneAction",
		},
		"invalid shape": {
			rows:   []capabilityGrant{oldRow("orders", catalog.Read, `{"ListarPedidosAction": ["x"]}`)},
			module: "orders",
		},
	} {
		t.Run(name, func(t *testing.T) {
			plan, _ := planGrantCutover(tc.rows, catalogInputs())
			if len(plan.Blocked) != 1 || plan.Blocked[0].Module != tc.module || plan.Blocked[0].Operation != tc.operation {
				t.Fatalf("blocked = %+v", plan.Blocked)
			}
			if plan.Digest != "" {
				t.Fatal("a blocked cutover has an approval digest")
			}
			message := (&GrantBlockedError{plan.Blocked}).Error()
			for _, part := range []string{`"bot"`, "c1", `"shop"`, tc.module, tc.operation} {
				if !strings.Contains(message, part) {
					t.Errorf("error %q does not name %q", message, part)
				}
			}
			if strings.Contains(message, "fictional-") {
				t.Errorf("error holds filter values: %q", message)
			}
		})
	}
}

func TestGrantCutoverDigest(t *testing.T) {
	rows := []capabilityGrant{
		oldRow("receivables", catalog.Read, listFilters),
		oldRow("receivables", catalog.InsertEdit, "{}"),
		oldRow("orders", catalog.Read, "{}"),
	}
	digest := func(rows []capabilityGrant, inputs map[string]moduleInputs) string {
		plan, _ := planGrantCutover(rows, inputs)
		return plan.Digest
	}
	approved := digest(rows, catalogInputs())
	reversed := slices.Clone(rows)
	slices.Reverse(reversed)
	if got := digest(reversed, catalogInputs()); got != approved {
		t.Error("the digest depends on the order of the rows")
	}
	edited := slices.Clone(rows)
	edited[0].Filters = otherFilters
	if digest(edited, catalogInputs()) == approved {
		t.Error("a changed filter value keeps the digest")
	}
	if digest(rows[1:], catalogInputs()) == approved {
		t.Error("a removed row keeps the digest")
	}
	// A change of the catalog that does not change the result still needs a
	// new review.
	inputs := catalogInputs()
	inputs["users"] = moduleInputs{Offered: []catalog.Capability{catalog.Read, catalog.Delete}}
	if digest(rows, inputs) == approved {
		t.Error("a changed catalog keeps the digest")
	}
}
