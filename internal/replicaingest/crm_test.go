package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replica"
	_ "modernc.org/sqlite"
)

func TestCRMWriters(test *testing.T) {
	ctx := context.Background()
	database, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	defer func() {
		if closeErr := database.Close(); closeErr != nil {
			test.Error(closeErr)
		}
	}()
	for _, query := range []string{"PRAGMA foreign_keys=ON", "CREATE TABLE accounts(id TEXT PRIMARY KEY)"} {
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
	if _, err = WriteCRMCaseList(ctx, database, "a", json.RawMessage(`{"id":1,"cliente":{"id":2},"estagio":{"id":3}}`), now); err != nil {
		test.Fatal(err)
	}
	detail := json.RawMessage(`{"id":1,"assunto":"detail","acoesRecentes":{"itens":[{"id":4,"idUsuario":{"id":6},"tipoData":"D"}]},"anotacoesRecentes":{"itens":[{"id":5,"anotacao":"note"}]}}`)
	if _, err = WriteCRMCaseDetail(ctx, database, "a", detail, now); err != nil {
		test.Fatal(err)
	}
	if _, err = WriteCRMMarkers(ctx, database, "a", 1, []json.RawMessage{json.RawMessage(`{"descricao":"old"}`)}, now); err != nil {
		test.Fatal(err)
	}
	if _, err = WriteCRMMarkers(ctx, database, "a", 1, []json.RawMessage{json.RawMessage(`{"descricao":"new"}`)}, now); err != nil {
		test.Fatal(err)
	}
	if _, err = WriteCRMCaseList(ctx, database, "a", json.RawMessage(`{"id":1}`), now); err != nil {
		test.Fatal(err)
	}
	if _, err = WriteCRMCaseDetail(ctx, database, "a", json.RawMessage(`{"id":1,"acoesRecentes":{"itens":[]}}`), now); err != nil {
		test.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM crm_cases WHERE account_id='a' AND id=1 AND detail_state='detail' AND assunto='detail'", "SELECT count(*) FROM contacts WHERE account_id='a' AND id=2 AND is_stub=1", "SELECT count(*) FROM crm_stages WHERE account_id='a' AND id=3 AND is_stub=1", "SELECT count(*) FROM users WHERE account_id='a' AND id=6 AND is_stub=1", "SELECT count(*) FROM crm_actions WHERE account_id='a' AND case_id=1 AND action_id=4", "SELECT count(*) FROM crm_notes WHERE account_id='a' AND case_id=1 AND note_id=5", "SELECT count(*) FROM crm_case_markers WHERE account_id='a' AND case_id=1 AND descricao='new'"} {
		var count int
		if err = database.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 1 {
			test.Fatalf("%s: %d %v", query, count, err)
		}
	}
	if _, err = WriteCRMActionList(ctx, database, "b", 1, json.RawMessage(`{"id":4}`), now); err == nil {
		test.Fatal("cross-account action accepted")
	}
	if _, err = WriteCRMMarkers(ctx, database, "b", 1, nil, now); err == nil {
		test.Fatal("cross-account markers accepted")
	}
	if _, err = WriteCRMCaseList(ctx, database, "a", json.RawMessage(`{"id":9,"cliente":{"id":10,"tipoPessoa":"bad"}}`), now); err == nil {
		test.Fatal("invalid enum accepted")
	}
	var count int
	if err = database.QueryRowContext(ctx, "SELECT count(*) FROM crm_cases WHERE id=9").Scan(&count); err != nil || count != 0 {
		test.Fatalf("invalid enum wrote row: %d %v", count, err)
	}
	if _, err = WriteCRMActionDetail(ctx, database, "a", 1, json.RawMessage(`{"id":4,"descricao":"done"}`), now); err != nil {
		test.Fatal(err)
	}
	if _, err = WriteCRMNote(ctx, database, "a", 1, json.RawMessage(`{"id":8,"usuario":{"id":11}}`), now); err != nil {
		test.Fatal(err)
	}
}
