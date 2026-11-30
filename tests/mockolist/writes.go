package mockolist

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// Writes is the in-memory write fixture. Its caller serializes Serve and
// OrderDetail. Each fictional account has a separate set of records.
type Writes struct {
	accounts map[string]*writeAccount
}

type writeAccount struct {
	nextOrder, nextQuote int
	orders               map[int]object
	quotes               map[int]bool
}

// Serve supports the Olist write operations used by integration tests.
func (f *Writes) Serve(w http.ResponseWriter, r *http.Request, account, path string) bool {
	switch {
	case r.Method == http.MethodPost && path == "/pedidos":
		var request struct{ Observacoes string }
		if !decodeWrite(w, r, &request) {
			return true
		}
		a, seed := f.account(account), accountSeed(account)
		a.nextOrder++
		id := a.nextOrder
		number := seed*1000 + id
		detail := orderDetail(account, 1, seed)
		detail["id"], detail["numeroPedido"], detail["observacoes"] = id, number, request.Observacoes
		a.orders[id] = detail
		writeJSON(w, object{"id": id, "numeroPedido": strconv.Itoa(number)})
		return true
	case r.Method == http.MethodPost && path == "/orcamentos":
		var request struct{ Observacao string }
		if !decodeWrite(w, r, &request) {
			return true
		}
		a := f.account(account)
		a.nextQuote++
		a.quotes[a.nextQuote] = true
		writeJSON(w, object{"id": a.nextQuote, "numeroProposta": strconv.Itoa(accountSeed(account)*1000 + a.nextQuote)})
		return true
	}
	id, suffix, ok := fixtureID(path, "/pedidos/")
	if r.Method == http.MethodPut && ok && suffix == "situacao" {
		var request struct{ Situacao int }
		if !decodeWrite(w, r, &request) {
			return true
		}
		a := f.account(account)
		detail := a.orders[id]
		if detail == nil && id >= 1 && id <= recordCount {
			detail = orderDetail(account, id, accountSeed(account))
		}
		if detail == nil {
			http.NotFound(w, r)
			return true
		}
		detail["situacao"] = request.Situacao
		a.orders[id] = detail
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	id, suffix, ok = fixtureID(path, "/orcamentos/")
	if r.Method == http.MethodDelete && ok && suffix == "" {
		a := f.account(account)
		if !a.quotes[id] {
			http.NotFound(w, r)
			return true
		}
		delete(a.quotes, id)
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

// QuoteDetail answers the read-back of a created quote, so a confirmed quote
// write reaches the replica the way it does upstream. A deleted quote is gone.
func (f *Writes) QuoteDetail(w http.ResponseWriter, r *http.Request, account, path string) bool {
	id, suffix, ok := fixtureID(path, "/orcamentos/")
	if !ok || suffix != "" {
		return false
	}
	a := f.accounts[account]
	if a == nil || !a.quotes[id] {
		// A quote that the fixture deleted is gone upstream.
		http.NotFound(w, r)
		return true
	}
	writeJSON(w, object{"id": id, "numeroProposta": strconv.Itoa(accountSeed(account)*1000 + id),
		"situacao": "Rascunho", "data": "2026-01-01"})
	return true
}

func (f *Writes) OrderDetail(w http.ResponseWriter, account, path string) bool {
	id, suffix, ok := fixtureID(path, "/pedidos/")
	a := f.accounts[account]
	if !ok || suffix != "" || a == nil || a.orders[id] == nil {
		return false
	}
	writeJSON(w, a.orders[id])
	return true
}

func (f *Writes) account(account string) *writeAccount {
	if f.accounts == nil {
		f.accounts = map[string]*writeAccount{}
	}
	a := f.accounts[account]
	if a == nil {
		a = &writeAccount{nextOrder: 100, nextQuote: 100, orders: map[int]object{}, quotes: map[int]bool{}}
		f.accounts[account] = a
	}
	return a
}

func decodeWrite(w http.ResponseWriter, r *http.Request, dst any) bool {
	if json.NewDecoder(r.Body).Decode(dst) != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, object{"mensagem": "invalid write body"})
		return false
	}
	return true
}
