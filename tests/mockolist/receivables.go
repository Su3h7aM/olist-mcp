package mockolist

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ServeReceivables serves fictional records with the documented response fields.
func ServeReceivables(w http.ResponseWriter, r *http.Request, client string) bool {
	if r.URL.Path == "/contas-receber" {
		params := r.URL.Query()
		items := make([]object, 0, recordCount)
		for id := 1; id <= recordCount; id++ {
			item := receivable(client, id)
			if matchesReceivableFixture(params, item) {
				items = append(items, item)
			}
		}
		writeFixturePage(w, params, items)
		return true
	}
	id, suffix, ok := fixtureID(r.URL.Path, "/contas-receber/")
	if !strings.HasPrefix(r.URL.Path, "/contas-receber/") {
		return false
	}
	if !ok || id > recordCount {
		http.NotFound(w, r)
		return true
	}
	switch suffix {
	case "":
		detail := receivable(client, id)
		delete(detail, "dataAtualizacao")
		detail["valorPago"] = 0.25
		detail["categoria"] = object{"id": id, "descricao": "Fictional sales"}
		writeJSON(w, detail)
	case "marcadores":
		writeJSON(w, []object{{"descricao": label("Receivable marker", client, id)}})
	default:
		return false
	}
	return true
}

func receivable(client string, id int) object {
	return object{
		"id": id, "situacao": []string{"aberto", "pago"}[id-1],
		"data": "2026-01-02", "dataVencimento": "2026-02-03", "dataAtualizacao": "2026-01-03 10:00:00",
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
