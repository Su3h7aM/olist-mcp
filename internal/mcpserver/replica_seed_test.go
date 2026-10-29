package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replica"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
	_ "modernc.org/sqlite"
)

// openReplicaDB creates a temp-file SQLite database with the replica schema
// and the given accounts. Writers require the accounts table to exist.
func openReplicaDB(test *testing.T, accounts ...string) *sql.DB {
	test.Helper()
	ctx := context.Background()
	database, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	test.Cleanup(func() { _ = database.Close() })
	if _, err := database.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		test.Fatal(err)
	}
	if _, err := database.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		test.Fatal(err)
	}
	if err := replica.Apply(ctx, database); err != nil {
		test.Fatal(err)
	}
	for _, account := range accounts {
		if _, err := database.ExecContext(ctx, "INSERT INTO accounts(id) VALUES(?)", account); err != nil {
			test.Fatal(err)
		}
	}
	return database
}

// openReplicaReader wraps database in a *replicaread.Reader.
func openReplicaReader(test *testing.T, database *sql.DB) *replicaread.Reader {
	test.Helper()
	reader, err := replicaread.New(database)
	if err != nil {
		test.Fatal(err)
	}
	return reader
}

// seedReplicaCatalog writes one product, one contact and one order for
// account. The order references the contact so the orders summary carries
// the cliente name. Payloads mirror the minimal valid shapes the ingest
// writers accept.
func seedReplicaCatalog(test *testing.T, database *sql.DB, account string) {
	test.Helper()
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	product := json.RawMessage(`{"id": 100, "sku": "SKU-1", "descricao": "Widget", "tipo": "S", "situacao": "A", "unidade": "un", "gtin": "789", "precos": {"preco": 10}}`)
	if _, err := replicaingest.WriteProductList(ctx, database, account, product, now); err != nil {
		test.Fatal(err)
	}
	contact := json.RawMessage(`{"id": 800, "nome": "Ada", "cpfCnpj": "11122233344", "email": "ada@example.com", "telefone": "555-0199", "situacao": "B"}`)
	if _, err := replicaingest.WriteContactList(ctx, database, account, contact, now); err != nil {
		test.Fatal(err)
	}
	order := json.RawMessage(`{"id": 12, "numeroPedido": 7, "situacao": 1, "data": "2024-02-03", "cliente": {"id": 800}, "valorTotalPedido": 12.5}`)
	if _, err := replicaingest.WriteOrderDetail(ctx, database, account, order, now); err != nil {
		test.Fatal(err)
	}
}

// markReplicaDone inserts a done sync_progress row for account and endpoint.
func markReplicaDone(test *testing.T, database *sql.DB, account, endpoint string) {
	test.Helper()
	if _, err := database.ExecContext(context.Background(),
		`INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done, last_success_at) VALUES(?, ?, 1, 'done', 3, '2026-09-30T08:00:00Z')`,
		account, endpoint); err != nil {
		test.Fatal(err)
	}
}
