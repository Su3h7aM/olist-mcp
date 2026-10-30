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

type quoteMapping struct {
	id       int64
	values   map[string]any
	stubs    []Stub
	children map[string][]map[string]any
}
type quoteField struct{ key, column, kind string }

func quoteFields(object rawObj, prefix string, fields []quoteField, values map[string]any, result *Result) error {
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
		case "qty":
			value, _ = optQty(object, result, prefix, field.key)
		case "money":
			parsed, valid := optMoney(object, result, prefix, field.key)
			value = parsed
			if !valid {
				result.add(prefix + field.key)
			}
		case "person":
			parsed, valid := optString(object, result, prefix, field.key)
			value = parsed
			if valid {
				if err := checkEnum(prefix+field.key, *parsed, map[string]bool{"J": true, "F": true, "E": true, "X": true}); err != nil {
					return err
				}
			}
		case "terms":
			parsed, valid := optString(object, result, prefix, field.key)
			value = parsed
			if valid {
				if err := checkEnum(prefix+field.key, *parsed, map[string]bool{"Nenhuma": true, "Parcelas": true, "Texto livre": true}); err != nil {
					return err
				}
			}
		}
		values[field.column] = value
	}
	for _, key := range unknownTop(object, known) {
		result.add(prefix + key)
	}
	return nil
}

func quoteMap(raw json.RawMessage, detail bool) (*quoteMapping, Result, error) {
	var result Result
	object, err := asObject(raw)
	if err != nil {
		return nil, result, err
	}
	identifier, valid := optInt(object, &result, "", "id")
	if !valid {
		return nil, result, fmt.Errorf("replicaingest: quote id required")
	}
	mapping := &quoteMapping{id: *identifier, values: map[string]any{}, children: map[string][]map[string]any{}}
	fields := []quoteField{{"id", "", "ignore"}, {"numeroProposta", "numero_proposta", "string"}, {"nomeModelo", "nome_modelo", "string"}, {"situacao", "situacao", "string"}, {"data", "data", "time"}, {"dataProximoContato", "data_proximo_contato", "time"}, {"valorTotal", "valor_total_cents", "money"}, {"contato", "", "ignore"}}
	if detail {
		fields = append(fields, quoteField{"observacao", "observacao", "string"}, quoteField{"introducao", "introducao", "string"}, quoteField{"valorSubtotal", "valor_subtotal_cents", "money"})
		for _, key := range []string{"assinatura", "listaPreco", "naturezaOperacao", "vendedor", "enderecoAlternativo", "transportador", "condicoesComerciais", "condicoesGerais", "itens", "extras"} {
			fields = append(fields, quoteField{key, "", "ignore"})
		}
	}
	if err := quoteFields(object, "", fields, mapping.values, &result); err != nil {
		return nil, result, err
	}
	delete(mapping.values, "")
	for _, ref := range []struct{ key, column, table string }{{"contato", "contato_id", "contacts"}, {"vendedor", "vendedor_id", "sellers"}, {"listaPreco", "lista_preco_id", "price_lists"}, {"naturezaOperacao", "natureza_operacao_id", "operation_natures"}} {
		if !detail && ref.key != "contato" {
			continue
		}
		nested, exists := optObj(object, &result, "", ref.key)
		if !exists {
			continue
		}
		quoteReference(nested, "id", ref.column, ref.table, ref.key+".", mapping, &result)
	}
	if detail {
		groups := []struct {
			key    string
			fields []quoteField
		}{
			{"assinatura", []quoteField{{"responsavel", "assinatura_responsavel", "string"}, {"saudacao", "assinatura_saudacao", "string"}}},
			{"enderecoAlternativo", []quoteField{{"bairro", "endereco_alternativo_bairro", "string"}, {"cep", "endereco_alternativo_cep", "string"}, {"complemento", "endereco_alternativo_complemento", "string"}, {"cpfCnpj", "endereco_alternativo_cpf_cnpj", "string"}, {"endereco", "endereco_alternativo_endereco", "string"}, {"enderecoNro", "endereco_alternativo_endereco_nro", "string"}, {"fone", "endereco_alternativo_fone", "string"}, {"idOrigem", "endereco_alternativo_id_origem", "int"}, {"ie", "endereco_alternativo_ie", "string"}, {"municipio", "endereco_alternativo_municipio", "string"}, {"nomeDestinatario", "endereco_alternativo_nome_destinatario", "string"}, {"tipo", "endereco_alternativo_tipo", "string"}, {"tipoPessoa", "endereco_alternativo_tipo_pessoa", "person"}, {"uf", "endereco_alternativo_uf", "string"}}},
			{"condicoesGerais", []quoteField{{"dataPrevistaEntrega", "condicoes_gerais_data_prevista_entrega", "time"}, {"descricaoPrazoEntrega", "condicoes_gerais_descricao_prazo_entrega", "string"}, {"validade", "condicoes_gerais_validade", "int"}}},
			{"extras", []quoteField{{"desconto", "extras_desconto_cents", "money"}, {"descricao", "extras_descricao", "string"}, {"frete", "extras_frete_cents", "money"}, {"pesoBruto", "extras_peso_bruto", "qty"}, {"pesoLiq", "extras_peso_liq", "qty"}, {"total", "extras_total_cents", "money"}}},
			{"condicoesComerciais", []quoteField{{"tipo", "condicoes_comerciais_tipo", "terms"}, {"textoLivre", "condicoes_comerciais_texto_livre", "string"}, {"parcelas", "", "ignore"}}},
		}
		for _, group := range groups {
			nested, exists := optObj(object, &result, "", group.key)
			if exists {
				if err := quoteFields(nested, group.key+".", group.fields, mapping.values, &result); err != nil {
					return nil, result, err
				}
				delete(mapping.values, "")
			}
		}
		if nested, exists := optObj(object, &result, "", "transportador"); exists {
			for _, ref := range []struct{ key, column, table string }{{"id", "transportador_id", "carriers"}, {"idFormaEnvio", "transportador_forma_envio_id", "shipping_methods"}, {"idFormaFrete", "transportador_forma_frete_id", "freight_methods"}} {
				quoteReference(nested, ref.key, ref.column, ref.table, "transportador.", mapping, &result)
			}
		}
		if terms, exists := optObj(object, &result, "", "condicoesComerciais"); exists {
			if parcels, exists := optObj(terms, &result, "condicoesComerciais.", "parcelas"); exists {
				for _, key := range unknownTop(parcels, map[string]bool{"condicao": true, "dias": true, "obs": true}) {
					result.add("condicoesComerciais.parcelas." + key)
				}
				if value, exists := optString(parcels, &result, "condicoesComerciais.parcelas.", "condicao"); exists {
					mapping.values["condicoes_comerciais_parcelas_condicao"] = value
				}
				for _, key := range []string{"dias", "obs"} {
					entries, _ := optArray(parcels, &result, "condicoesComerciais.parcelas.", key)
					for position, entry := range entries {
						var text string
						if err := json.Unmarshal(entry, &text); err != nil {
							result.add("condicoesComerciais.parcelas." + key)
							continue
						}
						mapping.children[key] = append(mapping.children[key], map[string]any{"position": position, "value": text})
					}
				}
			}
		}
		entries, _ := optArray(object, &result, "", "itens")
		for position, entry := range entries {
			item, err := asObject(entry)
			if err != nil {
				result.add("itens")
				continue
			}
			values := map[string]any{"position": position}
			err = quoteFields(item, "itens.", []quoteField{{"produto", "", "ignore"}, {"quantidade", "quantidade", "qty"}, {"valorUnitario", "valor_unitario_cents", "money"}, {"descrComplementarOrc", "descr_complementar", "string"}, {"prazoDisponibilidade", "prazo_disponibilidade", "int"}}, values, &result)
			if err != nil {
				return nil, result, err
			}
			delete(values, "")
			if product, exists := optObj(item, &result, "itens.", "produto"); exists {
				identifier, valid := optInt(product, &result, "itens.produto.", "id")
				if valid {
					values["product_id"] = identifier
					mapping.stubs = append(mapping.stubs, Stub{Table: "products", ID: *identifier})
				}
			}
			mapping.children["itens"] = append(mapping.children["itens"], values)
		}
	}
	return mapping, result.finish(), nil
}
func quoteReference(object rawObj, key, column, table, prefix string, mapping *quoteMapping, result *Result) {
	identifier, valid := optInt(object, result, prefix, key)
	if valid {
		mapping.values[column] = identifier
		mapping.stubs = append(mapping.stubs, Stub{Table: table, ID: *identifier})
	}
}

func quoteWrite(ctx context.Context, database *sql.DB, account string, raw json.RawMessage, now time.Time, table string, detail bool) (Result, error) {
	if account == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapping, result, err := quoteMap(raw, detail)
	if err != nil {
		return result, err
	}
	transaction, err := beginTx(ctx, database)
	if err != nil {
		return result, err
	}
	defer transaction.Rollback()
	timestamp := nowText(now)
	if err = ensureStubs(ctx, transaction, account, mapping.stubs, timestamp); err != nil {
		return result, err
	}
	columns := []string{"account_id", "id", "synced_at", "is_stub"}
	arguments := []any{account, mapping.id, timestamp, 0}
	updates := []string{"synced_at=excluded.synced_at", "is_stub=0"}
	keys := make([]string, 0, len(mapping.values))
	for key := range mapping.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		columns = append(columns, key)
		arguments = append(arguments, mapping.values[key])
		updates = append(updates, key+"=excluded."+key)
	}
	if table == "quotes" {
		if detail {
			columns = append(columns, "detail_state", "detail_synced_at")
			arguments = append(arguments, "detail", timestamp)
			updates = append(updates, "detail_state=excluded.detail_state", "detail_synced_at=excluded.detail_synced_at")
		} else {
			columns = append(columns, "list_seen_at")
			arguments = append(arguments, timestamp)
			updates = append(updates, "list_seen_at=excluded.list_seen_at")
		}
	}
	placeholders := make([]string, len(columns))
	for index := range placeholders {
		placeholders[index] = "?"
	}
	query := fmt.Sprintf("INSERT INTO %s(%s) VALUES(%s) ON CONFLICT(account_id,id) DO UPDATE SET %s", table, strings.Join(columns, ","), strings.Join(placeholders, ","), strings.Join(updates, ","))
	if _, err = transaction.ExecContext(ctx, query, arguments...); err != nil {
		return result, err
	}
	if detail {
		parent := "quote_id"
		prefix := "quote"
		if table == "quote_templates" {
			parent = "template_id"
			prefix = "quote_template"
		}
		for _, child := range []struct{ key, table, value string }{{"itens", prefix + "_items", ""}, {"dias", prefix + "_payment_days", "dia"}, {"obs", prefix + "_payment_notes", "obs"}} {
			if err = deleteChildren(ctx, transaction, account, child.table, parent, mapping.id); err != nil {
				return result, err
			}
			for _, row := range mapping.children[child.key] {
				if child.key == "itens" {
					query = fmt.Sprintf("INSERT INTO %s(account_id,%s,position,product_id,quantidade,valor_unitario_cents,descr_complementar,prazo_disponibilidade) VALUES(?,?,?,?,?,?,?,?)", child.table, parent)
					_, err = transaction.ExecContext(ctx, query, account, mapping.id, row["position"], row["product_id"], row["quantidade"], row["valor_unitario_cents"], row["descr_complementar"], row["prazo_disponibilidade"])
				} else {
					query = fmt.Sprintf("INSERT INTO %s(account_id,%s,position,%s) VALUES(?,?,?,?)", child.table, parent, child.value)
					_, err = transaction.ExecContext(ctx, query, account, mapping.id, row["position"], row["value"])
				}
				if err != nil {
					return result, err
				}
			}
		}
	}
	if err = transaction.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

// WriteQuoteList writes a quote list item.
func WriteQuoteList(ctx context.Context, database *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return quoteWrite(ctx, database, account, raw, now, "quotes", false)
}

// WriteQuoteDetail writes a quote detail and replaces its owned children.
func WriteQuoteDetail(ctx context.Context, database *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return quoteWrite(ctx, database, account, raw, now, "quotes", true)
}

// WriteQuoteTemplate writes a quote template and replaces its owned children.
func WriteQuoteTemplate(ctx context.Context, database *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return quoteWrite(ctx, database, account, raw, now, "quote_templates", true)
}

// WriteQuoteMarkers replaces the markers returned for one quote.
func WriteQuoteMarkers(ctx context.Context, database *sql.DB, account string, identifier int64, entries []json.RawMessage, now time.Time) (Result, error) {
	var result Result
	if account == "" || identifier == 0 {
		return result, fmt.Errorf("replicaingest: account and quote id required")
	}
	rows := make([]map[string]any, 0, len(entries))
	for position, entry := range entries {
		object, err := asObject(entry)
		if err != nil {
			result.add("marcadores")
			continue
		}
		row := map[string]any{"position": position}
		if err := quoteFields(object, "marcadores.", []quoteField{{"descricao", "descricao", "string"}, {"cor", "cor", "string"}}, row, &result); err != nil {
			return result.finish(), err
		}
		rows = append(rows, row)
	}
	transaction, err := beginTx(ctx, database)
	if err != nil {
		return result.finish(), err
	}
	defer transaction.Rollback()
	if err := deleteChildren(ctx, transaction, account, "quote_markers", "quote_id", identifier); err != nil {
		return result.finish(), err
	}
	for _, row := range rows {
		if _, err := transaction.ExecContext(ctx, "INSERT INTO quote_markers(account_id,quote_id,position,descricao,cor) VALUES(?,?,?,?,?)", account, identifier, row["position"], row["descricao"], row["cor"]); err != nil {
			return result.finish(), err
		}
	}
	if len(rows) == 0 {
		var exists int
		if err := transaction.QueryRowContext(ctx, "SELECT 1 FROM quotes WHERE account_id=? AND id=?", account, identifier).Scan(&exists); err != nil {
			return result.finish(), err
		}
	}
	if err := transaction.Commit(); err != nil {
		return result.finish(), err
	}
	return result.finish(), nil
}
