package olistfake

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func multipartBody(data []byte, boundary string) (object, error) {
	reader := multipart.NewReader(bytes.NewReader(data), boundary)
	result := object{}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		text, err := io.ReadAll(part)
		if err != nil || part.FormName() == "" {
			return nil, errors.New("invalid form part")
		}
		if part.FileName() != "" {
			result[part.FormName()] = part.FileName()
		} else if value, err := strconv.ParseFloat(string(text), 64); err == nil {
			result[part.FormName()] = value
		} else {
			result[part.FormName()] = string(text)
		}
	}
}

func (s *Server) mutate(path string, op operation, body any) response {
	parent, row := s.target(path)
	if len(op.PathParams) > 0 && row == nil && !s.isCollection(path) {
		return problem(http.StatusNotFound, "write target not in seed")
	}
	patch, _ := body.(object)
	if s.isCollection(path) && op.Method == http.MethodPost && !isValueCollection(path) {
		id := s.create(path, patch)
		return s.writeResponse(op, id)
	}
	if op.Method == http.MethodDelete && parent == path {
		s.remove(path)
		return s.writeResponse(op, asID(row["id"]))
	}
	if op.Method == http.MethodPost {
		if collection := creationTarget(path); collection != "" {
			if strings.HasSuffix(path, "/venda") && row != nil {
				patch = maps.Clone(row)
			}
			id := s.create(collection, patch)
			if row != nil && collection == "/notas" {
				row["idNotaFiscal"] = id
			}
			return s.writeResponse(op, id)
		}
	}
	id := asID(row["id"])
	if parent != path && isValueCollection(path) {
		s.changeCollection(path, parent, op, body)
	} else if row != nil {
		if patch != nil {
			s.update(parent, patch)
		}
		if parent != path {
			s.action(path, parent, op, body)
		}
	} else {
		// Contract actions without a record route retain their own result.
		s.seed.Records[path] = object{"result": body}
	}
	return s.writeResponse(op, id)
}

func (s *Server) target(path string) (string, object) {
	for current := path; current != ""; current = parentPath(current) {
		if row, ok := s.seed.Records[current]; ok {
			return current, row
		}
	}
	return "", nil
}

func (s *Server) isCollection(path string) bool {
	if _, ok := s.seed.Lists[path]; ok {
		return true
	}
	if route, ok := catalog.Find(http.MethodGet, path); ok {
		op := s.contract.operations[route.ID]
		return op.paged || op.array
	}
	return path == "/categorias" || strings.HasSuffix(path, "/variacoes")
}

func creationTarget(path string) string {
	switch {
	case strings.HasSuffix(path, "/venda"):
		return "/pedidos"
	case strings.HasSuffix(path, "/gerar-nota-fiscal"), path == "/notas/xml", path == "/notas/xml/fornecedor", path == "/notas/nota-fiscal-consumidor/xml":
		return "/notas"
	case strings.HasSuffix(path, "/transformar-produto"):
		return "/produtos"
	}
	return ""
}

func isValueCollection(path string) bool {
	switch path[strings.LastIndexByte(path, '/')+1:] {
	case "marcadores", "anexos", "tags", "kit", "custos":
		return parentPath(path) != "" && path != "/produtos/custos"
	}
	return false
}

func (s *Server) create(collection string, patch object) int64 {
	s.nextID++
	id := s.nextID
	row := maps.Clone(patch)
	if row == nil {
		row = object{}
	}
	row["id"] = id
	s.normalizeRecord(collection, row, id)
	path := recordPath(collection, id)
	if route, ok := catalog.Find(http.MethodGet, path); ok {
		row = s.contract.project(s.contract.operations[route.ID].response, row)
	}
	s.seed.Records[path] = row
	s.refreshList(path, row, id)
	return id
}

func (s *Server) normalizeRecord(collection string, row object, id int64) {
	switch collection {
	case "/pedidos":
		row["numeroPedido"] = id
		if _, ok := row["situacao"]; !ok {
			row["situacao"] = 0
		}
		if contact := asID(row["idContato"]); contact > 0 {
			row["cliente"] = object{"id": contact}
		}
	case "/orcamentos":
		row["numeroProposta"] = id
	case "/notas":
		row["numero"] = id
	}
}

func (s *Server) update(path string, patch object) {
	row := s.seed.Records[path]
	if route, ok := catalog.Find(http.MethodGet, path); ok {
		patch = s.contract.project(s.contract.operations[route.ID].response, patch)
	}
	delete(patch, "id")
	for key, value := range patch {
		if existing, ok := row[key].(object); ok {
			if updates, ok := value.(object); ok {
				maps.Copy(existing, updates)
				continue
			}
		}
		row[key] = value
	}
	s.refreshList(path, row, asID(row["id"]))
}

func (s *Server) refreshList(path string, row object, id int64) {
	collection := parentPath(path)
	if collection == "/categorias" {
		collection += "/todas"
	}
	route, found := catalog.Find(http.MethodGet, collection)
	if !found || id <= 0 {
		return
	}
	op := s.contract.operations[route.ID]
	body := maps.Clone(s.seed.Lists[collection][id])
	if body == nil {
		body = object{}
	}
	maps.Copy(body, row)
	if collection == "/pedidos" {
		if date := row["data"]; date != nil {
			body["dataCriacao"] = date
		}
		if value := row["valorTotalPedido"]; value != nil {
			body["valor"] = scalarString(value)
		}
	}
	item := s.contract.itemSchema(op)
	if item != nil {
		body = s.contract.project(item, body)
	}
	s.putList(collection, id, body)
}

func (s *Server) putList(path string, id int64, row object) {
	if s.seed.Lists[path] == nil {
		s.seed.Lists[path] = make(map[int64]object)
	}
	s.seed.Lists[path][id] = row
}

func (s *Server) remove(path string) {
	id := asID(s.seed.Records[path]["id"])
	delete(s.seed.Lists[parentPath(path)], id)
	if parentPath(path) == "/categorias" {
		delete(s.seed.Lists["/categorias/todas"], id)
	}
	for key := range s.seed.Records {
		if key == path || strings.HasPrefix(key, path+"/") {
			delete(s.seed.Records, key)
		}
	}
	for key := range s.seed.Lists {
		if strings.HasPrefix(key, path+"/") {
			delete(s.seed.Lists, key)
		}
	}
}

func (s *Server) action(path, parent string, op operation, body any) {
	name := strings.TrimPrefix(path, parent+"/")
	// Keep evidence of actions with no Olist GET fields in the fake state.
	switch name {
	case "lancar-contas", "estornar-contas":
		s.seed.Records[parent+"/lancamento-contas"] = object{"posted": name == "lancar-contas"}
	case "lancar-estoque", "estornar-estoque":
		s.seed.Records[parent+"/lancamento-estoque"] = object{"posted": name == "lancar-estoque"}
	default:
		if _, exists := catalog.Find(http.MethodGet, path); !exists {
			s.seed.Records[path] = object{"operation": op.ID, "body": body}
		}
	}
}

func (s *Server) changeCollection(path, parent string, op operation, body any) {
	if op.Method == http.MethodDelete || op.Method == http.MethodPut {
		delete(s.seed.Lists, path)
	}
	items, _ := body.([]any)
	if input, ok := body.(object); ok {
		for _, name := range []string{"itens", "tags", "anexos", "produtos", "custos"} {
			if values, ok := input[name].([]any); ok {
				items = values
				break
			}
		}
		if items == nil && op.Method != http.MethodDelete {
			items = []any{input}
		}
	}
	for _, value := range items {
		row, ok := value.(object)
		if !ok {
			continue
		}
		if id := asID(row["id"]); id > 0 {
			s.putList(path, id, row)
		} else {
			s.nextID++
			s.putList(path, s.nextID, row)
		}
	}
	values := sortedRows(s.seed.Lists[path], true)
	row := s.seed.Records[parent]
	if row == nil {
		return
	}
	name := path[strings.LastIndexByte(path, '/')+1:]
	switch name {
	case "marcadores", "anexos", "kit", "tags":
		row[name] = values
	}
	if name == "tags" && strings.HasPrefix(parent, "/produtos/") {
		s.seed.Records[path] = productTags(row, values)
	}
}

func (s *Server) writeResponse(op operation, id int64) response {
	if op.response == nil {
		return result(op.status, nil)
	}
	return result(op.status, s.contract.sample(op.response, id, true, 0))
}
