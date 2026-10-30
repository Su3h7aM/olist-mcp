package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

// ChildrenEndpoints returns one template per per-parent endpoint that has an
// exported replicaingest writer. Stages follow docs/replica-sync-plan
// section 1. The engine binds one Writer per parent id at runtime; the
// template Write only reports misuse outside that path.
//
// Paged follows the documented query parameters; Single identifies object
// responses. The 200 schema for both logs paths names only
// PaginatedResultModel, so the itens envelope remains an assumption.
func ChildrenEndpoints() []Endpoint {
	return []Endpoint{
		{
			Name: "invoice_item_detail", Mode: ModeChild, Stage: 2, Path: "/notas/{id}/itens/{nested}", Single: true,
			Write: childrenUnbound("invoice_item_detail"),
			Child: &Child{Parent: "invoices", IDField: "id", PathTemplate: "/notas/{id}/itens/{nested}"},
		},
		{
			Name: "purchase_order_markers", Mode: ModeChild, Stage: 3, Path: "/ordem-compra/{id}/marcadores",
			Write: childrenUnbound("purchase_order_markers"),
			Child: &Child{Parent: "purchase_order", IDField: "id", PathTemplate: "/ordem-compra/{id}/marcadores"},
		},
		{
			Name: "order_markers", Mode: ModeChild, Stage: 2, Path: "/pedidos/{id}/marcadores",
			Write: childrenUnbound("order_markers"),
			Child: &Child{Parent: "orders", IDField: "id", PathTemplate: "/pedidos/{id}/marcadores"},
		},
		{
			Name: "invoice_markers", Mode: ModeChild, Stage: 2, Path: "/notas/{id}/marcadores",
			Write: childrenUnbound("invoice_markers"),
			Child: &Child{Parent: "invoices", IDField: "id", PathTemplate: "/notas/{id}/marcadores"},
		},
		{
			Name: "shipment_labels", Mode: ModeChild, Stage: 2, Path: "/expedicao/{id}/expedicao/{nested}/etiquetas", Single: true,
			Write: childrenUnbound("shipment_labels"),
			Child: &Child{Parent: "shipment_groups", IDField: "id", PathTemplate: "/expedicao/{id}/expedicao/{nested}/etiquetas"},
		},
		{
			Name: "shipment_group_labels", Mode: ModeChild, Stage: 2, Path: "/expedicao/{id}/etiquetas", Single: true,
			Write: childrenUnbound("shipment_group_labels"),
			Child: &Child{Parent: "shipment_groups", IDField: "id", PathTemplate: "/expedicao/{id}/etiquetas"},
		},
		{
			Name: "invoice_link", Mode: ModeChild, Stage: 2, Path: "/notas/{id}/link", Single: true,
			Write: childrenUnbound("invoice_link"),
			Child: &Child{Parent: "invoices", IDField: "id", PathTemplate: "/notas/{id}/link"},
		},
		{
			Name: "contact_persons", Mode: ModeChild, Stage: 1, Path: "/contatos/{id}/pessoas", Paged: true, Items: "itens",
			Write: childrenUnbound("contact_persons"),
			Child: &Child{Parent: "contacts", IDField: "id", PathTemplate: "/contatos/{id}/pessoas"},
		},
		{
			Name: "product_attachments", Mode: ModeChild, Stage: 1, Path: "/produtos/{id}/anexos",
			Write: childrenUnbound("product_attachments"),
			Child: &Child{Parent: "products", IDField: "id", PathTemplate: "/produtos/{id}/anexos"},
		},
		{
			Name: "product_tags", Mode: ModeChild, Stage: 1, Path: "/produtos/{id}/tags", Single: true,
			Write: childrenUnbound("product_tags"),
			Child: &Child{Parent: "products", IDField: "id", PathTemplate: "/produtos/{id}/tags"},
		},
		{
			Name: "product_kit", Mode: ModeChild, Stage: 1, Path: "/produtos/{id}/kit",
			Write: childrenUnbound("product_kit"),
			Child: &Child{Parent: "products", IDField: "id", PathTemplate: "/produtos/{id}/kit"},
		},
		{
			Name: "product_production", Mode: ModeChild, Stage: 1, Path: "/produtos/{id}/fabricado", Single: true,
			Write: childrenUnbound("product_production"),
			Child: &Child{Parent: "products", IDField: "id", PathTemplate: "/produtos/{id}/fabricado"},
		},
		{
			Name: "stock_detail", Mode: ModeChild, Stage: 1, Path: "/estoque/{id}", Single: true,
			Write: childrenUnbound("stock_detail"),
			Child: &Child{Parent: "products", IDField: "id", PathTemplate: "/estoque/{id}"},
		},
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
			Name: "crm_action_detail", Mode: ModeChild, Stage: 2, Path: "/crm/assuntos/{id}/acoes/{nested}", Single: true,
			Write: childrenUnbound("crm_action_detail"),
			Child: &Child{Parent: "crm_cases", IDField: "id", PathTemplate: "/crm/assuntos/{id}/acoes/{nested}"},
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
	if strings.HasPrefix(childName, "crm_action_detail:") {
		actionID, err := strconv.ParseInt(strings.TrimPrefix(childName, "crm_action_detail:"), 10, 64)
		if err != nil || actionID <= 0 {
			return childrenUnbound(childName)
		}
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteCRMActionChildDetail(ctx, db, account, parentID, actionID, body, now)
		}
	}
	if strings.HasPrefix(childName, "invoice_item_detail:") {
		itemID, err := strconv.ParseInt(strings.TrimPrefix(childName, "invoice_item_detail:"), 10, 64)
		if err != nil || itemID <= 0 {
			return childrenUnbound(childName)
		}
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteInvoiceItemDetail(ctx, db, account, parentID, itemID, body, now)
		}
	}
	if strings.HasPrefix(childName, "shipment_labels:") {
		shipmentID, err := strconv.ParseInt(strings.TrimPrefix(childName, "shipment_labels:"), 10, 64)
		if err != nil || shipmentID <= 0 {
			return childrenUnbound(childName)
		}
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteShipmentLabels(ctx, db, account, parentID, shipmentID, body, now)
		}
	}
	switch childName {
	case "purchase_order_markers", "order_markers", "invoice_markers":
		kind := map[string]string{"purchase_order_markers": "purchase", "order_markers": "order", "invoice_markers": "invoice"}[childName]
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteDocumentMarkers(ctx, db, account, parentID, kind, body)
		}
	case "shipment_group_labels":
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteShipmentLabels(ctx, db, account, parentID, 0, body, now)
		}
	case "invoice_link":
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteInvoiceLink(ctx, db, account, parentID, body, now)
		}
	case "contact_persons":
		return childrenListPage("itens", func(ctx context.Context, db *sql.DB, account string, items []json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteContactPersons(ctx, db, account, parentID, items, now)
		})
	case "product_attachments":
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteProductAttachments(ctx, db, account, parentID, body, now)
		}
	case "product_tags":
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteProductTags(ctx, db, account, parentID, body, now)
		}
	case "product_kit", "product_production":
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteProductComponents(ctx, db, account, parentID, body, childName == "product_production", now)
		}
	case "stock_detail":
		return func(ctx context.Context, db *sql.DB, account string, body json.RawMessage, now time.Time) (replicaingest.Result, error) {
			return replicaingest.WriteStockDetail(ctx, db, account, parentID, body, now)
		}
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
