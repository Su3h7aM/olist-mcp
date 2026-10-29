package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ReceivableList is one mapped row from GET /contas-receber.
type ReceivableList struct {
	ID      int64
	Present map[string]any
	Stubs   []Stub
}

// ReceivableReceipt is one mapped row from GET /contas-receber/{id}/recebimentos.
type ReceivableReceipt struct {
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

// ReceivableMarker is one mapped row from GET /contas-receber/{id}/marcadores.
type ReceivableMarker struct {
	Position  int
	Descricao *string
}

// ReceivableDetail is the detail row plus its replaceable children.
type ReceivableDetail struct {
	Row      *ReceivableList
	Receipts []ReceivableReceipt
	Markers  []ReceivableMarker
	Stubs    []Stub
}

var receivableColumns = []string{
	"data", "data_vencimento", "data_competencia", "data_liquidacao", "data_atualizacao",
	"historico", "numero_documento", "serie_documento", "numero_banco",
	"valor_cents", "saldo_cents", "juros_cents", "multa_cents", "valor_pago_cents", "taxa_cents",
	"situacao", "dia_vencimento", "dia_semana_vencimento", "ocorrencia",
	"quantidade_parcelas", "quantidade_parcelas_antecipadas", "link_boleto",
	"contato_id", "categoria_id", "forma_recebimento_id",
}

var receivableListColumns = map[string]bool{
	"situacao": true, "data": true, "data_vencimento": true, "data_atualizacao": true,
	"historico": true, "numero_documento": true, "serie_documento": true,
	"numero_banco": true, "valor_cents": true, "saldo_cents": true,
	"quantidade_parcelas_antecipadas": true, "contato_id": true,
}

var receivableListKnown = map[string]bool{
	"id": true, "situacao": true, "data": true, "dataVencimento": true,
	"historico": true, "valor": true, "numeroDocumento": true, "numeroBanco": true,
	"serieDocumento": true, "cliente": true, "quantidadeParcelasAntecipadas": true,
	"saldo": true, "dataAtualizacao": true,
}

var receivableDetailKnown = map[string]bool{
	"id": true, "situacao": true, "data": true, "dataVencimento": true,
	"dataCompetencia": true, "dataLiquidacao": true,
	"diaVencimento": true, "diaSemanaVencimento": true,
	"numeroDocumento": true, "serieDocumento": true, "numeroBanco": true,
	"ocorrencia": true, "quantidadeParcelas": true,
	"valor": true, "saldo": true, "taxa": true, "juros": true, "multa": true,
	"valorPago": true, "cliente": true, "categoria": true, "formaRecebimento": true,
	"historico": true, "linkBoleto": true, "quantidadeParcelasAntecipadas": true,
}

var receivableContactKnown = map[string]bool{
	"id": true, "nome": true, "codigo": true, "fantasia": true,
	"tipoPessoa": true, "cpfCnpj": true, "inscricaoEstadual": true,
	"rg": true, "telefone": true, "celular": true, "email": true,
	"endereco": true,
}

var receivableCategoriaKnown = map[string]bool{"id": true, "descricao": true}

var receivableFormaKnown = map[string]bool{"id": true, "nome": true}

var receivableReceiptKnown = map[string]bool{
	"id": true, "data": true, "idConta": true, "valorPago": true,
	"valorTaxa": true, "valorJuro": true, "valorDesconto": true,
	"valorAcrescimo": true, "tipo": true,
}

var receivableMarkerKnown = map[string]bool{"descricao": true}

var receivableSituacaoSet = map[string]bool{
	"aberto": true, "cancelada": true, "pago": true, "parcial": true,
	"prevista": true, "atrasadas": true, "emissao": true,
}

var receivableOcorrenciaSet = map[string]bool{
	"U": true, "W": true, "Q": true, "M": true,
	"T": true, "S": true, "A": true, "P": true,
}

var receivableDiaSemanaSet = map[int64]bool{
	0: true, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true,
}

func receivableMapContact(obj rawObj, res *Result, prefix string, key string, row *ReceivableList, stubs *[]Stub) error {
	nest, present := optObj(obj, res, "", key)
	if !present {
		return nil
	}
	for _, extra := range unknownTop(nest, receivableContactKnown) {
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

func receivableMapCategoria(obj rawObj, res *Result, prefix string, row *ReceivableList, stubs *[]Stub) error {
	nest, present := optObj(obj, res, prefix, "categoria")
	if !present {
		return nil
	}
	for _, extra := range unknownTop(nest, receivableCategoriaKnown) {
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

func receivableMapForma(obj rawObj, res *Result, prefix string, row *ReceivableList, stubs *[]Stub) error {
	nest, present := optObj(obj, res, prefix, "formaRecebimento")
	if !present {
		return nil
	}
	for _, extra := range unknownTop(nest, receivableFormaKnown) {
		res.add(prefix + "formaRecebimento." + extra)
	}
	texts := map[string]string{}
	if name, present := optString(nest, res, prefix+"formaRecebimento.", "nome"); present {
		texts["nome"] = *name
		res.add(prefix + "formaRecebimento.nome")
	}
	if formaID, present := optID(nest, res, prefix+"formaRecebimento.", "id"); present {
		row.Present["forma_recebimento_id"] = formaID
		*stubs = append(*stubs, Stub{Table: "receipt_methods", ID: *formaID, Texts: texts})
	}
	return nil
}

func receivableMapBase(obj rawObj, res *Result, row *ReceivableList, stubs *[]Stub) error {
	if text, present := optString(obj, res, "", "situacao"); present {
		if err := checkEnum("situacao", *text, receivableSituacaoSet); err != nil {
			return err
		}
		row.Present["situacao"] = text
	}
	for _, field := range [][2]string{{"data", "data"}, {"dataVencimento", "data_vencimento"}, {"dataAtualizacao", "data_atualizacao"}} {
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
	if text, present := optString(obj, res, "", "numeroBanco"); present {
		row.Present["numero_banco"] = text
	}
	if num, present := optInt(obj, res, "", "quantidadeParcelasAntecipadas"); present {
		row.Present["quantidade_parcelas_antecipadas"] = num
	}
	for _, field := range [][2]string{{"valor", "valor_cents"}, {"saldo", "saldo_cents"}} {
		if cents, present := optMoney(obj, res, "", field[0]); present {
			row.Present[field[1]] = cents
		}
	}
	return receivableMapContact(obj, res, "", "cliente", row, stubs)
}

func receivableMapMoneyAlways(obj rawObj, res *Result, row *ReceivableList, key string, col string) {
	if cents, present := optMoney(obj, res, "", key); present {
		row.Present[col] = cents
	} else {
		res.add(key)
		row.Present[col] = nil
	}
}

// MapReceivableList maps one GET /contas-receber list item.
func MapReceivableList(raw json.RawMessage) (*ReceivableList, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, extra := range unknownTop(obj, receivableListKnown) {
		res.add(extra)
	}
	id, present := optID(obj, &res, "", "id")
	if !present {
		return nil, res, fmt.Errorf("replicaingest: receivable list item without id")
	}
	row := &ReceivableList{ID: *id, Present: map[string]any{}}
	var stubs []Stub
	if err := receivableMapBase(obj, &res, row, &stubs); err != nil {
		return nil, res, err
	}
	row.Stubs = stubs
	return row, res.finish(), nil
}

// MapReceivableDetail maps one GET /contas-receber/{idContaReceber} detail.
func MapReceivableDetail(raw json.RawMessage) (*ReceivableDetail, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, extra := range unknownTop(obj, receivableDetailKnown) {
		res.add(extra)
	}
	id, present := optID(obj, &res, "", "id")
	if !present {
		return nil, res, fmt.Errorf("replicaingest: receivable detail without id")
	}
	row := &ReceivableList{ID: *id, Present: map[string]any{}}
	var stubs []Stub
	if err := receivableMapBase(obj, &res, row, &stubs); err != nil {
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
		if err := checkIntEnum("diaSemanaVencimento", *num, receivableDiaSemanaSet); err != nil {
			return nil, res, err
		}
		row.Present["dia_semana_vencimento"] = num
	}
	if text, present := optString(obj, &res, "", "ocorrencia"); present {
		if err := checkEnum("ocorrencia", *text, receivableOcorrenciaSet); err != nil {
			return nil, res, err
		}
		row.Present["ocorrencia"] = text
	}
	if num, present := optInt(obj, &res, "", "quantidadeParcelas"); present {
		row.Present["quantidade_parcelas"] = num
	}
	for _, field := range [][2]string{
		{"valor", "valor_cents"}, {"saldo", "saldo_cents"},
		{"juros", "juros_cents"}, {"multa", "multa_cents"},
		{"valorPago", "valor_pago_cents"}, {"taxa", "taxa_cents"},
	} {
		receivableMapMoneyAlways(obj, &res, row, field[0], field[1])
	}
	if text, present := optString(obj, &res, "", "linkBoleto"); present {
		row.Present["link_boleto"] = text
	}
	if err := receivableMapCategoria(obj, &res, "", row, &stubs); err != nil {
		return nil, res, err
	}
	if err := receivableMapForma(obj, &res, "", row, &stubs); err != nil {
		return nil, res, err
	}
	mapped := &ReceivableDetail{Row: row, Stubs: stubs}
	return mapped, res.finish(), nil
}

// MapReceivableReceipt maps one GET /contas-receber/{id}/recebimentos item.
func MapReceivableReceipt(raw json.RawMessage) (*ReceivableReceipt, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, extra := range unknownTop(obj, receivableReceiptKnown) {
		res.add(extra)
	}
	id, present := optID(obj, &res, "", "id")
	if !present {
		res.add("recebimentos.id")
		return nil, res.finish(), fmt.Errorf("replicaingest: receivable receipt without id")
	}
	receipt := &ReceivableReceipt{ReceiptID: *id}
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

// MapReceivableMarker maps one GET /contas-receber/{id}/marcadores item.
func MapReceivableMarker(raw json.RawMessage, position int) (*ReceivableMarker, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, extra := range unknownTop(obj, receivableMarkerKnown) {
		res.add("marcadores." + extra)
	}
	marker := &ReceivableMarker{Position: position}
	if text, present := optString(obj, &res, "marcadores.", "descricao"); present {
		marker.Descricao = text
	}
	return marker, res.finish(), nil
}

func receivableCarriedCols(row *ReceivableList, list bool) []string {
	var cols []string
	for _, col := range receivableColumns {
		if _, carried := row.Present[col]; !carried {
			continue
		}
		if list && !receivableListColumns[col] {
			continue
		}
		cols = append(cols, col)
	}
	return cols
}

func receivableUpsertRow(ctx context.Context, tx *sql.Tx, accountID string, row *ReceivableList, cols []string, nowStr string, detail bool) error {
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
	query := fmt.Sprintf("INSERT INTO receivables(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		strings.Join(names, ", "), strings.Join(vals, ", "), strings.Join(sets, ", "))
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert receivable %d: %w", row.ID, err)
	}
	return nil
}

func receivableReplaceReceipts(ctx context.Context, tx *sql.Tx, accountID string, receivableID int64, receipts []ReceivableReceipt) error {
	if err := deleteChildren(ctx, tx, accountID, "receivable_receipts", "receivable_id", receivableID); err != nil {
		return err
	}
	for _, receipt := range receipts {
		query := `INSERT INTO receivable_receipts(account_id, receivable_id, receipt_id, data, id_conta, tipo, valor_pago_cents, valor_acrescimo_cents, valor_desconto_cents, valor_juro_cents, valor_taxa_cents) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, accountID, receivableID, receipt.ReceiptID, receipt.Data, receipt.IdConta, receipt.Tipo, receipt.ValorPagoCents, receipt.ValorAcrescimoCents, receipt.ValorDescontoCents, receipt.ValorJuroCents, receipt.ValorTaxaCents); err != nil {
			return fmt.Errorf("replicaingest: insert receivable receipt: %w", err)
		}
	}
	return nil
}

func receivableReplaceMarkers(ctx context.Context, tx *sql.Tx, accountID string, receivableID int64, markers []ReceivableMarker) error {
	if err := deleteChildren(ctx, tx, accountID, "receivable_markers", "receivable_id", receivableID); err != nil {
		return err
	}
	for _, marker := range markers {
		query := `INSERT INTO receivable_markers(account_id, receivable_id, position, descricao) VALUES(?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, accountID, receivableID, marker.Position, marker.Descricao); err != nil {
			return fmt.Errorf("replicaingest: insert receivable marker: %w", err)
		}
	}
	return nil
}

func receivableEnsureParent(ctx context.Context, tx *sql.Tx, accountID string, receivableID int64, nowStr string) error {
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO receivables(account_id, id, is_stub, synced_at) VALUES(?, ?, 1, ?)", accountID, receivableID, nowStr); err != nil {
		return fmt.Errorf("replicaingest: ensure receivable %d: %w", receivableID, err)
	}
	return nil
}

func receivableMapChildren(receiptsRaw []json.RawMessage, markersRaw []json.RawMessage, res *Result) ([]ReceivableReceipt, []ReceivableMarker) {
	var receipts []ReceivableReceipt
	var markers []ReceivableMarker
	for _, raw := range receiptsRaw {
		receipt, mappedRes, err := MapReceivableReceipt(raw)
		res.Skipped = append(res.Skipped, mappedRes.Skipped...)
		if err != nil {
			continue
		}
		receipts = append(receipts, *receipt)
	}
	for position, raw := range markersRaw {
		marker, mappedRes, err := MapReceivableMarker(raw, position)
		res.Skipped = append(res.Skipped, mappedRes.Skipped...)
		if err != nil {
			continue
		}
		markers = append(markers, *marker)
	}
	return receipts, markers
}

// WriteReceivableList writes one GET /contas-receber list item.
func WriteReceivableList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapReceivableList(item)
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
	if err := receivableUpsertRow(ctx, tx, accountID, mapped, receivableCarriedCols(mapped, true), nowStr, false); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit receivable list: %w", err)
	}
	return res, nil
}

// WriteReceivableDetail writes one GET /contas-receber/{idContaReceber} detail.
// Nil child slices leave children untouched; non-nil slices replace them, including empty slices.
func WriteReceivableDetail(ctx context.Context, db *sql.DB, accountID string, detail json.RawMessage, receiptsRaw []json.RawMessage, markersRaw []json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapReceivableDetail(detail)
	if err != nil {
		return res, err
	}
	receipts, markers := receivableMapChildren(receiptsRaw, markersRaw, &res)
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
	if err := receivableUpsertRow(ctx, tx, accountID, mapped.Row, receivableCarriedCols(mapped.Row, false), nowStr, true); err != nil {
		return res, err
	}
	if receiptsRaw != nil {
		if err := receivableReplaceReceipts(ctx, tx, accountID, mapped.Row.ID, receipts); err != nil {
			return res, err
		}
	}
	if markersRaw != nil {
		if err := receivableReplaceMarkers(ctx, tx, accountID, mapped.Row.ID, markers); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit receivable detail: %w", err)
	}
	return res, nil
}

// WriteReceivableReceipts replaces one receivable's receipts.
func WriteReceivableReceipts(ctx context.Context, db *sql.DB, accountID string, receivableID int64, items []json.RawMessage, now time.Time) (Result, error) {
	var res Result
	if accountID == "" {
		return res, fmt.Errorf("replicaingest: account id required")
	}
	if receivableID == 0 {
		return res, fmt.Errorf("replicaingest: receivable id required")
	}
	var receipts []ReceivableReceipt
	for _, raw := range items {
		receipt, mappedRes, err := MapReceivableReceipt(raw)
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
	if err := receivableEnsureParent(ctx, tx, accountID, receivableID, nowStr); err != nil {
		return res, err
	}
	if err := receivableReplaceReceipts(ctx, tx, accountID, receivableID, receipts); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit receivable receipts: %w", err)
	}
	return res, nil
}

// WriteReceivableMarkers replaces one receivable's markers.
func WriteReceivableMarkers(ctx context.Context, db *sql.DB, accountID string, receivableID int64, items []json.RawMessage, now time.Time) (Result, error) {
	var res Result
	if accountID == "" {
		return res, fmt.Errorf("replicaingest: account id required")
	}
	if receivableID == 0 {
		return res, fmt.Errorf("replicaingest: receivable id required")
	}
	var markers []ReceivableMarker
	for position, raw := range items {
		marker, mappedRes, err := MapReceivableMarker(raw, position)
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
	if err := receivableEnsureParent(ctx, tx, accountID, receivableID, nowStr); err != nil {
		return res, err
	}
	if err := receivableReplaceMarkers(ctx, tx, accountID, receivableID, markers); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit receivable markers: %w", err)
	}
	return res, nil
}
