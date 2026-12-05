package vocabulary

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog/naming"
)

// parityDoc is the inventory whose tables, relations and fields this package
// must review. The test reads it, so a name that appears there and has no
// vocabulary row fails here.
const parityDoc = "../../docs/replica-parity.md"

// undocumentedReason explains every entry of undocumentedShapes. D0069 captures
// the key structure of a response the contract does not document before a table
// is designed, so this naming pass fixes the table and its relations and no
// field of it.
const undocumentedReason = "shape not documented, D0069"

// undocumentedShapes are the operations whose 200 application/json response the
// pinned contract does not document: the † rows of section 1 of the parity
// document. The test asserts that this list is exactly the set of † rows, so a
// route that gains or loses a schema must edit the list instead of silently
// changing the coverage of the naming pass.
var undocumentedShapes = map[string]string{
	"ListarCrmAssuntoMarcadoresAction":  undocumentedReason,
	"ListarCrmEstagiosAction":           undocumentedReason,
	"ListarDepositosAction":             undocumentedReason,
	"ListarMarcadoresOrcamentoAction":   undocumentedReason,
	"ListarModelosOrcamentoAction":      undocumentedReason,
	"ObterAnexosProdutoAction":          undocumentedReason,
	"ObterMarcadoresContaPagarAction":   undocumentedReason,
	"ObterMarcadoresContaReceberAction": undocumentedReason,
	"ObterMarcadoresNotaFiscalAction":   undocumentedReason,
	"ObterMarcadoresOrdemCompraAction":  undocumentedReason,
	"ObterMarcadoresOrdemServicoAction": undocumentedReason,
	"ObterMarcadoresPedidoAction":       undocumentedReason,
	"ObterProdutoKitAction":             undocumentedReason,
}

// childShapeExceptions lists the child tables outside the
// <parent singular>_<child> shape, with the reason that keeps the name.
var childShapeExceptions = map[string]string{
	"stock_movement_logs": "a movement line belongs to the product's stock position, not to one stock item row",
}

// roleRelations lists the relations that carry a business role instead of the
// target table. The foreign-key column follows the role (parent_category_id,
// parent_product_id, responsible_user_id), and that is the existing schema.
var roleRelations = map[string]string{
	"carrier_contact":  "a document names a carrier contact",
	"variant":          "the product detail names other product IDs as its variants",
	"parent_category":  "the parent of a category is another category (product_categories.parent_category_id)",
	"parent_product":   "the parent of a product is another product (products.parent_product_id)",
	"responsible_user": "a CRM action has an owner and a responsible user (crm_actions.responsible_user_id)",
	"supplier_contact": "a product supplier names a contact (product_suppliers.supplier_contact_id)",
	"seller_contact":   "the seller on a service order is a contact (service_orders.seller_contact_id)",
}

// unclearEdges lists the reference edges that section 3.1 states but whose
// field the contract does not type, so this pass names no relation for them.
var unclearEdges = map[string]string{
	"service_orders -> shipping_methods": "the model names idForma with no type (section 5, open question 6)",
}

var codeSpan = regexp.MustCompile("`([^`]+)`")

type relationRow struct {
	key    Key
	name   string
	target string
}

type parity struct {
	lines     []string
	tables    map[string]string   // table name -> upstream source
	source    map[string]string   // upstream source -> table name
	parent    map[string]string   // child table -> parent table
	children  map[string][]string // table name -> child table names
	relations []relationRow
	reviewed  map[string]bool // "kind upstream" for every review row
}

func newParity(t *testing.T) *parity {
	t.Helper()
	var lines []string
	if data, err := os.ReadFile(parityDoc); err == nil {
		lines = strings.Split(string(data), "\n")
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	p := &parity{
		lines:    lines,
		tables:   make(map[string]string),
		source:   make(map[string]string),
		parent:   make(map[string]string),
		children: make(map[string][]string),
		reviewed: make(map[string]bool),
	}
	for _, item := range Inventory() {
		if item.Kind != Table {
			continue
		}
		name, ok := English(Table, item.Scope, item.Olist)
		if !ok {
			t.Fatalf("%s has no reviewed table name", item.Key)
		}
		key := tableSource(item.Scope, item.Olist)
		if other, exists := p.tables[name]; exists && !(sharesTable(name, other) && sharesTable(name, key)) {
			t.Fatalf("sources %q and %q both map to table %q", other, key, name)
		}
		if other, exists := p.source[key]; exists {
			t.Fatalf("source %q maps to tables %q and %q", key, other, name)
		}
		p.source[key] = name
		if _, alias := p.tables[name]; alias {
			continue
		}
		p.tables[name] = key
		if item.Scope == "" {
			continue
		}
		parent, ok := p.source[item.Scope]
		if !ok {
			t.Fatalf("table %q declares parent %q with no table row", name, item.Scope)
		}
		p.parent[name] = parent
		p.children[parent] = append(p.children[parent], name)
	}
	rows, _, err := ParseReview(review)
	if err != nil {
		t.Fatal(err)
	}
	for key := range rows {
		p.reviewed[string(key.Kind)+" "+key.Olist] = true
	}
	targets, err := RelationTargets()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range Inventory() {
		if item.Kind != Relation {
			continue
		}
		name, ok := English(Relation, item.Scope, item.Olist)
		if !ok {
			t.Fatalf("%s has no reviewed relation name", item.Key)
		}
		target, ok := targets[item.Key]
		if !ok {
			t.Fatalf("%s has no reviewed target table", item.Key)
		}
		p.relations = append(p.relations, relationRow{key: item.Key, name: name, target: target})
	}
	if len(p.tables) == 0 || len(p.relations) == 0 {
		t.Fatal("no reviewed table or relation rows")
	}
	for name := range p.children {
		slices.Sort(p.children[name])
	}
	return p
}

// TestParityNames is the naming contract of the replica parity work: every table,
// relation and field the parity document names has one reviewed row, and every
// row follows the convention of D0069.
func TestParityNames(t *testing.T) {
	p := newParity(t)
	t.Run("table convention", p.checkTableConvention)
	t.Run("relation convention", p.checkRelationConvention)
	t.Run("origin columns", p.checkOriginColumns)
	if len(p.lines) > 0 {
		t.Run("tables are named", p.checkTablesNamed)
		t.Run("edges are named", p.checkEdges)
		t.Run("references are named", p.checkReferences)
		t.Run("undocumented shapes are excluded", p.checkUndocumented)
	}
}

func (p *parity) checkTablesNamed(t *testing.T) {
	named := make(map[string]bool)
	for _, section := range []struct{ heading, column string }{
		{"## 1. Every documented", "proposed table"},
		{"### 2.1 Resource registry", "proposed tables"},
	} {
		rows := p.table(t, section.heading)
		index := p.column(t, rows, section.column)
		for _, row := range rows[1:] {
			for _, name := range codeSpans(row[index]) {
				base, _, _ := strings.Cut(name, ".")
				if base == "none" {
					continue
				}
				named[base] = true
				if scan, ok := strings.CutSuffix(base, "_scan"); ok {
					if _, exists := p.tables[scan]; !exists {
						t.Errorf("%s names scan table %q, but there is no table %q", section.heading, base, scan)
					}
					continue
				}
				if _, exists := p.tables[base]; !exists {
					t.Errorf("%s names table %q with no vocabulary table row", section.heading, base)
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.tables)) {
		if !named[name] {
			t.Errorf("table %q has no row in the parity document", name)
		}
	}
}

func (p *parity) checkTableConvention(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(p.tables)) {
		if !naming.Slug(name) {
			t.Errorf("table %q is not lowercase snake_case", name)
		}
		parent, child := p.parent[name]
		if !child {
			if !plural(name) {
				t.Errorf("top-level table %q is not plural", name)
			}
			continue
		}
		if reason, ok := childShapeExceptions[name]; ok {
			t.Logf("table %q keeps its shape: %s", name, reason)
			continue
		}
		if want := singular(parent) + "_"; !strings.HasPrefix(name, want) {
			t.Errorf("child table %q does not start with %q, the singular of its parent %q", name, want, parent)
		}
	}
}

func (p *parity) checkRelationConvention(t *testing.T) {
	columns := make(map[string]bool)
	names := make(map[string][]string)
	for _, relation := range p.relations {
		if !naming.Slug(relation.name) {
			t.Errorf("%s: relation name %q is not lowercase snake_case", relation.key, relation.name)
		}
		source, ok := p.source[relation.key.Scope]
		if !ok {
			t.Errorf("%s: no table loads from its scope", relation.key)
		}
		column := source + "." + relation.name + "_id"
		if columns[column] && p.tables[source] == relation.key.Scope {
			t.Errorf("%s writes column %q twice", relation.key, column)
		}
		columns[column] = true
		if _, ok := p.tables[relation.target]; !ok {
			t.Errorf("%s targets table %q with no vocabulary table row", relation.key, relation.target)
			continue
		}
		names[relation.target] = append(names[relation.target], relation.name)
		parent, child := p.parent[relation.target]
		if child {
			if _, ok := childShapeExceptions[relation.target]; ok {
				continue
			}
			if want := singular(parent) + "_" + relation.name; want != relation.target {
				t.Errorf("%s names child table %q, but %q from %q is %q", relation.key, relation.target, relation.name, parent, want)
			}
			continue
		}
		if _, ok := roleRelations[relation.name]; ok {
			continue
		}
		if want := singular(relation.target); want != relation.name {
			t.Errorf("%s names the relation %q, but its target %q is singular %q", relation.key, relation.name, relation.target, want)
		}
	}
	for _, target := range slices.Sorted(maps.Keys(names)) {
		concepts := make(map[string]bool)
		for _, name := range names[target] {
			if _, role := roleRelations[name]; !role {
				concepts[name] = true
			}
		}
		if len(concepts) > 1 {
			t.Errorf("table %q is named by several concepts %v; keep one name", target, slices.Sorted(maps.Keys(concepts)))
		}
	}
	for _, table := range slices.Sorted(maps.Keys(p.children)) {
		for _, child := range p.children[table] {
			named := false
			for _, relation := range p.relations {
				if relation.target == child && p.source[relation.key.Scope] == table {
					named = true
				}
			}
			if !named {
				t.Errorf("child table %q has no relation from its parent %q", child, table)
			}
		}
	}
}

func (p *parity) checkEdges(t *testing.T) {
	rows := p.table(t, "### 3.1 Edges")
	unclear := make(map[string]bool)
	for _, row := range rows[1:] {
		from := firstWord(row[0])
		if _, ok := p.tables[from]; !ok {
			t.Errorf("edge source %q has no vocabulary table row", from)
			continue
		}
		for _, part := range strings.Split(row[1], ",") {
			part = strings.TrimSpace(strings.ReplaceAll(part, "`", ""))
			lower := strings.ToLower(part)
			switch {
			case strings.HasPrefix(lower, "and "):
				if !strings.Contains(lower, "origem") {
					t.Errorf("edge %q to %q: unexpected phrase", from, part)
				}
				continue
			case strings.Contains(lower, "unclear"):
				unclear[from+" -> "+firstWord(part)] = true
				continue
			}
			to := firstWord(part)
			if !p.edge(from, to) {
				t.Errorf("edge %s -> %s has no relation row", from, to)
			}
		}
	}
	for edge := range unclear {
		if _, ok := unclearEdges[edge]; !ok {
			t.Errorf("edge %s is unclear in the document and has no entry in unclearEdges", edge)
		}
	}
	for edge := range unclearEdges {
		if !unclear[edge] {
			t.Errorf("unclearEdges names %s, but the document does not mark it unclear", edge)
		}
	}
}

func (p *parity) checkReferences(t *testing.T) {
	rows := p.table(t, "### 2.2 References")
	resource, field, target := p.column(t, rows, "resource"), p.column(t, rows, "field in the response"), p.column(t, rows, "target")
	for _, row := range rows[1:] {
		source := firstWord(row[resource])
		if _, ok := p.tables[source]; !ok {
			t.Errorf("reference source %q has no vocabulary table row", source)
		}
		for _, name := range fieldNames(row[field]) {
			if !p.reviewed[string(Field)+" "+name] {
				t.Errorf("%s: field %q has no vocabulary field row", source, name)
			}
		}
		names, skip := targetNames(row[target])
		if skip != "" {
			continue
		}
		for _, name := range names {
			if _, ok := p.tables[name]; !ok {
				t.Errorf("%s: target %q has no vocabulary table row", source, name)
			}
			if !p.edge(source, name) {
				t.Errorf("%s -> %s has no relation row", source, name)
			}
		}
	}
}

func (p *parity) checkUndocumented(t *testing.T) {
	rows := p.table(t, "## 1. Every documented")
	operation, kind, table := p.column(t, rows, "operation ID"), p.column(t, rows, "kind"), p.column(t, rows, "proposed table")
	marked := make(map[string]bool)
	for _, row := range rows[1:] {
		name := firstWord(row[operation])
		if !strings.Contains(row[kind], "†") {
			continue
		}
		marked[name] = true
		if _, ok := undocumentedShapes[name]; !ok {
			t.Errorf("%s documents no response schema and is not in undocumentedShapes (%s)", name, undocumentedReason)
		}
		if len(codeSpans(row[table])) == 0 {
			t.Errorf("%s documents no response schema, but its table is still unnamed", name)
		}
	}
	for name, reason := range undocumentedShapes {
		if !marked[name] {
			t.Errorf("undocumentedShapes lists %s (%s), but the document does not mark it †", name, reason)
		}
	}
}

func (p *parity) checkOriginColumns(t *testing.T) {
	for upstream, name := range map[string]string{"origem.tipo": "origin_type", "origem.id": "origin_id"} {
		if !p.reviewed[string(Field)+" "+upstream] {
			t.Errorf("the polymorphic origin column %q has no vocabulary field row", name)
		}
		if reviewed, ok := English(Field, "gateway", upstream); !ok || reviewed != name {
			t.Errorf("field %q maps to %q, want %q", upstream, reviewed, name)
		}
	}
}

// edge reports whether a relation names the edge, directly or through the child
// table that holds the reference.
func (p *parity) edge(from, to string) bool {
	for _, relation := range p.relations {
		if relation.target != to {
			continue
		}
		source, ok := p.source[relation.key.Scope]
		if ok && (source == from || slices.Contains(p.children[from], source)) {
			return true
		}
	}
	return false
}

func (p *parity) table(t *testing.T, heading string) [][]string {
	t.Helper()
	index := slices.IndexFunc(p.lines, func(line string) bool { return strings.HasPrefix(line, heading) })
	if index < 0 {
		t.Fatalf("%s: heading %q not found", parityDoc, heading)
	}
	var rows [][]string
	for _, line := range p.lines[index+1:] {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			if len(rows) > 0 {
				break
			}
			continue
		}
		rows = append(rows, cells(trimmed))
	}
	if len(rows) < 3 {
		t.Fatalf("%s: no table under %q", parityDoc, heading)
	}
	return append([][]string{rows[0]}, rows[2:]...)
}

func (p *parity) column(t *testing.T, rows [][]string, name string) int {
	t.Helper()
	for i, cell := range rows[0] {
		if cell == name {
			return i
		}
	}
	t.Fatalf("%s: no column %q", parityDoc, name)
	return 0
}

func cells(line string) []string {
	parts := strings.Split(strings.Trim(line, "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func codeSpans(cell string) []string {
	var names []string
	for _, match := range codeSpan.FindAllStringSubmatch(cell, -1) {
		names = append(names, match[1])
	}
	return names
}

func firstWord(cell string) string {
	fields := strings.Fields(strings.ReplaceAll(strings.ReplaceAll(cell, "`", ""), "†", ""))
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], "*")
}

func fieldNames(cell string) []string {
	var names []string
	for _, part := range strings.Split(cell, ",") {
		part = strings.ReplaceAll(part, "`", "")
		if head, _, ok := strings.Cut(part, " ("); ok {
			part = head
		}
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		for _, segment := range strings.Split(fields[0], ".") {
			if segment = strings.TrimSuffix(segment, "[]"); segment != "" {
				names = append(names, segment)
			}
		}
	}
	return names
}

func targetNames(cell string) (names []string, skip string) {
	lower := strings.ToLower(cell)
	switch {
	case strings.Contains(lower, "polymorphic"):
		return nil, "polymorphic, stored as data (D0069)"
	case strings.HasPrefix(lower, "no:"), strings.Contains(lower, "unclear"):
		return nil, "target not readable or not clear (D0069: a plain number)"
	}
	for _, part := range strings.Split(cell, ",") {
		part = strings.ReplaceAll(strings.TrimSpace(part), "`", "")
		if head, _, ok := strings.Cut(part, " ("); ok {
			part = head
		}
		if part != "" {
			names = append(names, part)
		}
	}
	return names, ""
}

func singular(name string) string {
	if strings.HasSuffix(name, "ies") && len(name) > 3 {
		return name[:len(name)-3] + "y"
	}
	return strings.TrimSuffix(name, "s")
}
