package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
	"github.com/jackc/pgx/v5"
)

func (c *checker) writeTarget(ctx context.Context, op catalog.Operation) ([]int64, string) {
	if len(op.PathParams) == 0 {
		return nil, op.Path
	}
	if c.orderInvoiceID > 0 && strings.HasPrefix(op.Path, "/notas/") &&
		(strings.HasSuffix(op.Path, "-estoque") || strings.HasSuffix(op.Path, "-contas")) {
		return []int64{c.orderInvoiceID}, fmt.Sprintf("/notas/%d/%s", c.orderInvoiceID, op.Path[strings.LastIndexByte(op.Path, '/')+1:])
	}
	targetPath := op.Path
	if op.ID == "AtualizarProdutoEstoqueAction" {
		// A product can exist before its first stock observation.
		targetPath = strings.Replace(op.Path, "/estoque/", "/produtos/", 1)
	}
	parts := strings.Split(targetPath, "/")
	last := 0
	for i, part := range parts {
		if strings.HasPrefix(part, "{") {
			last = i
		}
	}
	pattern := parts[:last+1]
	if op.ID == "ExcluirProdutoListaDePrecosAction" {
		product := c.exampleID(ctx, "products")
		for _, path := range slices.Sorted(maps.Keys(c.tracked)) {
			if ids := matchIDs(pattern[:3], path); len(ids) == 1 && product > 0 {
				return append(ids, product), path + "/produtos/" + strconv.FormatInt(product, 10)
			}
		}
	}
	if strings.Contains(op.Path, "/movimentacoes/{idMovimentacao}/") {
		for _, path := range slices.Sorted(maps.Keys(c.tracked)) {
			ids := matchIDs(pattern[:3], path)
			if len(ids) == 1 {
				if child := c.replicaChildID(ctx, "bank_statement_movements", ids[0]); child > 0 {
					return append(ids, child), path + "/movimentacoes/" + strconv.FormatInt(child, 10) + "/" + parts[last+1]
				}
			}
		}
	}
	// Prefer records created by this run. A new parent can have no original children.
	for _, paths := range [][]string{slices.Sorted(maps.Keys(c.tracked)), slices.Sorted(maps.Keys(c.seed.Records))} {
		for _, path := range paths {
			ids := matchIDs(pattern, path)
			if len(ids) == len(op.PathParams) {
				resolved := path + strings.TrimPrefix(targetPath, strings.Join(pattern, "/"))
				if targetPath != op.Path {
					resolved = strings.Replace(resolved, "/produtos/", "/estoque/", 1)
				}
				return ids, resolved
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
	if targetPath != op.Path {
		parts[1] = "estoque"
	}
	return ids, strings.Join(parts, "/")
}

func (c *checker) replicaChildID(ctx context.Context, entity string, parent int64) int64 {
	spec := c.resources[entity]
	column, ok := spec.ParentColumn()
	if !ok {
		return 0
	}
	var id int64
	_ = c.pool.QueryRow(ctx, `SELECT child.olist_id FROM `+tableName(spec.Name)+` child
 JOIN `+tableName(spec.Parent.Name)+` root ON child.`+pgx.Identifier{column}.Sanitize()+` = root.id
 WHERE root.account_id = $1 AND root.olist_id = $2 AND child.account_id = root.account_id
 AND to_jsonb(child)->>'deleted_at' IS NULL ORDER BY child.olist_id LIMIT 1`, c.accountID, parent).Scan(&id)
	return id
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

func (c *checker) writeFields(fields map[string]any, op catalog.Operation, path string) map[string]any {
	switch op.ID {
	case "AtualizarProdutoCustoAction", "AtualizarProdutoVariacaoCustoAction", "DeletarAnexoProdutoAction":
		prefix := strings.Split(path+"/{id}", "/")
		paths := slices.Sorted(maps.Keys(c.tracked))
		for i := len(paths) - 1; i >= 0; i-- {
			if ids := matchIDs(prefix, paths[i]); len(ids) == 1 {
				fields["id"] = float64(ids[0])
				break
			}
		}
	}
	if strings.HasSuffix(path, "/custos") && op.Method == http.MethodPut {
		fields["precoCusto"] = 21.0
	}
	return fields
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
		case "AlterarSituacaoSeparacaoAction":
			out["situacao"] = 2.0
		case "AtualizarSituacaoOrdemCompraAction", "AtualizarSituacaoOrdemServicoAction":
			out["situacao"] = 3.0
		}
	}
	if op.Method == http.MethodPut {
		out["dataVencimento"] = time.Now().AddDate(0, 0, 1).Format(time.DateOnly)
	}
	switch op.ID {
	case "AtualizarProdutoEstoqueAction":
		out["tipo"] = "E"
	case "AtualizarContatoStatusCrmAction":
		out["statusCrm"] = "P"
	case "AtualizarProdutoFabricadoAction":
		out["etapas"] = []any{label}
	case "AdicionarAnexosProdutoAction", "AtualizarAnexosProdutoAction":
		out["url"], out["externo"] = "https://example.invalid/sandbox/"+rand.Text(), true
	case "CancelarXmlNotaFiscalAction":
		for _, path := range slices.Sorted(maps.Keys(c.tracked)) {
			if id := pathParameterID("/notas/{id}", path, "id"); strings.HasPrefix(path, "/notas/") && id > 0 {
				out["numeroNota"], out["serieNota"] = strconv.FormatInt(id, 10), "1"
				break
			}
		}
	case "CriarAgrupamentoAction", "OneStepShippingAction":
		if id := c.exampleID(ctx, "orders"); id > 0 {
			out["idsPedidos"] = []any{float64(id)}
		}
	case "AdicionarOrigensAgrupamentoAction":
		out["objetosAvulsos"] = []any{map[string]any{"descricao": label, "data": date}}
	case "AlterarExpedicaoAgrupamentoAction":
		out["volume"] = map[string]any{"pesoBruto": 2.0}
	}
	if strings.HasSuffix(op.Path, "/despacho") {
		out["urlRastreamento"] = "https://example.invalid/sandbox"
	}
	contact := c.exampleID(ctx, "contacts")
	if contact > 0 {
		out["idContato"] = float64(contact)
		out["contato"] = map[string]any{"id": float64(contact)}
		switch op.ID {
		case "CriarOrdemServicoAction", "AtualizarOrdemServicoAction":
			out["cliente"] = out["contato"]
		}
	}
	if id := c.exampleID(ctx, "deposits"); id > 0 {
		out["deposito"] = map[string]any{"id": float64(id)}
	}
	if id := c.exampleID(ctx, "products"); id > 0 {
		out["idProduto"] = float64(id)
		out["produto"] = map[string]any{"id": float64(id)}
		quantity := 1.0
		if op.ID == "AtualizarItensPedidoAction" {
			quantity = 2
		}
		switch op.ID {
		case "CriarOrdemServicoAction":
			out["assistenciaTecnica"] = map[string]any{"pecas": []any{
				map[string]any{"produto": map[string]any{"id": float64(id)}, "quantidade": serviceOrderPartQuantity, "valorUnitario": 42.0},
			}}
		case "CriarListaDePrecosAction", "AtualizarListaDePrecosAction":
			out["itens"] = []any{map[string]any{"idProduto": float64(id), "preco": 42.0, "precoPromocional": 40.0}}
		case "CriarOrdemCompraAction", "AtualizarOrdemCompraAction":
			out["itens"] = []any{map[string]any{"produto": map[string]any{"id": float64(id)}, "quantidade": quantity, "valor": 42.0}}
		case "CriarOrcamentoAction", "AtualizarOrcamentoAction":
			out["itens"] = []any{map[string]any{
				"produto": map[string]any{"id": float64(id)}, "quantidade": quantity, "valorUnitario": "42.00",
			}}
		case "CriarPedidoAction", "AtualizarItensPedidoAction":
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
