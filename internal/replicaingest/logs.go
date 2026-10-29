package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replica"
)

type logsMovement struct {
	ID                 int64
	ProductID          int64
	DepositID          *int64
	MovementType       *string
	Quantity           *float64
	UnitCostCents      *int64
	OccurredAt         *string
	OriginCode         *string
	OriginLabel        *string
	OriginDocumentType *string
	OriginDocumentID   *int64
	Note               *string
	UserName           *string
}

type logsChange struct {
	LogID           int64
	Action          *string
	DataHora        *string
	DescricaoOrigem *string
	Origem          *string
	NomeUsuario     *string
}

var logsMovementKnown = map[string]bool{
	"data": true, "id": true, "idDeposito": true, "idOrigem": true, "idProduto": true, "objOrigem": true, "observacao": true, "origem": true, "origemDescricao": true, "preco": true, "quantidade": true, "tipo": true, "usuario": true,
}

var logsChangeKnown = map[string]bool{
	"acao": true, "dataHora": true, "descricaoOrigem": true, "id": true, "nomeUsuario": true, "origem": true,
}

var logsMovementTipoSet = map[string]bool{"B": true, "E": true, "S": true}

func logsMapMovement(rawItem json.RawMessage) (*logsMovement, []Stub, Result, error) {
	var res Result
	var stubs []Stub
	object, err := asObject(rawItem)
	if err != nil {
		return nil, nil, res, err
	}
	for _, key := range unknownTop(object, logsMovementKnown) {
		res.add(key)
	}
	ident, ok := optID(object, &res, "", "id")
	if !ok {
		res.add("id")
		return nil, nil, res, fmt.Errorf("replicaingest: stock movement without id")
	}
	product, ok := optID(object, &res, "", "idProduto")
	if !ok {
		res.add("idProduto")
		return nil, nil, res, fmt.Errorf("replicaingest: stock movement without idProduto")
	}
	mapped := &logsMovement{ID: *ident, ProductID: *product}
	stubs = append(stubs, Stub{Table: "products", ID: *product})
	if tipo, ok := optString(object, &res, "", "tipo"); ok {
		if err := checkEnum("tipo", *tipo, logsMovementTipoSet); err != nil {
			return nil, nil, res, err
		}
		mapped.MovementType = tipo
	} else {
		res.add("tipo")
	}
	if quantidade, ok := optQty(object, &res, "", "quantidade"); ok {
		mapped.Quantity = quantidade
	} else {
		res.add("quantidade")
	}
	if preco, ok := optMoney(object, &res, "", "preco"); ok {
		mapped.UnitCostCents = preco
	} else {
		res.add("preco")
	}
	if ocorrido, ok := optTime(object, &res, "", "data"); ok {
		mapped.OccurredAt = ocorrido
	} else {
		res.add("data")
	}
	if deposito, ok := optID(object, &res, "", "idDeposito"); ok {
		if _, present := stubTextCols["deposits"]; present {
			mapped.DepositID = deposito
			stubs = append(stubs, Stub{Table: "deposits", ID: *deposito})
		} else {
			res.add("idDeposito")
		}
	}
	if codigo, ok := optString(object, &res, "", "origem"); ok {
		mapped.OriginCode = codigo
	}
	if rotulo, ok := optString(object, &res, "", "origemDescricao"); ok {
		mapped.OriginLabel = rotulo
	}
	if documento, ok := optString(object, &res, "", "objOrigem"); ok {
		mapped.OriginDocumentType = documento
	}
	if origemID, ok := optInt(object, &res, "", "idOrigem"); ok {
		mapped.OriginDocumentID = origemID
	}
	if nota, ok := optString(object, &res, "", "observacao"); ok {
		mapped.Note = nota
	}
	if usuario, ok := optString(object, &res, "", "usuario"); ok {
		mapped.UserName = usuario
	}
	return mapped, stubs, res.finish(), nil
}

func logsMapChange(rawItem json.RawMessage) (*logsChange, Result, bool, error) {
	var res Result
	object, err := asObject(rawItem)
	if err != nil {
		return nil, res, false, err
	}
	for _, key := range unknownTop(object, logsChangeKnown) {
		res.add(key)
	}
	ident, ok := optID(object, &res, "", "id")
	if !ok {
		res.add("id")
		return nil, res.finish(), false, fmt.Errorf("replicaingest: product change without id")
	}
	mapped := &logsChange{LogID: *ident}
	if acao, ok := optString(object, &res, "", "acao"); ok {
		mapped.Action = acao
	}
	if stamp, ok := optString(object, &res, "", "dataHora"); ok && *stamp != "" {
		parsed, err := replica.ParseTimestamp(*stamp)
		if err != nil {
			res.add("dataHora")
			return nil, res.finish(), true, nil
		}
		if parsed != "" {
			mapped.DataHora = &parsed
		}
	}
	if descricao, ok := optString(object, &res, "", "descricaoOrigem"); ok {
		mapped.DescricaoOrigem = descricao
	}
	if origem, ok := optString(object, &res, "", "origem"); ok {
		mapped.Origem = origem
	}
	if usuario, ok := optString(object, &res, "", "nomeUsuario"); ok {
		mapped.NomeUsuario = usuario
	}
	return mapped, res.finish(), false, nil
}

func logsUpsertMovement(ctx context.Context, tx *sql.Tx, accountID string, mapped *logsMovement, nowStr string) error {
	query := `INSERT INTO stock_movement(account_id, id, product_id, deposit_id, movement_type, quantity, unit_cost_cents, occurred_at, origin_code, origin_label, origin_document_type, origin_document_id, note, user_name, synced_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(account_id, id) DO UPDATE SET product_id = excluded.product_id, deposit_id = excluded.deposit_id, movement_type = excluded.movement_type, quantity = excluded.quantity, unit_cost_cents = excluded.unit_cost_cents, occurred_at = excluded.occurred_at, origin_code = excluded.origin_code, origin_label = excluded.origin_label, origin_document_type = excluded.origin_document_type, origin_document_id = excluded.origin_document_id, note = excluded.note, user_name = excluded.user_name, synced_at = excluded.synced_at`
	if _, err := tx.ExecContext(ctx, query, accountID, mapped.ID, mapped.ProductID, mapped.DepositID, mapped.MovementType, mapped.Quantity, mapped.UnitCostCents, mapped.OccurredAt, mapped.OriginCode, mapped.OriginLabel, mapped.OriginDocumentType, mapped.OriginDocumentID, mapped.Note, mapped.UserName, nowStr); err != nil {
		return fmt.Errorf("replicaingest: upsert stock movement %d: %w", mapped.ID, err)
	}
	return nil
}

func logsUpsertChange(ctx context.Context, tx *sql.Tx, accountID string, productID int64, mapped *logsChange) error {
	query := `INSERT INTO product_change_logs(account_id, product_id, log_id, acao, data_hora, descricao_origem, origem, nome_usuario) VALUES(?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(account_id, product_id, log_id) DO UPDATE SET acao = excluded.acao, data_hora = excluded.data_hora, descricao_origem = excluded.descricao_origem, origem = excluded.origem, nome_usuario = excluded.nome_usuario`
	if _, err := tx.ExecContext(ctx, query, accountID, productID, mapped.LogID, mapped.Action, mapped.DataHora, mapped.DescricaoOrigem, mapped.Origem, mapped.NomeUsuario); err != nil {
		return fmt.Errorf("replicaingest: upsert product change %d: %w", mapped.LogID, err)
	}
	return nil
}

// MapLogsStockMovement maps one LogMovimentacaoEstoqueResponseModel item without writing it.
func MapLogsStockMovement(rawItem json.RawMessage) (*logsMovement, []Stub, Result, error) {
	return logsMapMovement(rawItem)
}

// MapLogsProductChange maps one LogAlteracaoProdutoResponseModel item without writing it.
func MapLogsProductChange(rawItem json.RawMessage) (*logsChange, Result, error) {
	mapped, res, _, err := logsMapChange(rawItem)
	return mapped, res, err
}

// WriteLogsStockMovements writes one page of GET /estoque/{idProduto}/logs-movimentacao items idempotently.
func WriteLogsStockMovements(ctx context.Context, db *sql.DB, accountID string, items []json.RawMessage, now time.Time) (Result, error) {
	var res Result
	if accountID == "" {
		return res, fmt.Errorf("replicaingest: account id required")
	}
	mappedMoves := make([]*logsMovement, 0, len(items))
	var stubs []Stub
	for _, rawItem := range items {
		mapped, itemStubs, itemRes, err := logsMapMovement(rawItem)
		res.Skipped = append(res.Skipped, itemRes.Skipped...)
		if err != nil {
			return res.finish(), err
		}
		mappedMoves = append(mappedMoves, mapped)
		stubs = append(stubs, itemStubs...)
	}
	res = res.finish()
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, stubs, nowStr); err != nil {
		return res, err
	}
	for _, mapped := range mappedMoves {
		if err := logsUpsertMovement(ctx, tx, accountID, mapped, nowStr); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit stock movements: %w", err)
	}
	return res, nil
}

// WriteLogsProductChanges writes one page of GET /produtos/{idProduto}/logs-alteracao items idempotently.
func WriteLogsProductChanges(ctx context.Context, db *sql.DB, accountID string, productID int64, items []json.RawMessage, now time.Time) (Result, error) {
	var res Result
	if accountID == "" {
		return res, fmt.Errorf("replicaingest: account id required")
	}
	if productID == 0 {
		return res, fmt.Errorf("replicaingest: product id required")
	}
	mappedChanges := make([]*logsChange, 0, len(items))
	for _, rawItem := range items {
		mapped, itemRes, skip, err := logsMapChange(rawItem)
		res.Skipped = append(res.Skipped, itemRes.Skipped...)
		if err != nil {
			return res.finish(), err
		}
		if skip {
			continue
		}
		mappedChanges = append(mappedChanges, mapped)
	}
	res = res.finish()
	sort.SliceStable(mappedChanges, func(first, second int) bool {
		return mappedChanges[first].LogID < mappedChanges[second].LogID
	})
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := ensureStubs(ctx, tx, accountID, []Stub{{Table: "products", ID: productID}}, nowStr); err != nil {
		return res, err
	}
	for _, mapped := range mappedChanges {
		if err := logsUpsertChange(ctx, tx, accountID, productID, mapped); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit product changes: %w", err)
	}
	return res, nil
}
