package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// nowText returns now in UTC RFC 3339 for sync columns.
func nowText(now time.Time) string {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return now.UTC().Format(time.RFC3339)
}

func beginTx(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		return nil, fmt.Errorf("replicaingest: enable foreign keys: %w", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("replicaingest: begin: %w", err)
	}
	return tx, nil
}

// stubTextCols whitelists the text columns a stub row may carry per table.
// Keys come from this package's own mappers, never from the payload.
var stubTextCols = map[string][]string{
	"categories":    {"descricao", "caminho_completo"},
	"brands":        {"descricao"},
	"products":      {"sku", "descricao"},
	"contacts":      {"nome"},
	"sellers":       {},
	"deposits":      {"descricao"},
	"tags":          {"nome"},
	"tag_groups":    {"nome"},
	"contact_types": {"nome"},
}

// Order registry parents. Stubs carry only the key unless a name column
// is listed, so an order can reference them before their own sync runs.
func init() {
	stubTextCols["sales_channels"] = []string{"nome"}
	stubTextCols["intermediaries"] = []string{"nome"}
	stubTextCols["operation_natures"] = []string{"nome"}
	stubTextCols["carriers"] = []string{"nome"}
	stubTextCols["shipping_methods"] = []string{"nome"}
	stubTextCols["freight_methods"] = []string{"nome"}
	stubTextCols["receipt_methods"] = []string{"nome"}
	stubTextCols["payment_means"] = []string{"nome"}
	stubTextCols["payment_methods"] = []string{"nome"}
	stubTextCols["price_lists"] = []string{}
	stubTextCols["revenue_expense_categories"] = []string{}
	stubTextCols["invoices"] = []string{}
	stubTextCols["accounting_accounts"] = []string{"descricao"}
	stubTextCols["bank_accounts"] = []string{"descricao"}
	stubTextCols["financial_accounts"] = []string{"descricao"}
	stubTextCols["cash_entries"] = []string{"historico"}
	stubTextCols["users"] = []string{"nome"}
	stubTextCols["receipt_means"] = []string{"nome"}
	stubTextCols["crm_stages"] = []string{"descricao"}
	stubTextCols["services"] = []string{"nome"}
}

// ensureStubs inserts stub rows (is_stub = 1) only for keys that have no
// row yet. INSERT OR IGNORE never touches an existing row, so a stub never
// overwrites a real row; known names fill stub NULLs but never real rows.
func ensureStubs(ctx context.Context, tx *sql.Tx, accountID string, stubs []Stub, nowStr string) error {
	for _, s := range stubs {
		cols, ok := stubTextCols[s.Table]
		if !ok {
			return fmt.Errorf("replicaingest: unknown stub table %q", s.Table)
		}
		names := make([]string, 0, len(cols)+4)
		names = append(names, "account_id", "id")
		args := []any{accountID, s.ID}
		vals := make([]string, 0, len(cols)+4)
		vals = append(vals, "?", "?")
		for _, c := range cols {
			names = append(names, c)
			vals = append(vals, "?")
			if v, ok := s.Texts[c]; ok {
				args = append(args, v)
			} else {
				args = append(args, nil)
			}
		}
		names = append(names, "is_stub", "synced_at")
		vals = append(vals, "1", "?")
		args = append(args, nowStr)
		q := fmt.Sprintf("INSERT OR IGNORE INTO %s(%s) VALUES(%s)", s.Table, strings.Join(names, ", "), strings.Join(vals, ", "))
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return fmt.Errorf("replicaingest: ensure stub %s/%d: %w", s.Table, s.ID, err)
		}
		if len(cols) > 0 {
			sets := make([]string, 0, len(cols))
			uargs := make([]any, 0, len(cols)+2)
			for _, c := range cols {
				if v, ok := s.Texts[c]; ok {
					sets = append(sets, c+" = COALESCE("+c+", ?)")
					uargs = append(uargs, v)
				}
			}
			if len(sets) > 0 {
				uargs = append(uargs, accountID, s.ID)
				uq := fmt.Sprintf("UPDATE %s SET %s WHERE account_id = ? AND id = ? AND is_stub = 1", s.Table, strings.Join(sets, ", "))
				if _, err := tx.ExecContext(ctx, uq, uargs...); err != nil {
					return fmt.Errorf("replicaingest: fill stub %s/%d: %w", s.Table, s.ID, err)
				}
			}
		}
	}
	return nil
}

func upsertProductRow(ctx context.Context, tx *sql.Tx, accountID string, row *ProductRow, cols []string, nowStr string, detail bool) error {
	names := []string{"account_id", "id"}
	vals := []string{"?", "?"}
	args := []any{accountID, row.ID}
	for _, c := range cols {
		names = append(names, c)
		vals = append(vals, "?")
		args = append(args, row.value(c))
	}
	names = append(names, "synced_at", "is_stub")
	vals = append(vals, "?", "0")
	args = append(args, nowStr)
	sets := make([]string, 0, len(cols)+3)
	for _, c := range cols {
		sets = append(sets, c+" = excluded."+c)
	}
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
	sets = append(sets, "synced_at = excluded.synced_at", "is_stub = 0")
	q := fmt.Sprintf("INSERT INTO products(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		strings.Join(names, ", "), strings.Join(vals, ", "), strings.Join(sets, ", "))
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert product %d: %w", row.ID, err)
	}
	return nil
}

func upsertContactRow(ctx context.Context, tx *sql.Tx, accountID string, row *ContactRow, cols []string, nowStr string, detail bool) error {
	names := []string{"account_id", "id"}
	vals := []string{"?", "?"}
	args := []any{accountID, row.ID}
	for _, c := range cols {
		names = append(names, c)
		vals = append(vals, "?")
		args = append(args, row.value(c))
	}
	names = append(names, "synced_at", "is_stub")
	vals = append(vals, "?", "0")
	args = append(args, nowStr)
	sets := make([]string, 0, len(cols)+3)
	for _, c := range cols {
		sets = append(sets, c+" = excluded."+c)
	}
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
	sets = append(sets, "synced_at = excluded.synced_at", "is_stub = 0")
	q := fmt.Sprintf("INSERT INTO contacts(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		strings.Join(names, ", "), strings.Join(vals, ", "), strings.Join(sets, ", "))
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert contact %d: %w", row.ID, err)
	}
	return nil
}

func carriedProductListCols(row *ProductRow) []string {
	var cols []string
	for _, c := range productColumns {
		if productListColumns[c] && row.Present[c] {
			cols = append(cols, c)
		}
	}
	return cols
}

// carriedProductCols returns every carried column in stable order. A detail
// write updates these, so columns the detail does not carry keep whatever
// the list (or an earlier detail) set instead of going NULL.
func carriedProductCols(row *ProductRow) []string {
	var cols []string
	for _, c := range productColumns {
		if row.Present[c] {
			cols = append(cols, c)
		}
	}
	return cols
}

// carriedContactCols is the contact equivalent of carriedProductCols.
func carriedContactCols(row *ContactRow) []string {
	var cols []string
	for _, c := range contactColumns {
		if row.Present[c] {
			cols = append(cols, c)
		}
	}
	return cols
}

func carriedContactListCols(row *ContactRow) []string {
	var cols []string
	for _, c := range contactColumns {
		if contactListColumns[c] && row.Present[c] {
			cols = append(cols, c)
		}
	}
	return cols
}

// WriteProductList writes one /produtos list item. It updates only the
// columns the list carries plus list_seen_at, so it never writes NULL over
// a field that a detail fetch already set, and it never touches children
// or detail_state.
func WriteProductList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	m, res, err := MapProductList(item)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, m.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertProductRow(ctx, tx, accountID, m.Row, carriedProductListCols(m.Row), nowStr, false); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit product list: %w", err)
	}
	return res, nil
}

func deleteChildren(ctx context.Context, tx *sql.Tx, accountID string, table, parentCol string, parentID int64) error {
	q := fmt.Sprintf("DELETE FROM %s WHERE account_id = ? AND %s = ?", table, parentCol)
	if _, err := tx.ExecContext(ctx, q, accountID, parentID); err != nil {
		return fmt.Errorf("replicaingest: replace %s: %w", table, err)
	}
	return nil
}

// WriteProductDetail writes one GET /produtos/{id} detail in one
// transaction: the carried columns, detail_state = 'detail' with
// detail_synced_at, and a replace of the record's children. Columns the
// detail does not carry keep their stored values.
func WriteProductDetail(ctx context.Context, db *sql.DB, accountID string, detail json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	m, res, err := MapProductDetail(detail)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, m.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertProductRow(ctx, tx, accountID, m.Row, carriedProductCols(m.Row), nowStr, true); err != nil {
		return res, err
	}
	pid := m.Row.ID
	for _, t := range []struct{ table, col string }{
		{"product_variations", "product_id"},
		{"product_suppliers", "product_id"},
		{"product_kit_items", "product_id"},
		{"product_production_items", "product_id"},
		{"product_production_steps", "product_id"},
		{"product_attachments", "product_id"},
		{"product_tags", "product_id"},
		{"product_seo_keywords", "product_id"},
	} {
		if err := deleteChildren(ctx, tx, accountID, t.table, t.col, pid); err != nil {
			return res, err
		}
	}
	for _, v := range m.Variations {
		q := `INSERT INTO product_variations(account_id, product_id, variation_id, descricao, sku, gtin, preco_cents, preco_custo_cents, preco_custo_medio_cents, preco_promocional_cents, estoque_controlar, estoque_dias_preparacao, estoque_localizacao, estoque_maximo, estoque_minimo, estoque_quantidade, estoque_sob_encomenda) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, v.VariationID, v.Descricao, v.SKU, v.GTIN, v.PrecoCents, v.PrecoCustoCents, v.PrecoCustoMedioCents, v.PrecoPromocionalCents, v.EstoqueControlar, v.EstoqueDiasPreparacao, v.EstoqueLocalizacao, v.EstoqueMaximo, v.EstoqueMinimo, v.EstoqueQuantidade, v.EstoqueSobEncomenda); err != nil {
			return res, fmt.Errorf("replicaingest: insert variation: %w", err)
		}
	}
	for _, g := range m.Grades {
		q := `INSERT INTO variation_grades(account_id, product_id, variation_id, position, chave, valor) VALUES(?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, g.VariationID, g.Position, g.Chave, g.Valor); err != nil {
			return res, fmt.Errorf("replicaingest: insert grade: %w", err)
		}
	}
	for _, s := range m.Suppliers {
		q := `INSERT INTO product_suppliers(account_id, product_id, position, supplier_contact_id, supplier_nome, codigo_produto_no_fornecedor) VALUES(?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, s.Position, s.SupplierContactID, s.SupplierNome, s.CodigoProdutoNoFornecedor); err != nil {
			return res, fmt.Errorf("replicaingest: insert supplier: %w", err)
		}
	}
	for _, c := range m.Kit {
		q := `INSERT INTO product_kit_items(account_id, product_id, position, component_product_id, quantidade) VALUES(?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, c.Position, c.ComponentProductID, c.Quantidade); err != nil {
			return res, fmt.Errorf("replicaingest: insert kit item: %w", err)
		}
	}
	for _, c := range m.ProductionItems {
		q := `INSERT INTO product_production_items(account_id, product_id, position, component_product_id, quantidade) VALUES(?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, c.Position, c.ComponentProductID, c.Quantidade); err != nil {
			return res, fmt.Errorf("replicaingest: insert production item: %w", err)
		}
	}
	for i, etapa := range m.ProductionSteps {
		q := `INSERT INTO product_production_steps(account_id, product_id, position, etapa) VALUES(?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, i, etapa); err != nil {
			return res, fmt.Errorf("replicaingest: insert production step: %w", err)
		}
	}
	for _, a := range m.Attachments {
		q := `INSERT INTO product_attachments(account_id, product_id, attachment_id, externo, url) VALUES(?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, a.AttachmentID, a.Externo, a.URL); err != nil {
			return res, fmt.Errorf("replicaingest: insert attachment: %w", err)
		}
	}
	for _, t := range m.Tags {
		q := `INSERT INTO product_tags(account_id, product_id, tag_id, tag_nome, tag_group_id, tag_group_nome) VALUES(?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, t.TagID, t.TagNome, t.TagGroupID, t.TagGroupNome); err != nil {
			return res, fmt.Errorf("replicaingest: insert tag: %w", err)
		}
	}
	for i, kw := range m.Keywords {
		q := `INSERT INTO product_seo_keywords(account_id, product_id, position, keyword) VALUES(?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, pid, i, kw); err != nil {
			return res, fmt.Errorf("replicaingest: insert keyword: %w", err)
		}
	}
	// Nested custos[] are upserted without deleting history rows: the
	// /custos endpoint owns the full history and WriteProductCosts merges
	// the same way.
	for _, cp := range m.Costs {
		if err := upsertCostPoint(ctx, tx, accountID, pid, cp); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit product detail: %w", err)
	}
	return res, nil
}

func upsertCostPoint(ctx context.Context, tx *sql.Tx, accountID string, productID int64, cp CostPoint) error {
	q := `INSERT INTO product_cost_history(account_id, product_id, recorded_on, cost_cents, sale_price_cents, average_cost_cents, recoverable_taxes_cents, balance_before, balance_after) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, product_id, recorded_on) DO UPDATE SET cost_cents = excluded.cost_cents, sale_price_cents = excluded.sale_price_cents, average_cost_cents = excluded.average_cost_cents, recoverable_taxes_cents = excluded.recoverable_taxes_cents, balance_before = excluded.balance_before, balance_after = excluded.balance_after`
	if _, err := tx.ExecContext(ctx, q, accountID, productID, cp.RecordedOn, cp.CostCents, cp.SalePriceCents, cp.AverageCostCents, cp.RecoverableTaxesCents, cp.BalanceBefore, cp.BalanceAfter); err != nil {
		return fmt.Errorf("replicaingest: upsert cost point: %w", err)
	}
	return nil
}

// WriteProductCosts writes GET /produtos/{id}/custos items for one product
// in one transaction. Items without a usable date key are skipped and
// counted in the result.
func WriteProductCosts(ctx context.Context, db *sql.DB, accountID string, productID int64, items []json.RawMessage, now time.Time) (Result, error) {
	var res Result
	if accountID == "" {
		return res, fmt.Errorf("replicaingest: account id required")
	}
	if productID == 0 {
		return res, fmt.Errorf("replicaingest: product id required")
	}
	var points []CostPoint
	for _, item := range items {
		cp, ok := mapCostItem(item, &res, "")
		if !ok {
			continue
		}
		points = append(points, cp)
	}
	res = res.finish()
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, []Stub{{Table: "products", ID: productID}}, nowStr); err != nil {
		return res, err
	}
	for _, cp := range points {
		if err := upsertCostPoint(ctx, tx, accountID, productID, cp); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit costs: %w", err)
	}
	return res, nil
}

// WriteStock writes one /estoque list item in one transaction: stub rows
// for the product and deposits, then a replace of the product's
// stock_balance rows with snapshot_at. Product-level totals in the payload
// are derived and not stored.
func WriteStock(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	it, stubs, res, err := MapStockItem(item)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	shell := Stub{Table: "products", ID: it.ProductID, Texts: map[string]string{}}
	if it.SKU != nil {
		shell.Texts["sku"] = *it.SKU
	}
	if it.Nome != nil {
		shell.Texts["descricao"] = *it.Nome
	}
	if err := ensureStubs(ctx, tx, accountID, append([]Stub{shell}, stubs...), nowStr); err != nil {
		return res, err
	}
	if err := deleteChildren(ctx, tx, accountID, "stock_balance", "product_id", it.ProductID); err != nil {
		return res, err
	}
	for _, dep := range it.Deposits {
		q := `INSERT INTO stock_balance(account_id, product_id, deposit_id, saldo, reservado, disponivel, desconsiderar, snapshot_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, it.ProductID, dep.DepositID, dep.Saldo, dep.Reservado, dep.Disponivel, dep.Desconsiderar, nowStr); err != nil {
			return res, fmt.Errorf("replicaingest: insert stock balance: %w", err)
		}
	}
	if it.Localizacao != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE products SET estoque_localizacao = ? WHERE account_id = ? AND id = ?", *it.Localizacao, accountID, it.ProductID); err != nil {
			return res, fmt.Errorf("replicaingest: update product location: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit stock: %w", err)
	}
	return res, nil
}

// WriteContactList writes one /contatos list item. It updates only the
// columns the list carries plus list_seen_at, so it never writes NULL over
// a detail field, and it never touches children or detail_state.
func WriteContactList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	m, res, err := MapContactList(item)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, m.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertContactRow(ctx, tx, accountID, m.Row, carriedContactListCols(m.Row), nowStr, false); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit contact list: %w", err)
	}
	return res, nil
}

// WriteContactDetail writes one GET /contatos/{id} detail in one
// transaction: the carried columns, detail_state = 'detail' with
// detail_synced_at, and a replace of the contact's children
// (contact_persons, contact_type_links). Columns the detail does not carry
// keep their stored values.
func WriteContactDetail(ctx context.Context, db *sql.DB, accountID string, detail json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	m, res, err := MapContactDetail(detail)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, m.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertContactRow(ctx, tx, accountID, m.Row, carriedContactCols(m.Row), nowStr, true); err != nil {
		return res, err
	}
	cid := m.Row.ID
	if err := deleteChildren(ctx, tx, accountID, "contact_persons", "contact_id", cid); err != nil {
		return res, err
	}
	if err := deleteChildren(ctx, tx, accountID, "contact_type_links", "contact_id", cid); err != nil {
		return res, err
	}
	for _, p := range m.Persons {
		q := `INSERT INTO contact_persons(account_id, contact_id, person_id, nome, email, telefone, ramal, setor, list_seen_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, cid, p.PersonID, p.Nome, p.Email, p.Telefone, p.Ramal, p.Setor, nowStr); err != nil {
			return res, fmt.Errorf("replicaingest: insert contact person: %w", err)
		}
	}
	for _, t := range m.TypeLinks {
		q := `INSERT INTO contact_type_links(account_id, contact_id, type_id) VALUES(?, ?, ?)`
		if _, err := tx.ExecContext(ctx, q, accountID, cid, t.TypeID); err != nil {
			return res, fmt.Errorf("replicaingest: insert type link: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit contact detail: %w", err)
	}
	return res, nil
}
