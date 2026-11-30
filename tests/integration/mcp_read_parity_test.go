//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestMCPReadParity(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	account := companies[0]
	g := e.start()
	g.authorize(account)
	specs := replica.Registry()
	seedReadParity(t, e, account, specs)
	before := e.olist.callCount()

	listing := listMCPSchemas(t, g, e.serviceToken)
	if len(listing) != 3 || !listing["describe"].Annotations.ReadOnlyHint || listing["read"].InputSchema == nil {
		t.Fatal("read credential cannot discover read and describe")
	}
	compact := listing["read"].InputSchema
	compactValidator, err := compact.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	type discoveredPath struct {
		schema   *jsonschema.Schema
		resolved *jsonschema.Resolved
		steps    []*jsonschema.Schema
	}
	paths := make(map[string]discoveredPath)
	for _, name := range compact.Properties["entity"].Enum {
		schema := describeMCPSchema(t, g, e.serviceToken, "entity", name.(string))
		if !slices.Equal(schema.Properties["entity"].Enum, []any{name}) {
			t.Fatalf("describe returned an incorrect entity for %v", name)
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		for entity, steps := range parityReadPaths(t, schema) {
			if prev, found := paths[entity]; !found || len(steps) < len(prev.steps) {
				paths[entity] = discoveredPath{schema, resolved, steps}
			}
		}
	}
	columns, err := replica.ReadColumns(t.Context(), e.pool, specs)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range specs {
		t.Run(spec.TableName(), func(t *testing.T) {
			entry := paths[spec.TableName()]
			path, discovery := entry.steps, entry.schema
			if len(path) == 0 {
				t.Fatal("registered entity missing from discovery")
			}
			fields := parityFields(t, discovery, path[len(path)-1])
			count := 0
			for _, column := range columns[spec.TableName()] {
				if spec.IsReadDataColumn(column.Name) && column.Type != "jsonb" {
					count++
				}
			}
			if spec.TableName() == "invoices" {
				count++ // document_url is derived from the invoice ID.
			}
			if len(fields) != count || count == 0 {
				t.Fatalf("schema lists %d fields, want %d", len(fields), count)
			}
			// A path uses one node per selector and one field per ancestor.
			// The compiler's 80-node budget also counts every selected field.
			maxFields := 80 - len(path) - (len(path) - 1)
			if len(fields) > maxFields {
				t.Logf("%d fields require multiple reads within the node budget", len(fields))
			}
			for batch := range slices.Chunk(fields, maxFields) {
				args := parityRequest(t, discovery, path, account, batch)
				if err := entry.resolved.Validate(args); err != nil {
					t.Fatal(err)
				}
				if err := compactValidator.Validate(args); err != nil {
					t.Fatal(err)
				}
				body, err := json.Marshal(args)
				if err != nil {
					t.Fatal(err)
				}
				page := readMCP(t, g, e.serviceToken, string(body))
				if page.Error != nil || len(page.Rows) != 1 {
					t.Fatalf("read parity returned %+v", page)
				}
				var row map[string]any
				if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil {
					t.Fatal(err)
				}
				for _, step := range path[1:] {
					row = parityRelation(t, row, step.Properties["relation"].Enum[0].(string))
				}
				for _, field := range batch {
					if _, ok := row[field]; !ok {
						t.Errorf("missing field %s", field)
					}
				}
			}
		})
	}
	// The registered foreign keys cover parent, child and reference directions.
	// Read a parent through its child as well as projecting each child above.
	page := readMCP(t, g, e.serviceToken, `{"entity":"orders","accounts":["empresa_01"],"id":1,"fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limit":1,"include":[{"relation":"order","fields":["id"]},{"relation":"product","fields":["id"]}]}]}`)
	if page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("parent and reference read returned %+v", page)
	}
	var order map[string]any
	if err := json.Unmarshal(page.Rows[0].Data, &order); err != nil {
		t.Fatal(err)
	}
	item := parityRelation(t, order, "items")
	for _, name := range []string{"order", "product"} {
		if got := parityRelation(t, item, name)["id"]; got != float64(1) {
			t.Errorf("%s id = %v, want 1", name, got)
		}
	}
	// A table that names products twice exposes both references: the kit line owns
	// a collection of products from its parent and names its component product.
	// The two forward edges are told apart by their columns (D0073).
	page = readMCP(t, g, e.serviceToken, `{"entity":"products","accounts":["empresa_01"],"id":1,"fields":["id"],"include":[{"relation":"kit_items","fields":["quantity"],"limit":1,"include":[{"relation":"parent_product","fields":["id"]},{"relation":"product","fields":["id"]}]}]}`)
	if page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("kit line read returned %+v", page)
	}
	var products map[string]any
	if err := json.Unmarshal(page.Rows[0].Data, &products); err != nil {
		t.Fatal(err)
	}
	kit := parityRelation(t, products, "kit_items")
	for _, name := range []string{"parent_product", "product"} {
		if got := parityRelation(t, kit, name)["id"]; got != float64(1) {
			t.Errorf("kit %s id = %v, want 1", name, got)
		}
	}
	// A picking order owns its items through the parent column, and an item
	// names its product.
	page = readMCP(t, g, e.serviceToken, `{"entity":"picking_orders","accounts":["empresa_01"],"id":1,"fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limit":1,"include":[{"relation":"product","fields":["id"]}]}]}`)
	if page.Error != nil || len(page.Rows) != 1 {
		t.Fatalf("picking read returned %+v", page)
	}
	var picking map[string]any
	if err := json.Unmarshal(page.Rows[0].Data, &picking); err != nil {
		t.Fatal(err)
	}
	pickingItem := parityRelation(t, picking, "items")
	if got := parityRelation(t, pickingItem, "product")["id"]; got != float64(1) {
		t.Errorf("picking product id = %v, want 1", got)
	}
	if e.olist.callCount() != before {
		t.Fatal("warm parity reads made upstream calls")
	}
}

func parityReadPaths(t *testing.T, discovery *jsonschema.Schema) map[string][]*jsonschema.Schema {
	t.Helper()
	queue := [][]*jsonschema.Schema{{discovery}}
	paths := make(map[string][]*jsonschema.Schema)
	visited := make(map[*jsonschema.Schema]bool)
	for len(queue) != 0 {
		path := queue[0]
		queue = queue[1:]
		selector := path[len(path)-1]
		if visited[selector] {
			continue
		}
		visited[selector] = true
		key := strings.TrimPrefix(selector.Properties["fields"].Ref, "#/$defs/")
		entity := strings.TrimSuffix(key, "_fields")
		if _, exists := paths[entity]; !exists {
			paths[entity] = path
		}
		if include := selector.Properties["include"]; include != nil {
			for _, ref := range include.Items.OneOf {
				child := discovery.Defs[strings.TrimPrefix(ref.Ref, "#/$defs/")]
				if child == nil {
					t.Fatalf("missing definition for %s", ref.Ref)
				}
				queue = append(queue, append(slices.Clone(path), child))
			}
		}
	}
	return paths
}

func parityFields(t *testing.T, discovery, selector *jsonschema.Schema) []string {
	t.Helper()
	def := discovery.Defs[strings.TrimPrefix(selector.Properties["fields"].Ref, "#/$defs/")]
	if def != nil && def.Ref != "" {
		def = discovery.Defs[strings.TrimPrefix(def.Ref, "#/$defs/")]
	}
	if def == nil || def.Items == nil {
		t.Fatal("selector has no field definition")
	}
	fields := make([]string, 0, len(def.Items.Enum))
	for _, field := range def.Items.Enum {
		fields = append(fields, field.(string))
	}
	return fields
}

func parityRequest(t *testing.T, discovery *jsonschema.Schema, path []*jsonschema.Schema, account string, fields []string) map[string]any {
	t.Helper()
	root := path[0]
	args := map[string]any{"entity": root.Properties["entity"].Enum[0], "accounts": []any{account}, "limit": 1}
	if root.Properties["id"] != nil {
		args["id"] = 1
	}
	selector := args
	if len(path) > 1 {
		selector["fields"] = []any{parityFields(t, discovery, root)[0]}
	}
	for i, step := range path[1:] {
		next := map[string]any{"relation": step.Properties["relation"].Enum[0], "limit": 1}
		if i < len(path)-2 {
			next["fields"] = []any{parityFields(t, discovery, step)[0]}
		}
		selector["include"] = []any{next}
		selector = next
	}
	values := make([]any, len(fields))
	for i, field := range fields {
		values[i] = field
	}
	selector["fields"] = values
	return args
}

func parityRelation(t *testing.T, row map[string]any, name string) map[string]any {
	t.Helper()
	value := row[name]
	if page, ok := value.(map[string]any); ok && page["rows"] != nil {
		children := readChildPage(t, row, name)
		if len(children.Rows) != 1 || *children.HasMore {
			t.Fatalf("relation %s = %v, want one row and has_more=false", name, page)
		}
		value = children.Rows[0]
	}
	child, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("relation %s = %v, want one row", name, row[name])
	}
	return child
}

func seedReadParity(t *testing.T, e *env, account string, specs []replica.ResourceSpec) {
	t.Helper()
	ctx := t.Context()
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT table_name,column_name,is_nullable='NO' AND column_default IS NULL
 FROM information_schema.columns WHERE table_schema='replica' AND is_generated='NEVER' AND is_identity='NO'`)
		if err != nil {
			return err
		}
		columns := make(map[string]map[string]bool)
		for rows.Next() {
			var table, column string
			var required bool
			if err := rows.Scan(&table, &column, &required); err != nil {
				rows.Close()
				return err
			}
			if columns[table] == nil {
				columns[table] = make(map[string]bool)
			}
			columns[table][column] = required
		}
		if err := rows.Err(); err != nil {
			return err
		}
		ids := make(map[string]int64)
		for len(ids) != len(specs) {
			previous := len(ids)
			for _, spec := range specs {
				if ids[spec.Name] != 0 || slices.ContainsFunc(spec.Relations, func(ref replica.ResourceRelation) bool {
					return columns[spec.TableName()][ref.Column] && ids[ref.Target.Name] == 0
				}) {
					continue
				}
				id, err := insertReadParityRow(t, tx, spec, columns[spec.TableName()], e.ids[account], ids)
				if err != nil {
					return err
				}
				ids[spec.Name] = id
			}
			if previous == len(ids) {
				return fmt.Errorf("fixture has a cycle of required foreign keys")
			}
		}
		for _, spec := range specs {
			for _, ref := range spec.Relations {
				if columns[spec.TableName()][ref.Column] || ref.Target.Name == spec.Name {
					continue
				}
				if _, err := tx.Exec(ctx, `UPDATE `+spec.Table()+` SET `+pgx.Identifier{ref.Column}.Sanitize()+`=$1 WHERE id=$2`, ids[ref.Target.Name], ids[spec.Name]); err != nil {
					return err
				}
			}
			// Every owned collection carries its own observation (D0079), and the
			// fixture is the response that carries it.
			for _, collection := range spec.Collections {
				checkedAt := pgx.Identifier{collection.ObservationColumn("checked_at")}.Sanitize()
				revision := pgx.Identifier{collection.ObservationColumn("revision")}.Sanitize()
				if _, err := tx.Exec(ctx, `UPDATE `+spec.Table()+` SET `+checkedAt+`=now(),`+revision+`=1 WHERE id=$1`, ids[spec.Name]); err != nil {
					return err
				}
			}
			if spec.ListOperation != "" {
				if _, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_observed_at,list_revision) VALUES ($1,$2,now(),1)`, e.ids[account], spec.Name); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func insertReadParityRow(t *testing.T, tx pgx.Tx, spec replica.ResourceSpec, columns map[string]bool, account string, ids map[string]int64) (int64, error) {
	t.Helper()
	values := map[string]string{
		"account_id": "$1", "olist_id": "1", "ordinal": "0", "revision": "1", "raw": "'{}'",
		"list_revision": "1", "scan_revision": "1", "list_position": "0", "list_item": "'{}'",
		"detail": "'{}'", "detail_loaded": "true",
	}
	// A fixture row proves every observation that a read can ask for: the detail,
	// and the own observation of each owned collection (D0079).
	for name := range columns {
		if strings.HasSuffix(name, "_checked_at") {
			values[name] = "now()"
		}
	}
	for _, ref := range spec.Relations {
		if columns[ref.Column] {
			values[ref.Column] = fmt.Sprint(ids[ref.Target.Name])
		}
	}
	var keys, expressions []string
	for _, column := range slices.Sorted(maps.Keys(values)) {
		if _, exists := columns[column]; exists {
			keys = append(keys, pgx.Identifier{column}.Sanitize())
			expressions = append(expressions, values[column])
		}
	}
	var id int64
	err := tx.QueryRow(t.Context(), `INSERT INTO `+spec.Table()+` (`+strings.Join(keys, ",")+`) VALUES (`+strings.Join(expressions, ",")+`) RETURNING id`, account).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("seed %s: %w", spec.TableName(), err)
	}
	return id, nil
}

func TestMCPReadRelationIndexes(t *testing.T) {
	e := newEnv(t, nil)
	specs := replica.Registry()
	columns, err := replica.ReadColumns(t.Context(), e.pool, specs)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range specs {
		observations := spec.FieldObservations()
		for _, column := range columns[spec.TableName()] {
			if column.Type == "numeric" && spec.IsReadDataColumn(column.Name) {
				if _, ok := observations[column.Name]; !ok {
					t.Errorf("%s.%s has no registered numeric field", spec.TableName(), column.Name)
				}
			}
		}
		for _, ref := range spec.Relations {
			table := spec.TableName()
			i := slices.IndexFunc(columns[table], func(col replica.ReadColumn) bool { return col.Name == ref.Column })
			if i < 0 || columns[table][i].Index == "" {
				t.Errorf("%s.%s -> %s has no readable indexed link", table, ref.Column, ref.Target.TableName())
				continue
			}
			t.Logf("%s.%s -> %s uses %s", table, ref.Column, ref.Target.TableName(), columns[table][i].Index)
		}
	}
}

func TestMCPReadReceiptExtent(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.olist.contractReceivables = true
	account := companies[0]
	g := e.start()
	g.authorize(account)
	before := len(e.olist.callsOf(account))
	const request = `{"entity":"receivables","accounts":["empresa_01"],"id":1,"fields":["status","due_date","paid_amount"],"include":[{"relation":"receipts","fields":["id"],"limit":1}]}`
	for range 2 {
		page := readMCP(t, g, e.serviceToken, request)
		if page.Error != nil || len(page.Rows) != 1 {
			t.Fatalf("read with receipts returned %+v", page)
		}
		var row struct {
			Status     string                            `json:"status"`
			DueDate    string                            `json:"due_date"`
			PaidAmount struct{ Amount, Currency string } `json:"paid_amount"`
			Receipts   childPage                         `json:"receipts"`
		}
		if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil {
			t.Fatal(err)
		}
		if row.Status != "open" || row.DueDate != "2026-02-03" || row.PaidAmount.Amount != "0.25" || row.PaidAmount.Currency != "BRL" || row.Receipts.Rows == nil || len(row.Receipts.Rows) != 0 || row.Receipts.HasMore == nil || *row.Receipts.HasMore {
			t.Fatalf("unexpected typed receivable %+v", row)
		}
	}
	calls := e.olist.callsOf(account)[before:]
	if len(calls) != 2 || !strings.HasSuffix(calls[0].path, "/contas-receber/1") || !strings.HasSuffix(calls[1].path, "/contas-receber/1/recebimentos") {
		t.Fatalf("expected one detail load and one receipt load, got %+v", calls)
	}
}
