package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

func logsCountRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var total int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&total); err != nil {
		t.Fatal(err)
	}
	return total
}

func logsForeignKeyViolations(t *testing.T, db *sql.DB) int {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	violations := 0
	for rows.Next() {
		violations++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return violations
}

func logsSkippedContains(res Result, wanted string) bool {
	for _, skipped := range res.Skipped {
		if skipped == wanted {
			return true
		}
	}
	return false
}

func TestLogsStockMovementBatchInserted(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "idDeposito": 7, "tipo": "E", "quantidade": 5, "preco": 12.5, "data": "2026-01-15 14:30:00", "origem": "ajuste_manual", "origemDescricao": "Ajuste manual", "objOrigem": "pedido", "idOrigem": 42, "observacao": "entrada", "usuario": "Ana"}`),
		json.RawMessage(`{"id": 2, "idProduto": 100, "tipo": "S", "quantidade": 2, "preco": 7, "data": "2026-01-16", "usuario": "Bob"}`),
	}
	res, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("unexpected skipped: %v", res.Skipped)
	}
	var productID int64
	var depositID sql.NullInt64
	var movementType sql.NullString
	var quantity sql.NullFloat64
	var unitCost sql.NullInt64
	var occurred sql.NullString
	var originCode, originLabel, originDocType, note, userName sql.NullString
	var originDocID sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT product_id, deposit_id, movement_type, quantity, unit_cost_cents, occurred_at, origin_code, origin_label, origin_document_type, origin_document_id, note, user_name FROM stock_movement WHERE account_id = 'acc-a' AND id = 1`).Scan(&productID, &depositID, &movementType, &quantity, &unitCost, &occurred, &originCode, &originLabel, &originDocType, &originDocID, &note, &userName); err != nil {
		t.Fatal(err)
	}
	if productID != 100 || !depositID.Valid || depositID.Int64 != 7 {
		t.Fatalf("parent ids: product %d deposit %v", productID, depositID)
	}
	if !movementType.Valid || movementType.String != "E" {
		t.Fatalf("movement_type: %v", movementType)
	}
	if !quantity.Valid || quantity.Float64 != 5 {
		t.Fatalf("quantity: %v", quantity)
	}
	if !unitCost.Valid || unitCost.Int64 != 1250 {
		t.Fatalf("unit_cost_cents: %v", unitCost)
	}
	if !occurred.Valid || occurred.String != "2026-01-15T14:30:00-03:00" {
		t.Fatalf("occurred_at: %v", occurred)
	}
	if !originCode.Valid || originCode.String != "ajuste_manual" {
		t.Fatalf("origin_code: %v", originCode)
	}
	if !originLabel.Valid || originLabel.String != "Ajuste manual" {
		t.Fatalf("origin_label: %v", originLabel)
	}
	if !originDocType.Valid || originDocType.String != "pedido" {
		t.Fatalf("origin_document_type: %v", originDocType)
	}
	if !originDocID.Valid || originDocID.Int64 != 42 {
		t.Fatalf("origin_document_id: %v", originDocID)
	}
	if !note.Valid || note.String != "entrada" {
		t.Fatalf("note: %v", note)
	}
	if !userName.Valid || userName.String != "Ana" {
		t.Fatalf("user_name: %v", userName)
	}
	var secondDeposit sql.NullInt64
	var secondOccurred sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT deposit_id, occurred_at FROM stock_movement WHERE account_id = 'acc-a' AND id = 2`).Scan(&secondDeposit, &secondOccurred); err != nil {
		t.Fatal(err)
	}
	if secondDeposit.Valid {
		t.Fatalf("missing deposit must stay NULL, got %v", secondDeposit)
	}
	if !secondOccurred.Valid || secondOccurred.String != "2026-01-16" {
		t.Fatalf("date-only occurred_at: %v", secondOccurred)
	}
	if stub := logsCountRows(t, db, `SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 100`); stub != 1 {
		t.Fatalf("product stub is_stub: %d", stub)
	}
	if stub := logsCountRows(t, db, `SELECT is_stub FROM deposits WHERE account_id = 'acc-a' AND id = 7`); stub != 1 {
		t.Fatalf("deposit stub is_stub: %d", stub)
	}
	if violations := logsForeignKeyViolations(t, db); violations != 0 {
		t.Fatalf("foreign_key_check reported %d violations", violations)
	}
}

func TestLogsStockMovementBatchIdempotent(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "E", "quantidade": 5, "preco": 10, "data": "2026-01-15 14:30:00"}`),
		json.RawMessage(`{"id": 2, "idProduto": 100, "tipo": "S", "quantidade": 2, "data": "2026-01-16"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow2); err != nil {
		t.Fatal(err)
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a'`); total != 2 {
		t.Fatalf("repeated batch duplicated rows: %d", total)
	}
	updated := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "E", "quantidade": 5, "preco": 10, "data": "2026-01-15 14:30:00", "observacao": "revisada"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", updated, testNow2); err != nil {
		t.Fatal(err)
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a'`); total != 2 {
		t.Fatalf("replay changed row count: %d", total)
	}
	var note sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT note FROM stock_movement WHERE account_id = 'acc-a' AND id = 1`).Scan(&note); err != nil {
		t.Fatal(err)
	}
	if !note.Valid || note.String != "revisada" {
		t.Fatalf("replay did not update note: %v", note)
	}
}

func TestLogsStockMovementMissingProductStub(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 9999, "tipo": "E", "quantidade": 1, "data": "2026-01-15 14:30:00"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow); err != nil {
		t.Fatal(err)
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a' AND id = 1 AND product_id = 9999`); total != 1 {
		t.Fatalf("movement with missing product not stored: %d", total)
	}
	if stub := logsCountRows(t, db, `SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 9999`); stub != 1 {
		t.Fatalf("missing product did not gain a stub: %d", stub)
	}
	if violations := logsForeignKeyViolations(t, db); violations != 0 {
		t.Fatalf("foreign_key_check reported %d violations", violations)
	}
}

func TestLogsStockMovementCrossAccount(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "E", "quantidade": 5, "data": "2026-01-15 14:30:00"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow); err != nil {
		t.Fatal(err)
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-b'`); total != 0 {
		t.Fatalf("acc-b sees acc-a rows: %d", total)
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-b", items, testNow); err != nil {
		t.Fatal(err)
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a'`); total != 1 {
		t.Fatalf("acc-a rows disturbed: %d", total)
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM products WHERE account_id = 'acc-b' AND id = 100 AND is_stub = 1`); total != 1 {
		t.Fatalf("acc-b did not gain its own stub: %d", total)
	}
	if violations := logsForeignKeyViolations(t, db); violations != 0 {
		t.Fatalf("foreign_key_check reported %d violations", violations)
	}
}

func TestLogsStockMovementInvalidTipo(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "X", "quantidade": 1, "data": "2026-01-15 14:30:00"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow); err == nil {
		t.Fatal("invalid tipo should have been rejected")
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a'`); total != 0 {
		t.Fatalf("invalid tipo wrote rows: %d", total)
	}
}

func TestLogsStockMovementBadMoney(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "E", "preco": "abc", "data": "2026-01-15 14:30:00"}`),
	}
	res, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !logsSkippedContains(res, "preco") {
		t.Fatalf("bad money not counted: %v", res.Skipped)
	}
	if !logsSkippedContains(res, "quantidade") {
		t.Fatalf("missing quantity not counted: %v", res.Skipped)
	}
	var quantity sql.NullFloat64
	var unitCost sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT quantity, unit_cost_cents FROM stock_movement WHERE account_id = 'acc-a' AND id = 1`).Scan(&quantity, &unitCost); err != nil {
		t.Fatal(err)
	}
	if quantity.Valid {
		t.Fatalf("bad quantity must stay NULL, got %v", quantity)
	}
	if unitCost.Valid {
		t.Fatalf("bad money must stay NULL, got %v", unitCost)
	}
}

func TestLogsProductChangesOrdered(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 3, "acao": "Preco alterado", "dataHora": "2026-01-15T14:30:00", "origem": "api", "descricaoOrigem": "Via API", "nomeUsuario": "Bob"}`),
		json.RawMessage(`{"id": 1, "acao": "Criado", "dataHora": "2026-01-14T09:00:00", "origem": "painel", "descricaoOrigem": "Painel", "nomeUsuario": "Ana"}`),
		json.RawMessage(`{"id": 2, "acao": "Estoque ajustado", "dataHora": "not-a-date", "origem": "api"}`),
	}
	res, err := WriteLogsProductChanges(ctx, db, "acc-a", 100, items, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !logsSkippedContains(res, "dataHora") {
		t.Fatalf("unparseable dataHora not counted: %v", res.Skipped)
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM product_change_logs WHERE account_id = 'acc-a' AND product_id = 100`); total != 2 {
		t.Fatalf("unparseable entry must store nothing, rows: %d", total)
	}
	rows, err := db.QueryContext(ctx, `SELECT log_id, acao, data_hora, origem, descricao_origem, nome_usuario FROM product_change_logs WHERE account_id = 'acc-a' AND product_id = 100 ORDER BY log_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type changeRow struct {
		logID     int64
		action    string
		stamp     string
		origin    string
		originDet string
		user      string
	}
	var ordered []changeRow
	for rows.Next() {
		var entry changeRow
		var action, stamp, origin, originDet, user sql.NullString
		if err := rows.Scan(&entry.logID, &action, &stamp, &origin, &originDet, &user); err != nil {
			t.Fatal(err)
		}
		if action.Valid {
			entry.action = action.String
		}
		if stamp.Valid {
			entry.stamp = stamp.String
		}
		if origin.Valid {
			entry.origin = origin.String
		}
		if originDet.Valid {
			entry.originDet = originDet.String
		}
		if user.Valid {
			entry.user = user.String
		}
		ordered = append(ordered, entry)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ordered) != 2 || ordered[0].logID != 1 || ordered[1].logID != 3 {
		t.Fatalf("entries out of order or missing: %+v", ordered)
	}
	if ordered[0].stamp != "2026-01-14T09:00:00-03:00" {
		t.Fatalf("dataHora not parsed: %q", ordered[0].stamp)
	}
	if ordered[1].action != "Preco alterado" || ordered[1].origin != "api" || ordered[1].originDet != "Via API" || ordered[1].user != "Bob" {
		t.Fatalf("change fields: %+v", ordered[1])
	}
	if stub := logsCountRows(t, db, `SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 100`); stub != 1 {
		t.Fatalf("change parent did not gain a stub: %d", stub)
	}
	replay := []json.RawMessage{
		json.RawMessage(`{"id": 1, "acao": "Criado duas vezes", "dataHora": "2026-01-14T09:00:00", "origem": "painel"}`),
	}
	if _, err := WriteLogsProductChanges(ctx, db, "acc-a", 100, replay, testNow2); err != nil {
		t.Fatal(err)
	}
	if total := logsCountRows(t, db, `SELECT count(*) FROM product_change_logs WHERE account_id = 'acc-a' AND product_id = 100`); total != 2 {
		t.Fatalf("replay duplicated rows: %d", total)
	}
	var action sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT acao FROM product_change_logs WHERE account_id = 'acc-a' AND product_id = 100 AND log_id = 1`).Scan(&action); err != nil {
		t.Fatal(err)
	}
	if !action.Valid || action.String != "Criado duas vezes" {
		t.Fatalf("replay did not update keyed row: %v", action)
	}
	if violations := logsForeignKeyViolations(t, db); violations != 0 {
		t.Fatalf("foreign_key_check reported %d violations", violations)
	}
}
