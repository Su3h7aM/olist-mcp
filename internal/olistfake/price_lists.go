package olistfake

import (
	"net/http"
	"strings"
)

// The request accepts multiple exceptions. The pinned detail response exposes
// a single exception, so publish the first by product ID in that response.
func (s *Server) replacePriceExceptions(path string, patch object) {
	items, ok := patch["itens"]
	if !ok {
		return
	}
	collection := path + "/produtos"
	delete(s.seed.Lists, collection)
	for _, item := range objectRows(items) {
		if id := asID(item["idProduto"]); id > 0 {
			s.putList(collection, id, item)
		}
	}
	s.publishPriceException(path, collection)
}

func (s *Server) publishPriceException(path, collection string) {
	row := s.seed.Records[path]
	delete(row, "excecoes")
	if items := sortedRows(s.seed.Lists[collection], true); len(items) > 0 {
		row["excecoes"] = items[0]
	}
}

func (s *Server) deletePriceException(path string, op operation) response {
	collection := parentPath(path)
	parent := parentPath(collection)
	row := s.seed.Records[parent]
	id := asID(path[strings.LastIndexByte(path, '/')+1:])
	if row == nil {
		return problem(http.StatusNotFound, "price list not in seed")
	}
	if s.seed.Lists[collection] == nil {
		if item, ok := row["excecoes"].(object); ok {
			s.putList(collection, asID(item["idProduto"]), item)
		}
	}
	if _, ok := s.seed.Lists[collection][id]; !ok {
		return problem(http.StatusNotFound, "price list product not in seed")
	}
	delete(s.seed.Lists[collection], id)
	s.publishPriceException(parent, collection)
	return s.writeResponse(op, id)
}
