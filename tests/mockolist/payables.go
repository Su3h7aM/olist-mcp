package mockolist

import (
	"net/http"
	"net/url"
	"strconv"
)

// ServePayables serves fictional records with the documented list and detail shapes.
func ServePayables(w http.ResponseWriter, r *http.Request, client string) bool {
	return serveFinancialAccount(w, r, client, "/contas-pagar", "Payable marker", payableFixture, matchesPayableFixture, payableDetail)
}

func payableFixture(client string, id int) object {
	item := financialAccountFixture(client, id)
	item["cliente"] = object{"id": id, "nome": label("Supplier", client, id)}
	item["marcadores"] = []object{{"descricao": label("Payable marker", client, id)}}
	return item
}

func payableDetail(item object) {
	item["contato"] = item["cliente"]
	delete(item, "cliente")
	item["valorPago"] = 0.5
	item["categoria"] = object{"id": item["id"], "descricao": "Fictional expenses"}
	item["formaPagamento"] = object{"id": item["id"], "nome": "Fictional payment method"}
}

func matchesPayableFixture(params url.Values, item object) bool {
	id := item["id"].(int)
	if params.Has("idContato") && params.Get("idContato") != strconv.Itoa(id) {
		return false
	}
	for _, key := range []string{"nomeCliente", "cpfCnpj", "dataInicialEmissao", "dataFinalEmissao", "dataInicialVencimento", "dataFinalVencimento", "numeroDocumento", "marcadores", "orderBy"} {
		if params.Has(key) {
			// A canned subset detects any change to the default list after forwarding.
			return id == 2
		}
	}
	return matchesReceivableFixture(params, item)
}
