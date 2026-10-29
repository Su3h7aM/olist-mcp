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

type crmField struct{ key, column, kind string }
type crmMapping struct {
	id      int64
	values  map[string]any
	stubs   []Stub
	actions []*crmMapping
	notes   []*crmMapping
}

func crmFields(object rawObj, prefix string, fields []crmField, values map[string]any, result *Result) error {
	known := map[string]bool{}
	for _, field := range fields {
		known[field.key] = true
		if _, present := object[field.key]; !present {
			continue
		}
		var value any
		switch field.kind {
		case "string":
			value, _ = optString(object, result, prefix, field.key)
		case "time":
			value, _ = optTime(object, result, prefix, field.key)
		case "int":
			value, _ = optInt(object, result, prefix, field.key)
		case "bool":
			value, _ = optBool(object, result, prefix, field.key)
		case "action", "person", "status":
			parsed, valid := optString(object, result, prefix, field.key)
			value = parsed
			allowed := map[string]bool{"D": true, "Q": true, "E": true, "N": true}
			if field.kind == "person" {
				allowed = contactTipoPessoaSet
			}
			if field.kind == "status" {
				allowed = contactStatusCrmSet
			}
			if valid {
				if err := checkEnum(prefix+field.key, *parsed, allowed); err != nil {
					return err
				}
			}
		}
		if field.column != "" {
			values[field.column] = value
		}
	}
	for _, key := range unknownTop(object, known) {
		result.add(prefix + key)
	}
	return nil
}

func crmNested(object rawObj, key, prefix, table, idcolumn string, fields []crmField, mapping *crmMapping, result *Result) error {
	raw, exists := object[key]
	if !exists {
		return nil
	}
	delete(object, key)
	if isNull(raw) {
		if idcolumn != "" {
			mapping.values[idcolumn] = nil
		}
		return nil
	}
	nested, err := asObject(raw)
	if err != nil {
		result.add(prefix + key)
		return nil
	}
	if idcolumn != "" {
		identifier, valid := optInt(nested, result, prefix+key+".", "id")
		delete(nested, "id")
		if valid {
			mapping.values[idcolumn] = identifier
			mapping.stubs = append(mapping.stubs, Stub{Table: table, ID: *identifier})
		} else {
			mapping.values[idcolumn] = nil
		}
	}
	return crmFields(nested, prefix+key+".", fields, mapping.values, result)
}

func crmMapCase(raw json.RawMessage, detail bool) (*crmMapping, Result, error) {
	var result Result
	object, err := asObject(raw)
	if err != nil {
		return nil, result, err
	}
	identifier, valid := optInt(object, &result, "", "id")
	if !valid || *identifier <= 0 {
		return nil, result, fmt.Errorf("replicaingest: CRM case id required")
	}
	delete(object, "id")
	mapping := &crmMapping{id: *identifier, values: map[string]any{}}
	clientFields := []crmField{{"nome", "cliente_nome", "string"}, {"codigo", "cliente_codigo", "string"}, {"cpfCnpj", "cliente_cpf_cnpj", "string"}, {"email", "cliente_email", "string"}, {"telefone", "cliente_telefone", "string"}, {"celular", "cliente_celular", "string"}, {"fantasia", "cliente_fantasia", "string"}, {"rg", "cliente_rg", "string"}, {"inscricaoEstadual", "cliente_inscricao_estadual", "string"}, {"statusCrm", "cliente_status_crm", "status"}, {"tipoPessoa", "cliente_tipo_pessoa", "person"}}
	if client, valid := optObj(object, &result, "", "cliente"); valid {
		for _, nested := range []struct {
			key    string
			fields []crmField
		}{
			{"endereco", []crmField{{"endereco", "cliente_endereco_logradouro", "string"}, {"numero", "cliente_endereco_numero", "string"}, {"complemento", "cliente_endereco_complemento", "string"}, {"bairro", "cliente_endereco_bairro", "string"}, {"municipio", "cliente_endereco_municipio", "string"}, {"uf", "cliente_endereco_uf", "string"}, {"cep", "cliente_endereco_cep", "string"}, {"pais", "cliente_endereco_pais", "string"}}},
			{"pessoaContato", []crmField{{"nome", "cliente_pessoa_nome", "string"}, {"email", "cliente_pessoa_email", "string"}, {"telefone", "cliente_pessoa_telefone", "string"}, {"ramal", "cliente_pessoa_ramal", "string"}, {"departamento", "cliente_pessoa_departamento", "string"}}},
		} {
			if err := crmNested(client, nested.key, "cliente.", "", "", nested.fields, mapping, &result); err != nil {
				return nil, result, err
			}
		}
		encoded, marshalErr := json.Marshal(client)
		if marshalErr != nil {
			return nil, result, marshalErr
		}
		object["cliente"] = encoded
	}
	if err := crmNested(object, "cliente", "", "contacts", "cliente_id", clientFields, mapping, &result); err != nil {
		return nil, result, err
	}
	if err := crmNested(object, "estagio", "", "crm_stages", "estagio_id", []crmField{{"descricao", "", "string"}}, mapping, &result); err != nil {
		return nil, result, err
	}
	if err := crmNested(object, "proximaAcao", "", "", "", []crmField{{"descricao", "proxima_acao_descricao", "string"}, {"data", "proxima_acao_data", "time"}, {"tipo", "proxima_acao_tipo", "action"}}, mapping, &result); err != nil {
		return nil, result, err
	}
	fields := []crmField{{"assunto", "assunto", "string"}, {"data", "data", "time"}, {"dataAtualizacao", "data_atualizacao", "time"}, {"arquivado", "arquivado", "bool"}, {"estrela", "estrela", "bool"}, {"totalAcoes", "total_acoes", "int"}, {"totalAnotacoes", "total_anotacoes", "int"}}
	if detail {
		for _, entry := range []struct{ key, kind string }{{"acoesRecentes", "action"}, {"anotacoesRecentes", "note"}} {
			if nested, exists := optObj(object, &result, "", entry.key); exists {
				items, _ := optArray(nested, &result, entry.key+".", "itens")
				for _, item := range items {
					child, childResult, childErr := crmMapChild(item, entry.kind)
					result.Skipped = append(result.Skipped, childResult.Skipped...)
					if childErr != nil {
						return nil, result, childErr
					}
					if entry.kind == "action" {
						mapping.actions = append(mapping.actions, child)
					} else {
						mapping.notes = append(mapping.notes, child)
					}
					mapping.stubs = append(mapping.stubs, child.stubs...)
				}
				for _, key := range unknownTop(nested, map[string]bool{"itens": true, "limit": true, "total": true}) {
					result.add(entry.key + "." + key)
				}
			}
			delete(object, entry.key)
		}
	}
	if err := crmFields(object, "", fields, mapping.values, &result); err != nil {
		return nil, result, err
	}
	return mapping, result.finish(), nil
}

func crmMapChild(raw json.RawMessage, kind string) (*crmMapping, Result, error) {
	var result Result
	object, err := asObject(raw)
	if err != nil {
		return nil, result, err
	}
	identifier, valid := optInt(object, &result, "", "id")
	if !valid || *identifier <= 0 {
		return nil, result, fmt.Errorf("replicaingest: CRM %s id required", kind)
	}
	delete(object, "id")
	mapping := &crmMapping{id: *identifier, values: map[string]any{}}
	fields := []crmField{{"data", "data", "time"}, {"anotacao", "anotacao", "string"}}
	refs := []struct{ key, column string }{{"usuario", "usuario_id"}}
	if kind == "action" {
		fields = []crmField{{"descricao", "descricao", "string"}, {"data", "data", "time"}, {"dataCriacao", "data_criacao", "time"}, {"dataConcluida", "data_concluida", "time"}, {"acaoConcluida", "acao_concluida", "bool"}, {"tipoData", "tipo_data", "action"}}
		refs = []struct{ key, column string }{{"idUsuario", "usuario_id"}, {"idUsuarioResponsavel", "responsavel_id"}}
		for _, key := range []string{"idContato", "idAssunto"} {
			if _, exists := object[key]; exists {
				result.add(key)
				delete(object, key)
			}
		}
	}
	for _, ref := range refs {
		if err := crmNested(object, ref.key, "", "users", ref.column, []crmField{{"nome", "", "string"}}, mapping, &result); err != nil {
			return nil, result, err
		}
	}
	if err := crmFields(object, "", fields, mapping.values, &result); err != nil {
		return nil, result, err
	}
	return mapping, result.finish(), nil
}

func crmUpsert(ctx context.Context, tx *sql.Tx, table string, keys map[string]any, values map[string]any) error {
	columns := make([]string, 0, len(keys)+len(values))
	for column := range keys {
		columns = append(columns, column)
	}
	sort.Strings(columns)
	keycols := append([]string{}, columns...)
	others := make([]string, 0, len(values))
	for column := range values {
		others = append(others, column)
	}
	sort.Strings(others)
	columns = append(columns, others...)
	args := make([]any, 0, len(columns))
	marks := make([]string, 0, len(columns))
	updates := make([]string, 0, len(others))
	for _, column := range columns {
		if value, ok := keys[column]; ok {
			args = append(args, value)
		} else {
			args = append(args, values[column])
			updates = append(updates, column+"=excluded."+column)
		}
		marks = append(marks, "?")
	}
	conflict := "DO NOTHING"
	if len(updates) > 0 {
		conflict = "DO UPDATE SET " + strings.Join(updates, ",")
	}
	query := fmt.Sprintf("INSERT INTO %s(%s) VALUES(%s) ON CONFLICT(%s) %s", table, strings.Join(columns, ","), strings.Join(marks, ","), strings.Join(keycols, ","), conflict)
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: CRM upsert %s: %w", table, err)
	}
	return nil
}

func crmWrite(ctx context.Context, db *sql.DB, account string, caseID int64, raw json.RawMessage, now time.Time, kind string, detail bool) (Result, error) {
	var result Result
	if account == "" {
		return result, fmt.Errorf("replicaingest: account id required")
	}
	var mapping *crmMapping
	var err error
	if kind == "case" {
		mapping, result, err = crmMapCase(raw, detail)
	} else {
		if caseID <= 0 {
			return result, fmt.Errorf("replicaingest: case id required")
		}
		if kind == "action" {
			object, parseErr := asObject(raw)
			if parseErr != nil {
				return result, parseErr
			}
			if _, present := object["idAssunto"]; present && !isNull(object["idAssunto"]) {
				identifier, valid := optInt(object, &result, "", "idAssunto")
				if !valid || *identifier != caseID {
					return result, fmt.Errorf("replicaingest: CRM action case mismatch")
				}
			}
		}
		mapping, result, err = crmMapChild(raw, kind)
	}
	if err != nil {
		return result, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	stamp := nowText(now)
	if err = ensureStubs(ctx, tx, account, mapping.stubs, stamp); err != nil {
		return result, err
	}
	table := "crm_cases"
	keys := map[string]any{"account_id": account, "id": mapping.id}
	if kind != "case" {
		table = "crm_actions"
		key := "action_id"
		if kind == "note" {
			table = "crm_notes"
			key = "note_id"
		}
		keys = map[string]any{"account_id": account, "case_id": caseID, key: mapping.id}
	}
	if kind != "note" {
		if detail {
			mapping.values["detail_state"] = "detail"
			mapping.values["detail_synced_at"] = stamp
		} else {
			mapping.values["list_seen_at"] = stamp
		}
	}
	if kind == "case" {
		mapping.values["synced_at"] = stamp
		mapping.values["is_stub"] = 0
	}
	if err = crmUpsert(ctx, tx, table, keys, mapping.values); err != nil {
		return result, err
	}
	for _, child := range mapping.actions {
		child.values["list_seen_at"] = stamp
		if err = crmUpsert(ctx, tx, "crm_actions", map[string]any{"account_id": account, "case_id": mapping.id, "action_id": child.id}, child.values); err != nil {
			return result, err
		}
	}
	for _, child := range mapping.notes {
		if err = crmUpsert(ctx, tx, "crm_notes", map[string]any{"account_id": account, "case_id": mapping.id, "note_id": child.id}, child.values); err != nil {
			return result, err
		}
	}
	if err = tx.Commit(); err != nil {
		return result, fmt.Errorf("replicaingest: commit CRM: %w", err)
	}
	return result, nil
}

// WriteCRMCaseList writes a CRM case list item.
func WriteCRMCaseList(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return crmWrite(ctx, db, account, 0, raw, now, "case", false)
}

// WriteCRMCaseDetail writes a CRM case detail.
func WriteCRMCaseDetail(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return crmWrite(ctx, db, account, 0, raw, now, "case", true)
}

// WriteCRMActionList writes a CRM action list item.
func WriteCRMActionList(ctx context.Context, db *sql.DB, account string, caseID int64, raw json.RawMessage, now time.Time) (Result, error) {
	return crmWrite(ctx, db, account, caseID, raw, now, "action", false)
}

// WriteCRMActionDetail writes a CRM action detail.
func WriteCRMActionDetail(ctx context.Context, db *sql.DB, account string, caseID int64, raw json.RawMessage, now time.Time) (Result, error) {
	return crmWrite(ctx, db, account, caseID, raw, now, "action", true)
}

// WriteCRMNote writes a CRM note list item.
func WriteCRMNote(ctx context.Context, db *sql.DB, account string, caseID int64, raw json.RawMessage, now time.Time) (Result, error) {
	return crmWrite(ctx, db, account, caseID, raw, now, "note", false)
}

// WriteCRMMarkers replaces the markers returned for a CRM case.
func WriteCRMMarkers(ctx context.Context, db *sql.DB, account string, caseID int64, items []json.RawMessage, now time.Time) (Result, error) {
	var result Result
	if account == "" || caseID <= 0 {
		return result, fmt.Errorf("replicaingest: account and case id required")
	}
	markers := make([]map[string]any, 0, len(items))
	for _, item := range items {
		object, err := asObject(item)
		if err != nil {
			return result, err
		}
		values := map[string]any{}
		if err := crmFields(object, "", []crmField{{"descricao", "descricao", "string"}, {"cor", "cor", "string"}}, values, &result); err != nil {
			return result, err
		}
		markers = append(markers, values)
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRowContext(ctx, "SELECT 1 FROM crm_cases WHERE account_id=? AND id=?", account, caseID).Scan(&exists); err != nil {
		return result, fmt.Errorf("replicaingest: CRM case not found: %w", err)
	}
	if err = deleteChildren(ctx, tx, account, "crm_case_markers", "case_id", caseID); err != nil {
		return result, err
	}
	for position, marker := range markers {
		if err = crmUpsert(ctx, tx, "crm_case_markers", map[string]any{"account_id": account, "case_id": caseID, "position": position}, marker); err != nil {
			return result, err
		}
	}
	if err = tx.Commit(); err != nil {
		return result, fmt.Errorf("replicaingest: commit CRM markers: %w", err)
	}
	return result.finish(), nil
}
