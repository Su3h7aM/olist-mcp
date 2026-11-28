package mockolist

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ServeOrders serves documented order response shapes for a fictional account.
// It returns false for paths outside the order fixture.
func ServeOrders(w http.ResponseWriter, r *http.Request, client string) bool {
	seed := accountSeed(client)
	if r.URL.Path == "/pedidos" {
		writeOrderPage(w, r.URL.Query(), client, seed)
		return true
	}
	id, suffix, ok := fixtureID(r.URL.Path, "/pedidos/")
	if !strings.HasPrefix(r.URL.Path, "/pedidos/") {
		return false
	}
	if !ok || id > recordCount {
		http.NotFound(w, r)
		return true
	}
	switch suffix {
	case "":
		writeJSON(w, orderDetail(client, id, seed))
	case "marcadores":
		writeJSON(w, orderMarkers(id))
	default:
		return false
	}
	return true
}

func fixtureID(path, prefix string) (int, string, bool) {
	tail, ok := strings.CutPrefix(path, prefix)
	if !ok {
		return 0, "", false
	}
	text, suffix, _ := strings.Cut(tail, "/")
	id, err := strconv.Atoi(text)
	return id, suffix, err == nil && id > 0
}

func writeOrderPage(w http.ResponseWriter, params url.Values, client string, seed int) {
	limit, offset := int64(100), int64(0)
	for name, dst := range map[string]*int64{"limit": &limit, "offset": &offset} {
		if params.Has(name) {
			value, err := strconv.ParseInt(params.Get(name), 10, 64)
			if err != nil {
				value = -1
			}
			*dst = value
		}
	}
	if limit < 1 || limit > 100 || offset < 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, object{"mensagem": "invalid page"})
		return
	}
	all := make([]object, 0, recordCount)
	for id := 1; id <= recordCount; id++ {
		item := orderSummary(client, id, seed)
		if matchesOrder(params, item) {
			all = append(all, item)
		}
	}
	start := min(offset, int64(len(all)))
	stop := min(start+limit, int64(len(all)))
	writeJSON(w, object{"itens": all[start:stop], "paginacao": object{"limit": limit, "offset": offset, "total": len(all)}})
}

func matchesOrder(params url.Values, item object) bool {
	filters := map[string]int{
		"numero": item["numeroPedido"].(int), "situacao": item["situacao"].(int),
		"origemPedido": item["origemPedido"].(int), "idVendedor": item["vendedor"].(object)["id"].(int),
	}
	for name, want := range filters {
		if params.Has(name) {
			got, err := strconv.Atoi(params.Get(name))
			if err != nil || got != want {
				return false
			}
		}
	}
	return true
}

func orderSummary(client string, id, seed int) object {
	return object{
		"id": id, "numeroPedido": seed*10 + id, "situacao": []int{3, 1}[id-1], "dataCriacao": "2026-01-02",
		"valor": fmt.Sprintf("%d.00", seed+id), "origemPedido": id - 1,
		"cliente":  object{"id": id, "nome": label("Customer", client, id), "codigo": code("c", client, id)},
		"vendedor": object{"id": id, "nome": label("Seller", client, id)},
	}
}

func orderDetail(client string, id, seed int) object {
	summary := orderSummary(client, id, seed)
	return object{
		"id": id, "numeroPedido": summary["numeroPedido"], "situacao": summary["situacao"], "data": summary["dataCriacao"],
		"cliente": summary["cliente"], "vendedor": summary["vendedor"], "origemPedido": summary["origemPedido"],
		"valorTotalPedido": seed + id, "marcadores": orderMarkers(id),
		"itens": []object{{"produto": object{"id": id, "sku": code("sku", client, id)}, "quantidade": 2, "valorUnitario": 10.5}},
	}
}

func orderMarkers(id int) []object {
	return []object{{"descricao": fmt.Sprintf("Order marker %d", id)}}
}
