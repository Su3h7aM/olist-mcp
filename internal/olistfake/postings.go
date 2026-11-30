package olistfake

import (
	"math"
	"strconv"
)

type posting struct {
	accounts []string
	stock    []stockMovement
}

type stockMovement struct {
	product, deposit int64
	quantity         float64
	price            any
	origin           string
	originID         int64
}

func orderFromQuote(quote object) object {
	items := make([]object, 0)
	for _, item := range objectRows(quote["itens"]) {
		if id := asID(field(item, "produto.id")); id > 0 {
			items = append(items, object{
				"produto": object{"id": id}, "quantidade": amount(item["quantidade"]),
				"valorUnitario": amount(field(item, "valorUnitario", "preco")),
			})
		}
	}
	return object{
		"situacao": 0, "cliente": quote["contato"], "data": quote["data"], "observacoes": quote["observacao"],
		"itens": items, "valorTotalPedido": orderAmount(quote),
	}
}

func invoiceFromSource(source object) object {
	items := make([]object, 0)
	for _, item := range objectRows(source["itens"]) {
		items = append(items, object{
			"idProduto": field(item, "produto.id", "idProduto"), "quantidade": item["quantidade"],
			"valorUnitario": item["valorUnitario"],
		})
	}
	return object{"tipo": "S", "cliente": field(source, "cliente", "contato"), "itens": items, "valor": orderAmount(source)}
}

func (s *Server) postAccounts(path string, reverse bool) {
	posted := s.postings[path]
	if reverse {
		for _, account := range posted.accounts {
			s.remove(account)
		}
		posted.accounts = nil
		s.postings[path] = posted
		return
	}
	if len(posted.accounts) != 0 {
		return
	}
	row := s.seed.Records[path]
	collection := "/contas-receber"
	if parentPath(path) == "/ordem-compra" || row["tipo"] == "E" {
		collection = "/contas-pagar"
	}
	amount := orderAmount(row)
	if amount <= 0 {
		return
	}
	date := field(row, "data", "dataEmissao")
	account := object{"valor": amount, "contato": field(row, "cliente", "contato"), "data": date, "dataVencimento": date}
	id := s.create(collection, account)
	if collection == "/contas-receber" {
		switch parentPath(path) {
		case "/pedidos":
			s.seed.Lists[collection][id]["idVenda"] = row["id"]
		case "/notas":
			s.seed.Lists[collection][id]["idNota"] = row["id"]
		}
	}
	posted.accounts = append(posted.accounts, recordPath(collection, id))
	s.postings[path] = posted
}

func orderAmount(row object) float64 {
	if total := field(row, "valorTotalPedido", "totalPedidoCompra", "totalOrdemServico", "valorTotal", "valor"); total != nil {
		return amount(total)
	}
	return itemsAmount(row)
}

func itemsAmount(row object) float64 {
	var total float64
	for _, item := range objectRows(row["itens"]) {
		total += amount(item["quantidade"]) * amount(field(item, "valorUnitario", "preco"))
	}
	return total
}

func normalizeQuoteItems(row object) {
	for _, item := range objectRows(row["itens"]) {
		if price := item["valorUnitario"]; price != nil {
			item["valorUnitario"] = amount(price)
		}
	}
}

func setQuoteTotals(row object) {
	subtotal := itemsAmount(row)
	row["valorSubtotal"] = subtotal
	row["valorTotal"] = subtotal + amount(field(row, "extras.total")) + amount(field(row, "extras.frete")) - amount(field(row, "extras.desconto"))
}

func setPurchaseTotal(row object) {
	row["totalPedidoCompra"] = amount(row["totalProdutos"]) + amount(row["frete"]) - amount(row["desconto"])
}

func amount(value any) float64 {
	result, _ := strconv.ParseFloat(scalarString(value), 64)
	return result
}

// The service-order write accepts part IDs that its detail never returns.
func (s *Server) setServiceParts(path string, patch object) {
	parts := field(patch, "assistenciaTecnica.pecas")
	if parts == nil {
		return
	}
	items := objectRows(parts)
	s.serviceParts[path] = items
	var total float64
	for _, item := range items {
		total += amount(item["quantidade"]) * amount(item["valorUnitario"])
	}
	patch["totalPecas"], patch["totalOrdemServico"] = total, total
}

func (s *Server) postStock(path string, reverse bool, patch object) {
	posted := s.postings[path]
	if reverse {
		for _, movement := range posted.stock {
			movement.quantity = -movement.quantity
			s.applyMovement(movement)
		}
		posted.stock = nil
		s.postings[path] = posted
		return
	}
	if len(posted.stock) != 0 {
		return
	}
	row := s.seed.Records[path]
	deposit := asID(field(patch, "deposito.id"))
	if deposit == 0 {
		deposit = asID(field(row, "deposito.id"))
	}
	direction := -1.0
	if parentPath(path) == "/ordem-compra" || row["tipo"] == "E" {
		direction = 1
	}
	items := objectRows(row["itens"])
	origin := parentPath(path)[1:]
	if parentPath(path) == "/ordem-servico" {
		items = s.serviceParts[path]
	}
	for _, item := range items {
		product := asID(field(item, "produto.id", "idProduto"))
		quantity := amount(item["quantidade"])
		if product > 0 && quantity > 0 {
			movement := stockMovement{
				product: product, deposit: deposit, quantity: direction * quantity,
				price: field(item, "preco", "valorUnitario"), origin: origin, originID: asID(row["id"]),
			}
			if s.applyMovement(movement) {
				posted.stock = append(posted.stock, movement)
			}
		}
	}
	s.postings[path] = posted
}

func (s *Server) applyMovement(movement stockMovement) bool {
	kind := "E"
	if movement.quantity < 0 {
		kind = "S"
	}
	return s.moveStock(recordPath("/estoque", movement.product), object{
		"tipo": kind, "quantidade": math.Abs(movement.quantity), "deposito": object{"id": movement.deposit},
		"precoUnitario": movement.price, "objOrigem": movement.origin, "idOrigem": movement.originID,
	}) > 0
}
