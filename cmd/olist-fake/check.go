package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type checker struct {
	api                gatewayClient
	contract           *olistfake.Contract
	pool               *pgxpool.Pool
	account, accountID string
	seed               olistfake.Seed
	resources          map[string]replica.ResourceSpec
	tracked            map[string]bool
	orderInvoiceID     int64
	serviceStockResult error
}

func check(ctx context.Context, contract *olistfake.Contract, state string) error {
	secret, err := os.ReadFile(stateFile(state, "token"))
	if err != nil {
		return errors.New("cannot read the sandbox credential file")
	}
	account, err := os.ReadFile(stateFile(state, "account"))
	if err != nil {
		return errors.New("cannot read the sandbox account file")
	}
	seed, err := olistfake.ReadSeed(stateFile(state, "seed.json"))
	if err != nil {
		return err
	}
	pool, err := sandboxPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	slug := strings.TrimSpace(string(account))
	c := checker{
		api:      gatewayClient{client: localHTTP(), token: strings.TrimSpace(string(secret)), account: slug},
		contract: contract, pool: pool, account: slug, seed: seed,
		resources: make(map[string]replica.ResourceSpec), tracked: make(map[string]bool),
	}
	if err := pool.QueryRow(ctx, "SELECT id::text FROM accounts WHERE slug = $1", c.account).Scan(&c.accountID); err != nil {
		return stageError("look up the sandbox account", err)
	}
	for _, spec := range replica.Registry() {
		c.resources[spec.Name] = spec
	}
	failures := 0
	for _, name := range slices.Sorted(maps.Keys(c.resources)) {
		if spec := c.resources[name]; readable(spec) {
			failures += printCheck("read/"+name, c.checkRead(ctx, spec))
		}
	}
	for _, document := range catalog.Documents() {
		failures += printCheck("document/"+document.Kind, c.checkDocument(ctx, document))
	}
	for _, item := range expectedWrites() {
		err := c.write(ctx, item.op)
		if reason := transportOnly[item.op.ID]; err == nil && reason != "" {
			fmt.Printf("%s ok (transport only: %s)\n", item.name, reason)
		} else {
			failures += printCheck(item.name, err)
		}
		if item.op.ID == serviceOrderStockPosting {
			if err != nil {
				c.serviceStockResult = errors.New("service-order write failed before the stock effect could be checked")
			}
			failures += printCheck(item.name+"/stock_effect", c.serviceStockResult)
		}
	}
	if failures != 0 {
		return fmt.Errorf("%d sandbox checks failed", failures)
	}
	return nil
}

func printCheck(name string, err error) int {
	if err != nil {
		fmt.Printf("%s fail %s\n", name, err)
		return 1
	}
	fmt.Printf("%s ok\n", name)
	return 0
}

// mirrorRead returns the operation when the HTTP mirror serves it as a read.
func mirrorRead(id string) (catalog.Operation, bool) {
	op, ok := catalog.ByID(id)
	return op, ok && op.Method == http.MethodGet && op.MirrorRead()
}

func readable(spec replica.ResourceSpec) bool {
	_, list := mirrorRead(spec.ListOperation)
	_, detail := mirrorRead(spec.Detail.Operation)
	return list || detail
}

// checkRead reads the mirror routes of one resource and its replica table.
func (c *checker) checkRead(ctx context.Context, spec replica.ResourceSpec) error {
	var rows int
	if err := c.pool.QueryRow(ctx, `SELECT count(*) FROM `+tableName(spec.Name)+` WHERE account_id = $1`, c.accountID).Scan(&rows); err != nil {
		return stageError("read the replica table", err)
	}
	if op, ok := mirrorRead(spec.ListOperation); ok {
		if err := c.checkList(ctx, op); err != nil {
			return fmt.Errorf("list: %w", err)
		}
	}
	if op, ok := mirrorRead(spec.Detail.Operation); ok {
		_, path := c.writeTarget(ctx, op)
		if err := c.checkDetail(ctx, path); err != nil {
			return fmt.Errorf("detail: %w", err)
		}
	}
	return nil
}

func (c *checker) checkList(ctx context.Context, op catalog.Operation) error {
	_, path := c.writeTarget(ctx, op)
	query := requiredQuery(op)
	if _, paged := op.QueryParameter("limit"); paged {
		query.Set("limit", "1")
	}
	res, err := c.api.get(ctx, path, query)
	if err != nil {
		return err
	}
	if res.status != http.StatusOK {
		return res.problem("read")
	}
	records, ok := listRecords(res.body)
	if !ok {
		return errors.New("invalid list response")
	}
	for _, record := range records {
		if record.Account != c.account {
			return errors.New("a record does not name the selected account")
		}
	}
	return nil
}

func (c *checker) checkDetail(ctx context.Context, path string) error {
	res, err := c.api.get(ctx, path, nil)
	if err != nil {
		return err
	}
	if res.status != http.StatusOK {
		return res.problem("read")
	}
	var record mirrorRecord
	if json.Unmarshal(res.body, &record) != nil || record.Account != c.account {
		return errors.New("invalid detail response")
	}
	return nil
}

type mirrorRecord struct {
	ID      int64  `json:"id"`
	Account string `json:"conta"`
}

// listRecords accepts the list shapes of the mirror: a page, an array, or the
// single root of a category tree.
func listRecords(body []byte) ([]mirrorRecord, bool) {
	var records []mirrorRecord
	if json.Unmarshal(body, &records) == nil {
		return records, records != nil
	}
	var page struct {
		Items   []mirrorRecord `json:"itens"`
		Account string         `json:"conta"`
	}
	if json.Unmarshal(body, &page) != nil {
		return nil, false
	}
	if page.Items == nil && page.Account != "" {
		return []mirrorRecord{{Account: page.Account}}, true
	}
	return page.Items, page.Items != nil
}

func (c *checker) checkDocument(ctx context.Context, document catalog.Document) error {
	op, _ := catalog.ByID(document.OperationID)
	_, path := c.writeTarget(ctx, op)
	before, err := c.upstreamCalls(ctx, op.ID)
	if err != nil {
		return err
	}
	res, err := c.api.send(ctx, gatewayRequest{method: http.MethodGet, path: path})
	if err != nil {
		return err
	}
	if res.status != http.StatusOK {
		return res.problem("document")
	}
	if res.header.Get("Cache-Control") != "no-store" {
		return errors.New("the document response can be stored")
	}
	if document.Binary() {
		if res.header.Get("Content-Type") != "application/pdf" || res.header.Get("Content-Security-Policy") != "sandbox" || len(res.body) == 0 {
			return errors.New("expected the fictional invoice PDF in a sandbox")
		}
	} else {
		var fields map[string]json.RawMessage
		if json.Unmarshal(res.body, &fields) != nil || len(fields) <= 1 {
			return errors.New("expected the fictional document fields")
		}
	}
	after, err := c.upstreamCalls(ctx, op.ID)
	if err == nil && (after.Attempts != before.Attempts+1 || after.Succeeded != before.Succeeded+1) {
		return errors.New("expected one successful upstream document fetch")
	}
	return err
}

func (c *checker) exampleID(ctx context.Context, entity string) int64 {
	var id int64
	if spec := c.resources[entity]; spec.Name != "" {
		_ = c.pool.QueryRow(ctx, `SELECT olist_id FROM `+tableName(spec.Name)+` row WHERE account_id = $1 AND olist_id > 0 AND to_jsonb(row)->>'deleted_at' IS NULL ORDER BY olist_id LIMIT 1`, c.accountID).Scan(&id)
	}
	return id
}

func tableName(table string) string { return pgx.Identifier{"replica", table}.Sanitize() }

func (c *checker) snapshot(ctx context.Context, entity string, id int64) ([]byte, error) {
	if id <= 0 || c.resources[entity].Name == "" {
		return nil, nil
	}
	var snapshot []byte
	err := c.pool.QueryRow(ctx, `SELECT `+c.snapshotRow(entity, 0)+` FROM `+tableName(entity)+` r0 WHERE account_id = $1 AND olist_id = $2`, c.accountID, id).Scan(&snapshot)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, stageError("read the replica snapshot", err)
	}
	return snapshot, nil
}

func (c *checker) snapshotRow(entity string, depth int) string {
	alias := "r" + strconv.Itoa(depth)
	fields := make([]string, 0, 5)
	for _, column := range []string{"raw", "detail", "list_item", "markers", "deleted_at"} {
		fields = append(fields, "to_jsonb("+alias+")->'"+column+"'")
	}
	// A variation's cost can change without a new product or variation body.
	for _, name := range slices.Sorted(maps.Keys(c.resources)) {
		child := c.resources[name]
		if child.Parent.Name != entity {
			continue
		}
		if column, ok := child.ParentColumn(); ok {
			childAlias := "r" + strconv.Itoa(depth+1)
			fields = append(fields, `(SELECT jsonb_agg(value ORDER BY value) FROM (SELECT `+c.snapshotRow(name, depth+1)+` AS value FROM `+
				tableName(name)+` `+childAlias+` WHERE `+childAlias+`.account_id = $1 AND `+
				childAlias+`.`+pgx.Identifier{column}.Sanitize()+` = `+alias+`.id) children)`)
		}
	}
	return "jsonb_build_array(" + strings.Join(fields, ",") + ")"
}

type expectedWrite struct {
	name string
	op   catalog.Operation
}

func expectedWrites() []expectedWrite {
	var writes []expectedWrite
	for _, op := range catalog.Operations() {
		if !op.MirrorWrite() {
			continue
		}
		name, ok := vocabulary.English(vocabulary.Operation, "", op.ID)
		if !ok {
			name = op.ID
		}
		writes = append(writes, expectedWrite{name, op})
	}
	rank := func(op catalog.Operation) int {
		switch op.ID {
		case "IgnorarMovimentacaoExtratoBancarioAction":
			return 31
		case "DesfazerIgnorarMovimentacaoExtratoBancarioAction":
			return 32
		case "IncluirLancamentoMovimentacaoExtratoBancarioAction":
			return 33
		case "EstornarLancamentoMovimentacaoExtratoBancarioAction":
			return 34
		case "VincularContaMovimentacaoExtratoBancarioAction":
			return 35
		case "IncluirVariacoesCustoEmLoteAction", "LancarEstoqueNotaFiscalAction", "LancarContasNotaFiscalAction":
			return 40
		case "ExcluirProdutoVariacaoCustoAction":
			return 65
		}
		if strings.Contains(op.Path, "/estornar") {
			return 60
		}
		switch op.Method {
		case http.MethodPost:
			if len(op.PathParams) == 0 {
				return 0
			}
			return 10 * (1 + len(op.PathParams))
		case http.MethodDelete:
			if strings.Contains(op.Path, "}/") {
				return 70
			}
			return 100
		}
		return 50
	}
	slices.SortFunc(writes, func(left, right expectedWrite) int {
		if diff := rank(left.op) - rank(right.op); diff != 0 {
			return diff
		}
		return strings.Compare(left.name, right.name)
	})
	return writes
}

func (c *checker) write(ctx context.Context, op catalog.Operation) error {
	ids, path := c.writeTarget(ctx, op)
	if len(ids) != len(op.PathParams) {
		return errors.New("no matching record in the sandbox seed")
	}
	fields := c.fixtureFields(ctx, op)
	request := gatewayRequest{method: op.Method, path: path, query: requiredQuery(op), key: rand.Text()}
	body, valid := c.contract.SampleBody(op.ID, c.bodyID(ids), c.writeFields(fields, op, path))
	if !valid {
		return errors.New("cannot generate a valid contract body")
	}
	var err error
	if request.body, request.contentType, err = c.contract.EncodeBody(op.ID, body); err != nil {
		return errors.New("cannot encode the contract body")
	}
	entity := c.entityFor(op.Path)
	var id int64
	if len(ids) > 0 {
		id = ids[len(ids)-1]
		if entity != "" {
			for _, opID := range []string{c.resources[entity].Detail.Operation, c.resources[entity].ListOperation} {
				if readOp, ok := catalog.ByID(opID); ok && len(readOp.PathParams) > 0 && len(readOp.PathParams) < len(ids) {
					id = ids[len(readOp.PathParams)-1]
					break
				}
			}
		}
	}
	if op.ID == "IncluirCustosProdutosAction" {
		productID, _ := fields["idProduto"].(float64)
		entity, id = "products", int64(productID)
	}
	if op.ID == "CancelarXmlNotaFiscalAction" {
		number, _ := fields["numeroNota"].(string)
		id, _ = strconv.ParseInt(number, 10, 64)
		entity = "invoices"
	}
	accountFilter := postingFilter(op.ID, path)
	var postedBefore []int64
	if accountFilter != nil {
		var err error
		postedBefore, err = c.postedReceivables(ctx, accountFilter)
		if err != nil {
			return err
		}
	}
	before, err := c.snapshot(ctx, entity, id)
	if err != nil {
		return err
	}
	var stockProduct int64
	stockDelta := expectedStockDelta(op.ID)
	if stockDelta != 0 {
		stockProduct = c.exampleID(ctx, "products")
		if op.ID == "AtualizarProdutoEstoqueAction" {
			stockProduct = id
		}
	}
	var stockBefore float64
	if stockDelta != 0 {
		stockBefore, err = c.fakeStockBalance(ctx, stockProduct)
		if err != nil {
			return err
		}
	}
	countBefore, err := c.upstreamCalls(ctx, op.ID)
	if err != nil {
		return err
	}
	res, err := c.api.send(ctx, request)
	if err != nil {
		return fmt.Errorf("send write: %w", err)
	}
	if res.status < 200 || res.status >= 300 {
		return res.problem("write")
	}
	countAfter, err := c.upstreamCalls(ctx, op.ID)
	if err != nil {
		return err
	}
	if countAfter.Succeeded != countBefore.Succeeded+1 {
		return errors.New("fake did not record exactly one successful write")
	}
	if accountFilter != nil {
		return c.checkReceivablePosting(ctx, accountFilter, strings.HasSuffix(path, "/estornar-contas"), postedBefore)
	}
	if stockDelta != 0 {
		err := c.checkStockPosting(ctx, op.ID, stockProduct, stockBefore+stockDelta)
		if op.ID == serviceOrderStockPosting {
			c.serviceStockResult = err
		} else {
			return err
		}
	}
	if transportOnly[op.ID] != "" {
		if countAfter.Attempts != countBefore.Attempts+1 {
			return errors.New("expected exactly one upstream write attempt")
		}
		return c.verifyWriteReplay(ctx, op.ID, request, res, countAfter)
	}
	if newID := responseID(res.body); newID > 0 && (op.Method == http.MethodPost || op.Method == http.MethodPut) {
		newPath, newEntity := c.createdTarget(path, op, newID)
		if newPath != "" {
			c.tracked[newPath] = true
			if newEntity != "" {
				entity, id = newEntity, newID
				before = nil
			}
		}
	}
	c.trackShipping(res.body, op.ID)
	if op.ID == "GerarNotaFiscalPedidoAction" {
		c.orderInvoiceID = responseID(res.body)
	}
	if op.Method == http.MethodDelete && numericTail(path) {
		delete(c.tracked, path)
		delete(c.seed.Records, path)
	}
	if entity == "" || id == 0 {
		return errors.New("write succeeded, but no replica record can be read back")
	}
	deletesRecord := op.Method == http.MethodDelete && numericTail(path) && len(op.PathParams) == 1
	if err := c.readBack(ctx, entity, id, deletesRecord); err != nil {
		return fmt.Errorf("write succeeded, but %w", err)
	}
	after, err := c.snapshot(ctx, entity, id)
	if err != nil {
		return err
	}
	if bytes.Equal(before, after) {
		return errors.New("write succeeded, but the replica snapshot did not change")
	}
	return c.checkReplicaRow(ctx, entity, id, deletesRecord)
}

// readBack reads the affected record through the mirror when its resource has a
// detail route that the record ID alone names.
func (c *checker) readBack(ctx context.Context, entity string, id int64, deleted bool) error {
	op, ok := mirrorRead(c.resources[entity].Detail.Operation)
	if !ok || len(op.PathParams) != 1 {
		return nil
	}
	path := strings.Replace(op.Path, "{"+op.PathParams[0].Name+"}", strconv.FormatInt(id, 10), 1)
	res, err := c.api.get(ctx, path, nil)
	if err != nil {
		return err
	}
	if deleted {
		if res.status != http.StatusNotFound {
			return errors.New("the mirror still answers the deleted record")
		}
		return nil
	}
	if res.status != http.StatusOK {
		return res.problem("read-back")
	}
	var record mirrorRecord
	if json.Unmarshal(res.body, &record) != nil || record.Account != c.account || record.ID != 0 && record.ID != id {
		return errors.New("the mirror did not return the affected record")
	}
	return nil
}

// checkReplicaRow checks that the replica holds a live row for the record, or
// no live row after a delete.
func (c *checker) checkReplicaRow(ctx context.Context, entity string, id int64, deleted bool) error {
	var live bool
	err := c.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM `+tableName(entity)+` row
 WHERE account_id = $1 AND olist_id = $2 AND to_jsonb(row)->>'deleted_at' IS NULL)`, c.accountID, id).Scan(&live)
	if err != nil {
		return stageError("read the replica row", err)
	}
	if live == deleted {
		if deleted {
			return errors.New("the deleted record is still live in the replica")
		}
		return errors.New("the affected record is not live in the replica")
	}
	return nil
}

func pathParameterID(template, path, name string) int64 {
	parts := strings.Split(path, "/")
	for i, part := range strings.Split(template, "/") {
		if part == "{"+name+"}" && i < len(parts) {
			id, _ := strconv.ParseInt(parts[i], 10, 64)
			return id
		}
	}
	return 0
}

func (c *checker) trackShipping(body json.RawMessage, operation string) {
	if operation != "CriarAgrupamentoAction" {
		return
	}
	var group struct {
		ID           int64
		IDsExpedicao []int64
	}
	if json.Unmarshal(body, &group) == nil && group.ID > 0 {
		for _, id := range group.IDsExpedicao {
			c.tracked[fmt.Sprintf("/expedicao/%d/expedicao/%d", group.ID, id)] = true
		}
	}
}

func (c *checker) entityFor(path string) string {
	best, length := "", 0
	for _, spec := range c.resources {
		if !readable(spec) {
			continue
		}
		for _, id := range []string{spec.ListOperation, spec.Detail.Operation, spec.MarkerOperation} {
			op, ok := catalog.ByID(id)
			if ok && len(op.Path) > length && (path == op.Path || strings.HasPrefix(path, op.Path+"/")) {
				best, length = spec.Name, len(op.Path)
			}
		}
	}
	return best
}

func (c *checker) createdTarget(path string, op catalog.Operation, id int64) (string, string) {
	base := path
	switch {
	case path == "/categorias":
		return path + "/" + strconv.FormatInt(id, 10), "product_categories"
	case strings.HasSuffix(path, "/venda"):
		return "/pedidos/" + strconv.FormatInt(id, 10), "orders"
	case strings.HasSuffix(path, "/gerar-nota-fiscal"), strings.HasPrefix(path, "/notas/xml"), path == "/notas/nota-fiscal-consumidor/xml":
		return "/notas/" + strconv.FormatInt(id, 10), "invoices"
	case strings.HasSuffix(path, "/transformar-produto"):
		return "/produtos/" + strconv.FormatInt(id, 10), "products"
	case op.ID == "IncluirLancamentoMovimentacaoExtratoBancarioAction":
		return "/caixa/" + strconv.FormatInt(id, 10), "cash_entries"
	case op.ID == "OneStepShippingAction":
		return "/expedicao/" + strconv.FormatInt(id, 10), c.entityFor("/expedicao")
	case op.ID == "IncluirCustosProdutosAction", op.ID == "IncluirVariacoesCustoEmLoteAction":
		return "", ""
	case numericTail(path):
		return "", ""
	}
	if len(op.PathParams) != 0 {
		// Child records use their own ID in subsequent writes. The read-back
		// still reads the root entity, whose ID was taken from the request.
		return base + "/" + strconv.FormatInt(id, 10), ""
	}
	return base + "/" + strconv.FormatInt(id, 10), c.entityFor(op.Path)
}

func numericTail(path string) bool {
	id, err := strconv.ParseInt(path[strings.LastIndexByte(path, '/')+1:], 10, 64)
	return err == nil && id > 0
}

var transportOnly = map[string]string{
	serviceOrderStockPosting:            "service-order detail gives no part IDs",
	"GerarOrdemProducaoPedidoAction":    "no production order GET",
	"TransformarServicoEmProdutoAction": "success has no product ID or documented relation",
	"LancarContasOrdemCompraAction":     "no source filter or resulting account ID",
	"LancarContasOrdemServicoAction":    "no source filter or resulting account ID",
}

type callCounts struct{ Attempts, Succeeded int }

func (c *checker) verifyWriteReplay(ctx context.Context, operation string, request gatewayRequest, first gatewayResponse, before callCounts) error {
	replay, err := c.api.send(ctx, request)
	if err != nil {
		return err
	}
	if replay.status != first.status || !bytes.Equal(replay.body, first.body) {
		return errors.New("replay did not return the original upstream result")
	}
	after, err := c.upstreamCalls(ctx, operation)
	if err == nil && before != after {
		return errors.New("replay made a second upstream call")
	}
	return err
}

func (c *checker) upstreamCalls(ctx context.Context, operation string) (callCounts, error) {
	endpoint := fakeURL + "/_sandbox/calls?operation=" + url.QueryEscape(operation)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return callCounts{}, errors.New("cannot build the fake call history request")
	}
	res, err := c.api.client.Do(req)
	if err != nil {
		return callCounts{}, errors.New("cannot reach the fake call history")
	}
	defer res.Body.Close()
	var history callCounts
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&history) != nil {
		return callCounts{}, errors.New("cannot read the fake call history")
	}
	return history, nil
}

func responseID(body json.RawMessage) int64 {
	var rows []json.RawMessage
	if json.Unmarshal(body, &rows) == nil && len(rows) == 1 {
		return responseID(rows[0])
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return 0
	}
	for _, key := range []string{"id", "idNota", "idAcao"} {
		var id int64
		if json.Unmarshal(fields[key], &id) == nil && id > 0 {
			return id
		}
	}
	if json.Unmarshal(fields["itens"], &rows) == nil && len(rows) == 1 {
		var group struct{ IDAgrupamento int64 }
		if json.Unmarshal(rows[0], &group) == nil && group.IDAgrupamento > 0 {
			return group.IDAgrupamento
		}
	}
	if json.Unmarshal(fields["tags"], &rows) == nil && len(rows) == 1 {
		return responseID(rows[0])
	}
	return 0
}
