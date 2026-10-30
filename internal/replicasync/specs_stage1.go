package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

// Stage1Endpoints returns the core sales, catalog, fiscal, finance and stock specifications.
func Stage1Endpoints() []Endpoint {
	return []Endpoint{
		{Name: "contacts", UpdatedFilter: "dataAtualizacao", UpdatedField: "dataAtualizacao", UpdatedColumn: "data_atualizacao", Stage: 1, Path: "/contatos", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteContactList(contextValue, database, account, item, timestamp)
		}, Detail: &Detail{PathTemplate: "/contatos/{id}", IDField: "id", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteContactDetail(contextValue, database, account, item, timestamp)
		}}},
		{Name: "products", UpdatedFilter: "dataAlteracao", UpdatedField: "dataAlteracao", UpdatedColumn: "data_alteracao", Stage: 1, Path: "/produtos", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteProductList(contextValue, database, account, item, timestamp)
		}, Detail: &Detail{PathTemplate: "/produtos/{id}", IDField: "id", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteProductDetail(contextValue, database, account, item, timestamp)
		}}},
		{Name: "orders", UpdatedFilter: "dataAtualizacao", Stage: 1, Path: "/pedidos", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteOrderList(contextValue, database, account, item, timestamp)
		}, Detail: &Detail{PathTemplate: "/pedidos/{id}", IDField: "id", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteOrderDetail(contextValue, database, account, item, timestamp)
		}}},
		{Name: "invoices", Stage: 1, Path: "/notas", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteInvoiceList(contextValue, database, account, item, timestamp)
		}, Detail: &Detail{PathTemplate: "/notas/{id}", IDField: "id", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteInvoiceDetail(contextValue, database, account, item, timestamp)
		}}},
		// UNVERIFIED: Swagger documents a single object, not the assumed itens envelope.
		{Name: "payables", Stage: 1, Path: "/contas-pagar", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WritePayableList(contextValue, database, account, item, timestamp)
		}, Detail: &Detail{PathTemplate: "/contas-pagar/{id}", IDField: "id", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WritePayableDetail(contextValue, database, account, item, nil, nil, timestamp)
		}}},
		{Name: "receivables", UpdatedFilter: "dataAtualizacao", UpdatedField: "dataAtualizacao", UpdatedColumn: "data_atualizacao", Stage: 1, Path: "/contas-receber", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteReceivableList(contextValue, database, account, item, timestamp)
		}, Detail: &Detail{PathTemplate: "/contas-receber/{id}", IDField: "id", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteReceivableDetail(contextValue, database, account, item, nil, nil, timestamp)
		}}},
		{Name: "cash", Stage: 1, Path: "/caixa", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteCashList(contextValue, database, account, item, timestamp)
		}, Detail: &Detail{PathTemplate: "/caixa/{id}", IDField: "id", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteCashDetail(contextValue, database, account, item, timestamp)
		}}},
		{Name: "bank_statements", Stage: 1, Path: "/extratos-bancarios", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteCashStatementList(contextValue, database, account, item, timestamp)
		}, Detail: &Detail{PathTemplate: "/extratos-bancarios/{id}", IDField: "id", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteCashStatementDetail(contextValue, database, account, item, timestamp)
		}}},
		{Name: "stock", UpdatedFilter: "dataAlteracao", Stage: 1, Path: "/estoque", Paged: true, Items: "itens", Write: func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteStock(contextValue, database, account, item, timestamp)
		}},
	}
}
