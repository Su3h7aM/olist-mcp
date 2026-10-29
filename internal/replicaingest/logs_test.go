package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

func logsCountRows(test *testing.T, db *sql.DB, query string, args ...any) int {
	test.Helper()
	var total int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&total); err != nil {
		test.Fatal(err)
	}
	return total
}

func logsForeignKeyViolations(test2 *testing.T, db *sql.DB) int {
	test2.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA foreign_key_check")
	if err != nil {
		test2.Fatal(err)
	}
	defer rows.Close()
	violations := 0
	for rows.Next() {
		violations++
	}
	if err := rows.Err(); err != nil {
		test2.Fatal(err)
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

func TestLogsStockMovementBatchInserted(test3 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test3)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "idDeposito": 7, "tipo": "E", "quantidade": 5, "preco": 12.5, "data": "2026-01-15 14:30:00", "origem": "ajuste_manual", "origemDescricao": "Ajuste manual", "objOrigem": "pedido", "idOrigem": 42, "observacao": "entrada", "usuario": "Ana"}`),
		json.RawMessage(`{"id": 2, "idProduto": 100, "tipo": "S", "quantidade": 2, "preco": 7, "data": "2026-01-16", "usuario": "Bob"}`),
	}
	res, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow)
	if err != nil {
		test3.Fatal(err)
	}
	if len(res.Skipped) != 0 {
		test3.Fatalf("unexpected skipped: %v", res.Skipped)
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
		test3.Fatal(err)
	}
	if productID != 100 || !depositID.Valid || depositID.Int64 != 7 {
		test3.Fatalf("parent ids: product %d deposit %v", productID, depositID)
	}
	if !movementType.Valid || movementType.String != "E" {
		test3.Fatalf("movement_type: %v", movementType)
	}
	if !quantity.Valid || quantity.Float64 != 5 {
		test3.Fatalf("quantity: %v", quantity)
	}
	if !unitCost.Valid || unitCost.Int64 != 1250 {
		test3.Fatalf("unit_cost_cents: %v", unitCost)
	}
	if !occurred.Valid || occurred.String != "2026-01-15T14:30:00-03:00" {
		test3.Fatalf("occurred_at: %v", occurred)
	}
	if !originCode.Valid || originCode.String != "ajuste_manual" {
		test3.Fatalf("origin_code: %v", originCode)
	}
	if !originLabel.Valid || originLabel.String != "Ajuste manual" {
		test3.Fatalf("origin_label: %v", originLabel)
	}
	if !originDocType.Valid || originDocType.String != "pedido" {
		test3.Fatalf("origin_document_type: %v", originDocType)
	}
	if !originDocID.Valid || originDocID.Int64 != 42 {
		test3.Fatalf("origin_document_id: %v", originDocID)
	}
	if !note.Valid || note.String != "entrada" {
		test3.Fatalf("note: %v", note)
	}
	if !userName.Valid || userName.String != "Ana" {
		test3.Fatalf("user_name: %v", userName)
	}
	var secondDeposit sql.NullInt64
	var secondOccurred sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT deposit_id, occurred_at FROM stock_movement WHERE account_id = 'acc-a' AND id = 2`).Scan(&secondDeposit, &secondOccurred); err != nil {
		test3.Fatal(err)
	}
	if secondDeposit.Valid {
		test3.Fatalf("missing deposit must stay NULL, got %v", secondDeposit)
	}
	if !secondOccurred.Valid || secondOccurred.String != "2026-01-16" {
		test3.Fatalf("date-only occurred_at: %v", secondOccurred)
	}
	if stub := logsCountRows(test3, db, `SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 100`); stub != 1 {
		test3.Fatalf("product stub is_stub: %d", stub)
	}
	if stub := logsCountRows(test3, db, `SELECT is_stub FROM deposits WHERE account_id = 'acc-a' AND id = 7`); stub != 1 {
		test3.Fatalf("deposit stub is_stub: %d", stub)
	}
	if violations := logsForeignKeyViolations(test3, db); violations != 0 {
		test3.Fatalf("foreign_key_check reported %d violations", violations)
	}
}

func TestLogsStockMovementBatchIdempotent(test4 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test4)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "E", "quantidade": 5, "preco": 10, "data": "2026-01-15 14:30:00"}`),
		json.RawMessage(`{"id": 2, "idProduto": 100, "tipo": "S", "quantidade": 2, "data": "2026-01-16"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow); err != nil {
		test4.Fatal(err)
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow2); err != nil {
		test4.Fatal(err)
	}
	if total := logsCountRows(test4, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a'`); total != 2 {
		test4.Fatalf("repeated batch duplicated rows: %d", total)
	}
	updated := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "E", "quantidade": 5, "preco": 10, "data": "2026-01-15 14:30:00", "observacao": "revisada"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", updated, testNow2); err != nil {
		test4.Fatal(err)
	}
	if total := logsCountRows(test4, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a'`); total != 2 {
		test4.Fatalf("replay changed row count: %d", total)
	}
	var note sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT note FROM stock_movement WHERE account_id = 'acc-a' AND id = 1`).Scan(&note); err != nil {
		test4.Fatal(err)
	}
	if !note.Valid || note.String != "revisada" {
		test4.Fatalf("replay did not update note: %v", note)
	}
}

func TestLogsStockMovementMissingProductStub(test5 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test5)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 9999, "tipo": "E", "quantidade": 1, "data": "2026-01-15 14:30:00"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow); err != nil {
		test5.Fatal(err)
	}
	if total := logsCountRows(test5, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a' AND id = 1 AND product_id = 9999`); total != 1 {
		test5.Fatalf("movement with missing product not stored: %d", total)
	}
	if stub := logsCountRows(test5, db, `SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 9999`); stub != 1 {
		test5.Fatalf("missing product did not gain a stub: %d", stub)
	}
	if violations := logsForeignKeyViolations(test5, db); violations != 0 {
		test5.Fatalf("foreign_key_check reported %d violations", violations)
	}
}

func TestLogsStockMovementCrossAccount(test6 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test6)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "E", "quantidade": 5, "data": "2026-01-15 14:30:00"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow); err != nil {
		test6.Fatal(err)
	}
	if total := logsCountRows(test6, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-b'`); total != 0 {
		test6.Fatalf("acc-b sees acc-a rows: %d", total)
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-b", items, testNow); err != nil {
		test6.Fatal(err)
	}
	if total := logsCountRows(test6, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a'`); total != 1 {
		test6.Fatalf("acc-a rows disturbed: %d", total)
	}
	if total := logsCountRows(test6, db, `SELECT count(*) FROM products WHERE account_id = 'acc-b' AND id = 100 AND is_stub = 1`); total != 1 {
		test6.Fatalf("acc-b did not gain its own stub: %d", total)
	}
	if violations := logsForeignKeyViolations(test6, db); violations != 0 {
		test6.Fatalf("foreign_key_check reported %d violations", violations)
	}
}

func TestLogsStockMovementInvalidTipo(test7 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test7)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "X", "quantidade": 1, "data": "2026-01-15 14:30:00"}`),
	}
	if _, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow); err == nil {
		test7.Fatal("invalid tipo should have been rejected")
	}
	if total := logsCountRows(test7, db, `SELECT count(*) FROM stock_movement WHERE account_id = 'acc-a'`); total != 0 {
		test7.Fatalf("invalid tipo wrote rows: %d", total)
	}
}

func TestLogsStockMovementBadMoney(test8 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test8)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 1, "idProduto": 100, "tipo": "E", "preco": "abc", "data": "2026-01-15 14:30:00"}`),
	}
	res, err := WriteLogsStockMovements(ctx, db, "acc-a", items, testNow)
	if err != nil {
		test8.Fatal(err)
	}
	if !logsSkippedContains(res, "preco") {
		test8.Fatalf("bad money not counted: %v", res.Skipped)
	}
	if !logsSkippedContains(res, "quantidade") {
		test8.Fatalf("missing quantity not counted: %v", res.Skipped)
	}
	var quantity sql.NullFloat64
	var unitCost sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT quantity, unit_cost_cents FROM stock_movement WHERE account_id = 'acc-a' AND id = 1`).Scan(&quantity, &unitCost); err != nil {
		test8.Fatal(err)
	}
	if quantity.Valid {
		test8.Fatalf("bad quantity must stay NULL, got %v", quantity)
	}
	if unitCost.Valid {
		test8.Fatalf("bad money must stay NULL, got %v", unitCost)
	}
}

func TestLogsProductChangesOrdered(test9 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test9)
	items := []json.RawMessage{
		json.RawMessage(`{"id": 3, "acao": "Preco alterado", "dataHora": "2026-01-15T14:30:00", "origem": "api", "descricaoOrigem": "Via API", "nomeUsuario": "Bob"}`),
		json.RawMessage(`{"id": 1, "acao": "Criado", "dataHora": "2026-01-14T09:00:00", "origem": "painel", "descricaoOrigem": "Painel", "nomeUsuario": "Ana"}`),
		json.RawMessage(`{"id": 2, "acao": "Estoque ajustado", "dataHora": "not-a-date", "origem": "api"}`),
	}
	res, err := WriteLogsProductChanges(ctx, db, "acc-a", 100, items, testNow)
	if err != nil {
		test9.Fatal(err)
	}
	if !logsSkippedContains(res, "dataHora") {
		test9.Fatalf("unparseable dataHora not counted: %v", res.Skipped)
	}
	if total := logsCountRows(test9, db, `SELECT count(*) FROM product_change_logs WHERE account_id = 'acc-a' AND product_id = 100`); total != 2 {
		test9.Fatalf("unparseable entry must store nothing, rows: %d", total)
	}
	rows, err := db.QueryContext(ctx, `SELECT log_id, acao, data_hora, origem, descricao_origem, nome_usuario FROM product_change_logs WHERE account_id = 'acc-a' AND product_id = 100 ORDER BY log_id`)
	if err != nil {
		test9.Fatal(err)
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
			test9.Fatal(err)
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
		test9.Fatal(err)
	}
	if len(ordered) != 2 || ordered[0].logID != 1 || ordered[1].logID != 3 {
		test9.Fatalf("entries out of order or missing: %+v", ordered)
	}
	if ordered[0].stamp != "2026-01-14T09:00:00-03:00" {
		test9.Fatalf("dataHora not parsed: %q", ordered[0].stamp)
	}
	if ordered[1].action != "Preco alterado" || ordered[1].origin != "api" || ordered[1].originDet != "Via API" || ordered[1].user != "Bob" {
		test9.Fatalf("change fields: %+v", ordered[1])
	}
	if stub := logsCountRows(test9, db, `SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 100`); stub != 1 {
		test9.Fatalf("change parent did not gain a stub: %d", stub)
	}
	replay := []json.RawMessage{
		json.RawMessage(`{"id": 1, "acao": "Criado duas vezes", "dataHora": "2026-01-14T09:00:00", "origem": "painel"}`),
	}
	if _, err := WriteLogsProductChanges(ctx, db, "acc-a", 100, replay, testNow2); err != nil {
		test9.Fatal(err)
	}
	if total := logsCountRows(test9, db, `SELECT count(*) FROM product_change_logs WHERE account_id = 'acc-a' AND product_id = 100`); total != 2 {
		test9.Fatalf("replay duplicated rows: %d", total)
	}
	var action sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT acao FROM product_change_logs WHERE account_id = 'acc-a' AND product_id = 100 AND log_id = 1`).Scan(&action); err != nil {
		test9.Fatal(err)
	}
	if !action.Valid || action.String != "Criado duas vezes" {
		test9.Fatalf("replay did not update keyed row: %v", action)
	}
	if violations := logsForeignKeyViolations(test9, db); violations != 0 {
		test9.Fatalf("foreign_key_check reported %d violations", violations)
	}
}
