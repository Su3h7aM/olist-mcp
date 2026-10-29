package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

type cashRecord struct {
	id       int64
	values   map[string]any
	stubs    []Stub
	children map[string][]map[string]any
}

func cashMap(raw json.RawMessage, statement, detail bool) (*cashRecord, Result, error) {
	var result Result
	object, err := asObject(raw)
	if err != nil {
		return nil, result, err
	}
	id, valid := optInt(object, &result, "", "id")
	if !valid {
		return nil, result, fmt.Errorf("replicaingest: cash record id required")
	}
	record := &cashRecord{id: *id, values: map[string]any{}, children: map[string][]map[string]any{}}
	known := map[string]bool{"id": true, "data": true, "conta": true}
	fields := map[string]string{"data": "time"}
	if statement {
		fields["arquivo"] = "string"
		if !detail {
			fields["totalLancamentos"] = "int"
			fields["totalLancamentosConciliados"] = "int"
		}
	} else {
		fields["historico"] = "string"
		fields["dataCompetencia"] = "string"
		fields["valor"] = "money"
		fields["tipo"] = "enum"
		known["contato"] = true
		if detail {
			known["categoria"] = true
		}
	}
	columns := map[string]string{"dataCompetencia": "data_competencia", "valor": "valor_cents", "totalLancamentos": "total_lancamentos", "totalLancamentosConciliados": "total_lancamentos_conciliados"}
	for key, kind := range fields {
		known[key] = true
		column := columns[key]
		if column == "" {
			column = key
		}
		var value any
		var present bool
		switch kind {
		case "time":
			value, present = optTime(object, &result, "", key)
		case "string":
			value, present = optString(object, &result, "", key)
		case "int":
			value, present = optInt(object, &result, "", key)
		case "money":
			value, present = optMoney(object, &result, "", key)
			if !present {
				result.add(key)
				if _, exists := object[key]; exists {
					record.values[column] = nil
				}
			}
		case "enum":
			var text *string
			text, present = optString(object, &result, "", key)
			if present {
				if err = checkEnum(key, *text, map[string]bool{"D": true, "C": true, "S": true}); err != nil {
					return nil, result.finish(), err
				}
				value = text
			}
		}
		if present {
			record.values[column] = value
		}
	}
	cashReference(object, "conta", "financial_accounts", "conta_id", "", record, &result)
	if !statement {
		cashReference(object, "contato", "contacts", "contato_id", "", record, &result)
		if detail {
			cashReference(object, "categoria", "revenue_expense_categories", "categoria_id", "", record, &result)
		}
	}
	if detail {
		if statement {
			known["movimentacoes"] = true
			err = cashChildren(object, "movimentacoes", record, &result)
		} else {
			known["anexos"] = true
			known["marcadores"] = true
			err = cashChildren(object, "anexos", record, &result)
			if err == nil {
				err = cashChildren(object, "marcadores", record, &result)
			}
		}
		if err != nil {
			return nil, result.finish(), err
		}
	}
	for _, key := range unknownTop(object, known) {
		result.add(key)
	}
	return record, result.finish(), nil
}

func cashReference(object rawObj, key, table, column, prefix string, record *cashRecord, result *Result) {
	nested, valid := optObj(object, result, prefix, key)
	if !valid {
		return
	}
	id, valid := optInt(nested, result, prefix+key+".", "id")
	if !valid {
		return
	}
	if _, allowed := stubTextCols[table]; !allowed {
		result.add(prefix + key + ".id")
		return
	}
	record.values[column] = id
	stub := Stub{Table: table, ID: *id, Texts: map[string]string{}}
	if table == "contacts" {
		if name, valid := optString(nested, result, prefix+key+".", "nome"); valid {
			stub.Texts["nome"] = *name
		}
	}
	record.stubs = append(record.stubs, stub)
	for _, name := range unknownTop(nested, map[string]bool{"id": true, "nome": table == "contacts"}) {
		result.add(prefix + key + "." + name)
	}
}

func cashChildren(object rawObj, key string, record *cashRecord, result *Result) error {
	items, valid := optArray(object, result, "", key)
	if !valid {
		return nil
	}
	for position, raw := range items {
		child, err := asObject(raw)
		if err != nil {
			result.add(key)
			continue
		}
		values := map[string]any{}
		prefix := key + "."
		known := map[string]bool{}
		if key == "marcadores" {
			known["descricao"] = true
			values["position"] = position
			if value, valid := optString(child, result, prefix, "descricao"); valid {
				values["descricao"] = value
			}
		} else {
			known["id"] = true
			id, valid := optInt(child, result, prefix, "id")
			if !valid {
				result.add(prefix + "id")
				continue
			}
			if key == "anexos" {
				values["attachment_id"] = id
				known["url"] = true
				known["externo"] = true
				if value, valid := optString(child, result, prefix, "url"); valid {
					values["url"] = value
				}
				if value, valid := optBool(child, result, prefix, "externo"); valid {
					values["externo"] = value
				}
			} else {
				values["movement_id"] = id
				for _, field := range []string{"data", "historico", "valor", "tipo", "situacao", "contato", "categoria", "lancamentoCaixa"} {
					known[field] = true
				}
				if value, valid := optTime(child, result, prefix, "data"); valid {
					values["data"] = value
				}
				if value, valid := optString(child, result, prefix, "historico"); valid {
					values["historico"] = value
				}
				if value, valid := optMoney(child, result, prefix, "valor"); valid {
					values["valor_cents"] = value
				} else {
					result.add(prefix + "valor")
				}
				if value, valid := optString(child, result, prefix, "tipo"); valid {
					if err := checkEnum(prefix+"tipo", *value, map[string]bool{"D": true, "C": true, "S": true}); err != nil {
						return err
					}
					values["tipo"] = value
				}
				if value, valid := optInt(child, result, prefix, "situacao"); valid {
					if err := checkIntEnum(prefix+"situacao", *value, map[int64]bool{0: true, 1: true, 2: true, 3: true}); err != nil {
						return err
					}
					values["situacao"] = value
				}
				nested := &cashRecord{values: values}
				cashReference(child, "contato", "contacts", "contato_id", prefix, nested, result)
				cashReference(child, "categoria", "revenue_expense_categories", "categoria_id", prefix, nested, result)
				cashReference(child, "lancamentoCaixa", "cash_entries", "lancamento_caixa_id", prefix, nested, result)
				record.stubs = append(record.stubs, nested.stubs...)
			}
		}
		for _, name := range unknownTop(child, known) {
			result.add(prefix + name)
		}
		record.children[key] = append(record.children[key], values)
	}
	return nil
}

func cashWrite(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time, statement, detail bool) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	record, result, err := cashMap(raw, statement, detail)
	if err != nil {
		return result, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	timestamp := nowText(now)
	if err = ensureStubs(ctx, tx, accountID, record.stubs, timestamp); err != nil {
		return result, err
	}
	table := "cash_entries"
	if statement {
		table = "bank_statements"
	}
	columns := []string{"account_id", "id", "synced_at"}
	args := []any{accountID, record.id, timestamp}
	updates := []string{"synced_at=excluded.synced_at", "is_stub=0"}
	keys := make([]string, 0, len(record.values))
	for key := range record.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		columns = append(columns, key)
		args = append(args, record.values[key])
		updates = append(updates, key+"=excluded."+key)
	}
	if detail {
		columns = append(columns, "detail_state", "detail_synced_at")
		args = append(args, "detail", timestamp)
		updates = append(updates, "detail_state='detail'", "detail_synced_at=excluded.detail_synced_at")
	} else {
		columns = append(columns, "list_seen_at")
		args = append(args, timestamp)
		updates = append(updates, "list_seen_at=excluded.list_seen_at")
	}
	placeholders := make([]string, len(columns))
	for index := range placeholders {
		placeholders[index] = "?"
	}
	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON CONFLICT(account_id,id) DO UPDATE SET %s", table, strings.Join(columns, ","), strings.Join(placeholders, ","), strings.Join(updates, ","))
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return result, err
	}
	if detail {
		childTables := map[string]string{"anexos": "cash_attachments", "marcadores": "cash_markers"}
		parent := "entry_id"
		if statement {
			childTables = map[string]string{"movimentacoes": "statement_movements"}
			parent = "statement_id"
		}
		for key, childTable := range childTables {
			if err = deleteChildren(ctx, tx, accountID, childTable, parent, record.id); err != nil {
				return result, err
			}
			for _, child := range record.children[key] {
				columns = []string{"account_id", parent}
				args = []any{accountID, record.id}
				keys = keys[:0]
				for name := range child {
					keys = append(keys, name)
				}
				sort.Strings(keys)
				for _, name := range keys {
					columns = append(columns, name)
					args = append(args, child[name])
				}
				placeholders = make([]string, len(columns))
				for index := range placeholders {
					placeholders[index] = "?"
				}
				query = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", childTable, strings.Join(columns, ","), strings.Join(placeholders, ","))
				if _, err = tx.ExecContext(ctx, query, args...); err != nil {
					return result, err
				}
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

// WriteCashList writes one cash list record.
func WriteCashList(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	return cashWrite(ctx, db, accountID, raw, now, false, false)
}

// WriteCashDetail writes one cash detail record and its children.
func WriteCashDetail(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	return cashWrite(ctx, db, accountID, raw, now, false, true)
}

// WriteCashStatementList writes one bank statement list record.
func WriteCashStatementList(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	return cashWrite(ctx, db, accountID, raw, now, true, false)
}

// WriteCashStatementDetail writes one bank statement and its movements.
func WriteCashStatementDetail(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	return cashWrite(ctx, db, accountID, raw, now, true, true)
}
