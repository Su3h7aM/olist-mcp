package olistfake

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/jackc/pgx/v5"
)

type seedReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type seedRow struct {
	ids              []int64
	fallbackID       int64
	categoryParentID int64
	// record is the whole JSON of the row: raw, else its detail, list item
	// or embedded reference.
	record, detail, listed json.RawMessage
	alternate              json.RawMessage
	markers                json.RawMessage
}

// SeedReplica reads only the active rows of the selected account from the copy.
func (c *Contract) SeedReplica(ctx context.Context, db seedReader, account, access, refresh string) (Seed, error) {
	specs := make(map[string]replica.ResourceSpec)
	for _, spec := range replica.Registry() {
		specs[spec.Name] = spec
	}
	columns, err := replicaColumns(ctx, db)
	if err != nil {
		return Seed{}, err
	}
	s := &Server{contract: c, seed: Seed{Access: access, Refresh: refresh, Records: map[string]object{}, Lists: map[string]map[int64]object{}}}
	wrappers := make(map[string]bool)
	for _, name := range slices.Sorted(maps.Keys(specs)) {
		spec := specs[name]
		operations := append([]string{spec.ListOperation, spec.Detail.Operation, spec.AlternateListOperation,
			spec.AlternateDetailOperation, spec.MarkerOperation}, spec.ChildOperations...)
		if !slices.ContainsFunc(operations, func(id string) bool { return id != "" }) && name != "bank_statement_movements" {
			continue
		}
		statement := resourceQuery(spec, specs, columns)
		if statement == "" {
			return Seed{}, fmt.Errorf("sandbox seed has no snapshot for %s", name)
		}
		rows, err := db.Query(ctx, statement, account)
		if err != nil {
			return Seed{}, fmt.Errorf("cannot read sandbox seed table %s", name)
		}
		// A row carries its ancestors' upstream IDs in path order.
		var row seedRow
		_, err = pgx.ForEachRow(rows, []any{&row.ids, &row.fallbackID, &row.record, &row.detail, &row.listed, &row.alternate, &row.markers, &row.categoryParentID}, func() error {
			for _, id := range operations {
				if op, ok := c.operations[id]; ok {
					if path := s.seedRoute(spec, row, op); path != "" {
						wrappers[path] = true
					}
				}
			}
			if name == "bank_statement_movements" {
				if path, ok := bindPath("/extratos-bancarios/{idExtratoBancario}/movimentacoes/{idMovimentacao}", row.ids); ok {
					s.seed.Records[path] = decodeObject(row.record)
				}
			}
			return nil
		})
		if err != nil {
			return Seed{}, fmt.Errorf("cannot decode sandbox seed table %s", name)
		}
	}
	for path := range wrappers {
		rows := sortedRows(s.seed.Lists[path], true)
		delete(s.seed.Lists, path)
		parent := s.seed.Records[parentPath(path)]
		switch {
		case strings.HasSuffix(path, "/tags"):
			s.seed.Records[path] = productTags(parent, rows)
		case strings.HasSuffix(path, "/fabricado"):
			manufacturing, _ := parent["producao"].(object)
			stages := manufacturing["etapas"]
			if stages == nil {
				stages = []string{}
			}
			s.seed.Records[path] = object{"produtos": rows, "etapas": stages}
		}
	}
	for path, group := range s.seed.Records {
		if parentPath(path) != "/expedicao" {
			continue
		}
		collection := path + "/expedicao"
		for _, shipment := range objectRows(group["expedicoes"]) {
			id := asID(shipment["id"])
			if id > 0 {
				s.seed.Records[recordPath(collection, id)] = shipment
				s.putList(collection, id, shipment)
			}
		}
	}
	for path, product := range s.seed.Records {
		if parentPath(path) != "/produtos" {
			continue
		}
		collection := path + "/variacoes"
		for _, variant := range objectRows(product["variacoes"]) {
			if id := asID(variant["id"]); id > 0 {
				s.seed.Records[recordPath(collection, id)] = variant
				s.putList(collection, id, variant)
			}
		}
	}

	if len(s.seed.Lists["/separacao"]) == 0 {
		server, err := NewServer(c, s.seed)
		if err != nil {
			return Seed{}, err
		}
		server.create("/separacao", object{"situacao": 1, "situacaoCheckout": 1})
	}
	return s.seed, nil
}

func replicaColumns(ctx context.Context, db seedReader) (map[string]map[string]bool, error) {
	rows, err := db.Query(ctx, `SELECT table_name, column_name FROM information_schema.columns WHERE table_schema = 'replica'`)
	if err != nil {
		return nil, fmt.Errorf("cannot inspect the sandbox replica schema")
	}
	result := make(map[string]map[string]bool)
	var table, column string
	_, err = pgx.ForEachRow(rows, []any{&table, &column}, func() error {
		if result[table] == nil {
			result[table] = make(map[string]bool)
		}
		result[table][column] = true
		return nil
	})
	return result, err
}

func resourceQuery(spec replica.ResourceSpec, specs map[string]replica.ResourceSpec, cols map[string]map[string]bool) string {
	columns := cols[spec.Name]
	if !columns["raw"] && !columns["list_item"] {
		return ""
	}
	join := " FROM " + relationName(spec.Name) + " r0"
	where := " WHERE r0.account_id = $1"
	var ids []string
	resource := spec
	for i := 0; ; i++ {
		alias := fmt.Sprintf("r%d.", i)
		if cols[resource.Name]["deleted_at"] {
			where += " AND " + alias + "deleted_at IS NULL"
		}
		ids = append(ids, "COALESCE("+optionalColumn(cols[resource.Name], alias, "olist_id", "NULL::bigint")+",0)")
		if resource.Parent.Name == "" {
			break
		}
		column, ok := resource.ParentColumn()
		if !ok {
			return ""
		}
		parent := resource.Parent.Name
		join += fmt.Sprintf(" JOIN %s r%d ON r%d.id = %s%s AND r%d.account_id = r0.account_id", relationName(parent), i+1, i+1, alias, ident(column), i+1)
		resource = specs[parent]
	}
	categoryParent := "0::bigint"
	if spec.Resource == replica.ProductCategories {
		join += " LEFT JOIN " + relationName(spec.Name) + " category_parent ON category_parent.id=r0.product_category_id AND category_parent.account_id=r0.account_id"
		categoryParent = "COALESCE(category_parent.olist_id,0)"
	}
	slices.Reverse(ids)
	record := "COALESCE(" + optionalColumn(columns, "r0.", "raw", "NULL::jsonb") + "," +
		optionalColumn(columns, "r0.", "detail", "NULL::jsonb") + "," +
		optionalColumn(columns, "r0.", "list_item", "NULL::jsonb") + "," +
		optionalColumn(columns, "r0.", "reference_item", "NULL::jsonb") + ")"
	return "SELECT ARRAY[" + strings.Join(ids, ",") + "], r0.id, " + record + ", " +
		optionalColumn(cols[spec.Name], "r0.", "detail", "NULL::jsonb") + ", " +
		optionalColumn(cols[spec.Name], "r0.", "list_item", "NULL::jsonb") + ", " +
		optionalColumn(cols[spec.Name], "r0.", "alternate_list_item", "NULL::jsonb") + ", " +
		optionalColumn(cols[spec.Name], "r0.", "markers", "NULL::jsonb") + ", " + categoryParent + join + where
}

func optionalColumn(columns map[string]bool, alias, name, fallback string) string {
	if !columns[name] {
		return fallback
	}
	return alias + ident(name)
}

func relationName(table string) string { return pgx.Identifier{"replica", table}.Sanitize() }
func ident(name string) string         { return pgx.Identifier{name}.Sanitize() }

func (s *Server) seedRoute(spec replica.ResourceSpec, row seedRow, op operation) string {
	id := row.ids[len(row.ids)-1]
	if id == 0 {
		id = -row.fallbackID
	}
	detail := decodeObject(row.detail)
	if detail == nil {
		detail = decodeObject(row.record)
	}
	if spec.MarkerOperation == op.ID {
		path, ok := bindPath(op.Path, row.ids)
		if ok {
			var markers []object
			if json.Unmarshal(row.markers, &markers) == nil {
				for i, marker := range markers {
					s.putList(path, int64(i+1), marker)
				}
			}
		}
		return ""
	}
	wrapper := op.ID == "ObterProdutoFabricadoAction" || op.ID == "ObterTagsProdutoAction"
	collection := !spec.Singleton && (op.ID == spec.ListOperation || op.array || op.paged || wrapper)
	listed := row.listed
	if op.ID == spec.AlternateListOperation && len(row.alternate) != 0 {
		listed = row.alternate
	}
	if collection {
		path, ok := bindPath(op.Path, row.ids[:len(row.ids)-1])
		if !ok {
			return ""
		}
		item := decodeObject(listed)
		if item == nil {
			item = detail
			if spec.Resource == replica.StockItems && item != nil {
				item = maps.Clone(item)
				item["idProduto"] = id
				if code := item["codigo"]; code != nil {
					item["sku"] = code
				}
			}
		}
		if len(item) != 0 {
			if schema := s.contract.itemSchema(op); schema != nil {
				item = s.contract.project(schema, item)
			}
			if spec.Resource == replica.ProductCategories {
				item["idCategoriaPai"] = row.categoryParentID
			}
			s.putList(path, id, item)
			if len(row.ids) == 1 || row.ids[len(row.ids)-1] > 0 {
				path := recordPath(path, id)
				if s.seed.Records[path] == nil {
					s.seed.Records[path] = item
				}
			}
		}
		if wrapper {
			return path
		}
		return ""
	}
	if path, ok := bindPath(op.Path, row.ids); ok && len(detail) != 0 {
		if op.ID == replica.GetStockItem && detail["id"] == nil {
			detail["id"] = id
			if sku := detail["sku"]; sku != nil {
				detail["codigo"] = sku
			}
		}
		s.seed.Records[path] = s.contract.project(op.response, detail)
	}
	return ""
}

func bindPath(pattern string, ids []int64) (string, bool) {
	parts := strings.Split(pattern, "/")
	i := 0
	for j, part := range parts {
		if strings.HasPrefix(part, "{") {
			if i == len(ids) || ids[i] <= 0 {
				return "", false
			}
			parts[j] = scalarString(ids[i])
			i++
		}
	}
	return strings.Join(parts, "/"), i == len(ids) || (i == 0 && len(ids) == 1)
}
