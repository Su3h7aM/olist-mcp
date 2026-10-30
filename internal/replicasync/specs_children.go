package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

// ChildrenEndpoints returns one template per per-parent endpoint that has an
// exported replicaingest writer. Stages follow docs/replica-sync-plan
// section 1. The engine binds one Writer per parent id at runtime; the
// template Write only reports misuse outside that path.
//
// Paged follows the swagger: limit and offset appear only on the costs, logs
// and CRM action and note paths. Single is never set: every child body with
// a writer is a list, either an itens envelope or a bare array. The swagger
// 200 schema for both logs paths names only PaginatedResultModel, but the
// itens envelope follows every other paged list, so Items stays "itens".
func ChildrenEndpoints() []Endpoint {
	return []Endpoint{
		{
			Name: "product_costs", Mode: ModeChild, Stage: 1, Path: "/produtos/{id}/custos", Paged: true, Items: "itens",
			Write: childrenUnbound("product_costs"),
			Child: &Child{Parent: "products", IDField: "id", PathTemplate: "/produtos/{id}/custos"},
		},
		{
			Name: "stock_movements", Mode: ModeChild, Stage: 1, Path: "/estoque/{id}/logs-movimentacao", Paged: true, Items: "itens",
			Write: childrenUnbound("stock_movements"),
			Child: &Child{Parent: "stock", IDField: "idProduto", PathTemplate: "/estoque/{id}/logs-movimentacao"},
		},
		{
			Name: "payable_receipts", Mode: ModeChild, Stage: 2, Path: "/contas-pagar/{id}/recebimentos", Items: "",
			Write: childrenUnbound("payable_receipts"),
			Child: &Child{Parent: "payables", IDField: "id", PathTemplate: "/contas-pagar/{id}/recebimentos"},
		},
		{
			Name: "receivable_receipts", Mode: ModeChild, Stage: 2, Path: "/contas-receber/{id}/recebimentos", Items: "",
			Write: childrenUnbound("receivable_receipts"),
			Child: &Child{Parent: "receivables", IDField: "id", PathTemplate: "/contas-receber/{id}/recebimentos"},
		},
		{
			Name: "crm_actions", Mode: ModeChild, Stage: 2, Path: "/crm/assuntos/{id}/acoes", Paged: true, Items: "itens",
			Write: childrenUnbound("crm_actions"),
			Child: &Child{Parent: "crm_cases", IDField: "id", PathTemplate: "/crm/assuntos/{id}/acoes"},
		},
		{
			Name: "crm_notes", Mode: ModeChild, Stage: 2, Path: "/crm/assuntos/{id}/anotacoes", Paged: true, Items: "itens",
			Write: childrenUnbound("crm_notes"),
			Child: &Child{Parent: "crm_cases", IDField: "id", PathTemplate: "/crm/assuntos/{id}/anotacoes"},
		},
		{
			Name: "product_changes", Mode: ModeChild, Stage: 3, Path: "/produtos/{id}/logs-alteracao", Paged: true, Items: "itens",
			Write: childrenUnbound("product_changes"),
			Child: &Child{Parent: "products", IDField: "id", PathTemplate: "/produtos/{id}/logs-alteracao"},
		},
		{
			Name: "payable_markers", Mode: ModeChild, Stage: 3, Path: "/contas-pagar/{id}/marcadores", Items: "",
			Write: childrenUnbound("payable_markers"),
			Child: &Child{Parent: "payables", IDField: "id", PathTemplate: "/contas-pagar/{id}/marcadores"},
		},
		{
			Name: "receivable_markers", Mode: ModeChild, Stage: 3, Path: "/contas-receber/{id}/marcadores", Items: "",
			Write: childrenUnbound("receivable_markers"),
			Child: &Child{Parent: "receivables", IDField: "id", PathTemplate: "/contas-receber/{id}/marcadores"},
		},
		{
			Name: "quote_markers", Mode: ModeChild, Stage: 3, Path: "/orcamentos/{id}/marcadores", Items: "",
			Write: childrenUnbound("quote_markers"),
			Child: &Child{Parent: "quotes", IDField: "id", PathTemplate: "/orcamentos/{id}/marcadores"},
		},
		{
			Name: "service_order_markers", Mode: ModeChild, Stage: 3, Path: "/ordem-servico/{id}/marcadores", Items: "",
			Write: childrenUnbound("service_order_markers"),
			Child: &Child{Parent: "service_orders", IDField: "id", PathTemplate: "/ordem-servico/{id}/marcadores"},
		},
		{
			Name: "crm_markers", Mode: ModeChild, Stage: 3, Path: "/crm/assuntos/{id}/marcadores", Items: "",
			Write: childrenUnbound("crm_markers"),
			Child: &Child{Parent: "crm_cases", IDField: "id", PathTemplate: "/crm/assuntos/{id}/marcadores"},
		},
	}
}

// childrenUnbound is the template Write: per-parent Writers come from
// childrenWriter, so calling one directly is always a bug.
func childrenUnbound(childName string) Writer {
	return func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
		return replicaingest.Result{}, fmt.Errorf("replicasync: child endpoint %s needs a bound parent id", childName)
	}
}

// childrenWriter binds one child Writer to one parent id.
func childrenWriter(childName string, parentID int64) Writer {
	switch childName {
	case "product_costs":
		return childrenListPage("itens", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteProductCosts(contextValue, database, account, parentID, items, timestamp)
		})
	case "stock_movements":
		return childrenListPage("itens", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteLogsStockMovements(contextValue, database, account, items, timestamp)
		})
	case "payable_receipts":
		return childrenListPage("", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WritePayableReceipts(contextValue, database, account, parentID, items, timestamp)
		})
	case "receivable_receipts":
		return childrenListPage("", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteReceivableReceipts(contextValue, database, account, parentID, items, timestamp)
		})
	case "crm_actions":
		return childrenItemPage("itens", func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteCRMActionList(contextValue, database, account, parentID, item, timestamp)
		})
	case "crm_notes":
		return childrenItemPage("itens", func(contextValue context.Context, database *sql.DB, account string, item json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteCRMNote(contextValue, database, account, parentID, item, timestamp)
		})
	case "product_changes":
		return childrenListPage("itens", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteLogsProductChanges(contextValue, database, account, parentID, items, timestamp)
		})
	case "payable_markers":
		return childrenListPage("", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WritePayableMarkers(contextValue, database, account, parentID, items, timestamp)
		})
	case "receivable_markers":
		return childrenListPage("", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteReceivableMarkers(contextValue, database, account, parentID, items, timestamp)
		})
	case "quote_markers":
		return childrenListPage("", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteQuoteMarkers(contextValue, database, account, parentID, items, timestamp)
		})
	case "service_order_markers":
		return childrenListPage("", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteServiceOrderMarkers(contextValue, database, account, parentID, items)
		})
	case "crm_markers":
		return childrenListPage("", func(contextValue context.Context, database *sql.DB, account string, items []json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteCRMMarkers(contextValue, database, account, parentID, items, timestamp)
		})
	default:
		return childrenUnbound(childName)
	}
}

// childrenListPage adapts a whole-list child writer to one fetched page
// body: the page items go to the writer together with the bound parent id.
func childrenListPage(itemsKey string, writeList func(context.Context, *sql.DB, string, []json.RawMessage, time.Time) (replicaingest.Result, error)) Writer {
	return func(contextValue context.Context, database *sql.DB, account string, body json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
		items, _, err := engineExtractItems(body, itemsKey)
		if err != nil {
			return replicaingest.Result{}, err
		}
		if items == nil {
			items = []json.RawMessage{}
		}
		return writeList(contextValue, database, account, items, timestamp)
	}
}

// childrenItemPage adapts a per-item child writer: one call per page item,
// stopping at the first item failure.
func childrenItemPage(itemsKey string, writeItem func(context.Context, *sql.DB, string, json.RawMessage, time.Time) (replicaingest.Result, error)) Writer {
	return func(contextValue context.Context, database *sql.DB, account string, body json.RawMessage, timestamp time.Time) (replicaingest.Result, error) {
		items, _, err := engineExtractItems(body, itemsKey)
		if err != nil {
			return replicaingest.Result{}, err
		}
		var combined replicaingest.Result
		for _, item := range items {
			if contextValue.Err() != nil {
				return combined, contextValue.Err()
			}
			one, err := writeItem(contextValue, database, account, item, timestamp)
			if err != nil {
				return combined, err
			}
			combined.Skipped = append(combined.Skipped, one.Skipped...)
		}
		return combined, nil
	}
}
