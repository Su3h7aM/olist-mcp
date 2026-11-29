package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/server"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

type Writer interface {
	WriteTool(context.Context, *policy.Credential, proxy.ToolWrite) (*olist.Response, proxy.Report, string)
}

type writeTool struct {
	name, operation, description string
	bodyType, bodyDescription    string
}

var writeTools = []writeTool{
	{"create_order", "CriarPedidoAction", "Create a sales order in Olist.", "object", "Olist order fields, such as contato, itens and observacoes."},
	{"update_order", "AtualizarPedidoAction", "Update an existing sales order.", "object", "Olist order fields to update."},
	{"update_order_tracking", "AtualizarInfoRastreamentoPedidoAction", "Update shipment tracking for an order.", "object", "Olist shipment tracking fields."},
	{"replace_order_items", "AtualizarItensPedidoAction", "Replace the order's item list.", "object", "Olist itens field with the full item list to retain."},
	{"set_order_status", "AtualizarSituacaoPedidoAction", "Change the status of an order.", "object", "Olist situacao integer code, for example 3 for Aprovada."},
	{"add_order_markers", "CriarMarcadoresPedidoAction", "Add markers to an order.", "array", "Olist marker objects to add."},
	{"update_order_markers", "AtualizarMarcadoresPedidoAction", "Update the markers on an order.", "array", "Olist marker objects to update."},
	{"delete_order_markers", "ExcluirMarcadoresPedidoAction", "Delete the markers from an order.", "", ""},
	{"post_order_accounts", "LancarContasPedidoAction", "Post the financial entries for an order.", "", ""},
	{"reverse_order_accounts", "EstornarContasPedidoAction", "Reverse the financial entries for an order.", "", ""},
	{"post_order_stock", "LancarEstoquePedidoAction", "Post the stock movements for an order.", "", ""},
	{"reverse_order_stock", "EstornarEstoquePedidoAction", "Reverse the stock movements for an order.", "", ""},
	{"create_order_invoice", "GerarNotaFiscalPedidoAction", "Generate a fiscal invoice for an order.", "object", "Olist modelo, 55 for NF-e or 65 for NFC-e."},
	{"create_order_production", "GerarOrdemProducaoPedidoAction", "Generate production orders from a sales order.", "object", "Olist production options, such as itens and lancarEstoque."},
	{"create_quote", "CriarOrcamentoAction", "Create an orçamento (sales quote) in Olist.", "object", "Olist quote fields, such as contato, itens and observacao."},
	{"update_quote", "AtualizarOrcamentoAction", "Update an orçamento (sales quote).", "object", "Olist quote fields to update."},
	{"set_quote_status", "AtualizarSituacaoOrcamentoAction", "Change the status of an orçamento (sales quote).", "object", "Olist situacao label, for example Aprovado."},
	{"delete_quote", "ExcluirOrcamentoAction", "Delete an orçamento (sales quote).", "", ""},
	{"add_quote_markers", "CriarMarcadoresOrcamentoAction", "Add markers to an orçamento (sales quote).", "array", "Olist marker objects to add."},
	{"delete_quote_markers", "ExcluirMarcadoresOrcamentoAction", "Delete the markers from an orçamento (sales quote).", "", ""},
	{"convert_quote_to_order", "GerarVendaDoOrcamentoAction", "Create a sales order from an orçamento (sales quote).", "", ""},
}

type writeArguments struct {
	Account string          `json:"account"`
	Key     string          `json:"idempotency_key"`
	ID      int64           `json:"id"`
	Body    json.RawMessage `json:"body"`
}

func registerWriteTools(tools *tools, service *sdk.Server) {
	for _, mutation := range writeTools {
		op, ok := catalog.ByID(mutation.operation)
		if !ok || !op.MirrorWrite() {
			panic("MCP write tool is missing a mirror operation: " + mutation.operation)
		}
		spec := tool{name: mutation.name, description: mutation.description, operation: op.ID, write: true}
		annotations := &sdk.ToolAnnotations{DestructiveHint: new(op.Method != http.MethodPost || strings.Contains(op.Path, "/estornar-")), IdempotentHint: true}
		registerTool(tools, service, spec, mutation.schema(op), annotations, func(ctx context.Context, raw json.RawMessage) *sdk.CallToolResult {
			return tools.runWrite(ctx, spec, op, raw)
		})
	}
}

func (mutation writeTool) schema(op catalog.Operation) *jsonschema.Schema {
	schema := &jsonschema.Schema{
		Type: "object", Required: []string{"account", "idempotency_key"},
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
		Properties: map[string]*jsonschema.Schema{
			"account":         {Type: "string", Description: "One granted account slug."},
			"idempotency_key": {Type: "string", Pattern: writes.KeyPattern, Description: "Generate one key for each intended write. Reuse it with the same arguments on retry."},
		},
	}
	if len(op.PathParams) > 0 {
		schema.Properties["id"] = &jsonschema.Schema{Type: "integer", Minimum: new(1.0), Description: "Positive Olist ID within the selected account."}
		schema.Required = append(schema.Required, "id")
	}
	if mutation.bodyType != "" {
		body := &jsonschema.Schema{Type: mutation.bodyType, Description: mutation.bodyDescription}
		if mutation.bodyType == "array" {
			body.Items = &jsonschema.Schema{Type: "object"}
		}
		schema.Properties["body"] = body
		schema.Required = append(schema.Required, "body")
	}
	return schema
}

func (t *tools) runWrite(ctx context.Context, spec tool, op catalog.Operation, raw json.RawMessage) *sdk.CallToolResult {
	var input writeArguments
	if json.Unmarshal(raw, &input) != nil {
		return toolError("invalid arguments")
	}
	path := op.Path
	if len(op.PathParams) > 0 {
		path = strings.Replace(path, "{"+op.PathParams[0].Name+"}", strconv.FormatInt(input.ID, 10), 1)
	}
	var body bytes.Buffer
	if len(input.Body) > 0 && json.Compact(&body, input.Body) != nil {
		return toolError("invalid arguments")
	}
	cred, _ := proxy.CredentialFromContext(ctx)
	res, report, message := t.writer.WriteTool(ctx, cred, proxy.ToolWrite{
		OperationID: op.ID, Path: path, Account: input.Account, Key: input.Key, Body: body.Bytes(),
	})
	report.Route = spec.name
	server.Report(ctx, report)
	return presentWrite(res, report, message)
}

type writeResult struct {
	Account string              `json:"account,omitempty"`
	Filters map[string][]string `json:"filters,omitempty"`
	Status  int                 `json:"status"`
	Code    string              `json:"code,omitempty"`
	Message string              `json:"message,omitempty"`
	Body    json.RawMessage     `json:"body,omitempty"`
}

func presentWrite(res *olist.Response, report proxy.Report, message string) *sdk.CallToolResult {
	result := writeResult{Account: report.Account, Filters: report.FixedFilters, Status: report.Status, Code: report.Code, Message: message}
	if res != nil && res.Status == http.StatusForbidden {
		result.Code = "permission_denied"
		result.Message = "Olist denied this operation. Ask the account administrator to check the application permissions in Olist and authorize the account again."
		response, _, _ := encodeResult(result, true)
		return response
	}
	if res != nil && len(res.Body) > 0 && len(res.Body) <= maxResultBytes {
		if json.Valid(res.Body) {
			result.Body = res.Body
		} else {
			result.Body, _ = json.Marshal(string(res.Body))
		}
	}
	isError := res == nil || res.Status >= http.StatusBadRequest
	response, size, err := encodeResult(result, isError)
	if err == nil && size <= maxResultBytes && (res == nil || len(res.Body) <= maxResultBytes) {
		return response
	}
	result.Body = nil
	result.Message = "The Olist response body exceeds the MCP size limit. The status records the write outcome."
	result.Filters = nil
	response, _, _ = encodeResult(result, isError)
	return response
}
