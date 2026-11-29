package mockolist

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ServeReceivables serves fictional records with the documented response fields.
func ServeReceivables(w http.ResponseWriter, r *http.Request, client string) bool {
	return serveFinancialAccount(w, r, client, "/contas-receber", "Receivable marker", receivable, matchesReceivableFixture, receivableDetail)
}

func serveFinancialAccount(w http.ResponseWriter, r *http.Request, client, path, marker string,
	record func(string, int) object, matches func(url.Values, object) bool, detail func(object)) bool {
	if r.URL.Path == path {
		params := r.URL.Query()
		items := make([]object, 0, recordCount)
		for id := 1; id <= recordCount; id++ {
			item := record(client, id)
			if matches(params, item) {
				items = append(items, item)
			}
		}
		writeFixturePage(w, params, items)
		return true
	}
	id, suffix, ok := fixtureID(r.URL.Path, path+"/")
	if !strings.HasPrefix(r.URL.Path, path+"/") {
		return false
	}
	if !ok || id > recordCount {
		http.NotFound(w, r)
		return true
	}
	switch suffix {
	case "":
		item := record(client, id)
		detail(item)
		writeJSON(w, item)
	case "marcadores":
		writeJSON(w, []object{{"descricao": label(marker, client, id)}})
	case "recebimentos":
		writeJSON(w, []object{})
	default:
		return false
	}
	return true
}

func receivableDetail(item object) {
	delete(item, "dataAtualizacao")
	item["valorPago"] = 0.25
	item["categoria"] = object{"id": item["id"], "descricao": "Fictional sales"}
}

func receivable(client string, id int) object {
	item := financialAccountFixture(client, id)
	item["dataAtualizacao"] = "2026-01-03 10:00:00"
	return item
}

func financialAccountFixture(client string, id int) object {
	return object{
		"id": id, "situacao": []string{"aberto", "pago"}[id-1],
		"data": "2026-01-02", "dataVencimento": "2026-02-03",
		"valor": float64(accountSeed(client)+id) + 0.25, "saldo": float64(accountSeed(client)+id) + 0.5,
		"numeroDocumento": fmt.Sprintf("%d", id), "serieDocumento": "F",
		"cliente": object{"id": id, "nome": label("Customer", client, id)},
	}
}

func matchesReceivableFixture(params url.Values, item object) bool {
	if !params.Has("situacao") {
		return true
	}
	if params.Get("situacao") == "atrasadas" {
		// A canned response for testing forwarding. It models no overdue rule.
		return item["id"] == 1
	}
	return params.Get("situacao") == item["situacao"]
}
