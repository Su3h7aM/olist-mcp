package olistfake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func (s *state) read(query url.Values, path string, op operation) response {
	if document, ok := op.Operation.Document(); ok {
		if s.seed.Records[parentPath(path)] == nil {
			return problem(http.StatusNotFound, "document owner not in seed")
		}
		return fictionalDocument(document.Kind, query.Get("format"))
	}
	rows, seeded := s.seed.Lists[path]
	if direct, ok := catalog.DirectVariantCostPath(path); ok && !seeded {
		rows, seeded = s.seed.Lists[direct]
	}
	if op.paged || op.array || seeded || op.ID == "ListarMeiosRecebimentoAction" || op.ID == "ListarArvoreCategoriasAction" {
		if len(op.PathParams) > 0 && !seeded && s.seed.Records[parentPath(path)] == nil {
			return problem(http.StatusNotFound, "parent record not in seed")
		}
		if op.ID == "ListarArvoreCategoriasAction" {
			return result(http.StatusOK, categoryTree(sortedRows(rows, false)))
		}
		return listResponse(op, rows, query, s.seed.Ascending)
	}
	if row := s.seed.Records[path]; row != nil {
		return result(http.StatusOK, row)
	}
	if root := s.seed.Records[parentPath(path)]; root != nil {
		switch op.ID {
		case "ObterTagsProdutoAction":
			return result(http.StatusOK, productTags(root, []object{}))
		case "ObterProdutoFabricadoAction":
			return result(http.StatusOK, object{"produtos": []object{}, "etapas": []string{}})
		}
	}
	return problem(http.StatusNotFound, "record not in seed")
}

func listResponse(op operation, rows map[int64]object, query url.Values, ascending bool) response {
	items := make([]object, 0)
	if order := query.Get("orderBy"); order != "" {
		ascending = order == "asc"
	}
	for _, row := range sortedRows(rows, ascending) {
		if !matches(row, query, op.ID) {
			continue
		}
		if op.ID == "ListarContasReceberAction" {
			// Keep the source IDs on the seed row for later filters.
			row = maps.Clone(row)
			delete(row, "idVenda")
			delete(row, "idNota")
		}
		items = append(items, row)
	}
	limit, offset := 100, 0
	if raw := query.Get("limit"); raw != "" {
		limit, _ = strconv.Atoi(raw)
	}
	if raw := query.Get("offset"); raw != "" {
		offset, _ = strconv.Atoi(raw)
	}
	if limit < 1 || limit > 100 || offset < 0 {
		return problem(http.StatusBadRequest, "invalid page")
	}
	total := len(items)
	if _, hasLimit := op.QueryParameter("limit"); op.paged || hasLimit {
		start := min(offset, total)
		items = items[start:min(start+limit, total)]
	}
	if op.array {
		return result(http.StatusOK, items)
	}
	if op.paged {
		return result(http.StatusOK, object{"itens": items, "paginacao": object{"offset": offset, "limit": limit, "total": total}})
	}
	return result(http.StatusOK, object{"itens": items})
}

func sortedRows(rows map[int64]object, ascending bool) []object {
	ids := slices.Sorted(maps.Keys(rows))
	if !ascending {
		slices.Reverse(ids)
	}
	items := make([]object, 0, len(ids))
	for _, id := range ids {
		items = append(items, rows[id])
	}
	return items
}

func productTags(parent object, items []object) object {
	return object{"id": parent["id"], "codigo": parent["sku"], "nome": parent["descricao"], "tags": items}
}

func categoryTree(rows []object) []object {
	children := make(map[int64][]object)
	for _, row := range rows {
		parentID := asID(field(row, "categoriaPai.id", "idCategoriaPai"))
		children[parentID] = append(children[parentID], row)
	}
	seen := make(map[int64]bool)
	var branch func(int64) []object
	branch = func(parent int64) []object {
		result := []object{}
		for _, row := range children[parent] {
			id := asID(row["id"])
			if seen[id] {
				continue
			}
			seen[id] = true
			result = append(result, object{"id": row["id"], "descricao": field(row, "descricao", "nome"), "filhas": branch(id)})
		}
		return result
	}
	return branch(0)
}

func field(root object, paths ...string) any {
	for _, path := range paths {
		var value any = root
		for name := range strings.SplitSeq(path, ".") {
			obj, _ := value.(object)
			value = obj[name]
		}
		if value != nil {
			return value
		}
	}
	return nil
}

func asID(value any) int64 {
	id, _ := strconv.ParseInt(fmt.Sprint(value), 10, 64)
	if f, ok := value.(float64); ok {
		return int64(f)
	}
	return id
}

// Apply documented predicates when the replica has the corresponding value.
// A missing field keeps the row so a fetch can still fill the demanded extent.
func matches(row object, query url.Values, operation string) bool {
	for name, values := range query {
		name = strings.TrimSuffix(name, "[]")
		value, mode := filterValue(row, name)
		if key, upper := dateFilter(operation, name); key != "" {
			date, _ := row[key].(string)
			if _, err := time.Parse(time.DateOnly, date); err != nil || !slices.ContainsFunc(values, func(input string) bool {
				if upper {
					return date <= input
				}
				return date >= input
			}) {
				return false
			}
			continue
		}
		if value == nil {
			if name == "idVenda" || name == "idNota" {
				return false
			}
			continue
		}
		actual := fmt.Sprint(value)
		if !slices.ContainsFunc(values, func(input string) bool {
			for requested := range strings.SplitSeq(input, ",") {
				switch mode {
				case "contains":
					return strings.Contains(strings.ToLower(actual), strings.ToLower(input))
				case "from":
					return actual >= input
				case "to":
					return actual <= input || strings.HasPrefix(actual, input+" ") || strings.HasPrefix(actual, input+"T")
				default:
					if strings.EqualFold(actual, requested) {
						return true
					}
				}
			}
			return false
		}) {
			return false
		}
	}
	return true
}

func dateFilter(operation, parameter string) (string, bool) {
	var key string
	switch operation {
	case "ListarPedidosAction":
		if parameter == "dataInicial" || parameter == "dataFinal" {
			key = "dataCriacao"
		}
	case "ListarNotasFiscaisAction":
		if parameter == "dataInicial" || parameter == "dataFinal" {
			key = "dataEmissao"
		}
	case "ListarLancamentosCaixaAction", "ListarOrdensCompraAction":
		if parameter == "dataInicial" || parameter == "dataFinal" {
			key = "data"
		}
	case "ListarOrcamentosAction":
		if parameter == "dataInicio" || parameter == "dataFim" {
			key = "data"
		}
	case "ListarOrdemServicoAction":
		if parameter == "dataInicialEmissao" || parameter == "dataFinalEmissao" {
			key = "data"
		}
	case "ListarContasReceberAction", "ListarContasPagarAction":
		if parameter == "dataInicialEmissao" || parameter == "dataFinalEmissao" {
			key = "data"
		}
		if parameter == "dataInicialVencimento" || parameter == "dataFinalVencimento" {
			key = "dataVencimento"
		}
	}
	return key, strings.HasPrefix(parameter, "dataFinal") || parameter == "dataFim"
}

func filterValue(row object, key string) (any, string) {
	switch key {
	case "offset", "limit", "orderBy", "filtrarPor", "marcadores", "idListaPreco":
		return nil, ""
	case "nomeCliente":
		return field(row, "cliente.nome", "contato.nome"), "contains"
	case "nomeFornecedor":
		return field(row, "fornecedor.nome"), "contains"
	case "codigoFornecedor":
		return field(row, "fornecedor.codigo"), ""
	case "numero":
		return field(row, "numeroPedido", "numero"), ""
	case "nome", "descricao", "pesquisa", "historico", "assunto":
		return field(row, key, "nome", "descricao"), "contains"
	case "cpfCnpj", "codigoCliente":
		key = strings.TrimSuffix(key, "Cliente")
		return field(row, key, "cliente."+key, "contato."+key), ""
	case "codigo":
		return field(row, "codigo", "sku"), ""
	case "idVendedor":
		return field(row, key, "vendedor.id"), ""
	case "idContato":
		return field(row, key, "contato.id", "cliente.id"), ""
	case "numeroPedidoEcommerce":
		return field(row, key, "ecommerce.numeroPedidoEcommerce"), ""
	case "dataInicial", "dataInicio", "dataInicialEmissao":
		return field(row, "data", "dataCriacao", "dataEmissao"), "from"
	case "dataFinal", "dataFim", "dataFinalEmissao":
		return field(row, "data", "dataCriacao", "dataEmissao"), "to"
	case "dataInicialVencimento":
		return field(row, "dataVencimento"), "from"
	case "dataFinalVencimento":
		return field(row, "dataVencimento"), "to"
	case "dataAtualizacao", "dataAlteracao", "dataCriacao":
		return field(row, key), "from"
	}
	return field(row, key), ""
}

func fictionalDocument(kind, format string) response {
	switch kind {
	case "invoice_link":
		return result(http.StatusOK, object{"link": "https://example.invalid/sandbox/invoice.pdf"})
	case "invoice_xml":
		return result(http.StatusOK, object{
			"xmlNfe":          "<NFe><infNFe>Fictional invoice</infNFe></NFe>",
			"xmlCancelamento": "<evento><infEvento>Fictional cancellation</infEvento></evento>",
		})
	case "shipment_group_labels", "shipment_labels":
		return result(http.StatusOK, object{"urls": fictionalLabelURLs()})
	}
	switch format {
	case "html":
		return response{200, []byte("<!doctype html><title>Sandbox</title><p>Fictional invoice</p>"), "text/html"}
	case "png":
		var b bytes.Buffer
		_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 384, 8)))
		return response{200, b.Bytes(), "image/png"}
	default:
		return response{200, fictionalPDF(), "application/pdf"}
	}
}

func fictionalLabelURLs() []string {
	return []string{"https://example.invalid/sandbox/label.pdf"}
}

func fictionalPDF() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, text := range []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, text)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}

func decodeObject(data json.RawMessage) object {
	var result object
	_ = json.Unmarshal(data, &result)
	return result
}
