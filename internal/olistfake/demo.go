package olistfake

import (
	"fmt"
	"hash/crc32"
	"maps"
	"strconv"
	"strings"
)

// demoRecords is the number of records of each demo resource. Every account has
// the same IDs, 1 to demoRecords, with different values, so that a mix of
// accounts shows in the data.
const demoRecords = 2

// DemoSecret is the client secret of every demo account.
const DemoSecret = "local-demo-client"

// DemoSeed is the fictional data of one demo account, named by its client ID.
// Its tokens derive from the client ID, so a stack can store them without
// asking the fake. It is a fixture, not a copy of the Olist contract.
func DemoSeed(client string) Seed {
	seed := int(crc32.ChecksumIEEE([]byte(client))%900) + 100
	text := func(kind string, id int) string { return fmt.Sprintf("%s %d of %s", kind, id, client) }
	code := func(kind string, id int) string { return strings.ToUpper(kind) + "-" + client + "-" + strconv.Itoa(id) }
	s := Seed{
		Client: client, Secret: DemoSecret, Ascending: true, NumberBase: int64(seed) * 1000, Access: "local-demo-access-" + client, Refresh: "local-demo-refresh-" + client,
		Records: map[string]object{}, Lists: map[string]map[int64]object{},
	}
	s.Records["/info"] = object{"cpfCnpj": fmt.Sprintf("%011d", crc32.ChecksumIEEE([]byte(client))), "razaoSocial": "Demo Company"}
	// add stores the record and its list item. A nil item makes the list item
	// the same as the record.
	add := func(collection string, id int, record, item object) {
		path := recordPath(collection, int64(id))
		s.Records[path] = record
		if item == nil {
			item = record
		}
		if s.Lists[collection] == nil {
			s.Lists[collection] = map[int64]object{}
		}
		s.Lists[collection][int64(id)] = item
	}
	markers := func(path string, rows ...object) {
		s.Lists[path] = map[int64]object{}
		for i, row := range rows {
			s.Lists[path][int64(i+1)] = row
		}
	}
	for id := 1; id <= demoRecords; id++ {
		status := map[bool]string{false: "B", true: "I"}[id == 2]
		contact := object{"id": id, "nome": text("Contact", id), "codigo": code("c", id), "situacao": status,
			"vendedor": object{"id": id, "nome": text("Seller", id)},
			"contatos": []object{{"id": id, "nome": text("Person", id), "ramal": "1", "email": "person@example.invalid", "setor": "Sales"}}}
		add("/contatos", id, contact, nil)

		status = map[bool]string{false: "A", true: "I"}[id == 2]
		product := object{"id": id, "sku": code("sku", id), "descricao": text("Product", id), "tipo": "S", "situacao": status, "precos": object{"preco": seed + id}}
		listed := maps.Clone(product)
		listed["dataAlteracao"] = "2026-01-01 10:00:00"
		add("/produtos", id, product, listed)
		s.Records[recordPath("/estoque", int64(id))] = object{"id": id, "nome": text("Product", id), "codigo": code("sku", id),
			"saldo": seed + id, "reservado": id, "disponivel": seed}

		customer := object{"id": id, "nome": text("Customer", id), "codigo": code("c", id)}
		seller := object{"id": id, "nome": text("Seller", id)}
		order := object{"id": id, "numeroPedido": seed*10 + id, "situacao": []int{3, 1}[id-1], "dataCriacao": "2026-01-02",
			"valor": fmt.Sprintf("%d.00", seed+id), "origemPedido": id - 1, "cliente": customer, "vendedor": seller}
		marker := []object{{"descricao": fmt.Sprintf("Order marker %d", id)}}
		add("/pedidos", id, object{
			"id": id, "numeroPedido": order["numeroPedido"], "situacao": order["situacao"], "data": order["dataCriacao"],
			"cliente": customer, "vendedor": seller, "origemPedido": order["origemPedido"], "valorTotalPedido": seed + id, "marcadores": marker,
			"itens": []object{{"produto": object{"id": id, "sku": code("sku", id)}, "quantidade": 2, "valorUnitario": 10.5}},
		}, order)
		markers(fmt.Sprintf("/pedidos/%d/marcadores", id), marker...)

		// Receivables and payables share the same fields. Their details differ.
		account := func() object {
			return object{
				"id": id, "situacao": []string{"aberto", "pago"}[id-1], "data": "2026-01-02", "dataVencimento": "2026-02-03",
				"valor": float64(seed+id) + 0.25, "saldo": float64(seed+id) + 0.5, "numeroDocumento": strconv.Itoa(id), "serieDocumento": "F",
				"cliente": object{"id": id, "nome": text("Customer", id)},
			}
		}
		receivable := account()
		receivable["dataAtualizacao"] = "2026-01-03 10:00:00"
		detail := account()
		detail["valorPago"], detail["categoria"] = 0.25, object{"id": id, "descricao": "Fictional sales"}
		add("/contas-receber", id, detail, receivable)
		markers(fmt.Sprintf("/contas-receber/%d/marcadores", id), object{"descricao": text("Receivable marker", id)})
		markers(fmt.Sprintf("/contas-receber/%d/recebimentos", id))

		payable := account()
		payable["cliente"] = object{"id": id, "nome": text("Supplier", id)}
		payable["marcadores"] = []object{{"descricao": text("Payable marker", id)}}
		detail = account()
		detail["contato"], detail["valorPago"] = object{"id": id, "nome": text("Supplier", id)}, 0.5
		detail["categoria"] = object{"id": id, "descricao": "Fictional expenses"}
		detail["formaPagamento"] = object{"id": id, "nome": "Fictional payment method"}
		delete(detail, "cliente")
		add("/contas-pagar", id, detail, payable)
		markers(fmt.Sprintf("/contas-pagar/%d/marcadores", id), object{"descricao": text("Payable marker", id)})
	}
	// The demo account has no access to these modules.
	s.Forbidden = []string{"/servicos", "/ordem-servico"}
	return s
}
