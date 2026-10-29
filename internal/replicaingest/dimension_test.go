package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replica"
	_ "modernc.org/sqlite"
)

var dimensionNow = time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)

var dimensionLater = time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)

type dimensionWriter func(context.Context, *sql.DB, string, json.RawMessage, time.Time) (Result, error)

type dimensionCase struct {
	name         string
	table        string
	id           int64
	singleton    bool
	write        dimensionWriter
	item         string
	invalid      string
	expect       map[string]any
	detail       dimensionWriter
	detailItem   string
	detailExpect map[string]any
	childTable   string
	childCount   int64
}

func dimensionCases() []dimensionCase {
	return []dimensionCase{
		{
			name:    "users",
			table:   "users",
			id:      7,
			write:   WriteDimensionUserList,
			item:    `{"id":7,"nome":"Ana","email":"ana@example.test","emailComunicacao":"ana.com@example.test","tipo":"vendedor"}`,
			invalid: `{"id":7,"tipo":"gerente"}`,
			expect:  map[string]any{"nome": "Ana", "email": "ana@example.test", "email_comunicacao": "ana.com@example.test", "tipo": "vendedor"},
		},
		{
			name:   "bank_accounts",
			table:  "bank_accounts",
			id:     11,
			write:  WriteDimensionBankAccountList,
			item:   `{"id":11,"descricao":"Conta Itau","banco":{"codigo":"341","descricao":"Itau Unibanco"}}`,
			expect: map[string]any{"descricao": "Conta Itau", "banco_codigo": "341", "banco_descricao": "Itau Unibanco"},
		},
		{
			name:    "financial_accounts",
			table:   "financial_accounts",
			id:      21,
			write:   WriteDimensionFinancialAccountList,
			item:    `{"id":21,"descricao":"Caixa geral","situacao":"A"}`,
			invalid: `{"id":21,"situacao":"X"}`,
			expect:  map[string]any{"descricao": "Caixa geral", "situacao": "A"},
		},
		{
			name:       "receipt_means",
			table:      "receipt_means",
			id:         31,
			write:      WriteDimensionReceiptMeanList,
			item:       `{"id":31,"nome":"Boleto","tipo":"banco","situacao":1,"formas":[3,5],"detalhes":{"tipo":"banco","descricao":"Banco do Brasil","banco":"001"}}`,
			invalid:    `{"id":31,"tipo":"banco","detalhes":{"tipo":"banco","banco":"999"}}`,
			expect:     map[string]any{"nome": "Boleto", "tipo": "banco", "situacao": int64(1), "detalhe_tipo": "banco", "detalhe_descricao": "Banco do Brasil", "detalhe_banco": "001", "detalhe_gateway": nil},
			childTable: "receipt_mean_forms",
			childCount: 2,
		},
		{
			name:         "crm_stages",
			table:        "crm_stages",
			id:           41,
			write:        WriteDimensionCRMStageList,
			item:         `{"id":41,"descricao":"Negociacao","ordem":2}`,
			expect:       map[string]any{"descricao": "Negociacao", "ordem": int64(2), "detail_state": "list"},
			detail:       WriteDimensionCRMStageDetail,
			detailItem:   `{"id":41,"descricao":"Negociacao final","ordem":3}`,
			detailExpect: map[string]any{"descricao": "Negociacao final", "ordem": int64(3), "detail_state": "detail"},
		},
		{
			name:         "services",
			table:        "services",
			id:           51,
			write:        WriteDimensionServiceList,
			item:         `{"id":51,"nome":"Consultoria","codigo":"01.01","codigoListaServicos":"1.01","descricaoComplementar":"Complemento","nbs":"1.2.3","observacoes":"Obs","preco":150.5,"situacao":"A","tipoItemSped":"09","unidade":"HORA"}`,
			expect:       map[string]any{"nome": "Consultoria", "codigo": "01.01", "codigo_lista_servicos": "1.01", "preco_cents": int64(15050), "situacao": "A", "unidade": "HORA", "detail_state": "list"},
			detail:       WriteDimensionServiceDetail,
			detailItem:   `{"id":51,"nome":"Consultoria","codigo":"01.01","preco":160}`,
			detailExpect: map[string]any{"preco_cents": int64(16000), "detail_state": "detail"},
		},
		{
			name:      "account_info",
			table:     "account_info",
			singleton: true,
			write:     WriteDimensionAccountInfo,
			item:      `{"cpfCnpj":"12345678000190","email":"loja@example.test","razaoSocial":"Loja LTDA","fantasia":"Loja","fone":"1133334444","inscricaoEstadual":"123","regimeTributario":3,"enderecoEmpresa":{"endereco":"Rua A","numero":"10","complemento":"Sala 2","bairro":"Centro","municipio":"Sao Paulo","uf":"SP","cep":"01000000","pais":"Brasil"}}`,
			invalid:   `{"regimeTributario":9}`,
			expect:    map[string]any{"cpf_cnpj": "12345678000190", "regime_tributario": int64(3), "endereco_empresa_logradouro": "Rua A", "endereco_empresa_uf": "SP"},
		},
	}
}

func dimensionOpenDB(test *testing.T) *sql.DB {
	test.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	test.Cleanup(func() {
		if err := db.Close(); err != nil {
			test.Error(err)
		}
	})
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		test.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		test.Fatal(err)
	}
	if err := replica.Apply(ctx, db); err != nil {
		test.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO accounts(id) VALUES('acc-a'), ('acc-b')"); err != nil {
		test.Fatal(err)
	}
	return db
}

func dimensionFetch(test *testing.T, db *sql.DB, tc dimensionCase, account string) map[string]any {
	test.Helper()
	query := fmt.Sprintf("SELECT * FROM %s WHERE account_id = ? AND id = ?", tc.table)
	args := []any{account, tc.id}
	if tc.singleton {
		query = fmt.Sprintf("SELECT * FROM %s WHERE account_id = ?", tc.table)
		args = []any{account}
	}
	rows, err := db.QueryContext(context.Background(), query, args...)
	if err != nil {
		test.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			test.Error(err)
		}
	}()
	columns, err := rows.Columns()
	if err != nil {
		test.Fatal(err)
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			test.Fatal(err)
		}
		return nil
	}
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for index := range values {
		pointers[index] = &values[index]
	}
	if err := rows.Scan(pointers...); err != nil {
		test.Fatal(err)
	}
	out := map[string]any{}
	for index, column := range columns {
		out[column] = values[index]
	}
	return out
}

func dimensionCount(test *testing.T, db *sql.DB, table, account string) int64 {
	test.Helper()
	var count int64
	query := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE account_id = ?", table)
	if err := db.QueryRowContext(context.Background(), query, account).Scan(&count); err != nil {
		test.Fatal(err)
	}
	return count
}

func dimensionSeedStub(test *testing.T, db *sql.DB, tc dimensionCase, account string) {
	test.Helper()
	query := fmt.Sprintf("INSERT OR IGNORE INTO %s(account_id, id, is_stub, synced_at) VALUES(?, ?, 1, ?)", tc.table)
	if _, err := db.ExecContext(context.Background(), query, account, tc.id, nowText(dimensionNow)); err != nil {
		test.Fatal(err)
	}
}

func dimensionCheckFields(test *testing.T, got map[string]any, expect map[string]any) {
	test.Helper()
	for key, want := range expect {
		if got[key] != want {
			test.Fatalf("column %s = %v (%T), want %v", key, got[key], got[key], want)
		}
	}
}

func dimensionCheckStamp(test *testing.T, got map[string]any, stamp time.Time) {
	test.Helper()
	if stub, hasStub := got["is_stub"]; hasStub && stub != int64(0) {
		test.Fatalf("is_stub = %v, want 0", stub)
	}
	if got["synced_at"] != nowText(stamp) {
		test.Fatalf("synced_at = %v, want %s", got["synced_at"], nowText(stamp))
	}
}

func TestDimensionInsertsRows(test *testing.T) {
	ctx := context.Background()
	for _, tc := range dimensionCases() {
		test.Run(tc.name, func(test *testing.T) {
			db := dimensionOpenDB(test)
			if _, err := tc.write(ctx, db, "acc-a", json.RawMessage(tc.item), dimensionNow); err != nil {
				test.Fatal(err)
			}
			got := dimensionFetch(test, db, tc, "acc-a")
			if got == nil {
				test.Fatal("row not inserted")
			}
			dimensionCheckFields(test, got, tc.expect)
			dimensionCheckStamp(test, got, dimensionNow)
			if tc.childTable != "" {
				if count := dimensionCount(test, db, tc.childTable, "acc-a"); count != tc.childCount {
					test.Fatalf("child rows = %d, want %d", count, tc.childCount)
				}
			}
		})
	}
}

func TestDimensionStubReplacedByRealRow(test *testing.T) {
	ctx := context.Background()
	for _, tc := range dimensionCases() {
		if tc.singleton {
			continue
		}
		test.Run(tc.name, func(test *testing.T) {
			db := dimensionOpenDB(test)
			dimensionSeedStub(test, db, tc, "acc-a")
			if got := dimensionFetch(test, db, tc, "acc-a"); got["is_stub"] != int64(1) {
				test.Fatalf("stub expected, got %v", got)
			}
			if _, err := tc.write(ctx, db, "acc-a", json.RawMessage(tc.item), dimensionLater); err != nil {
				test.Fatal(err)
			}
			got := dimensionFetch(test, db, tc, "acc-a")
			dimensionCheckFields(test, got, tc.expect)
			dimensionCheckStamp(test, got, dimensionLater)
		})
	}
}

func TestDimensionRealRowNotOverwrittenByStub(test *testing.T) {
	ctx := context.Background()
	for _, tc := range dimensionCases() {
		if tc.singleton {
			continue
		}
		test.Run(tc.name, func(test *testing.T) {
			db := dimensionOpenDB(test)
			if _, err := tc.write(ctx, db, "acc-a", json.RawMessage(tc.item), dimensionNow); err != nil {
				test.Fatal(err)
			}
			dimensionSeedStub(test, db, tc, "acc-a")
			got := dimensionFetch(test, db, tc, "acc-a")
			dimensionCheckFields(test, got, tc.expect)
			dimensionCheckStamp(test, got, dimensionNow)
		})
	}
}

func TestDimensionAccountIsolation(test *testing.T) {
	ctx := context.Background()
	for _, tc := range dimensionCases() {
		test.Run(tc.name, func(test *testing.T) {
			db := dimensionOpenDB(test)
			if _, err := tc.write(ctx, db, "acc-a", json.RawMessage(tc.item), dimensionNow); err != nil {
				test.Fatal(err)
			}
			snapshot := dimensionFetch(test, db, tc, "acc-a")
			if got := dimensionFetch(test, db, tc, "acc-b"); got != nil {
				test.Fatalf("acc-b sees acc-a row: %v", got)
			}
			if !tc.singleton {
				dimensionSeedStub(test, db, tc, "acc-b")
				if got := dimensionFetch(test, db, tc, "acc-b"); got["is_stub"] != int64(1) {
					test.Fatalf("acc-b stub expected, got %v", got)
				}
			}
			if _, err := tc.write(ctx, db, "acc-b", json.RawMessage(tc.item), dimensionLater); err != nil {
				test.Fatal(err)
			}
			if got := dimensionFetch(test, db, tc, "acc-a"); !reflect.DeepEqual(got, snapshot) {
				test.Fatalf("acc-a changed: got %v, want %v", got, snapshot)
			}
			dimensionCheckStamp(test, dimensionFetch(test, db, tc, "acc-b"), dimensionLater)
			if tc.childTable != "" {
				if count := dimensionCount(test, db, tc.childTable, "acc-a"); count != tc.childCount {
					test.Fatalf("acc-a child rows = %d, want %d", count, tc.childCount)
				}
			}
		})
	}
}

func TestDimensionRejectedEnumWritesNothing(test *testing.T) {
	ctx := context.Background()
	for _, tc := range dimensionCases() {
		if tc.invalid == "" {
			continue
		}
		test.Run(tc.name, func(test *testing.T) {
			db := dimensionOpenDB(test)
			if _, err := tc.write(ctx, db, "acc-a", json.RawMessage(tc.invalid), dimensionNow); err == nil {
				test.Fatal("invalid enum accepted")
			}
			if got := dimensionFetch(test, db, tc, "acc-a"); got != nil {
				test.Fatalf("row written despite rejection: %v", got)
			}
			if tc.childTable != "" {
				if count := dimensionCount(test, db, tc.childTable, "acc-a"); count != 0 {
					test.Fatalf("child rows written despite rejection: %d", count)
				}
			}
		})
	}
}

func TestDimensionDetailWritesState(test *testing.T) {
	ctx := context.Background()
	for _, tc := range dimensionCases() {
		if tc.detail == nil {
			continue
		}
		test.Run(tc.name, func(test *testing.T) {
			db := dimensionOpenDB(test)
			if _, err := tc.write(ctx, db, "acc-a", json.RawMessage(tc.item), dimensionNow); err != nil {
				test.Fatal(err)
			}
			if _, err := tc.detail(ctx, db, "acc-a", json.RawMessage(tc.detailItem), dimensionLater); err != nil {
				test.Fatal(err)
			}
			got := dimensionFetch(test, db, tc, "acc-a")
			dimensionCheckFields(test, got, tc.detailExpect)
			if got["detail_synced_at"] != nowText(dimensionLater) {
				test.Fatalf("detail_synced_at = %v", got["detail_synced_at"])
			}
			if _, err := tc.write(ctx, db, "acc-a", json.RawMessage(tc.item), dimensionLater); err != nil {
				test.Fatal(err)
			}
			if got := dimensionFetch(test, db, tc, "acc-a"); got["detail_state"] != "detail" {
				test.Fatalf("list write reset detail_state: %v", got["detail_state"])
			}
		})
	}
}
