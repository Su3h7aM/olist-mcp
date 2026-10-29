package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

type serviceOrderField struct{ key, column, kind string }

type serviceOrderRef struct {
	column string
	name   string
	stub   Stub
}

type serviceOrderMapping struct {
	id     int64
	values map[string]any
	refs   []serviceOrderRef
}

type serviceOrderMarker struct {
	position  int64
	descricao *string
}

var serviceOrderSituacaoSet = map[string]bool{"4": true, "3": true, "0": true, "2": true, "1": true, "5": true, "6": true, "7": true}

var serviceOrderListFields = []serviceOrderField{
	{"numeroOrdemServico", "numero_ordem_servico", "string"},
	{"data", "data", "time"},
	{"dataPrevista", "data_prevista", "time"},
	{"situacao", "situacao", "situacao"},
}

var serviceOrderExtraFields = []serviceOrderField{
	{"dataConclusao", "data_conclusao", "time"},
	{"idForma", "id_forma", "int"},
	{"idContaContabil", "id_conta_contabil", "int"},
	{"idLocalPrestacao", "id_local_prestacao", "string"},
	{"desconto", "desconto", "string"},
	{"totalOrdemServico", "total_ordem_servico", "string"},
	{"totalPecas", "total_pecas", "string"},
	{"totalServicos", "total_servicos", "string"},
	{"alqComissao", "alq_comissao", "qty"},
	{"vlrComissao", "vlr_comissao_cents", "money"},
	{"tecnico", "tecnico", "string"},
	{"orcado", "orcado", "bool"},
	{"orcar", "orcar", "bool"},
	{"equipamento", "equipamento", "string"},
	{"equipamentoSerie", "equipamento_serie", "string"},
	{"descricaoProblema", "descricao_problema", "string"},
	{"observacoes", "observacoes", "string"},
	{"observacoesInternas", "observacoes_internas", "string"},
	{"observacoesServico", "observacoes_servico", "string"},
}

var serviceOrderDetailFields = append(append([]serviceOrderField{}, serviceOrderListFields...), serviceOrderExtraFields...)

// MapServiceOrderList maps one GET /ordem-servico list item without touching the database.
func MapServiceOrderList(raw json.RawMessage) (*serviceOrderMapping, Result, error) {
	return serviceOrderMap(raw, false)
}

// MapServiceOrderDetail maps one GET /ordem-servico/{id} detail without touching the database.
func MapServiceOrderDetail(raw json.RawMessage) (*serviceOrderMapping, Result, error) {
	return serviceOrderMap(raw, true)
}

// MapServiceOrderMarkers maps GET /ordem-servico/{id}/marcadores items; malformed entries are counted and dropped.
func MapServiceOrderMarkers(entries []json.RawMessage) ([]serviceOrderMarker, Result) {
	var res Result
	rows := make([]serviceOrderMarker, 0, len(entries))
	for position, entry := range entries {
		object, err := asObject(entry)
		if err != nil {
			res.add("marcadores")
			continue
		}
		descricao, _ := optString(object, &res, "marcadores.", "descricao")
		for _, key := range unknownTop(object, map[string]bool{"descricao": true}) {
			res.add("marcadores." + key)
		}
		rows = append(rows, serviceOrderMarker{position: int64(position), descricao: descricao})
	}
	return rows, res.finish()
}

func serviceOrderMap(raw json.RawMessage, detail bool) (*serviceOrderMapping, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	identifier, valid := optID(object, &res, "", "id")
	if !valid {
		return nil, res, fmt.Errorf("replicaingest: service order id required")
	}
	mapping := &serviceOrderMapping{id: *identifier, values: map[string]any{}}
	known := map[string]bool{"id": true}
	fields := serviceOrderListFields
	if detail {
		fields = serviceOrderDetailFields
		serviceOrderNestedRef(object, &res, "contato", "contato_id", "contacts", mapping)
		serviceOrderNestedRef(object, &res, "vendedor", "vendedor_id", "contacts", mapping)
		serviceOrderNestedRef(object, &res, "categoria", "categoria_id", "revenue_expense_categories", mapping)
		serviceOrderNestedRef(object, &res, "formaRecebimento", "forma_recebimento_id", "receipt_methods", mapping)
		serviceOrderPlainRef(object, &res, "idDeposito", "deposito_id", "deposits", mapping)
		serviceOrderPlainRef(object, &res, "idListaPreco", "lista_preco_id", "price_lists", mapping)
		for _, key := range []string{"contato", "vendedor", "categoria", "formaRecebimento", "idDeposito", "idListaPreco"} {
			known[key] = true
		}
	} else {
		serviceOrderNestedRef(object, &res, "cliente", "contato_id", "contacts", mapping)
		known["cliente"] = true
		for _, key := range []string{"valor", "marcadores"} {
			known[key] = true
			if _, present := object[key]; present {
				res.add(key)
			}
		}
	}
	for _, field := range fields {
		known[field.key] = true
	}
	if err := serviceOrderLoad(object, fields, mapping.values, &res); err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, known) {
		res.add(key)
	}
	return mapping, res.finish(), nil
}

func serviceOrderLoad(object rawObj, fields []serviceOrderField, values map[string]any, res *Result) error {
	for _, field := range fields {
		if field.kind == "money" {
			parsed, valid := optMoney(object, res, "", field.key)
			if !valid {
				res.add(field.key)
			}
			values[field.column] = parsed
			continue
		}
		if _, present := object[field.key]; !present {
			continue
		}
		var value any
		switch field.kind {
		case "string":
			value, _ = optString(object, res, "", field.key)
		case "time":
			value, _ = optTime(object, res, "", field.key)
		case "int":
			value, _ = optInt(object, res, "", field.key)
		case "qty":
			value, _ = optQty(object, res, "", field.key)
		case "bool":
			value, _ = optBool(object, res, "", field.key)
		case "situacao":
			parsed, _, err := serviceOrderSituacao(object, res, field.key)
			if err != nil {
				return err
			}
			value = parsed
		}
		values[field.column] = value
	}
	return nil
}

func serviceOrderSituacao(object rawObj, res *Result, key string) (*string, bool, error) {
	raw, present := object[key]
	if !present || isNull(raw) {
		return nil, false, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		var code int64
		if errCode := json.Unmarshal(raw, &code); errCode != nil {
			res.add(key)
			return nil, false, nil
		}
		text = strconv.FormatInt(code, 10)
	}
	if text == "" {
		return nil, false, nil
	}
	if err := checkEnum(key, text, serviceOrderSituacaoSet); err != nil {
		return nil, false, err
	}
	return &text, true, nil
}

func serviceOrderNestedRef(object rawObj, res *Result, key, column, table string, mapping *serviceOrderMapping) {
	nested, present := optObj(object, res, "", key)
	if !present {
		return
	}
	identifier, valid := optID(nested, res, key+".", "id")
	if !valid {
		res.add(key + ".id")
		return
	}
	texts := map[string]string{}
	if name, ok := optString(nested, res, key+".", "nome"); ok {
		texts["nome"] = *name
	}
	mapping.refs = append(mapping.refs, serviceOrderRef{column: column, name: key + ".id", stub: Stub{Table: table, ID: *identifier, Texts: texts}})
}

func serviceOrderPlainRef(object rawObj, res *Result, key, column, table string, mapping *serviceOrderMapping) {
	identifier, valid := optID(object, res, "", key)
	if !valid {
		return
	}
	mapping.refs = append(mapping.refs, serviceOrderRef{column: column, name: key, stub: Stub{Table: table, ID: *identifier}})
}

func serviceOrderRowExists(ctx context.Context, tx *sql.Tx, accountID, table string, identifier int64) (bool, error) {
	var found int
	query := fmt.Sprintf("SELECT 1 FROM %s WHERE account_id = ? AND id = ?", table)
	err := tx.QueryRowContext(ctx, query, accountID, identifier).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("replicaingest: look up %s/%d: %w", table, identifier, err)
	}
	return true, nil
}

func serviceOrderResolveRefs(ctx context.Context, tx *sql.Tx, accountID string, mapping *serviceOrderMapping, res *Result) ([]Stub, error) {
	var stubs []Stub
	for _, ref := range mapping.refs {
		if _, ok := stubTextCols[ref.stub.Table]; ok {
			stubs = append(stubs, ref.stub)
			mapping.values[ref.column] = ref.stub.ID
			continue
		}
		exists, err := serviceOrderRowExists(ctx, tx, accountID, ref.stub.Table, ref.stub.ID)
		if err != nil {
			return nil, err
		}
		if exists {
			mapping.values[ref.column] = ref.stub.ID
			continue
		}
		mapping.values[ref.column] = nil
		res.add(ref.name)
	}
	return stubs, nil
}

func serviceOrderUpsert(ctx context.Context, tx *sql.Tx, accountID string, mapping *serviceOrderMapping, nowStr string, detail bool) error {
	keys := make([]string, 0, len(mapping.values))
	for key := range mapping.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	columns := []string{"account_id", "id", "synced_at", "is_stub"}
	arguments := []any{accountID, mapping.id, nowStr, 0}
	updates := []string{"synced_at=excluded.synced_at", "is_stub=0"}
	for _, key := range keys {
		columns = append(columns, key)
		arguments = append(arguments, mapping.values[key])
		updates = append(updates, key+"=excluded."+key)
	}
	if detail {
		columns = append(columns, "detail_state", "detail_synced_at")
		arguments = append(arguments, "detail", nowStr)
		updates = append(updates, "detail_state=excluded.detail_state", "detail_synced_at=excluded.detail_synced_at")
	} else {
		columns = append(columns, "list_seen_at")
		arguments = append(arguments, nowStr)
		updates = append(updates, "list_seen_at=excluded.list_seen_at")
	}
	placeholders := make([]string, len(columns))
	for index := range placeholders {
		placeholders[index] = "?"
	}
	query := fmt.Sprintf("INSERT INTO service_orders(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		strings.Join(columns, ", "), strings.Join(placeholders, ", "), strings.Join(updates, ", "))
	if _, err := tx.ExecContext(ctx, query, arguments...); err != nil {
		return fmt.Errorf("replicaingest: upsert service order %d: %w", mapping.id, err)
	}
	return nil
}

func serviceOrderWrite(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time, detail bool) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapping, res, err := serviceOrderMap(raw, detail)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	stubs, err := serviceOrderResolveRefs(ctx, tx, accountID, mapping, &res)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	if err := ensureStubs(ctx, tx, accountID, stubs, nowStr); err != nil {
		return res, err
	}
	if err := serviceOrderUpsert(ctx, tx, accountID, mapping, nowStr, detail); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit service order: %w", err)
	}
	return res.finish(), nil
}

// WriteServiceOrderList writes one /ordem-servico list item; detail_state and markers are left alone.
func WriteServiceOrderList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return serviceOrderWrite(ctx, db, accountID, item, now, false)
}

// WriteServiceOrderDetail writes one /ordem-servico/{id} detail and sets detail_state = 'detail'; markers come from their own endpoint.
func WriteServiceOrderDetail(ctx context.Context, db *sql.DB, accountID string, detail json.RawMessage, now time.Time) (Result, error) {
	return serviceOrderWrite(ctx, db, accountID, detail, now, true)
}

// WriteServiceOrderMarkers replaces the markers of one service order in one transaction; the order must exist for this account.
func WriteServiceOrderMarkers(ctx context.Context, db *sql.DB, accountID string, orderID int64, entries []json.RawMessage) (Result, error) {
	if accountID == "" || orderID == 0 {
		return Result{}, fmt.Errorf("replicaingest: account and service order id required")
	}
	rows, res := MapServiceOrderMarkers(entries)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	exists, err := serviceOrderRowExists(ctx, tx, accountID, "service_orders", orderID)
	if err != nil {
		return res, err
	}
	if !exists {
		return res, fmt.Errorf("replicaingest: service order %d not found for account", orderID)
	}
	if err := deleteChildren(ctx, tx, accountID, "service_order_markers", "order_id", orderID); err != nil {
		return res, err
	}
	for _, row := range rows {
		if _, err := tx.ExecContext(ctx, "INSERT INTO service_order_markers(account_id, order_id, position, descricao) VALUES(?, ?, ?, ?)", accountID, orderID, row.position, row.descricao); err != nil {
			return res, fmt.Errorf("replicaingest: insert service order marker: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit service order markers: %w", err)
	}
	return res, nil
}
