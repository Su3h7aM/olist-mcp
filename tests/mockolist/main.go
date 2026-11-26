// Command mockolist is a fake Olist API for the tests.
// All data is fictional. It is not the Olist contract: the routes and fields
// are placeholders until the official specification is confirmed (P0-04).
//
// Each account has its own path prefix (/empresa_01, /empresa_02). The two
// accounts share IDs but return different data, so tests can detect a mix.
// The server counts upstream calls per account and path at /_stats, which
// lets the cache spike (issue 0003) measure hits and misses.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// token is the only bearer token accepted. It is fictional and used only by
// the spike configuration.
const token = "spike-token"

type order struct {
	ID      int    `json:"id"`
	Account string `json:"conta"`
	Total   string `json:"valor_total"`
}

type server struct {
	mu     sync.Mutex
	counts map[string]int
	orders map[string][]order
}

func newServer() *server {
	s := &server{counts: map[string]int{}, orders: map[string][]order{}}
	// Same IDs in both accounts, different values.
	s.orders["empresa_01"] = []order{
		{ID: 1, Account: "empresa_01", Total: "100.00"},
		{ID: 2, Account: "empresa_01", Total: "200.00"},
	}
	s.orders["empresa_02"] = []order{
		{ID: 1, Account: "empresa_02", Total: "900.00"},
		{ID: 2, Account: "empresa_02", Total: "800.00"},
	}
	return s
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/_stats" {
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(w, http.StatusOK, s.counts)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+token {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"erro": "nao autorizado"})
		return
	}
	// Path shapes: /{conta}/pedidos and /{conta}/pedidos/{id}.
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[1] != "pedidos" {
		http.NotFound(w, r)
		return
	}
	acc := parts[0]
	list, ok := s.orders[acc]
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	s.counts[acc+" "+r.URL.Path]++
	s.mu.Unlock()

	if len(parts) == 2 {
		writeJSON(w, http.StatusOK, list)
		return
	}
	for _, o := range list {
		if parts[2] == strconv.Itoa(o.ID) {
			writeJSON(w, http.StatusOK, o)
			return
		}
	}
	http.NotFound(w, r)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:18080", "listen address")
	flag.Parse()
	log.Printf("mockolist listening on %s (fictional data, spike only)", *addr)
	log.Fatal(http.ListenAndServe(*addr, newServer()))
}
