package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type dimensionRow struct {
	table     string
	id        int64
	hasDetail bool
	columns   []string
	values    []any
}

type dimensionField struct {
	key    string
	column string
}

type dimensionForm struct {
	position int64
	value    int64
}

type dimensionReceiptMean struct {
	row   *dimensionRow
	forms []dimensionForm
}

func dimensionNewRow(table string, id int64, hasDetail bool) *dimensionRow {
	return &dimensionRow{table: table, id: id, hasDetail: hasDetail}
}

func (row *dimensionRow) add(column string, value any) {
	row.columns = append(row.columns, column)
	row.values = append(row.values, value)
}

func (row *dimensionRow) setText(column string, value *string) {
	if value == nil {
		row.add(column, nil)
		return
	}
	row.add(column, *value)
}

func (row *dimensionRow) setInt(column string, value *int64) {
	if value == nil {
		row.add(column, nil)
		return
	}
	row.add(column, *value)
}

func dimensionRequireAccount(accountID string) error {
	if accountID == "" {
		return fmt.Errorf("replicaingest: account id required")
	}
	return nil
}

func dimensionWriteTx(ctx context.Context, db *sql.DB, accountID string, now time.Time, work func(tx *sql.Tx, nowStr string) error) (err error) {
	tx, err := beginTx(ctx, db)
	if err != nil {
		return err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("replicaingest: rollback dimension: %w", rollbackErr))
		}
	}()
	if err := work(tx, nowText(now)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("replicaingest: commit dimension: %w", err)
	}
	return nil
}

func dimensionUpsert(ctx context.Context, tx *sql.Tx, accountID string, row *dimensionRow, detail bool, nowStr string) error {
	names := []string{"account_id", "id"}
	placeholders := []string{"?", "?"}
	args := []any{accountID, row.id}
	sets := []string{}
	for index, column := range row.columns {
		names = append(names, column)
		placeholders = append(placeholders, "?")
		args = append(args, row.values[index])
		sets = append(sets, column+" = excluded."+column)
	}
	names = append(names, "synced_at", "is_stub")
	placeholders = append(placeholders, "?", "0")
	args = append(args, nowStr)
	if row.hasDetail {
		if detail {
			names = append(names, "detail_state", "detail_synced_at")
			placeholders = append(placeholders, "'detail'", "?")
			args = append(args, nowStr)
			sets = append(sets, "detail_state = 'detail'", "detail_synced_at = excluded.detail_synced_at")
		} else {
			names = append(names, "list_seen_at")
			placeholders = append(placeholders, "?")
			args = append(args, nowStr)
			sets = append(sets, "list_seen_at = excluded.list_seen_at")
		}
	}
	sets = append(sets, "synced_at = excluded.synced_at", "is_stub = 0")
	query := fmt.Sprintf("INSERT INTO %s(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		row.table, strings.Join(names, ", "), strings.Join(placeholders, ", "), strings.Join(sets, ", "))
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert %s %d: %w", row.table, row.id, err)
	}
	return nil
}

func dimensionUpsertAccountInfo(ctx context.Context, tx *sql.Tx, accountID string, row *dimensionRow, nowStr string) error {
	names := []string{"account_id"}
	placeholders := []string{"?"}
	args := []any{accountID}
	sets := []string{}
	for index, column := range row.columns {
		names = append(names, column)
		placeholders = append(placeholders, "?")
		args = append(args, row.values[index])
		sets = append(sets, column+" = excluded."+column)
	}
	names = append(names, "synced_at")
	placeholders = append(placeholders, "?")
	args = append(args, nowStr)
	sets = append(sets, "synced_at = excluded.synced_at")
	query := fmt.Sprintf("INSERT INTO account_info(%s) VALUES(%s) ON CONFLICT(account_id) DO UPDATE SET %s",
		strings.Join(names, ", "), strings.Join(placeholders, ", "), strings.Join(sets, ", "))
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert account_info: %w", err)
	}
	return nil
}

func dimensionWriteRow(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time, mapFn func(json.RawMessage) (*dimensionRow, Result, error), detail bool) (Result, error) {
	if err := dimensionRequireAccount(accountID); err != nil {
		return Result{}, err
	}
	row, res, err := mapFn(item)
	if err != nil {
		return res, err
	}
	err = dimensionWriteTx(ctx, db, accountID, now, func(tx *sql.Tx, nowStr string) error {
		return dimensionUpsert(ctx, tx, accountID, row, detail, nowStr)
	})
	return res, err
}

var dimensionUserKnown = map[string]bool{"id": true, "nome": true, "email": true, "emailComunicacao": true, "tipo": true}

var dimensionUserTipoSet = map[string]bool{"vendedor": true, "": true, "contador": true}

func dimensionMapUser(raw json.RawMessage) (*dimensionRow, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, dimensionUserKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: user without id")
	}
	row := dimensionNewRow("users", *id, false)
	if text, ok := optString(object, &res, "", "nome"); ok {
		row.setText("nome", text)
	}
	if text, ok := optString(object, &res, "", "email"); ok {
		row.setText("email", text)
	}
	if text, ok := optString(object, &res, "", "emailComunicacao"); ok {
		row.setText("email_comunicacao", text)
	}
	if text, ok := optString(object, &res, "", "tipo"); ok {
		if err := checkEnum("tipo", *text, dimensionUserTipoSet); err != nil {
			return nil, res, err
		}
		row.setText("tipo", text)
	}
	return row, res.finish(), nil
}

// WriteDimensionUserList writes one GET /usuarios item.
func WriteDimensionUserList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return dimensionWriteRow(ctx, db, accountID, item, now, dimensionMapUser, false)
}

var dimensionBankAccountKnown = map[string]bool{"id": true, "descricao": true, "banco": true}

var dimensionBankKnown = map[string]bool{"codigo": true, "descricao": true}

func dimensionMapBankAccount(raw json.RawMessage) (*dimensionRow, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, dimensionBankAccountKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: bank account without id")
	}
	row := dimensionNewRow("bank_accounts", *id, false)
	if text, ok := optString(object, &res, "", "descricao"); ok {
		row.setText("descricao", text)
	}
	if banco, ok := optObj(object, &res, "", "banco"); ok {
		for _, key := range unknownTop(banco, dimensionBankKnown) {
			res.add("banco." + key)
		}
		if text, ok := optString(banco, &res, "banco.", "codigo"); ok {
			row.setText("banco_codigo", text)
		}
		if text, ok := optString(banco, &res, "banco.", "descricao"); ok {
			row.setText("banco_descricao", text)
		}
	}
	return row, res.finish(), nil
}

// WriteDimensionBankAccountList writes one GET /contas-bancarias item.
func WriteDimensionBankAccountList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return dimensionWriteRow(ctx, db, accountID, item, now, dimensionMapBankAccount, false)
}

var dimensionFinancialAccountKnown = map[string]bool{"id": true, "descricao": true, "situacao": true}

var dimensionFinancialSituacaoSet = map[string]bool{"A": true, "I": true}

func dimensionMapFinancialAccount(raw json.RawMessage) (*dimensionRow, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, dimensionFinancialAccountKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: financial account without id")
	}
	row := dimensionNewRow("financial_accounts", *id, false)
	if text, ok := optString(object, &res, "", "descricao"); ok {
		row.setText("descricao", text)
	}
	if text, ok := optString(object, &res, "", "situacao"); ok {
		if err := checkEnum("situacao", *text, dimensionFinancialSituacaoSet); err != nil {
			return nil, res, err
		}
		row.setText("situacao", text)
	}
	return row, res.finish(), nil
}

// WriteDimensionFinancialAccountList writes one GET /contas-financeiras item.
func WriteDimensionFinancialAccountList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return dimensionWriteRow(ctx, db, accountID, item, now, dimensionMapFinancialAccount, false)
}

var dimensionReceiptMeanKnown = map[string]bool{"id": true, "nome": true, "tipo": true, "situacao": true, "formas": true, "detalhes": true}

var dimensionReceiptTipoSet = map[string]bool{"banco": true, "gateway": true}

var dimensionReceiptSituacaoSet = map[int64]bool{1: true, 2: true}

var dimensionReceiptDetailKnown = map[string]bool{"tipo": true, "descricao": true, "banco": true, "gateway": true}

var dimensionReceiptBancoSet = map[string]bool{"001": true, "033": true, "041": true, "104": true, "104_SIGCB": true, "237": true, "341": true, "399": true, "748": true, "756": true, "004": true, "422": true, "136": true, "091": true, "197": true, "077": true, "509": true, "509_GUEST": true, "OUTRO": true}

var dimensionReceiptGatewaySet = map[int64]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true, 8: true, 9: true, 10: true, 11: true, 12: true, 13: true, 14: true, 15: true, 16: true, 17: true, 18: true, 99: true}

func dimensionMapReceiptMean(raw json.RawMessage) (*dimensionReceiptMean, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, dimensionReceiptMeanKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: receipt mean without id")
	}
	row := dimensionNewRow("receipt_means", *id, false)
	if text, ok := optString(object, &res, "", "nome"); ok {
		row.setText("nome", text)
	}
	if text, ok := optString(object, &res, "", "tipo"); ok {
		if err := checkEnum("tipo", *text, dimensionReceiptTipoSet); err != nil {
			return nil, res, err
		}
		row.setText("tipo", text)
	}
	if situacao, ok := optInt(object, &res, "", "situacao"); ok {
		if err := checkIntEnum("situacao", *situacao, dimensionReceiptSituacaoSet); err != nil {
			return nil, res, err
		}
		row.setInt("situacao", situacao)
	}
	if detail, ok := optObj(object, &res, "", "detalhes"); ok {
		for _, key := range unknownTop(detail, dimensionReceiptDetailKnown) {
			res.add("detalhes." + key)
		}
		if text, ok := optString(detail, &res, "detalhes.", "tipo"); ok {
			if err := checkEnum("detalhes.tipo", *text, dimensionReceiptTipoSet); err != nil {
				return nil, res, err
			}
			row.setText("detalhe_tipo", text)
		}
		if text, ok := optString(detail, &res, "detalhes.", "descricao"); ok {
			row.setText("detalhe_descricao", text)
		}
		if text, ok := optString(detail, &res, "detalhes.", "banco"); ok {
			if err := checkEnum("detalhes.banco", *text, dimensionReceiptBancoSet); err != nil {
				return nil, res, err
			}
			row.setText("detalhe_banco", text)
		}
		if gateway, ok := optInt(detail, &res, "detalhes.", "gateway"); ok {
			if err := checkIntEnum("detalhes.gateway", *gateway, dimensionReceiptGatewaySet); err != nil {
				return nil, res, err
			}
			row.setInt("detalhe_gateway", gateway)
		}
	}
	mean := &dimensionReceiptMean{row: row}
	if formas, ok := optArray(object, &res, "", "formas"); ok {
		for index, element := range formas {
			if isNull(element) {
				res.add("formas")
				continue
			}
			var value int64
			if err := json.Unmarshal(element, &value); err != nil {
				res.add("formas")
				continue
			}
			mean.forms = append(mean.forms, dimensionForm{position: int64(index), value: value})
		}
	}
	return mean, res.finish(), nil
}

// WriteDimensionReceiptMeanList writes one GET /meios-recebimento item and replaces its formas[] children.
func WriteDimensionReceiptMeanList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if err := dimensionRequireAccount(accountID); err != nil {
		return Result{}, err
	}
	mapped, res, err := dimensionMapReceiptMean(item)
	if err != nil {
		return res, err
	}
	err = dimensionWriteTx(ctx, db, accountID, now, func(tx *sql.Tx, nowStr string) error {
		if err := dimensionUpsert(ctx, tx, accountID, mapped.row, false, nowStr); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM receipt_mean_forms WHERE account_id = ? AND receipt_mean_id = ?", accountID, mapped.row.id); err != nil {
			return fmt.Errorf("replicaingest: replace receipt_mean_forms: %w", err)
		}
		for _, form := range mapped.forms {
			insertForm := "INSERT INTO receipt_mean_forms(account_id, receipt_mean_id, position, value) VALUES(?, ?, ?, ?)"
			if _, err := tx.ExecContext(ctx, insertForm, accountID, mapped.row.id, form.position, form.value); err != nil {
				return fmt.Errorf("replicaingest: insert receipt mean form: %w", err)
			}
		}
		return nil
	})
	return res, err
}

var dimensionCRMStageKnown = map[string]bool{"id": true, "descricao": true, "ordem": true}

func dimensionMapCRMStage(raw json.RawMessage) (*dimensionRow, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, dimensionCRMStageKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: crm stage without id")
	}
	row := dimensionNewRow("crm_stages", *id, true)
	if text, ok := optString(object, &res, "", "descricao"); ok {
		row.setText("descricao", text)
	}
	if ordem, ok := optInt(object, &res, "", "ordem"); ok {
		row.setInt("ordem", ordem)
	}
	return row, res.finish(), nil
}

// WriteDimensionCRMStageList writes one GET /crm/estagios item.
func WriteDimensionCRMStageList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return dimensionWriteRow(ctx, db, accountID, item, now, dimensionMapCRMStage, false)
}

// WriteDimensionCRMStageDetail writes one GET /crm/estagios/{idEstagio} detail with detail_state = 'detail'.
func WriteDimensionCRMStageDetail(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return dimensionWriteRow(ctx, db, accountID, item, now, dimensionMapCRMStage, true)
}

var dimensionServiceKnown = map[string]bool{"id": true, "nome": true, "tipoItemSped": true, "preco": true, "descricaoComplementar": true, "nbs": true, "situacao": true, "codigo": true, "unidade": true, "codigoListaServicos": true, "observacoes": true}

var dimensionServiceFields = []dimensionField{
	{key: "nome", column: "nome"},
	{key: "codigo", column: "codigo"},
	{key: "codigoListaServicos", column: "codigo_lista_servicos"},
	{key: "descricaoComplementar", column: "descricao_complementar"},
	{key: "nbs", column: "nbs"},
	{key: "observacoes", column: "observacoes"},
	{key: "situacao", column: "situacao"},
	{key: "tipoItemSped", column: "tipo_item_sped"},
	{key: "unidade", column: "unidade"},
}

func dimensionMapService(raw json.RawMessage) (*dimensionRow, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, dimensionServiceKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: service without id")
	}
	row := dimensionNewRow("services", *id, true)
	for _, field := range dimensionServiceFields {
		if text, ok := optString(object, &res, "", field.key); ok {
			row.setText(field.column, text)
		}
	}
	if cents, ok := optMoney(object, &res, "", "preco"); ok {
		row.setInt("preco_cents", cents)
	}
	return row, res.finish(), nil
}

// WriteDimensionServiceList writes one GET /servicos item.
func WriteDimensionServiceList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return dimensionWriteRow(ctx, db, accountID, item, now, dimensionMapService, false)
}

// WriteDimensionServiceDetail writes one GET /servicos/{idServico} detail with detail_state = 'detail'.
func WriteDimensionServiceDetail(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return dimensionWriteRow(ctx, db, accountID, item, now, dimensionMapService, true)
}

var dimensionAccountInfoKnown = map[string]bool{"cpfCnpj": true, "email": true, "enderecoEmpresa": true, "fantasia": true, "fone": true, "inscricaoEstadual": true, "razaoSocial": true, "regimeTributario": true}

var dimensionAccountInfoFields = []dimensionField{
	{key: "cpfCnpj", column: "cpf_cnpj"},
	{key: "email", column: "email"},
	{key: "razaoSocial", column: "razao_social"},
	{key: "fantasia", column: "fantasia"},
	{key: "fone", column: "fone"},
	{key: "inscricaoEstadual", column: "inscricao_estadual"},
}

var dimensionAddressFields = []dimensionField{
	{key: "endereco", column: "endereco_empresa_logradouro"},
	{key: "numero", column: "endereco_empresa_numero"},
	{key: "complemento", column: "endereco_empresa_complemento"},
	{key: "bairro", column: "endereco_empresa_bairro"},
	{key: "municipio", column: "endereco_empresa_municipio"},
	{key: "uf", column: "endereco_empresa_uf"},
	{key: "cep", column: "endereco_empresa_cep"},
	{key: "pais", column: "endereco_empresa_pais"},
}

var dimensionAddressKnown = map[string]bool{"numero": true, "complemento": true, "uf": true, "endereco": true, "municipio": true, "cep": true, "pais": true, "bairro": true}

func dimensionMapAccountInfo(raw json.RawMessage) (*dimensionRow, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, dimensionAccountInfoKnown) {
		res.add(key)
	}
	row := dimensionNewRow("account_info", 0, false)
	for _, field := range dimensionAccountInfoFields {
		text, _ := optString(object, &res, "", field.key)
		row.setText(field.column, text)
	}
	address, _ := optObj(object, &res, "", "enderecoEmpresa")
	for _, key := range unknownTop(address, dimensionAddressKnown) {
		res.add("enderecoEmpresa." + key)
	}
	for _, field := range dimensionAddressFields {
		text, _ := optString(address, &res, "enderecoEmpresa.", field.key)
		row.setText(field.column, text)
	}
	regime, ok := optInt(object, &res, "", "regimeTributario")
	if ok {
		if err := checkIntEnum("regimeTributario", *regime, map[int64]bool{1: true, 2: true, 3: true, 4: true}); err != nil {
			return nil, res, err
		}
	}
	row.setInt("regime_tributario", regime)
	return row, res.finish(), nil
}

// WriteDimensionAccountInfo writes the GET /info object for one account; each call replaces the account's singleton row.
func WriteDimensionAccountInfo(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if err := dimensionRequireAccount(accountID); err != nil {
		return Result{}, err
	}
	row, res, err := dimensionMapAccountInfo(item)
	if err != nil {
		return res, err
	}
	err = dimensionWriteTx(ctx, db, accountID, now, func(tx *sql.Tx, nowStr string) error {
		return dimensionUpsertAccountInfo(ctx, tx, accountID, row, nowStr)
	})
	return res, err
}
