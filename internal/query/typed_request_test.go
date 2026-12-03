package query

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

const (
	cursorList  = "ListarPedidosAction"
	cursorWrite = "CriarPedidoAction"
)

func cursorCredential() *policy.Credential {
	return &policy.Credential{ID: "credential", Accounts: map[string]map[string]policy.ModuleGrant{
		"first": {
			"orders":   {Level: catalog.Read, Filters: map[string]map[string][]string{cursorList: {"situacao": {"1"}}}},
			"contacts": {Level: catalog.Read},
		},
		"second": {"orders": {Level: catalog.Read}},
	}}
}

// An open cursor stays valid while what the selected accounts let the caller
// read stays the same, and no longer.
func TestCursorScopeFollowsTheReadAccessOfTheSelectedAccounts(t *testing.T) {
	input := readInput{readRequest: readRequest{Entity: "orders"}, Accounts: []string{"first"}}
	grants := []readGrant{{AccountID: accountA, AccountSlug: "first"}}
	scope := func(tool string, credential *policy.Credential) [32]byte {
		return cursorScope(tool, credential, input, grants)
	}
	open := scope("orders", cursorCredential())
	set := func(account, module string, grant policy.ModuleGrant) func(*policy.Credential) {
		return func(c *policy.Credential) { c.Accounts[account][module] = grant }
	}
	read := func(level catalog.Capability, filters map[string]map[string][]string) policy.ModuleGrant {
		return policy.ModuleGrant{Level: level, Filters: filters}
	}
	filtered := func(situation string) map[string]map[string][]string {
		return map[string]map[string][]string{cursorList: {"situacao": {situation}}}
	}
	withWrite := filtered("1")
	withWrite[cursorWrite] = map[string][]string{"origem": {"fictional"}}
	for name, tc := range map[string]struct {
		change func(*policy.Credential)
		valid  bool
	}{
		"nothing":                        {func(*policy.Credential) {}, true},
		"raised level":                   {set("first", "orders", read(catalog.Delete, filtered("1"))), true},
		"filter of a write route":        {set("first", "orders", read(catalog.InsertEdit, withWrite)), true},
		"raised level of related module": {set("first", "contacts", read(catalog.InsertEdit, nil)), true},
		"unselected account loses read":  {func(c *policy.Credential) { delete(c.Accounts["second"], "orders") }, true},
		"unselected account gains read":  {set("second", "contacts", read(catalog.Read, nil)), true},
		"unselected account filter":      {set("second", "orders", read(catalog.Read, filtered("3"))), true},
		"root read revoked":              {func(c *policy.Credential) { delete(c.Accounts["first"], "orders") }, false},
		"related read revoked":           {func(c *policy.Credential) { delete(c.Accounts["first"], "contacts") }, false},
		"read gained":                    {set("first", "products", read(catalog.Read, nil)), false},
		"read filter changed":            {set("first", "orders", read(catalog.Read, filtered("2"))), false},
		"read filter removed":            {set("first", "orders", read(catalog.Read, nil)), false},
		"related read filter added": {set("first", "contacts", read(catalog.Read, map[string]map[string][]string{
			"ListarContatosAction": {"codigo": {"fictional"}},
		})), false},
		"another credential": {func(c *policy.Credential) { c.ID = "other" }, false},
	} {
		credential := cursorCredential()
		tc.change(credential)
		if valid := scope("orders", credential) == open; valid != tc.valid {
			t.Errorf("%s: cursor valid = %v, want %v", name, valid, tc.valid)
		}
	}
	if scope("contacts", cursorCredential()) == open {
		t.Error("a cursor of one tool is valid for another")
	}
}

// The cursors of the releases before module levels hashed another structure,
// so the cutover ends them.
func TestCursorsFromBeforeModuleLevelsAreInvalid(t *testing.T) {
	cipher, err := newCursorCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	reader := &TypedReader{cursor: cipher}
	credential := cursorCredential()
	input := readInput{readRequest: readRequest{Entity: "orders"}, Accounts: []string{"first"}}
	grants := []readGrant{{AccountID: accountA, AccountSlug: "first", ReadModules: map[string]bool{"orders": true, "contacts": true}}}
	data, err := json.Marshal(struct {
		Credential string
		Input      readInput
		Grants     []readGrant
		Filters    map[string]map[string]map[string]map[string][]string
	}{credential.ID, input, grants, map[string]map[string]map[string]map[string][]string{
		"first": {"orders:read": credential.Accounts["first"]["orders"].Filters, "contacts:read": nil},
	}})
	if err != nil {
		t.Fatal(err)
	}
	old := reader.signCursor(pageCursor{}, sha256.Sum256(data))
	if _, err := reader.parseCursor(old, cursorScope("orders", credential, input, grants)); err != invalidCursor {
		t.Fatalf("cursor from before the cutover = %v, want %v", err, invalidCursor)
	}
}

// The literal read checks use the level rule, so every root needs a module that
// offers read.
func TestEveryReadRootModuleOffersRead(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	for _, entity := range model.entities {
		if entity.module != "" && !slices.Contains(catalog.OfferedLevels(entity.module), catalog.Read) {
			t.Errorf("%s uses module %s, which does not offer read", entity.name, entity.module)
		}
	}
}

// A level above read reads like read, with the same fixed filters.
func TestHigherLevelsReadWithTheSameFilters(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	reader := TypedReader{model: model}
	var first []string
	for _, level := range []catalog.Capability{catalog.Read, catalog.InsertEdit, catalog.Delete} {
		credential := &policy.Credential{ID: "credential", Accounts: map[string]map[string]policy.ModuleGrant{"first": {"orders": {Level: level}}}}
		roots := reader.ReadEntities(credential)
		if len(roots) == 0 || first != nil && !slices.Equal(roots, first) {
			t.Fatalf("%s roots = %v, read roots = %v", level, roots, first)
		}
		first = roots
	}
}
