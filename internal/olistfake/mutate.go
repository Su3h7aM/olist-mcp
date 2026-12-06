package olistfake

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func (c *Contract) multipartBody(data []byte, boundary string, op operation) (object, error) {
	reader := multipart.NewReader(bytes.NewReader(data), boundary)
	fields := c.shape(op.requestBody).properties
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
		switch {
		case part.FileName() != "":
			result[part.FormName()] = part.FileName()
		case c.shape(fields[part.FormName()]).kind == "integer", c.shape(fields[part.FormName()]).kind == "number":
			value, err := strconv.ParseFloat(string(text), 64)
			if err != nil {
				return nil, errors.New("invalid numeric form field")
			}
			result[part.FormName()] = value
		default:
			result[part.FormName()] = string(text)
		}
	}
}

// EncodeBody renders a sample body in the media type of the operation. It is the
// inverse of the form that the fake decodes: a binary property holds base64 text
// in the sample and becomes a file part.
func (c *Contract) EncodeBody(operationID string, body any) ([]byte, string, error) {
	op := c.operations[operationID]
	if body == nil {
		return nil, "", nil
	}
	if op.mediaType != "multipart/form-data" {
		data, err := json.Marshal(body)
		return data, op.mediaType, err
	}
	values, ok := body.(object)
	if !ok {
		return nil, "", errors.New("a form body must be an object")
	}
	fields := c.shape(op.requestBody).properties
	var data bytes.Buffer
	writer := multipart.NewWriter(&data)
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if values[name] == nil {
			continue
		}
		if err := writeFormField(writer, name, values[name], fields[name]["format"] == "binary"); err != nil {
			return nil, "", fmt.Errorf("encode form field %s: %w", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return data.Bytes(), writer.FormDataContentType(), nil
}

func writeFormField(writer *multipart.Writer, name string, value any, binary bool) error {
	if !binary {
		return writer.WriteField(name, scalarString(value))
	}
	text, ok := value.(string)
	if !ok {
		return errors.New("a file must be base64 text")
	}
	content, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return err
	}
	part, err := writer.CreateFormFile(name, name)
	if err != nil {
		return err
	}
	_, err = part.Write(content)
	return err
}

func (s *state) mutate(path string, op operation, body any) response {
	if direct, ok := catalog.DirectVariantCostPath(path); ok {
		path = direct
	}
	if op.ID == "ExcluirProdutoListaDePrecosAction" {
		return s.deletePriceException(path, op)
	}
	if op.ID == "AtualizarProdutoEstoqueAction" {
		patch, _ := body.(object)
		return s.changeStock(path, op, patch)
	}
	target := path
	if isValueCollection(path) || op.ID == "AtualizarProdutoFabricadoAction" {
		target = parentPath(path)
	}
	parent, row := s.target(target)
	if len(op.PathParams) > 0 && (row == nil || numericSegment(path) && parent != path) {
		return problem(http.StatusNotFound, "write target not in seed")
	}
	patch, _ := body.(object)
	switch op.ID {
	case "IncluirCustosProdutosAction":
		return s.createProductCosts(op, body)
	case "IncluirVariacoesCustoEmLoteAction":
		return s.createVariantCosts(parent, op, patch)
	case "CancelarXmlNotaFiscalAction":
		return s.cancelInvoiceXML(op, patch)
	case "EstornarEstoqueNotaFiscalAction":
		if len(s.postings[parent].stock) == 0 {
			return problem(http.StatusBadRequest, "invoice stock has not been posted")
		}
	case "CriarAgrupamentoAction", "OneStepShippingAction":
		return s.createShippingGroup(op, patch)
	case "AdicionarOrigensAgrupamentoAction", "ConcluirAgrupamentoAction":
		return s.updateShippingGroup(parent, op, patch)
	case "AlterarExpedicaoAgrupamentoAction":
		return s.updateShipment(parent, op, patch)
	}
	if strings.Contains(op.Path, "/movimentacoes/{idMovimentacao}/") {
		return s.changeMovement(parent, op, patch)
	}
	if path == "/tags" && op.Method == http.MethodPost {
		items, _ := body.([]any)
		created := make([]object, 0, len(items))
		for _, item := range items {
			fields, _ := item.(object)
			id := s.create(path, fields)
			created = append(created, s.seed.Records[recordPath(path, id)])
		}
		return result(op.status, object{"tags": created})
	}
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
				patch = orderFromQuote(row)
			}
			if collection == "/notas" && row != nil {
				patch = invoiceFromSource(row)
			}
			if op.ID == "TransformarServicoEmProdutoAction" {
				patch = object{"descricao": row["nome"], "sku": row["codigo"], "unidade": row["unidade"], "precos": object{"preco": row["preco"]}}
			}
			id := s.create(collection, patch)
			if row != nil && collection == "/notas" {
				s.update(parent, object{"idNotaFiscal": id})
			}
			return s.writeResponse(op, id)
		}
	}
	id := asID(row["id"])
	if parent != path && isValueCollection(path) {
		return s.changeCollection(path, parent, op, body)
	} else if row != nil {
		if patch != nil {
			switch op.ID {
			case "AtualizarListaDePrecosAction":
				s.replacePriceExceptions(parent, patch)
			case "AtualizarOrdemServicoAction":
				s.setServiceParts(parent, patch)
			}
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

func (s *state) target(path string) (string, object) {
	for current := path; current != ""; current = parentPath(current) {
		if row, ok := s.seed.Records[current]; ok {
			return current, row
		}
	}
	return "", nil
}

func (s *state) isCollection(path string) bool {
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

func (s *state) create(collection string, patch object) int64 {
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
		row = s.projectRecord(path, route, row)
	}
	s.seed.Records[path] = row
	if collection == "/listas-precos" {
		s.replacePriceExceptions(path, patch)
	}
	s.refreshList(path, row, id)
	s.embedChild(path)
	return id
}

func (s *state) normalizeRecord(collection string, row object, id int64) {
	switch collection {
	case "/pedidos":
		row["numeroPedido"] = s.number(id)
		if _, ok := row["situacao"]; !ok {
			row["situacao"] = 0
		}
		if contact := asID(row["idContato"]); contact > 0 {
			row["cliente"] = object{"id": contact}
		}
	case "/orcamentos":
		row["numeroProposta"] = scalarString(s.number(id))
		if row["situacao"] == nil {
			row["situacao"] = "Em aberto"
		}
		normalizeQuoteItems(row)
		setQuoteTotals(row)
	case "/notas":
		row["numero"] = scalarString(s.number(id))
		row["serie"] = "1"
		row["situacao"] = 1
	case "/ordem-compra":
		row["numeroPedido"] = scalarString(s.number(id))
		row["situacao"] = 0
		for _, item := range objectRows(row["itens"]) {
			item["preco"], item["ipi"] = item["valor"], item["aliquotaIPI"]
		}
		row["totalProdutos"] = itemsAmount(row)
		setPurchaseTotal(row)
	case "/ordem-servico":
		row["numeroOrdemServico"] = scalarString(s.number(id))
		s.setServiceParts(recordPath(collection, id), row)
	case "/extratos-bancarios":
		s.addStatementMovement(id, row)
	case "/contas-pagar", "/contas-receber":
		row["situacao"], row["saldo"] = "aberto", row["valor"]
		if collection == "/contas-receber" {
			row["cliente"] = row["contato"]
		}
	}
}

func (s *state) update(path string, patch object) {
	row := s.seed.Records[path]
	collection := parentPath(path)
	if collection == "/orcamentos" {
		normalizeQuoteItems(patch)
	}
	if route, ok := catalog.Find(http.MethodGet, path); ok {
		patch = s.projectRecord(path, route, patch)
	} else if route, ok := catalog.Find(http.MethodGet, parentPath(path)); ok {
		if schema := s.contract.itemSchema(s.contract.operations[route.ID]); schema != nil {
			patch = s.contract.project(schema, patch)
		}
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
	if collection == "/orcamentos" && (patch["itens"] != nil || patch["extras"] != nil) {
		setQuoteTotals(row)
	}
	if collection == "/ordem-compra" && (patch["desconto"] != nil || patch["frete"] != nil) && row["totalProdutos"] != nil {
		setPurchaseTotal(row)
	}
	s.refreshList(path, row, asID(row["id"]))
	s.embedChild(path)
}

func (s *state) refreshList(path string, row object, id int64) {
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
	if collection == "/contas-pagar" {
		body["cliente"] = row["contato"]
	}
	if collection == "/pedidos" {
		if date := row["data"]; date != nil {
			body["dataCriacao"] = date
		}
		if value := row["valorTotalPedido"]; value != nil {
			body["valor"] = scalarString(value)
		}
	}
	switch collection {
	case "/orcamentos":
		if value := row["valorTotal"]; value != nil {
			body["valorTotal"] = scalarString(value)
		}
	case "/ordem-compra":
		body["numero"] = row["numeroPedido"]
	case "/estoque":
		body["idProduto"], body["sku"] = id, row["codigo"]
	case "/expedicao":
		body["quantidadeObjetos"] = len(objectRows(row["expedicoes"]))
	}
	item := s.contract.itemSchema(op)
	if item != nil {
		body = s.contract.project(item, body)
	}
	s.putList(collection, id, body)
}

func (s *state) putList(path string, id int64, row object) {
	if s.seed.Lists[path] == nil {
		s.seed.Lists[path] = make(map[int64]object)
	}
	s.seed.Lists[path][id] = row
}

func (s *state) remove(path string) {
	delete(s.serviceParts, path)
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
	s.embedChild(path)
}

func (s *state) action(path, parent string, op operation, body any) {
	name := strings.TrimPrefix(path, parent+"/")
	// Keep evidence of actions with no Olist GET fields in the fake state.
	patch, _ := body.(object)
	switch name {
	case "preco":
		s.update(parent, object{"precos": patch})
	case "fabricado":
		s.seed.Records[path] = patch
		s.update(parent, object{"producao": patch})
	case "emitir", "cancelar":
		if strings.HasPrefix(parent, "/notas/") {
			status := 6
			if name == "cancelar" {
				status = 3
			}
			s.update(parent, object{"situacao": status})
		}
	case "baixar", "estornar":
		s.applyReceipt(parent, name, patch)
	case "lancar-contas", "estornar-contas":
		s.postAccounts(parent, name == "estornar-contas")
	case "lancar-estoque", "estornar-estoque":
		s.postStock(parent, name == "estornar-estoque", patch)
	default:
		if _, exists := catalog.Find(http.MethodGet, path); !exists {
			s.seed.Records[path] = object{"operation": op.ID, "body": body}
		}
	}
}

func (s *state) changeCollection(path, parent string, op operation, body any) response {
	name := path[strings.LastIndexByte(path, '/')+1:]
	if op.Method == http.MethodDelete {
		if selected, ok := body.(object); ok && asID(selected["id"]) > 0 {
			delete(s.seed.Lists[path], asID(selected["id"]))
		} else {
			delete(s.seed.Lists, path)
		}
	} else if op.Method == http.MethodPut && name != "custos" {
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
	changed := make([]object, 0, len(items))
	for _, value := range items {
		row, ok := value.(object)
		if !ok {
			continue
		}
		if name == "custos" {
			changed = append(changed, s.storeCost(path, row))
			continue
		}
		if name == "tags" {
			row = maps.Clone(row)
			id := asID(row["idTag"])
			if id <= 0 {
				id = s.create("/tags", row)
			}
			row["id"] = id
			delete(row, "idTag")
		}
		id := asID(row["id"])
		if id <= 0 {
			s.nextID++
			id = s.nextID
		}
		if name == "anexos" {
			row["id"] = id
		}
		s.putList(path, id, row)
		changed = append(changed, row)
	}
	values := sortedRows(s.seed.Lists[path], true)
	row := s.seed.Records[parent]
	if read, ok := catalog.Find(http.MethodGet, parent); ok {
		shape := s.contract.shape(s.contract.operations[read.ID].response)
		if shape.properties[name] != nil && name != "custos" {
			row[name] = values
		}
	}
	if name == "tags" && strings.HasPrefix(parent, "/produtos/") {
		s.seed.Records[path] = productTags(row, values)
	}
	if schema := s.contract.shape(op.response); schema.kind == "array" {
		for i, row := range changed {
			changed[i] = s.contract.project(schema.items, row)
		}
		return result(op.status, changed)
	}
	return s.writeResponse(op, asID(row["id"]))
}

func (s *state) storeCost(path string, patch object) object {
	id := asID(patch["id"])
	if id == 0 {
		s.nextID++
		id = s.nextID
	}
	record := recordPath(path, id)
	row := maps.Clone(s.seed.Records[record])
	if row == nil {
		row = object{}
	}
	maps.Copy(row, patch)
	row["id"] = id
	if read, ok := catalog.Find(http.MethodGet, path); ok {
		row = s.contract.project(s.contract.itemSchema(s.contract.operations[read.ID]), row)
	}
	s.seed.Records[record] = row
	s.putList(path, id, row)
	return row
}

func (s *state) createProductCosts(op operation, body any) response {
	items, _ := body.([]any)
	for _, value := range items {
		row, _ := value.(object)
		if s.seed.Records[recordPath("/produtos", asID(row["idProduto"]))] == nil {
			return problem(http.StatusNotFound, "product not in seed")
		}
	}
	changes := make([]object, 0, len(items))
	for _, value := range items {
		patch, _ := value.(object)
		id := asID(patch["idProduto"])
		row := maps.Clone(s.storeCost(recordPath("/produtos", id)+"/custos", patch))
		row["idProduto"] = id
		changes = append(changes, row)
	}
	return result(op.status, changes)
}

func (s *state) createVariantCosts(parent string, op operation, patch object) response {
	collection := parent + "/variacoes"
	variants := sortedRows(s.seed.Lists[collection], true)
	changes := make([]object, 0, len(variants))
	for _, variant := range variants {
		id := asID(variant["id"])
		row := maps.Clone(s.storeCost(recordPath("/produtos", id)+"/custos", patch))
		row["idVariacao"] = id
		changes = append(changes, row)
	}
	return result(op.status, changes)
}

func (s *state) writeResponse(op operation, id int64) response {
	if op.response == nil {
		return result(op.status, nil)
	}
	body := s.contract.sample(op.response, id, true, 0)
	if fields, ok := body.(object); ok && s.seed.NumberBase != 0 {
		for name, value := range fields {
			if _, text := value.(string); text && strings.HasPrefix(name, "numero") {
				fields[name] = scalarString(s.number(id))
			}
		}
	}
	return result(op.status, body)
}

// number is the document number of a new record.
func (s *state) number(id int64) int64 { return s.seed.NumberBase + id }

func numericSegment(path string) bool {
	id, err := strconv.ParseInt(path[strings.LastIndexByte(path, '/')+1:], 10, 64)
	return err == nil && id > 0
}

// The child routes and the parent response represent the same Olist records.
func (s *state) embedChild(path string) {
	collection := parentPath(path)
	parent := parentPath(collection)
	root := s.seed.Records[parent]
	if root == nil {
		return
	}
	switch collection[strings.LastIndexByte(collection, '/')+1:] {
	case "pessoas":
		root["contatos"] = sortedRows(s.seed.Lists[collection], true)
	case "variacoes":
		if row := s.seed.Records[path]; row != nil {
			s.putList(collection, asID(row["id"]), row)
		}
		root["variacoes"] = sortedRows(s.seed.Lists[collection], true)
	case "expedicao":
		if row := s.seed.Records[path]; row != nil {
			s.putList(collection, asID(row["id"]), row)
		}
		root["expedicoes"] = sortedRows(s.seed.Lists[collection], true)
		s.refreshList(parent, root, asID(root["id"]))
	}
}

func (s *state) applyReceipt(parent, action string, patch object) {
	row := s.seed.Records[parent]
	if row == nil {
		return
	}
	path := parent + "/recebimentos"
	if action == "estornar" {
		delete(s.seed.Lists, path)
		s.update(parent, object{"situacao": "aberto", "saldo": row["valor"], "valorPago": 0})
		return
	}
	paid := patch["valorPago"]
	if paid == nil {
		paid = row["saldo"]
	}
	s.nextID++
	entry := object{"id": s.nextID, "idConta": scalarString(row["id"]), "valorPago": paid}
	if date := patch["data"]; date != nil {
		entry["data"] = date
	}
	s.putList(path, s.nextID, entry)
	s.update(parent, object{"situacao": "pago", "saldo": 0, "valorPago": paid})
}

func (s *state) changeStock(path string, op operation, patch object) response {
	id := s.moveStock(path, patch)
	if id == 0 {
		return problem(http.StatusNotFound, "stock product not in seed")
	}
	return s.writeResponse(op, id)
}

func (s *state) moveStock(path string, patch object) int64 {
	item := s.seed.Records[path]
	if item == nil {
		product := s.seed.Records[strings.Replace(path, "/estoque/", "/produtos/", 1)]
		if product == nil {
			return 0
		}
		item = object{"id": product["id"], "nome": product["descricao"], "codigo": product["sku"], "unidade": product["unidade"], "reservado": 0, "depositos": []any{}}
		s.seed.Records[path] = item
	}
	balance := amount(item["saldo"])
	delta := amount(patch["quantidade"])
	depositID := asID(field(patch, "deposito.id"))
	deposits := objectRows(item["depositos"])
	var deposit object
	if depositID > 0 {
		for _, row := range deposits {
			if asID(row["id"]) == depositID {
				deposit = row
				break
			}
		}
		if deposit == nil {
			deposit = object{"id": depositID}
			deposits = append(deposits, deposit)
		}
	}
	switch patch["tipo"] {
	case "S":
		delta = -delta
	case "B":
		if deposit == nil {
			delta -= balance
		} else {
			delta -= amount(deposit["saldo"])
		}
	}
	if deposit != nil {
		deposit["saldo"] = amount(deposit["saldo"]) + delta
		deposit["disponivel"] = amount(deposit["saldo"]) - amount(deposit["reservado"])
	}
	balance += delta
	s.update(path, object{"saldo": balance, "disponivel": balance - amount(item["reservado"]), "depositos": deposits})
	s.nextID++
	log := object{
		"id": s.nextID, "idProduto": item["id"], "tipo": patch["tipo"], "quantidade": patch["quantidade"], "origem": "api",
		"data": time.Now().Format(time.DateTime),
	}
	for _, pair := range []struct{ source, target string }{
		{"data", "data"}, {"precoUnitario", "preco"}, {"observacoes", "observacao"}, {"idOrigem", "idOrigem"}, {"objOrigem", "objOrigem"},
	} {
		if value := patch[pair.source]; value != nil {
			log[pair.target] = value
		}
	}
	if depositID > 0 {
		log["idDeposito"] = depositID
	}
	s.putList(path+"/logs-movimentacao", s.nextID, log)
	return s.nextID
}

func (s *state) projectRecord(path string, route catalog.Operation, patch object) object {
	patch = maps.Clone(patch)
	if patch == nil {
		return nil
	}
	switch route.ID {
	case "ObterCrmAssuntoAction":
		if description := patch["descricao"]; description != nil {
			patch["assunto"] = description
		}
	case "ObterOrdemServicoAction":
		for source, target := range map[string]string{"descricao": "descricaoProblema", "observacao": "observacoes", "observacaoInterna": "observacoesInternas", "dataInicio": "data", "cliente": "contato"} {
			if value := patch[source]; value != nil {
				patch[target] = value
			}
		}
		if status := patch["situacao"]; status != nil {
			patch["situacao"] = scalarString(status)
		}
	case "ObterOrdemCompraAction":
		if discount := patch["desconto"]; discount != nil {
			patch["desconto"] = scalarString(discount)
		}
	}
	result := s.contract.project(s.contract.operations[route.ID].response, patch)
	if strings.HasPrefix(path, "/categorias/") {
		if parent, exists := patch["idCategoriaPai"]; exists {
			result["categoriaPai"] = object{"id": parent}
		}
	}
	return result
}
