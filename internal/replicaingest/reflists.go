package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// refListTableSpec lists the mapped columns of one reference table in stable
// order. hasDetail marks tables with the detail enrichment columns, which a
// list write fills through list_seen_at without touching detail_state.
type refListTableSpec struct {
	columns   []string
	hasDetail bool
}

// refListTables covers the reference tables that have a list endpoint.
// payment_means, operation_natures, carriers, freight_methods and
// sales_channels have no endpoint of their own and get no writer here.
var refListTables = map[string]refListTableSpec{
	"price_lists": {
		columns:   []string{"descricao", "acrescimo_desconto"},
		hasDetail: true,
	},
	"payment_methods": {
		columns:   []string{"nome", "situacao"},
		hasDetail: true,
	},
	"receipt_methods": {
		columns:   []string{"nome", "situacao", "forma"},
		hasDetail: true,
	},
	"shipping_methods": {
		columns:   []string{"nome", "situacao", "tipo"},
		hasDetail: true,
	},
	"intermediaries": {
		columns:   []string{"nome", "cnpj", "canal_venda"},
		hasDetail: true,
	},
	"revenue_expense_categories": {
		columns: []string{"descricao", "grupo"},
	},
}

// refListSituacaoSet holds the documented situacao codes (1 habilitada,
// 2 desabilitada).
var refListSituacaoSet = map[string]bool{"1": true, "2": true}

// refListShippingTipoSet holds the documented GET /formas-envio tipo codes,
// 0 through 35.
var refListShippingTipoSet = func() map[string]bool {
	codes := map[string]bool{}
	for code := 0; code <= 35; code++ {
		codes[strconv.Itoa(code)] = true
	}
	return codes
}()

// refListFormaSet holds the documented GET /formas-recebimento forma codes.
var refListFormaSet = map[int64]bool{
	0: true, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true,
	8: true, 9: true, 10: true, 11: true, 12: true, 13: true, 14: true, 15: true,
	18: true, 23: true, 24: true,
}

// refListSetReal stores a REAL value. acrescimoDesconto is an adjustment
// factor, not money, so it is not converted to cents.
func refListSetReal(row *RegistryRow, column string, value *float64) {
	row.values[column] = value
	row.Present[column] = true
}

// refListEnumField reads a string enum that the swagger types as string but
// lists with integer members. A JSON string or integer is accepted and stored
// as TEXT; a value outside allowed rejects the record.
func refListEnumField(object rawObj, res *Result, row *RegistryRow, key, column string, allowed map[string]bool) error {
	raw, ok := object[key]
	if !ok || isNull(raw) {
		return nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		var number int64
		if numberErr := json.Unmarshal(raw, &number); numberErr != nil {
			res.add(key)
			return nil
		}
		text = strconv.FormatInt(number, 10)
	}
	if err := checkEnum(key, text, allowed); err != nil {
		return err
	}
	row.setText(column, &text)
	return nil
}

// refListIntEnumField reads an integer enum column and rejects a value outside
// allowed.
func refListIntEnumField(object rawObj, res *Result, row *RegistryRow, key, column string, allowed map[int64]bool) error {
	value, ok := optInt(object, res, "", key)
	if !ok {
		return nil
	}
	if err := checkIntEnum(key, *value, allowed); err != nil {
		return err
	}
	row.setInt(column, value)
	return nil
}

// refListMapItem maps one list item. The id is required, unknown keys are
// reported as skipped, and fill maps the carried fields.
func refListMapItem(table string, raw json.RawMessage, known map[string]bool, fill func(object rawObj, res *Result, row *RegistryRow) error) (*RegistryItem, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, known) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: %s list item without id", table)
	}
	row := newRegistryRow(table, *id)
	if err := fill(object, &res, row); err != nil {
		return nil, res, err
	}
	return &RegistryItem{Row: row}, res.finish(), nil
}

// refListMapPriceList maps one GET /listas-precos list item.
func refListMapPriceList(raw json.RawMessage) (*RegistryItem, Result, error) {
	known := map[string]bool{"id": true, "descricao": true, "acrescimoDesconto": true}
	return refListMapItem("price_lists", raw, known, func(object rawObj, res *Result, row *RegistryRow) error {
		if text, ok := optString(object, res, "", "descricao"); ok {
			row.setText("descricao", text)
		}
		if factor, ok := optQty(object, res, "", "acrescimoDesconto"); ok {
			refListSetReal(row, "acrescimo_desconto", factor)
		}
		return nil
	})
}

// refListMapPaymentMethod maps one GET /formas-pagamento list item.
func refListMapPaymentMethod(raw json.RawMessage) (*RegistryItem, Result, error) {
	known := map[string]bool{"id": true, "nome": true, "situacao": true}
	return refListMapItem("payment_methods", raw, known, func(object rawObj, res *Result, row *RegistryRow) error {
		if text, ok := optString(object, res, "", "nome"); ok {
			row.setText("nome", text)
		}
		return refListEnumField(object, res, row, "situacao", "situacao", refListSituacaoSet)
	})
}

// refListMapReceiptMethod maps one GET /formas-recebimento list item.
func refListMapReceiptMethod(raw json.RawMessage) (*RegistryItem, Result, error) {
	known := map[string]bool{"id": true, "nome": true, "situacao": true, "forma": true}
	return refListMapItem("receipt_methods", raw, known, func(object rawObj, res *Result, row *RegistryRow) error {
		if text, ok := optString(object, res, "", "nome"); ok {
			row.setText("nome", text)
		}
		if err := refListEnumField(object, res, row, "situacao", "situacao", refListSituacaoSet); err != nil {
			return err
		}
		return refListIntEnumField(object, res, row, "forma", "forma", refListFormaSet)
	})
}

// refListMapShippingMethod maps one GET /formas-envio list item. The
// gatewayLogistico object names shipping_gateways, which has no entry in
// stubTextCols, so no stub can be created and gateway_id is not written; the
// field is reported as skipped.
func refListMapShippingMethod(raw json.RawMessage) (*RegistryItem, Result, error) {
	known := map[string]bool{"id": true, "nome": true, "situacao": true, "tipo": true, "gatewayLogistico": true}
	return refListMapItem("shipping_methods", raw, known, func(object rawObj, res *Result, row *RegistryRow) error {
		if text, ok := optString(object, res, "", "nome"); ok {
			row.setText("nome", text)
		}
		if err := refListEnumField(object, res, row, "situacao", "situacao", refListSituacaoSet); err != nil {
			return err
		}
		if err := refListEnumField(object, res, row, "tipo", "tipo", refListShippingTipoSet); err != nil {
			return err
		}
		if !isNull(object["gatewayLogistico"]) {
			res.add("gatewayLogistico")
		}
		return nil
	})
}

// refListMapIntermediary maps one GET /intermediadores list item.
func refListMapIntermediary(raw json.RawMessage) (*RegistryItem, Result, error) {
	known := map[string]bool{"id": true, "nome": true, "cnpj": true, "canalVenda": true}
	return refListMapItem("intermediaries", raw, known, func(object rawObj, res *Result, row *RegistryRow) error {
		if text, ok := optString(object, res, "", "nome"); ok {
			row.setText("nome", text)
		}
		if text, ok := optString(object, res, "", "cnpj"); ok {
			row.setText("cnpj", text)
		}
		if text, ok := optString(object, res, "", "canalVenda"); ok {
			row.setText("canal_venda", text)
		}
		return nil
	})
}

// refListMapRevenueCategory maps one GET /categorias-receita-despesa list item.
func refListMapRevenueCategory(raw json.RawMessage) (*RegistryItem, Result, error) {
	known := map[string]bool{"id": true, "descricao": true, "grupo": true}
	return refListMapItem("revenue_expense_categories", raw, known, func(object rawObj, res *Result, row *RegistryRow) error {
		if text, ok := optString(object, res, "", "descricao"); ok {
			row.setText("descricao", text)
		}
		if text, ok := optString(object, res, "", "grupo"); ok {
			row.setText("grupo", text)
		}
		return nil
	})
}

// refListUpsert upserts one reference row. Only the columns the payload
// carried are set, so a list write never writes NULL over a stored value.
// is_stub becomes 0 and, on tables with the detail columns, list_seen_at is
// set.
func refListUpsert(ctx context.Context, tx *sql.Tx, accountID, table string, row *RegistryRow, nowStr string) error {
	spec := refListTables[table]
	names := []string{"account_id", "id"}
	placeholders := []string{"?", "?"}
	args := []any{accountID, row.ID}
	var sets []string
	for _, column := range spec.columns {
		if !row.Present[column] {
			continue
		}
		names = append(names, column)
		placeholders = append(placeholders, "?")
		args = append(args, row.value(column))
		sets = append(sets, column+" = excluded."+column)
	}
	names = append(names, "synced_at", "is_stub")
	placeholders = append(placeholders, "?", "0")
	args = append(args, nowStr)
	if spec.hasDetail {
		names = append(names, "list_seen_at")
		placeholders = append(placeholders, "?")
		args = append(args, nowStr)
		sets = append(sets, "list_seen_at = excluded.list_seen_at")
	}
	sets = append(sets, "synced_at = excluded.synced_at", "is_stub = 0")
	query := fmt.Sprintf("INSERT INTO %s(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		table, strings.Join(names, ", "), strings.Join(placeholders, ", "), strings.Join(sets, ", "))
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert %s %d: %w", table, row.ID, err)
	}
	return nil
}

// refListWriteItem maps one list item, then writes its stubs and row in one
// transaction. A mapping error returns before any write, so a rejected
// record leaves no row.
func refListWriteItem(ctx context.Context, db *sql.DB, accountID, table string, mapFn func(json.RawMessage) (*RegistryItem, Result, error), item json.RawMessage, now time.Time) (result Result, err error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, result, err := mapFn(item)
	if err != nil {
		return result, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return result, err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("replicaingest: rollback %s: %w", table, rollbackErr))
		}
	}()
	if err := ensureStubs(ctx, tx, accountID, mapped.Stubs, nowStr); err != nil {
		return result, err
	}
	if err := refListUpsert(ctx, tx, accountID, table, mapped.Row, nowStr); err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, fmt.Errorf("replicaingest: commit %s: %w", table, err)
	}
	return result, nil
}

// refListWritePriceList writes one GET /listas-precos list item.
func refListWritePriceList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "price_lists", refListMapPriceList, item, now)
}

// refListWritePaymentMethod writes one GET /formas-pagamento list item.
func refListWritePaymentMethod(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "payment_methods", refListMapPaymentMethod, item, now)
}

// refListWriteReceiptMethod writes one GET /formas-recebimento list item.
func refListWriteReceiptMethod(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "receipt_methods", refListMapReceiptMethod, item, now)
}

// refListWriteShippingMethod writes one GET /formas-envio list item.
func refListWriteShippingMethod(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "shipping_methods", refListMapShippingMethod, item, now)
}

// refListWriteIntermediary writes one GET /intermediadores list item.
func refListWriteIntermediary(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "intermediaries", refListMapIntermediary, item, now)
}

// refListWriteRevenueCategory writes one GET /categorias-receita-despesa list item.
func refListWriteRevenueCategory(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "revenue_expense_categories", refListMapRevenueCategory, item, now)
}
