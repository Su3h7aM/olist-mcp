package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// RegistryRow is one mapped registry record (brands, categories, tags, tag_groups, sellers, contact_types, deposits). Every column except the key is nullable; Present records which columns this payload carried with a usable value, so a list write updates only those and never writes NULL over a field a stub fill or an earlier write already set.
type RegistryRow struct {
	Table   string
	ID      int64
	Present map[string]bool
	values  map[string]any
}

func newRegistryRow(table string, id int64) *RegistryRow {
	return &RegistryRow{Table: table, ID: id, Present: map[string]bool{}, values: map[string]any{}}
}

func (row *RegistryRow) setText(col string, value *string) {
	row.values[col] = value
	row.Present[col] = true
}

func (row *RegistryRow) setInt(col string, value *int64) {
	row.values[col] = value
	row.Present[col] = true
}

func (row *RegistryRow) setBool(col string, value *int) {
	row.values[col] = value
	row.Present[col] = true
}

func (row *RegistryRow) value(col string) any {
	return row.values[col]
}

// registrySpec describes one registry table: the mapped columns in stable
// order, the subset a list item carries, and whether the table carries
// the detail_state/list_seen_at/detail_synced_at enrichment columns.
// Only categories and deposits have those columns; the other five tables
// are written whole by their list endpoint and have no detail state.
type registrySpec struct {
	columns     []string
	listColumns map[string]bool
	hasDetail   bool
}

var registrySpecs = map[string]registrySpec{
	"brands": {
		columns:     []string{"descricao"},
		listColumns: map[string]bool{"descricao": true},
	},
	"categories": {
		// The /categorias/todas tree carries descricao and the parent
		// structure; caminho_completo arrives on CategoriaResponseModel
		// nests and is accepted when a payload carries it.
		columns:     []string{"descricao", "caminho_completo", "parent_id"},
		listColumns: map[string]bool{"descricao": true, "caminho_completo": true, "parent_id": true},
		hasDetail:   true,
	},
	"tags": {
		columns:     []string{"nome", "grupo", "tag_group_id"},
		listColumns: map[string]bool{"nome": true, "grupo": true, "tag_group_id": true},
	},
	"tag_groups": {
		columns:     []string{"nome"},
		listColumns: map[string]bool{"nome": true},
	},
	"sellers": {
		columns:     []string{"situacao", "contact_id"},
		listColumns: map[string]bool{"situacao": true, "contact_id": true},
	},
	"contact_types": {
		columns:     []string{"nome", "perfil_contato"},
		listColumns: map[string]bool{"nome": true, "perfil_contato": true},
	},
	"deposits": {
		columns:     []string{"descricao", "padrao", "desconsidera_saldo", "possui_reserva", "tipo"},
		listColumns: map[string]bool{"descricao": true, "padrao": true, "desconsidera_saldo": true, "possui_reserva": true, "tipo": true},
		hasDetail:   true,
	},
}

// contactPerfilSet holds the documented perfilContato codes (0-5) for
// GET /contatos/tipos. The swagger declares the JSON type as string with
// integer enum values, so both numbers and numeric strings are accepted.
var contactPerfilSet = map[int64]bool{0: true, 1: true, 2: true, 3: true, 4: true, 5: true}

// carriedRegistryCols returns the carried columns in stable order. A detail
// write updates these, so columns the payload does not carry keep whatever
// a list write, a stub fill, or an earlier write set instead of going NULL.
func carriedRegistryCols(row *RegistryRow) []string {
	spec := registrySpecs[row.Table]
	var cols []string
	for _, column := range spec.columns {
		if row.Present[column] {
			cols = append(cols, column)
		}
	}
	return cols
}

// carriedRegistryListCols is the list-write equivalent: only the columns
// the list shape carries are updated, plus list_seen_at on tables that
// have it, so a list write never touches detail_state.
func carriedRegistryListCols(row *RegistryRow) []string {
	spec := registrySpecs[row.Table]
	var cols []string
	for _, column := range spec.columns {
		if spec.listColumns[column] && row.Present[column] {
			cols = append(cols, column)
		}
	}
	return cols
}

// upsertRegistryRow upserts one registry row, mirroring upsertProductRow:
// only the carried columns are set, is_stub becomes 0, and on tables that
// carry it a detail write sets detail_state = 'detail' while a list write
// sets only list_seen_at.
func upsertRegistryRow(ctx context.Context, tx *sql.Tx, accountID string, row *RegistryRow, cols []string, nowStr string, detail bool) error {
	spec := registrySpecs[row.Table]
	var names, vals []string
	var args []any
	names = append(names, "account_id", "id")
	vals = append(vals, "?", "?")
	args = append(args, accountID, row.ID)
	for _, column := range cols {
		names = append(names, column)
		vals = append(vals, "?")
		args = append(args, row.value(column))
	}
	names = append(names, "synced_at", "is_stub")
	vals = append(vals, "?", "0")
	args = append(args, nowStr)
	sets := make([]string, 0, len(cols)+3)
	for _, updateColumn := range cols {
		sets = append(sets, updateColumn+" = excluded."+updateColumn)
	}
	if spec.hasDetail {
		if detail {
			names = append(names, "detail_state", "detail_synced_at")
			vals = append(vals, "'detail'", "?")
			args = append(args, nowStr)
			sets = append(sets, "detail_state = 'detail'", "detail_synced_at = excluded.detail_synced_at")
		} else {
			names = append(names, "list_seen_at")
			vals = append(vals, "?")
			args = append(args, nowStr)
			sets = append(sets, "list_seen_at = excluded.list_seen_at")
		}
	}
	sets = append(sets, "synced_at = excluded.synced_at", "is_stub = 0")
	query := fmt.Sprintf("INSERT INTO %s(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		row.Table, strings.Join(names, ", "), strings.Join(vals, ", "), strings.Join(sets, ", "))
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert %s %d: %w", row.Table, row.ID, err)
	}
	return nil
}

// writeRegistryItems writes mapped registry rows in one transaction: stub
// rows for foreign-key targets first, then the real rows (is_stub = 0).
// A stub (INSERT OR IGNORE) never overwrites a real row; a real write
// replaces a stub. Detail writes set detail_state = 'detail' on tables
// that carry it; list writes set only list_seen_at.
func writeRegistryItems(ctx context.Context, db *sql.DB, accountID string, rows []*RegistryRow, stubs []Stub, now time.Time, detail bool) (Result, error) {
	var res Result
	if accountID == "" {
		return res, fmt.Errorf("replicaingest: account id required")
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, stubs, nowStr); err != nil {
		return res, err
	}
	for _, row := range rows {
		var cols []string
		if detail {
			cols = carriedRegistryCols(row)
		} else {
			cols = carriedRegistryListCols(row)
		}
		if err := upsertRegistryRow(ctx, tx, accountID, row, cols, nowStr, detail); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit registry: %w", err)
	}
	return res, nil
}

// RegistryItem is one mapped single-record registry payload.
type RegistryItem struct {
	Row   *RegistryRow
	Stubs []Stub
}

// RegistryTree is one mapped category payload: rows in parent-first (preorder) order so the self-FK parent row is written first.
type RegistryTree struct {
	Rows  []*RegistryRow
	Stubs []Stub
}

var brandListKnown = map[string]bool{"id": true, "descricao": true}

// MapBrandList maps one GET /marcas list item (ListagemMarcasResponseModel: id, descricao).
func MapBrandList(raw json.RawMessage) (*RegistryItem, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, brandListKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: brand list item without id")
	}
	row := newRegistryRow("brands", *id)
	if value, ok := optString(object, &res, "", "descricao"); ok {
		row.setText("descricao", value)
	}
	return &RegistryItem{Row: row}, res.finish(), nil
}

// WriteBrandList writes one GET /marcas list item. The list shape is the full record; the write replaces a stub with a real row (is_stub = 0).
func WriteBrandList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapBrandList(item)
	if err != nil {
		return res, err
	}
	_, err = writeRegistryItems(ctx, db, accountID, []*RegistryRow{mapped.Row}, mapped.Stubs, now, false)
	if err != nil {
		return res, err
	}
	return res, nil
}

var categoryNodeKnown = map[string]bool{"id": true, "descricao": true, "caminhoCompleto": true, "filhas": true}

var categoryDetailKnown = map[string]bool{"id": true, "descricao": true, "caminhoCompleto": true, "categoriaPai": true, "filhas": true}

var categoryParentKnown = map[string]bool{"id": true, "descricao": true}

func mapCategoryNode(object rawObj, res *Result, prefix string, parentID *int64, tree *RegistryTree) error {
	for _, key := range unknownTop(object, categoryNodeKnown) {
		res.add(prefix + key)
	}
	id, ok := optID(object, res, prefix, "id")
	if !ok {
		return fmt.Errorf("replicaingest: category without id")
	}
	row := newRegistryRow("categories", *id)
	if value, ok := optString(object, res, prefix, "descricao"); ok {
		row.setText("descricao", value)
	}
	if caminhoCompletoValue, ok := optString(object, res, prefix, "caminhoCompleto"); ok {
		row.setText("caminho_completo", caminhoCompletoValue)
	}
	if parentID != nil {
		parentRowID := *parentID
		row.setInt("parent_id", &parentRowID)
	}
	tree.Rows = append(tree.Rows, row)
	if arr, ok := optArray(object, res, prefix, "filhas"); ok {
		for _, item := range arr {
			child, err := asObject(item)
			if err != nil {
				res.add(prefix + "filhas")
				continue
			}
			if err := mapCategoryNode(child, res, prefix+"filhas.", id, tree); err != nil {
				res.add(prefix + "filhas.id")
				continue
			}
		}
	}
	return nil
}

// MapCategoryTree maps one GET /categorias/todas tree node (ListarArvoreCategoriasModelResponse: id, descricao, filhas[] which recurse into the same shape), flattened parent-first with parent links.
func MapCategoryTree(raw json.RawMessage) (*RegistryTree, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	tree := &RegistryTree{}
	if err := mapCategoryNode(object, &res, "", nil, tree); err != nil {
		return nil, res, err
	}
	return tree, res.finish(), nil
}

// WriteCategoryTree writes one GET /categorias/todas tree node with all its descendants in one transaction, parent rows first so the self-FK holds. Every node is a list write: list_seen_at is set and detail_state is never touched.
func WriteCategoryTree(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	tree, res, err := MapCategoryTree(item)
	if err != nil {
		return res, err
	}
	if _, err := writeRegistryItems(ctx, db, accountID, tree.Rows, tree.Stubs, now, false); err != nil {
		return res, err
	}
	return res, nil
}

// MapCategoryDetail maps one GET /categorias/{idCategoria} detail (ObterCategoriaResponseModel: id, descricao, categoriaPai{id, descricao}, filhas[]). The parent becomes a stub when it does not exist yet; filhas[] are full nodes written as list rows.
func MapCategoryDetail(raw json.RawMessage) (*RegistryTree, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, categoryDetailKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: category detail without id")
	}
	tree := &RegistryTree{}
	row := newRegistryRow("categories", *id)
	if value, ok := optString(object, &res, "", "descricao"); ok {
		row.setText("descricao", value)
	}
	if caminhoCompletoValue, ok := optString(object, &res, "", "caminhoCompleto"); ok {
		row.setText("caminho_completo", caminhoCompletoValue)
	}
	if parent, ok := optObj(object, &res, "", "categoriaPai"); ok {
		for _, parentKey := range unknownTop(parent, categoryParentKnown) {
			res.add("categoriaPai." + parentKey)
		}
		if parentID, ok := optID(parent, &res, "categoriaPai.", "id"); ok {
			row.setInt("parent_id", parentID)
			texts := map[string]string{}
			if nome, ok := optString(parent, &res, "categoriaPai.", "descricao"); ok {
				texts["descricao"] = *nome
			}
			tree.Stubs = append(tree.Stubs, Stub{Table: "categories", ID: *parentID, Texts: texts})
		}
	}
	tree.Rows = append(tree.Rows, row)
	if arr, ok := optArray(object, &res, "", "filhas"); ok {
		for _, item := range arr {
			child, err := asObject(item)
			if err != nil {
				res.add("filhas")
				continue
			}
			if err := mapCategoryNode(child, &res, "filhas.", id, tree); err != nil {
				res.add("filhas.id")
				continue
			}
		}
	}
	return tree, res.finish(), nil
}

// WriteCategoryDetail writes one GET /categorias/{idCategoria} detail in one transaction: the node with detail_state = 'detail', a stub for an unknown parent, and the filhas[] nodes as list rows. Child rows are independent records, so unlike product children they are upserted, never deleted and replaced.
func WriteCategoryDetail(ctx context.Context, db *sql.DB, accountID string, detail json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	tree, res, err := MapCategoryDetail(detail)
	if err != nil {
		return res, err
	}
	if len(tree.Rows) == 0 {
		return res, fmt.Errorf("replicaingest: category detail without id")
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, tree.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertRegistryRow(ctx, tx, accountID, tree.Rows[0], carriedRegistryCols(tree.Rows[0]), nowStr, true); err != nil {
		return res, err
	}
	for _, row := range tree.Rows[1:] {
		if err := upsertRegistryRow(ctx, tx, accountID, row, carriedRegistryListCols(row), nowStr, false); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit registry: %w", err)
	}
	return res, nil
}

var tagListKnown = map[string]bool{"id": true, "nome": true, "grupo": true, "idGrupoTag": true}

// MapTagList maps one GET /tags list item (ListagemTagsResponseModel: id, nome, grupo free-text label, idGrupoTag link into tag_groups).
func MapTagList(raw json.RawMessage) (*RegistryItem, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, tagListKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: tag list item without id")
	}
	item := &RegistryItem{Row: newRegistryRow("tags", *id)}
	if value, ok := optString(object, &res, "", "nome"); ok {
		item.Row.setText("nome", value)
	}
	if grupoValue, ok := optString(object, &res, "", "grupo"); ok {
		item.Row.setText("grupo", grupoValue)
	}
	if groupID, ok := optID(object, &res, "", "idGrupoTag"); ok {
		item.Row.setInt("tag_group_id", groupID)
		item.Stubs = append(item.Stubs, Stub{Table: "tag_groups", ID: *groupID})
	}
	return item, res.finish(), nil
}

// WriteTagList writes one GET /tags list item, stubbing the tag group first so the composite foreign key holds.
func WriteTagList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapTagList(item)
	if err != nil {
		return res, err
	}
	if _, err := writeRegistryItems(ctx, db, accountID, []*RegistryRow{mapped.Row}, mapped.Stubs, now, false); err != nil {
		return res, err
	}
	return res, nil
}

var tagGroupListKnown = map[string]bool{"id": true, "nome": true}

// MapTagGroupList maps one GET /grupos-tags list item (ListagemGruposTagsResponseModel: id, nome).
func MapTagGroupList(raw json.RawMessage) (*RegistryItem, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, tagGroupListKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: tag group list item without id")
	}
	row := newRegistryRow("tag_groups", *id)
	if value, ok := optString(object, &res, "", "nome"); ok {
		row.setText("nome", value)
	}
	return &RegistryItem{Row: row}, res.finish(), nil
}

// WriteTagGroupList writes one GET /grupos-tags list item.
func WriteTagGroupList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapTagGroupList(item)
	if err != nil {
		return res, err
	}
	if _, err := writeRegistryItems(ctx, db, accountID, []*RegistryRow{mapped.Row}, mapped.Stubs, now, false); err != nil {
		return res, err
	}
	return res, nil
}

var sellerListKnown = map[string]bool{"id": true, "situacao": true, "contato": true}

var sellerContactKnown = map[string]bool{"id": true, "nome": true}

// MapSellerList maps one GET /vendedores list item (ListagemVendedoresModelResponse: id, situacao E(B,A,I,E), contato nesting ContatoModelResponse). contato carries no column of its own: its id becomes contact_id (unenforced; the contacts↔sellers cycle is broken on this side, see migrations/003_replica.sql) with a stub for the contact row, and its nome fills the stub but is otherwise counted as skipped, mirroring vendedor.nome on the contact side.
func MapSellerList(raw json.RawMessage) (*RegistryItem, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, sellerListKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: seller list item without id")
	}
	item := &RegistryItem{Row: newRegistryRow("sellers", *id)}
	if value, ok := optString(object, &res, "", "situacao"); ok {
		if err := checkEnum("situacao", *value, contactSituacaoSet); err != nil {
			return nil, res, err
		}
		item.Row.setText("situacao", value)
	}
	if contact, ok := optObj(object, &res, "", "contato"); ok {
		for _, contactKey := range unknownTop(contact, sellerContactKnown) {
			res.add("contato." + contactKey)
		}
		if contactID, ok := optID(contact, &res, "contato.", "id"); ok {
			item.Row.setInt("contact_id", contactID)
			texts := map[string]string{}
			if nome, ok := optString(contact, &res, "contato.", "nome"); ok {
				texts["nome"] = *nome
				res.add("contato.nome")
			}
			item.Stubs = append(item.Stubs, Stub{Table: "contacts", ID: *contactID, Texts: texts})
		}
	}
	return item, res.finish(), nil
}

// WriteSellerList writes one GET /vendedores list item, stubbing the nested contact first.
func WriteSellerList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapSellerList(item)
	if err != nil {
		return res, err
	}
	if _, err := writeRegistryItems(ctx, db, accountID, []*RegistryRow{mapped.Row}, mapped.Stubs, now, false); err != nil {
		return res, err
	}
	return res, nil
}

var contactTypeListKnown = map[string]bool{"id": true, "nome": true, "perfilContato": true}

// MapContactTypeList maps one GET /contatos/tipos list item (ListarTiposDeContatosModelResponse: id, nome, perfilContato E(0-5)).
func MapContactTypeList(raw json.RawMessage) (*RegistryItem, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, contactTypeListKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: contact type list item without id")
	}
	item := &RegistryItem{Row: newRegistryRow("contact_types", *id)}
	if value, ok := optString(object, &res, "", "nome"); ok {
		item.Row.setText("nome", value)
	}
	if perfilContatoValue, ok := optInt(object, &res, "", "perfilContato"); ok {
		if err := checkIntEnum("perfilContato", *perfilContatoValue, contactPerfilSet); err != nil {
			return nil, res, err
		}
		item.Row.setInt("perfil_contato", perfilContatoValue)
	}
	return item, res.finish(), nil
}

// WriteContactTypeList writes one GET /contatos/tipos list item.
func WriteContactTypeList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapContactTypeList(item)
	if err != nil {
		return res, err
	}
	if _, err := writeRegistryItems(ctx, db, accountID, []*RegistryRow{mapped.Row}, mapped.Stubs, now, false); err != nil {
		return res, err
	}
	return res, nil
}

var depositKnown = map[string]bool{"id": true, "descricao": true, "padrao": true, "desconsideraSaldo": true, "possuiReserva": true, "tipo": true}

// mapDeposit maps one deposit object (DetalheDepositoResponseModel, the
// shape of both GET /depositos items and GET /depositos/{idDeposito}:
// id, descricao, padrao/desconsideraSaldo/possuiReserva booleans, tipo
// free text with no documented enum, stored verbatim).
func mapDeposit(object rawObj, res *Result, prefix string) *RegistryRow {
	id, ok := optID(object, res, prefix, "id")
	if !ok {
		return nil
	}
	row := newRegistryRow("deposits", *id)
	if value, ok := optString(object, res, prefix, "descricao"); ok {
		row.setText("descricao", value)
	}
	if padraoValue, ok := optBool(object, res, prefix, "padrao"); ok {
		row.setBool("padrao", padraoValue)
	}
	if desconsideraSaldoValue, ok := optBool(object, res, prefix, "desconsideraSaldo"); ok {
		row.setBool("desconsidera_saldo", desconsideraSaldoValue)
	}
	if possuiReservaValue, ok := optBool(object, res, prefix, "possuiReserva"); ok {
		row.setBool("possui_reserva", possuiReservaValue)
	}
	if tipoValue, ok := optString(object, res, prefix, "tipo"); ok {
		row.setText("tipo", tipoValue)
	}
	return row
}

// MapDepositList maps one GET /depositos list item.
func MapDepositList(raw json.RawMessage) (*RegistryItem, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, depositKnown) {
		res.add(key)
	}
	row := mapDeposit(object, &res, "")
	if row == nil {
		return nil, res, fmt.Errorf("replicaingest: deposit list item without id")
	}
	return &RegistryItem{Row: row}, res.finish(), nil
}

// MapDepositDetail maps one GET /depositos/{idDeposito} detail, the same shape as the list item.
func MapDepositDetail(raw json.RawMessage) (*RegistryItem, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, depositKnown) {
		res.add(key)
	}
	row := mapDeposit(object, &res, "")
	if row == nil {
		return nil, res, fmt.Errorf("replicaingest: deposit detail without id")
	}
	return &RegistryItem{Row: row}, res.finish(), nil
}

// WriteDepositList writes one GET /depositos list item: the carried fields plus list_seen_at, never touching detail_state.
func WriteDepositList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapDepositList(item)
	if err != nil {
		return res, err
	}
	if _, err := writeRegistryItems(ctx, db, accountID, []*RegistryRow{mapped.Row}, mapped.Stubs, now, false); err != nil {
		return res, err
	}
	return res, nil
}

// WriteDepositDetail writes one GET /depositos/{idDeposito} detail with detail_state = 'detail'.
func WriteDepositDetail(ctx context.Context, db *sql.DB, accountID string, detail json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapDepositDetail(detail)
	if err != nil {
		return res, err
	}
	if _, err := writeRegistryItems(ctx, db, accountID, []*RegistryRow{mapped.Row}, mapped.Stubs, now, true); err != nil {
		return res, err
	}
	return res, nil
}
