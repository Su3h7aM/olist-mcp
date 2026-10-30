package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type refListCase struct {
	name  string
	table string
	write func(context.Context, *sql.DB, string, json.RawMessage, time.Time) (Result, error)
	real  string
	want  map[string]any
	bad   []string
}

var refListCases = []refListCase{
	{
		name:  "price_lists",
		table: "price_lists",
		write: WriteReferencePriceList,
		real:  `{"id": 5, "descricao": "Atacado", "acrescimoDesconto": 10.5}`,
		want:  map[string]any{"descricao": "Atacado", "acrescimo_desconto": 10.5},
		bad:   []string{`{"descricao": "no id"}`},
	},
	{
		name:  "payment_methods",
		table: "payment_methods",
		write: WriteReferencePaymentMethod,
		real:  `{"id": 5, "nome": "Boleto", "situacao": "1"}`,
		want:  map[string]any{"nome": "Boleto", "situacao": "1"},
		bad:   []string{`{"id": 5, "nome": "X", "situacao": "9"}`, `{"nome": "no id", "situacao": "1"}`},
	},
	{
		name:  "receipt_methods",
		table: "receipt_methods",
		write: WriteReferenceReceiptMethod,
		real:  `{"id": 5, "nome": "Cartao", "situacao": 2, "forma": 3}`,
		want:  map[string]any{"nome": "Cartao", "situacao": "2", "forma": int64(3)},
		bad:   []string{`{"id": 5, "forma": 16}`, `{"id": 5, "situacao": "3"}`, `{"nome": "no id"}`},
	},
	{
		name:  "shipping_methods",
		table: "shipping_methods",
		write: WriteReferenceShippingMethod,
		real:  `{"id": 5, "nome": "Correios", "situacao": "1", "tipo": "1", "gatewayLogistico": {"id": 9, "nome": "G"}}`,
		want:  map[string]any{"nome": "Correios", "situacao": "1", "tipo": "1"},
		bad:   []string{`{"id": 5, "tipo": "36"}`, `{"id": 5, "situacao": "0"}`, `{"nome": "no id"}`},
	},
	{
		name:  "intermediaries",
		table: "intermediaries",
		write: WriteReferenceIntermediary,
		real:  `{"id": 5, "nome": "Inter", "cnpj": "00000000000191", "canalVenda": "Site"}`,
		want:  map[string]any{"nome": "Inter", "cnpj": "00000000000191", "canal_venda": "Site"},
		bad:   []string{`{"nome": "no id"}`},
	},
	{
		name:  "revenue_expense_categories",
		table: "revenue_expense_categories",
		write: WriteReferenceRevenueCategory,
		real:  `{"id": 5, "descricao": "Vendas", "grupo": "Receita"}`,
		want:  map[string]any{"descricao": "Vendas", "grupo": "Receita"},
		bad:   []string{`{"descricao": "no id"}`},
	},
}

// refListRowState reads the requested columns of id 5 plus is_stub and
// synced_at for one account.
func refListRowState(test *testing.T, db *sql.DB, table, account string, columns []string) map[string]any {
	test.Helper()
	selected := append(append([]string{}, columns...), "is_stub", "synced_at")
	values := make([]any, len(selected))
	pointers := make([]any, len(selected))
	for index := range values {
		pointers[index] = &values[index]
	}
	query := "SELECT " + strings.Join(selected, ", ") + " FROM " + table + " WHERE account_id = ? AND id = 5"
	if err := db.QueryRowContext(context.Background(), query, account).Scan(pointers...); err != nil {
		test.Fatal(err)
	}
	state := map[string]any{}
	for index, column := range selected {
		state[column] = values[index]
	}
	return state
}

func refListWantColumns(testCase refListCase) []string {
	columns := make([]string, 0, len(testCase.want))
	for column := range testCase.want {
		columns = append(columns, column)
	}
	return columns
}

func refListExpect(test *testing.T, db *sql.DB, testCase refListCase, account string, stub int64, synced string) {
	test.Helper()
	columns := refListWantColumns(testCase)
	state := refListRowState(test, db, testCase.table, account, columns)
	if state["is_stub"] != stub || state["synced_at"] != synced {
		test.Fatalf("%s: is_stub/synced_at = %v/%v, want %d/%s", testCase.table, state["is_stub"], state["synced_at"], stub, synced)
	}
	for _, column := range columns {
		if state[column] != testCase.want[column] {
			test.Fatalf("%s.%s = %v, want %v", testCase.table, column, state[column], testCase.want[column])
		}
	}
}

// refListStub creates a stub row for id 5 the way a referencing writer does.
// No public writer in this package stubs these tables yet, so the stub is
// created through ensureStubs in its own transaction.
func refListStub(test *testing.T, db *sql.DB, account string, testCase refListCase) {
	test.Helper()
	ctx := context.Background()
	tx, err := beginTx(ctx, db)
	if err != nil {
		test.Fatal(err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			test.Error(rollbackErr)
		}
	}()
	stub := Stub{Table: testCase.table, ID: 5, Texts: map[string]string{"nome": "STUB", "descricao": "STUB"}}
	if err := ensureStubs(ctx, tx, account, []Stub{stub}, nowText(testNow)); err != nil {
		test.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		test.Fatal(err)
	}
}

func TestRefListInsertsRow(test *testing.T) {
	ctx := context.Background()
	for _, testCase := range refListCases {
		test.Run(testCase.name, func(test *testing.T) {
			db := openTestDB(test)
			if _, err := testCase.write(ctx, db, "acc-a", json.RawMessage(testCase.real), testNow); err != nil {
				test.Fatal(err)
			}
			refListExpect(test, db, testCase, "acc-a", 0, nowText(testNow))
			fkClean(test, db)
		})
	}
}

func TestRefListStubReplacedByRealRow(test *testing.T) {
	ctx := context.Background()
	for _, testCase := range refListCases {
		test.Run(testCase.name, func(test *testing.T) {
			db := openTestDB(test)
			refListStub(test, db, "acc-a", testCase)
			if state := refListRowState(test, db, testCase.table, "acc-a", nil); state["is_stub"] != int64(1) {
				test.Fatalf("stub expected: %v", state)
			}
			if _, err := testCase.write(ctx, db, "acc-a", json.RawMessage(testCase.real), testNextDayNow); err != nil {
				test.Fatal(err)
			}
			refListExpect(test, db, testCase, "acc-a", 0, nowText(testNextDayNow))
			if rowCount := count(test, db, "SELECT count(*) FROM "+testCase.table+" WHERE account_id = 'acc-a' AND id = 5"); rowCount != 1 {
				test.Fatalf("rows after replace: %d", rowCount)
			}
			fkClean(test, db)
		})
	}
}

func TestRefListRealRowNotOverwrittenByStub(test *testing.T) {
	ctx := context.Background()
	for _, testCase := range refListCases {
		test.Run(testCase.name, func(test *testing.T) {
			db := openTestDB(test)
			if _, err := testCase.write(ctx, db, "acc-a", json.RawMessage(testCase.real), testNow); err != nil {
				test.Fatal(err)
			}
			refListStub(test, db, "acc-a", testCase)
			refListExpect(test, db, testCase, "acc-a", 0, nowText(testNow))
			fkClean(test, db)
		})
	}
}

func TestRefListAccountIsolation(test *testing.T) {
	ctx := context.Background()
	for _, testCase := range refListCases {
		test.Run(testCase.name, func(test *testing.T) {
			db := openTestDB(test)
			if _, err := testCase.write(ctx, db, "acc-a", json.RawMessage(testCase.real), testNow); err != nil {
				test.Fatal(err)
			}
			query := "SELECT count(*) FROM " + testCase.table + " WHERE account_id = ? AND id = 5"
			if rowCount := count(test, db, query, "acc-b"); rowCount != 0 {
				test.Fatalf("acc-b sees acc-a row: %d", rowCount)
			}
			if _, err := testCase.write(ctx, db, "acc-b", json.RawMessage(testCase.real), testNextDayNow); err != nil {
				test.Fatal(err)
			}
			refListExpect(test, db, testCase, "acc-a", 0, nowText(testNow))
			refListExpect(test, db, testCase, "acc-b", 0, nowText(testNextDayNow))
			fkClean(test, db)
		})
	}
}

func TestRefListRejectedRecordWritesNothing(test *testing.T) {
	ctx := context.Background()
	for _, testCase := range refListCases {
		test.Run(testCase.name, func(test *testing.T) {
			db := openTestDB(test)
			for _, badPayload := range testCase.bad {
				if _, err := testCase.write(ctx, db, "acc-a", json.RawMessage(badPayload), testNow); err == nil {
					test.Fatalf("record must be rejected: %s", badPayload)
				}
			}
			if rowCount := count(test, db, "SELECT count(*) FROM "+testCase.table); rowCount != 0 {
				test.Fatalf("rejected records left %d rows", rowCount)
			}
		})
	}
}

func TestRefListSkippedFields(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	result, err := WriteReferenceShippingMethod(ctx, db, "acc-a", json.RawMessage(`{"id": 5, "nome": "Sedex", "situacao": 2, "tipo": "1", "gatewayLogistico": {"id": 9}, "zzz": 1}`), testNow)
	if err != nil {
		test.Fatal(err)
	}
	if has(result.Skipped, "gatewayLogistico") || !has(result.Skipped, "zzz") {
		test.Fatalf("skipped fields: %v", result.Skipped)
	}
	state := refListRowState(test, db, "shipping_methods", "acc-a", []string{"situacao"})
	if state["situacao"] != "2" {
		test.Fatalf("numeric situacao stored as %v, want \"2\"", state["situacao"])
	}
	fkClean(test, db)
}
