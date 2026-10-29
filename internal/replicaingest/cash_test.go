package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/su3h7am/olist-mcp/internal/replica"
	"path/filepath"
	"testing"
	"time"
)

func cashTestDB(test *testing.T) *sql.DB {
	test.Helper()
	database, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	test.Cleanup(func() {
		if err := database.Close(); err != nil {
			test.Error(err)
		}
	})
	ctx := context.Background()
	if _, err = database.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		test.Fatal(err)
	}
	if err = replica.Apply(ctx, database); err != nil {
		test.Fatal(err)
	}
	if _, err = database.ExecContext(ctx, "INSERT INTO accounts VALUES ('a'),('b')"); err != nil {
		test.Fatal(err)
	}
	return database
}

func TestCashLifecycle(test *testing.T) {
	database := cashTestDB(test)
	ctx := context.Background()
	now := time.Now()
	_, err := WriteCashList(ctx, database, "a", json.RawMessage(`{"id":1,"valor":1.235,"contato":{"id":3},"conta":{"id":5}}`), now)
	if err != nil {
		test.Fatal(err)
	}
	_, err = WriteCashDetail(ctx, database, "a", json.RawMessage(`{"id":1,"categoria":{"id":4},"anexos":[{"id":9,"url":"x"}],"marcadores":[{"descricao":"tag"}]}`), now)
	if err != nil {
		test.Fatal(err)
	}
	_, err = WriteCashList(ctx, database, "a", json.RawMessage(`{"id":1,"historico":"updated"}`), now)
	if err != nil {
		test.Fatal(err)
	}
	var state string
	var cents, count, stub int
	if err = database.QueryRowContext(ctx, "SELECT detail_state,valor_cents FROM cash_entries WHERE account_id='a' AND id=1").Scan(&state, &cents); err != nil || state != "detail" || cents != 124 {
		test.Fatalf("row %s %d %v", state, cents, err)
	}
	if err = database.QueryRowContext(ctx, "SELECT count(*) FROM cash_attachments WHERE account_id='a' AND entry_id=1").Scan(&count); err != nil || count != 1 {
		test.Fatalf("children %d %v", count, err)
	}
	if err = database.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id='a' AND id=3").Scan(&stub); err != nil || stub != 1 {
		test.Fatalf("stub %d %v", stub, err)
	}
	_, err = WriteCashDetail(ctx, database, "a", json.RawMessage(`{"id":1,"anexos":[],"marcadores":[]}`), now)
	if err != nil {
		test.Fatal(err)
	}
	if err = database.QueryRowContext(ctx, "SELECT count(*) FROM cash_attachments WHERE account_id='a' AND entry_id=1").Scan(&count); err != nil || count != 0 {
		test.Fatalf("replace %d %v", count, err)
	}
	_, err = WriteCashList(ctx, database, "missing", json.RawMessage(`{"id":2}`), now)
	if err == nil {
		test.Fatal("unknown account accepted")
	}
	_, err = WriteCashList(ctx, database, "a", json.RawMessage(`{"id":2,"tipo":"X"}`), now)
	if err == nil {
		test.Fatal("invalid enum accepted")
	}
	if err = database.QueryRowContext(ctx, "SELECT count(*) FROM cash_entries WHERE id=2").Scan(&count); err != nil || count != 0 {
		test.Fatalf("invalid row %d %v", count, err)
	}
	result, err := WriteCashList(ctx, database, "a", json.RawMessage(`{"id":3,"valor":"bad"}`), now)
	if err != nil {
		test.Fatal(err)
	}
	var value sql.NullInt64
	if err = database.QueryRowContext(ctx, "SELECT valor_cents FROM cash_entries WHERE account_id='a' AND id=3").Scan(&value); err != nil || value.Valid || len(result.Skipped) == 0 {
		test.Fatalf("money %v %v %v", value, result, err)
	}
}

func TestCashStatementLifecycle(test *testing.T) {
	database := cashTestDB(test)
	ctx := context.Background()
	now := time.Now()
	_, err := WriteCashStatementList(ctx, database, "a", json.RawMessage(`{"id":7,"totalLancamentos":2}`), now)
	if err != nil {
		test.Fatal(err)
	}
	_, err = WriteCashStatementDetail(ctx, database, "a", json.RawMessage(`{"id":7,"movimentacoes":[{"id":8,"tipo":"D","valor":12.34,"lancamentoCaixa":{"id":99}}]}`), now)
	if err != nil {
		test.Fatal(err)
	}
	_, err = WriteCashStatementList(ctx, database, "a", json.RawMessage(`{"id":7,"arquivo":"new"}`), now)
	if err != nil {
		test.Fatal(err)
	}
	var state string
	var count int
	if err = database.QueryRowContext(ctx, "SELECT detail_state FROM bank_statements WHERE account_id='a' AND id=7").Scan(&state); err != nil || state != "detail" {
		test.Fatalf("state %s %v", state, err)
	}
	if err = database.QueryRowContext(ctx, "SELECT count(*) FROM statement_movements WHERE account_id='a' AND statement_id=7").Scan(&count); err != nil || count != 1 {
		test.Fatalf("movements %d %v", count, err)
	}
	_, err = WriteCashStatementDetail(ctx, database, "a", json.RawMessage(`{"id":7,"movimentacoes":[]}`), now)
	if err != nil {
		test.Fatal(err)
	}
	if err = database.QueryRowContext(ctx, "SELECT count(*) FROM statement_movements WHERE account_id='a' AND statement_id=7").Scan(&count); err != nil || count != 0 {
		test.Fatalf("replace %d %v", count, err)
	}
}
