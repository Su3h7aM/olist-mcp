package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/su3h7am/olist-mcp/internal/replica"
	_ "modernc.org/sqlite"
	"path/filepath"
	"testing"
	"time"
)

func TestQuoteWriters(test *testing.T) {
	ctx := context.Background()
	database, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	defer func() {
		if err := database.Close(); err != nil {
			test.Error(err)
		}
	}()
	for _, query := range []string{"PRAGMA foreign_keys=ON"} {
		if _, err = database.ExecContext(ctx, query); err != nil {
			test.Fatal(err)
		}
	}
	if err = replica.Apply(ctx, database); err != nil {
		test.Fatal(err)
	}
	if _, err = database.ExecContext(ctx, "INSERT INTO accounts(id) VALUES('a'),('b')"); err != nil {
		test.Fatal(err)
	}
	now := time.Now()
	if _, err = WriteQuoteList(ctx, database, "a", json.RawMessage(`{"id":1,"contato":{"id":4},"valorTotal":"1.25"}`), now); err != nil {
		test.Fatal(err)
	}
	detail := json.RawMessage(`{"id":1,"observacao":"detail","itens":[{"produto":{"id":8},"valorUnitario":2.345}],"condicoesComerciais":{"tipo":"Parcelas","parcelas":{"condicao":"30 60","dias":["30"],"obs":["x"]}}}`)
	if _, err = WriteQuoteDetail(ctx, database, "a", detail, now); err != nil {
		test.Fatal(err)
	}
	if _, err = WriteQuoteList(ctx, database, "a", json.RawMessage(`{"id":1}`), now); err != nil {
		test.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM quotes WHERE id=1 AND detail_state='detail' AND observacao='detail'", "SELECT count(*) FROM contacts WHERE id=4 AND is_stub=1", "SELECT count(*) FROM quote_items WHERE quote_id=1 AND valor_unitario_cents=235", "SELECT count(*) FROM quote_payment_days WHERE quote_id=1"} {
		var count int
		if err = database.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 1 {
			test.Fatalf("%s: %d %v", query, count, err)
		}
	}
	if _, err = WriteQuoteDetail(ctx, database, "a", json.RawMessage(`{"id":2,"condicoesComerciais":{"tipo":"invalid"}}`), now); err == nil {
		test.Fatal("invalid enum accepted")
	}
	if _, err = WriteQuoteList(ctx, database, "missing", json.RawMessage(`{"id":1}`), now); err == nil {
		test.Fatal("unknown account accepted")
	}
	result, err := WriteQuoteDetail(ctx, database, "a", json.RawMessage(`{"id":1,"valorTotal":"bad","itens":[]}`), now)
	if err != nil {
		test.Fatal(err)
	}
	if len(result.Skipped) == 0 {
		test.Fatal("missing skipped money")
	}
	var count int
	if err = database.QueryRowContext(ctx, "SELECT count(*) FROM quotes WHERE id=1 AND valor_total_cents IS NULL AND NOT EXISTS(SELECT 1 FROM quote_items WHERE quote_id=1)").Scan(&count); err != nil || count != 1 {
		test.Fatalf("replacement: %d %v", count, err)
	}
	if _, err = WriteQuoteTemplate(ctx, database, "b", detail, now); err != nil {
		test.Fatal(err)
	}
	var condition string
	if err = database.QueryRowContext(ctx, "SELECT condicoes_comerciais_parcelas_condicao FROM quote_templates WHERE account_id = ? AND id = ?", "b", 1).Scan(&condition); err != nil || condition != "30 60" {
		test.Fatalf("template condition: %q %v", condition, err)
	}
}
