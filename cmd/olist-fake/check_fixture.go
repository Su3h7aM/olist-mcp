package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func (c *checker) writeTarget(op catalog.Operation) ([]int64, string) {
	if len(op.PathParams) == 0 {
		return nil, op.Path
	}
	parts := strings.Split(op.Path, "/")
	last := 0
	for i, part := range parts {
		if strings.HasPrefix(part, "{") {
			last = i
		}
	}
	pattern := parts[:last+1]
	// Prefer records created by this run. A new parent can have no original children.
	for _, paths := range [][]string{slices.Sorted(maps.Keys(c.tracked)), slices.Sorted(maps.Keys(c.seed.Records))} {
		for _, path := range paths {
			ids := matchIDs(pattern, path)
			if len(ids) == len(op.PathParams) {
				return ids, path + strings.TrimPrefix(op.Path, strings.Join(pattern, "/"))
			}
		}
	}
	// A missing fixture is still a valid MCP request. Let the fake return
	// the route's 404 so every advertised tool goes through the write path.
	var ids []int64
	for i, part := range parts {
		if !strings.HasPrefix(part, "{") {
			continue
		}
		var found []int64
		for _, path := range slices.Sorted(maps.Keys(c.seed.Records)) {
			if found = matchIDs(parts[:i+1], path); len(found) > 0 {
				break
			}
		}
		id := int64(1)
		if len(found) > 0 {
			id = found[len(found)-1]
		}
		ids = append(ids, id)
		parts[i] = strconv.FormatInt(id, 10)
	}
	return ids, strings.Join(parts, "/")
}

func matchIDs(pattern []string, path string) []int64 {
	parts := strings.Split(path, "/")
	if len(parts) != len(pattern) {
		return nil
	}
	var ids []int64
	for i, part := range pattern {
		if !strings.HasPrefix(part, "{") {
			if parts[i] != part {
				return nil
			}
			continue
		}
		id, err := strconv.ParseInt(parts[i], 10, 64)
		if err != nil || id <= 0 {
			return nil
		}
		ids = append(ids, id)
	}
	return ids
}

func (c *checker) bodyID(ids []int64) int64 {
	if len(ids) > 0 {
		return ids[0]
	}
	return 1
}

func requiredQuery(op catalog.Operation, schema schemaProperty) map[string]any {
	query := map[string]any{}
	for _, parameter := range op.Query {
		name, _ := vocabulary.English(vocabulary.Query, op.ID, parameter.Name)
		if !slices.Contains(schema.Required, name) {
			continue
		}
		var value any = "Sandbox"
		switch parameter.Type {
		case "integer", "number":
			value = 1
		case "boolean":
			value = true
		}
		if len(parameter.Enum) != 0 {
			value = parameter.Enum[0]
			if parameter.Type != "string" {
				_ = json.Unmarshal([]byte(parameter.Enum[0]), &value)
			}
		}
		if parameter.Array {
			value = []any{value}
		}
		query[name] = value
	}
	return query
}

func (c *checker) fixtureFields(ctx context.Context, op catalog.Operation) map[string]any {
	label := "Sandbox " + rand.Text()[:10]
	date := time.Now().Format(time.DateOnly)
	out := map[string]any{
		"nome": label, "descricao": label, "historico": label, "anotacao": label,
		"observacao": label, "observacoes": label, "observacoesInternas": label,
		"codigo": label, "codigoRastreamento": label,
		"data": date, "dataVencimento": date, "dataPrevista": date,
		"sku": strings.ReplaceAll(label, " ", "-"), "valor": 42.0, "quantidade": 1.0,
		"preco": 42.0, "precoUnitario": 42.0, "precoCusto": 20.0, "custoMedio": 20.0,
		"arquivado": true, "estrela": true,
	}
	if strings.HasSuffix(op.Path, "/situacao") {
		switch op.ID {
		case "AtualizarSituacaoPedidoAction":
			out["situacao"] = 3.0
		case "AtualizarSituacaoOrcamentoAction":
			out["situacao"] = "Aprovado"
		}
	}
	if strings.HasSuffix(op.Path, "/despacho") {
		out["urlRastreamento"] = "https://example.invalid/sandbox"
	}
	contact := c.exampleID(ctx, "contacts")
	if contact > 0 {
		out["idContato"] = float64(contact)
		out["contato"] = map[string]any{"id": float64(contact)}
	}
	if id := c.exampleID(ctx, "deposits"); id > 0 {
		out["deposito"] = map[string]any{"id": float64(id)}
	}
	if id := c.exampleID(ctx, "products"); id > 0 {
		quantity := 1.0
		if op.ID == "AtualizarItensPedidoAction" {
			quantity = 2
		}
		switch op.ID {
		case "CriarPedidoAction", "AtualizarItensPedidoAction", "CriarOrcamentoAction", "AtualizarOrcamentoAction":
			out["itens"] = []any{map[string]any{
				"produto": map[string]any{"id": float64(id)}, "quantidade": quantity, "valorUnitario": 42.0,
			}}
		}
	}
	if op.Method == http.MethodPost && op.Path == "/pedidos" {
		out["situacao"] = 0.0
	}
	return out
}

// These tools had different names before the catalog-derived write surface.
// Match a legacy name only when discovery does not return the current name.
var legacyNames = map[string]string{
	"CriarMarcadoresPedidoAction":           "add_order_markers",
	"CriarMarcadoresOrcamentoAction":        "add_quote_markers",
	"GerarVendaDoOrcamentoAction":           "convert_quote_to_order",
	"GerarNotaFiscalPedidoAction":           "create_order_invoice",
	"GerarOrdemProducaoPedidoAction":        "create_order_production",
	"LancarContasPedidoAction":              "post_order_accounts",
	"LancarEstoquePedidoAction":             "post_order_stock",
	"AtualizarItensPedidoAction":            "replace_order_items",
	"EstornarContasPedidoAction":            "reverse_order_accounts",
	"AtualizarSituacaoPedidoAction":         "set_order_status",
	"AtualizarSituacaoOrcamentoAction":      "set_quote_status",
	"AtualizarInfoRastreamentoPedidoAction": "update_order_tracking",
}
