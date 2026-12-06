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
	references := authorized(func(w http.ResponseWriter, r *http.Request, client string, _ int) {
		ServeContactsProducts(w, r, client)
	})
	for _, path := range []string{"/contatos", "/produtos"} {
		mux.HandleFunc("GET "+path, references)
		mux.HandleFunc("GET "+path+"/{id}", references)
	}
	orders := authorized(func(w http.ResponseWriter, r *http.Request, client string, _ int) { ServeOrders(w, r, client) })
	mux.HandleFunc("GET /pedidos", orders)
	mux.HandleFunc("GET /pedidos/{id}", orders)
	mux.HandleFunc("GET /pedidos/{id}/marcadores", orders)
	for path, serve := range map[string]func(http.ResponseWriter, *http.Request, string) bool{
		"/contas-receber": ServeReceivables, "/contas-pagar": ServePayables,
	} {
		handler := authorized(func(w http.ResponseWriter, r *http.Request, client string, _ int) { serve(w, r, client) })
		mux.HandleFunc("GET "+path, handler)
		mux.HandleFunc("GET "+path+"/{id}", handler)
		mux.HandleFunc("GET "+path+"/{id}/marcadores", handler)
		mux.HandleFunc("GET "+path+"/{id}/recebimentos", handler)
	}
	mux.HandleFunc("GET /estoque/{id}", authorized(detail(stock)))
	for _, path := range []string{"/servicos", "/ordem-servico"} {
		mux.HandleFunc("GET "+path, authorized(func(w http.ResponseWriter, _ *http.Request, _ string, _ int) {
			w.WriteHeader(http.StatusForbidden)
		}))
	}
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
	status := "B"
	if id == 2 {
		status = "I"
	}
	return object{"id": id, "nome": label("Contact", client, id), "codigo": code("c", client, id), "situacao": status,
		"vendedor": object{"id": id, "nome": label("Seller", client, id)},
		"contatos": []object{{"id": id, "nome": label("Person", client, id), "ramal": "1", "email": "person@example.invalid", "setor": "Sales"}}}
}

func product(client string, id, seed int) object {
	status := "A"
	if id == 2 {
		status = "I"
	}
	return object{
		"id": id, "sku": code("sku", client, id), "descricao": label("Product", client, id), "tipo": "S", "situacao": status,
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
