package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// PayableList is one mapped row from GET /contas-pagar.
type PayableList struct {
	ID      int64
	Present map[string]any
	Stubs   []Stub
}

// PayableReceipt is one mapped row from GET /contas-pagar/{id}/recebimentos.
type PayableReceipt struct {
	ReceiptID           int64
	Data                *string
	IdConta             *string
	Tipo                *int64
	ValorPagoCents      *int64
	ValorAcrescimoCents *int64
	ValorDescontoCents  *int64
	ValorJuroCents      *int64
	ValorTaxaCents      *int64
}

// PayableMarker is one mapped row from GET /contas-pagar/{id}/marcadores.
type PayableMarker struct {
	Position  int
	Descricao *string
}

// PayableDetail is the detail row plus its replaceable children.
type PayableDetail struct {
	Row      *PayableList
	Receipts []PayableReceipt
	Markers  []PayableMarker
	Stubs    []Stub
}

var payableColumns = []string{
	"data", "data_vencimento", "data_competencia", "data_liquidacao",
	"historico", "numero_documento", "serie_documento",
	"valor_cents", "saldo_cents", "juros_cents", "multa_cents", "valor_pago_cents",
	"situacao", "dia_vencimento", "dia_semana_vencimento", "ocorrencia",
	"quantidade_parcelas", "contato_id", "categoria_id", "forma_pagamento_id",
}

var payableListColumns = map[string]bool{
	"situacao": true, "data": true, "data_vencimento": true,
	"historico": true, "numero_documento": true, "serie_documento": true,
	"valor_cents": true, "saldo_cents": true, "contato_id": true,
}

var payableListKnown = map[string]bool{
	"id": true, "situacao": true, "data": true, "dataVencimento": true,
	"historico": true, "valor": true, "saldo": true,
	"numeroDocumento": true, "serieDocumento": true,
	"cliente": true, "marcadores": true,
}

var payableDetailKnown = map[string]bool{
	"id": true, "situacao": true, "data": true, "dataVencimento": true,
	"dataCompetencia": true, "dataLiquidacao": true,
	"diaVencimento": true, "diaSemanaVencimento": true,
	"numeroDocumento": true, "serieDocumento": true,
	"ocorrencia": true, "quantidadeParcelas": true,
	"valor": true, "saldo": true, "valorPago": true, "multa": true, "juros": true,
	"contato": true, "categoria": true, "formaPagamento": true,
	"historico": true, "marcadores": true,
}

var payableContactKnown = map[string]bool{
	"id": true, "nome": true, "codigo": true, "fantasia": true,
	"tipoPessoa": true, "cpfCnpj": true, "inscricaoEstadual": true,
	"rg": true, "telefone": true, "celular": true, "email": true,
	"endereco": true,
}

var payableCategoriaKnown = map[string]bool{"id": true, "descricao": true}

var payableFormaKnown = map[string]bool{"id": true, "nome": true}

var payableReceiptKnown = map[string]bool{
	"id": true, "data": true, "idConta": true, "valorPago": true,
	"valorTaxa": true, "valorJuro": true, "valorDesconto": true,
	"valorAcrescimo": true, "tipo": true,
}

var payableMarkerKnown = map[string]bool{"descricao": true}

var payableSituacaoSet = map[string]bool{
	"aberto": true, "cancelada": true, "pago": true, "parcial": true,
	"prevista": true, "atrasadas": true, "emissao": true,
}

var payableOcorrenciaSet = map[string]bool{
	"U": true, "W": true, "Q": true, "M": true,
	"T": true, "S": true, "A": true, "P": true,
}

var payableDiaSemanaSet = map[int64]bool{
	0: true, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true,
}

func payableMapContact(obj rawObj, res *Result, prefix string, key string, row *PayableList, stubs *[]Stub) error {
	nest, present := optObj(obj, res, "", key)
	if !present {
		return nil
	}
	for _, extra := range unknownTop(nest, payableContactKnown) {
		res.add(prefix + key + "." + extra)
	}
	texts := map[string]string{}
	if name, present := optString(nest, res, prefix+key+".", "nome"); present {
		texts["nome"] = *name
	}
	if contactID, present := optID(nest, res, prefix+key+".", "id"); present {
		row.Present["contato_id"] = contactID
		*stubs = append(*stubs, Stub{Table: "contacts", ID: *contactID, Texts: texts})
	}
	for _, extra := range []string{"codigo", "fantasia", "tipoPessoa", "cpfCnpj", "inscricaoEstadual", "rg", "telefone", "celular", "email", "endereco"} {
		if carried, present := nest[extra]; present && !isNull(carried) {
			res.add(prefix + key + "." + extra)
		}
	}
	return nil
}

func payableMapCategoria(obj rawObj, res *Result, prefix string, row *PayableList, stubs *[]Stub) error {
	nest, present := optObj(obj, res, prefix, "categoria")
	if !present {
		return nil
	}
	for _, extra := range unknownTop(nest, payableCategoriaKnown) {
		res.add(prefix + "categoria." + extra)
	}
	if categoryID, present := optID(nest, res, prefix+"categoria.", "id"); present {
		row.Present["categoria_id"] = categoryID
		*stubs = append(*stubs, Stub{Table: "revenue_expense_categories", ID: *categoryID})
	}
	if carried, present := nest["descricao"]; present && !isNull(carried) {
		res.add(prefix + "categoria.descricao")
	}
	return nil
}

func payableMapForma(obj rawObj, res *Result, prefix string, row *PayableList, stubs *[]Stub) error {
	nest, present := optObj(obj, res, prefix, "formaPagamento")
	if !present {
		return nil
	}
	for _, extra := range unknownTop(nest, payableFormaKnown) {
		res.add(prefix + "formaPagamento." + extra)
	}
	texts := map[string]string{}
	if name, present := optString(nest, res, prefix+"formaPagamento.", "nome"); present {
		texts["nome"] = *name
		res.add(prefix + "formaPagamento.nome")
	}
	if formaID, present := optID(nest, res, prefix+"formaPagamento.", "id"); present {
		row.Present["forma_pagamento_id"] = formaID
		*stubs = append(*stubs, Stub{Table: "payment_methods", ID: *formaID, Texts: texts})
	}
	return nil
}

func payableMapBase(obj rawObj, res *Result, row *PayableList, stubs *[]Stub, contactKey string) error {
	if text, present := optString(obj, res, "", "situacao"); present {
		if err := checkEnum("situacao", *text, payableSituacaoSet); err != nil {
			return err
		}
		row.Present["situacao"] = text
	}
	for _, field := range [][2]string{{"data", "data"}, {"dataVencimento", "data_vencimento"}} {
		if when, present := optTime(obj, res, "", field[0]); present {
			row.Present[field[1]] = when
		}
	}
	if text, present := optString(obj, res, "", "historico"); present {
		row.Present["historico"] = text
	}
	if text, present := optString(obj, res, "", "numeroDocumento"); present {
		row.Present["numero_documento"] = text
	}
	if text, present := optString(obj, res, "", "serieDocumento"); present {
		row.Present["serie_documento"] = text
	}
	for _, field := range [][2]string{{"valor", "valor_cents"}, {"saldo", "saldo_cents"}} {
		if cents, present := optMoney(obj, res, "", field[0]); present {
			row.Present[field[1]] = cents
		}
	}
	if err := payableMapContact(obj, res, "", contactKey, row, stubs); err != nil {
		return err
	}
	if carried, present := obj["marcadores"]; present && !isNull(carried) {
		res.add("marcadores")
	}
	return nil
}

func payableMapMoneyAlways(obj rawObj, res *Result, row *PayableList, key string, col string) {
	if cents, present := optMoney(obj, res, "", key); present {
		row.Present[col] = cents
	} else {
		res.add(key)
		row.Present[col] = nil
	}
}

// MapPayableList maps one GET /contas-pagar list item.
func MapPayableList(raw json.RawMessage) (*PayableList, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, extra := range unknownTop(obj, payableListKnown) {
		res.add(extra)
	}
	id, present := optID(obj, &res, "", "id")
	if !present {
		return nil, res, fmt.Errorf("replicaingest: payable list item without id")
	}
	row := &PayableList{ID: *id, Present: map[string]any{}}
	var stubs []Stub
	if err := payableMapBase(obj, &res, row, &stubs, "cliente"); err != nil {
		return nil, res, err
	}
	row.Stubs = stubs
	return row, res.finish(), nil
}

// MapPayableDetail maps one GET /contas-pagar/{idContaPagar} detail.
func MapPayableDetail(raw json.RawMessage) (*PayableDetail, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, extra := range unknownTop(obj, payableDetailKnown) {
		res.add(extra)
	}
	id, present := optID(obj, &res, "", "id")
	if !present {
		return nil, res, fmt.Errorf("replicaingest: payable detail without id")
	}
	row := &PayableList{ID: *id, Present: map[string]any{}}
	var stubs []Stub
	if err := payableMapBase(obj, &res, row, &stubs, "contato"); err != nil {
		return nil, res, err
	}
	for _, field := range [][2]string{{"dataCompetencia", "data_competencia"}, {"dataLiquidacao", "data_liquidacao"}} {
		if when, present := optTime(obj, &res, "", field[0]); present {
			row.Present[field[1]] = when
		}
	}
	if num, present := optInt(obj, &res, "", "diaVencimento"); present {
		row.Present["dia_vencimento"] = num
	}
	if num, present := optInt(obj, &res, "", "diaSemanaVencimento"); present {
		if err := checkIntEnum("diaSemanaVencimento", *num, payableDiaSemanaSet); err != nil {
			return nil, res, err
		}
		row.Present["dia_semana_vencimento"] = num
	}
	if text, present := optString(obj, &res, "", "ocorrencia"); present {
		if err := checkEnum("ocorrencia", *text, payableOcorrenciaSet); err != nil {
			return nil, res, err
		}
		row.Present["ocorrencia"] = text
	}
	if num, present := optInt(obj, &res, "", "quantidadeParcelas"); present {
		row.Present["quantidade_parcelas"] = num
	}
	for _, field := range [][2]string{
		{"valor", "valor_cents"}, {"saldo", "saldo_cents"},
		{"juros", "juros_cents"}, {"multa", "multa_cents"}, {"valorPago", "valor_pago_cents"},
	} {
		payableMapMoneyAlways(obj, &res, row, field[0], field[1])
	}
	if err := payableMapCategoria(obj, &res, "", row, &stubs); err != nil {
		return nil, res, err
	}
	if err := payableMapForma(obj, &res, "", row, &stubs); err != nil {
		return nil, res, err
	}
	mapped := &PayableDetail{Row: row, Stubs: stubs}
	return mapped, res.finish(), nil
}

// MapPayableReceipt maps one GET /contas-pagar/{id}/recebimentos item.
func MapPayableReceipt(raw json.RawMessage) (*PayableReceipt, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, extra := range unknownTop(obj, payableReceiptKnown) {
		res.add(extra)
	}
	id, present := optID(obj, &res, "", "id")
	if !present {
		res.add("recebimentos.id")
		return nil, res.finish(), fmt.Errorf("replicaingest: payable receipt without id")
	}
	receipt := &PayableReceipt{ReceiptID: *id}
	if when, present := optTime(obj, &res, "recebimentos.", "data"); present {
		receipt.Data = when
	}
	if text, present := optString(obj, &res, "recebimentos.", "idConta"); present {
		receipt.IdConta = text
	}
	if num, present := optInt(obj, &res, "recebimentos.", "tipo"); present {
		receipt.Tipo = num
	}
	setMoney := func(key string, dest **int64) {
		if cents, present := optMoney(obj, &res, "recebimentos.", key); present {
			*dest = cents
		} else {
			res.add("recebimentos." + key)
		}
	}
	setMoney("valorPago", &receipt.ValorPagoCents)
	setMoney("valorAcrescimo", &receipt.ValorAcrescimoCents)
	setMoney("valorDesconto", &receipt.ValorDescontoCents)
	setMoney("valorJuro", &receipt.ValorJuroCents)
	setMoney("valorTaxa", &receipt.ValorTaxaCents)
	return receipt, res.finish(), nil
}

// MapPayableMarker maps one GET /contas-pagar/{id}/marcadores item.
func MapPayableMarker(raw json.RawMessage, position int) (*PayableMarker, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, extra := range unknownTop(obj, payableMarkerKnown) {
		res.add("marcadores." + extra)
	}
	marker := &PayableMarker{Position: position}
	if text, present := optString(obj, &res, "marcadores.", "descricao"); present {
		marker.Descricao = text
	}
	return marker, res.finish(), nil
}

func payableCarriedCols(row *PayableList, list bool) []string {
	var cols []string
	for _, col := range payableColumns {
		if _, carried := row.Present[col]; !carried {
			continue
		}
		if list && !payableListColumns[col] {
			continue
		}
		cols = append(cols, col)
	}
	return cols
}

func payableUpsertRow(ctx context.Context, tx *sql.Tx, accountID string, row *PayableList, cols []string, nowStr string, detail bool) error {
	names := []string{"account_id", "id"}
	vals := []string{"?", "?"}
	args := []any{accountID, row.ID}
	for _, col := range cols {
		names = append(names, col)
		vals = append(vals, "?")
		args = append(args, row.Present[col])
	}
	names = append(names, "synced_at", "is_stub")
	vals = append(vals, "?", "0")
	args = append(args, nowStr)
	sets := make([]string, 0, len(cols)+3)
	for _, col := range cols {
		sets = append(sets, col+" = excluded."+col)
	}
	if detail {
		names = append(names, "detail_state", "detail_synced_at")
		vals = append(vals, "'detail'", "?")
		args = append(args, nowStr)
		sets = append(sets, "detail_state = 'detail'", "detail_synced_at = excluded.detail_synced_at")
	} else {
		names = append(names, "list_seen_at")
		vals = append(vals, "?")
		args = append(args, nowStr)
		sets = append(sets, "list_seen_at = excluded.list_seen_at")
	}
	sets = append(sets, "synced_at = excluded.synced_at", "is_stub = 0")
	query := fmt.Sprintf("INSERT INTO payables(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		strings.Join(names, ", "), strings.Join(vals, ", "), strings.Join(sets, ", "))
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert payable %d: %w", row.ID, err)
	}
	return nil
}

func payableReplaceReceipts(ctx context.Context, tx *sql.Tx, accountID string, payableID int64, receipts []PayableReceipt) error {
	if err := deleteChildren(ctx, tx, accountID, "payable_receipts", "payable_id", payableID); err != nil {
		return err
	}
	for _, receipt := range receipts {
		query := `INSERT INTO payable_receipts(account_id, payable_id, receipt_id, data, id_conta, tipo, valor_pago_cents, valor_acrescimo_cents, valor_desconto_cents, valor_juro_cents, valor_taxa_cents) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, accountID, payableID, receipt.ReceiptID, receipt.Data, receipt.IdConta, receipt.Tipo, receipt.ValorPagoCents, receipt.ValorAcrescimoCents, receipt.ValorDescontoCents, receipt.ValorJuroCents, receipt.ValorTaxaCents); err != nil {
			return fmt.Errorf("replicaingest: insert payable receipt: %w", err)
		}
	}
	return nil
}

func payableReplaceMarkers(ctx context.Context, tx *sql.Tx, accountID string, payableID int64, markers []PayableMarker) error {
	if err := deleteChildren(ctx, tx, accountID, "payable_markers", "payable_id", payableID); err != nil {
		return err
	}
	for _, marker := range markers {
		query := `INSERT INTO payable_markers(account_id, payable_id, position, descricao) VALUES(?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, accountID, payableID, marker.Position, marker.Descricao); err != nil {
			return fmt.Errorf("replicaingest: insert payable marker: %w", err)
		}
	}
	return nil
}

func payableEnsureParent(ctx context.Context, tx *sql.Tx, accountID string, payableID int64, nowStr string) error {
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO payables(account_id, id, is_stub, synced_at) VALUES(?, ?, 1, ?)", accountID, payableID, nowStr); err != nil {
		return fmt.Errorf("replicaingest: ensure payable %d: %w", payableID, err)
	}
	return nil
}

func payableMapChildren(receiptsRaw []json.RawMessage, markersRaw []json.RawMessage, res *Result) ([]PayableReceipt, []PayableMarker) {
	var receipts []PayableReceipt
	var markers []PayableMarker
	for _, raw := range receiptsRaw {
		receipt, mappedRes, err := MapPayableReceipt(raw)
		res.Skipped = append(res.Skipped, mappedRes.Skipped...)
		if err != nil {
			continue
		}
		receipts = append(receipts, *receipt)
	}
	for position, raw := range markersRaw {
		marker, mappedRes, err := MapPayableMarker(raw, position)
		res.Skipped = append(res.Skipped, mappedRes.Skipped...)
		if err != nil {
			continue
		}
		markers = append(markers, *marker)
	}
	return receipts, markers
}

// WritePayableList writes one GET /contas-pagar list item.
func WritePayableList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapPayableList(item)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, mapped.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := payableUpsertRow(ctx, tx, accountID, mapped, payableCarriedCols(mapped, true), nowStr, false); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit payable list: %w", err)
	}
	return res, nil
}

// WritePayableDetail writes one GET /contas-pagar/{idContaPagar} detail.
// Nil child slices leave children untouched; non-nil slices replace them, including empty slices.
func WritePayableDetail(ctx context.Context, db *sql.DB, accountID string, detail json.RawMessage, receiptsRaw []json.RawMessage, markersRaw []json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapPayableDetail(detail)
	if err != nil {
		return res, err
	}
	receipts, markers := payableMapChildren(receiptsRaw, markersRaw, &res)
	res = res.finish()
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, mapped.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := payableUpsertRow(ctx, tx, accountID, mapped.Row, payableCarriedCols(mapped.Row, false), nowStr, true); err != nil {
		return res, err
	}
	if receiptsRaw != nil {
		if err := payableReplaceReceipts(ctx, tx, accountID, mapped.Row.ID, receipts); err != nil {
			return res, err
		}
	}
	if markersRaw != nil {
		if err := payableReplaceMarkers(ctx, tx, accountID, mapped.Row.ID, markers); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit payable detail: %w", err)
	}
	return res, nil
}

// WritePayableReceipts replaces one payable's receipts.
func WritePayableReceipts(ctx context.Context, db *sql.DB, accountID string, payableID int64, items []json.RawMessage, now time.Time) (Result, error) {
	var res Result
	if accountID == "" {
		return res, fmt.Errorf("replicaingest: account id required")
	}
	if payableID == 0 {
		return res, fmt.Errorf("replicaingest: payable id required")
	}
	var receipts []PayableReceipt
	for _, raw := range items {
		receipt, mappedRes, err := MapPayableReceipt(raw)
		res.Skipped = append(res.Skipped, mappedRes.Skipped...)
		if err != nil {
			continue
		}
		receipts = append(receipts, *receipt)
	}
	res = res.finish()
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := payableEnsureParent(ctx, tx, accountID, payableID, nowStr); err != nil {
		return res, err
	}
	if err := payableReplaceReceipts(ctx, tx, accountID, payableID, receipts); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit payable receipts: %w", err)
	}
	return res, nil
}

// WritePayableMarkers replaces one payable's markers.
func WritePayableMarkers(ctx context.Context, db *sql.DB, accountID string, payableID int64, items []json.RawMessage, now time.Time) (Result, error) {
	var res Result
	if accountID == "" {
		return res, fmt.Errorf("replicaingest: account id required")
	}
	if payableID == 0 {
		return res, fmt.Errorf("replicaingest: payable id required")
	}
	var markers []PayableMarker
	for position, raw := range items {
		marker, mappedRes, err := MapPayableMarker(raw, position)
		res.Skipped = append(res.Skipped, mappedRes.Skipped...)
		if err != nil {
			continue
		}
		markers = append(markers, *marker)
	}
	res = res.finish()
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := payableEnsureParent(ctx, tx, accountID, payableID, nowStr); err != nil {
		return res, err
	}
	if err := payableReplaceMarkers(ctx, tx, accountID, payableID, markers); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit payable markers: %w", err)
	}
	return res, nil
}
