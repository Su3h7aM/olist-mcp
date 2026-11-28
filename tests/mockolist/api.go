package mockolist

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// recordCount is the number of records of each resource. Every account has the
// same IDs, 1 to recordCount, with different values, so a mix of accounts shows.
const recordCount = 2

// Call is one API request that the fake received. Client is the client ID of
// the account of its access token, empty without a valid token.
type Call struct {
	Client string `json:"client"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Query  string `json:"query,omitempty"`
}

// Calls returns the API requests so far, in order of arrival. Requests to the
// identity provider are not API requests.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// record notes every API request, also the ones that no route accepts.
func (s *Server) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth" && r.URL.Path != "/token" {
			client, _ := account(r)
			s.mu.Lock()
			s.calls = append(s.calls, Call{Client: client, Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery})
			s.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}

type object = map[string]any

// resource makes the record of an account with an ID. seed differs per account.
type resource func(client string, id, seed int) object

func handleReads(mux *http.ServeMux) {
	for path, make := range map[string]resource{"contatos": contact, "produtos": product} {
		mux.HandleFunc("GET /"+path, authorized(list(make)))
		mux.HandleFunc("GET /"+path+"/{id}", authorized(detail(make)))
	}
	orders := authorized(func(w http.ResponseWriter, r *http.Request, client string, _ int) { ServeOrders(w, r, client) })
	mux.HandleFunc("GET /pedidos", orders)
	mux.HandleFunc("GET /pedidos/{id}", orders)
	mux.HandleFunc("GET /pedidos/{id}/marcadores", orders)
	receivables := authorized(func(w http.ResponseWriter, r *http.Request, client string, _ int) { ServeReceivables(w, r, client) })
	mux.HandleFunc("GET /contas-receber", receivables)
	mux.HandleFunc("GET /contas-receber/{id}", receivables)
	mux.HandleFunc("GET /contas-receber/{id}/marcadores", receivables)
	mux.HandleFunc("GET /estoque/{id}", authorized(detail(stock)))
}

func authorized(next func(w http.ResponseWriter, r *http.Request, client string, seed int)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		client, ok := account(r)
		if !ok {
			http.Error(w, "Invalid demo token", http.StatusUnauthorized)
			return
		}
		next(w, r, client, accountSeed(client))
	}
}

func accountSeed(client string) int { return int(crc32.ChecksumIEEE([]byte(client))%900) + 100 }

// list answers one page in the envelope of the Olist lists (docs/olist-api.md).
func list(make resource) func(http.ResponseWriter, *http.Request, string, int) {
	return func(w http.ResponseWriter, r *http.Request, client string, seed int) {
		limit, offset := page(r, "limit", 100), page(r, "offset", 0)
		items := []object{}
		for id := offset + 1; id <= recordCount && len(items) < limit; id++ {
			items = append(items, make(client, id, seed))
		}
		writeJSON(w, object{"itens": items, "paginacao": object{"limit": limit, "offset": offset, "total": recordCount}})
	}
}

func detail(make resource) func(http.ResponseWriter, *http.Request, string, int) {
	return func(w http.ResponseWriter, r *http.Request, client string, seed int) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id < 1 || id > recordCount {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, make(client, id, seed))
	}
}

func page(r *http.Request, name string, fallback int) int {
	if value, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil && value >= 0 {
		return value
	}
	return fallback
}

func label(kind, client string, id int) string {
	return fmt.Sprintf("%s %d of %s", kind, id, client)
}

func code(kind, client string, id int) string {
	return strings.ToUpper(kind) + "-" + client + "-" + strconv.Itoa(id)
}

// ServeOrderDependencies supplies the standalone details used by the sync fixture.
func ServeOrderDependencies(w http.ResponseWriter, r *http.Request, client string) bool {
	path := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(path) != 2 {
		return false
	}
	var make resource
	switch path[0] {
	case "contatos":
		make = contact
	case "produtos":
		make = product
	default:
		return false
	}
	r.SetPathValue("id", path[1])
	detail(make)(w, r, client, accountSeed(client))
	return true
}

func contact(client string, id, _ int) object {
	return object{"id": id, "nome": label("Contact", client, id), "codigo": code("c", client, id), "situacao": "B"}
}

func product(client string, id, seed int) object {
	return object{
		"id": id, "sku": code("sku", client, id), "descricao": label("Product", client, id), "tipo": "S", "situacao": "A",
		"precos": object{"preco": seed + id},
	}
}

func stock(client string, id, seed int) object {
	return object{
		"id": id, "nome": label("Product", client, id), "codigo": code("sku", client, id),
		"saldo": seed + id, "reservado": id, "disponivel": seed,
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeFixturePage(w http.ResponseWriter, params url.Values, all []object) {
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
	start := min(offset, int64(len(all)))
	stop := min(start+limit, int64(len(all)))
	writeJSON(w, object{"itens": all[start:stop], "paginacao": object{"limit": limit, "offset": offset, "total": len(all)}})
}
