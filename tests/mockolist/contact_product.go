package mockolist

import (
	"net/http"
	"strconv"
)

// ServeContactsProducts serves the contact and product list and detail fixtures.
// Other filters can be tested for forwarding without assigning them undocumented behavior.
func ServeContactsProducts(w http.ResponseWriter, r *http.Request, client string) bool {
	var make resource
	switch r.URL.Path {
	case "/contatos":
		make = contact
	case "/produtos":
		make = product
	default:
		return ServeOrderDependencies(w, r, client)
	}
	params := r.URL.Query()
	items := []object{}
	for id := 1; id <= recordCount; id++ {
		item := make(client, id, accountSeed(client))
		if status := params.Get("situacao"); status != "" && item["situacao"] != status {
			continue
		}
		if r.URL.Path == "/contatos" {
			if seller := params.Get("idVendedor"); seller != "" && seller != strconv.Itoa(id) {
				continue
			}
		} else {
			item["dataAlteracao"] = "2026-01-01 10:00:00"
		}
		items = append(items, item)
	}
	writeFixturePage(w, params, items)
	return true
}
