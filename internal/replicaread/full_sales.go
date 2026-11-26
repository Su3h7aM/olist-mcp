package replicaread

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
)

type salesField struct{ column, key, kind string }

func salesProjectColumns(out, row map[string]any, fields []salesField) {
	for _, f := range fields {
		switch f.kind {
		case "i":
			salesPutInt(out, row, f.column, f.key)
		case "m":
			salesPutMoney(out, row, f.column, f.key)
		case "f":
			salesPutFloat(out, row, f.column, f.key)
		case "r":
			salesPutRef(out, row, f.column, f.key)
		default:
			salesPutText(out, row, f.column, f.key)
		}
	}
}
func salesProjectObject(out, row map[string]any, key string, fields []salesField) {
	obj := map[string]any{}
	salesProjectColumns(obj, row, fields)
	if len(obj) > 0 {
		out[key] = obj
	}
}
func salesProjectQuote(full bool) projectionFields {
	return func(ctx context.Context, reader *Reader, account string, r map[string]any) (map[string]any, error) {
		id, _ := salesInt(r, "id")
		out := map[string]any{}
		salesPutInt(out, r, "id", "id")
		salesProjectColumns(out, r, []salesField{{"numero_proposta", "numeroProposta", ""}, {"situacao", "situacao", ""}, {"data", "data", ""}, {"data_proximo_contato", "dataProximoContato", ""}, {"nome_modelo", "nomeModelo", ""}, {"valor_total_cents", "valorTotal", "m"}, {"contato_id", "contato", "r"}})
		if !full {
			if cents, ok := salesInt(r, "valor_total_cents"); ok {
				out["valorTotal"] = fmt.Sprintf("%.2f", float64(cents)/100)
			}
			return out, nil
		}
		salesProjectColumns(out, r, []salesField{{"observacao", "observacao", ""}, {"introducao", "introducao", ""}, {"lista_preco_id", "listaPreco", "r"}, {"natureza_operacao_id", "naturezaOperacao", "r"}, {"vendedor_id", "vendedor", "r"}, {"valor_subtotal_cents", "valorSubtotal", "m"}})
		salesProjectObject(out, r, "assinatura", []salesField{{"assinatura_responsavel", "responsavel", ""}, {"assinatura_saudacao", "saudacao", ""}})
		salesProjectObject(out, r, "transportador", []salesField{{"transportador_id", "id", "i"}, {"transportador_forma_envio_id", "idFormaEnvio", "i"}, {"transportador_forma_frete_id", "idFormaFrete", "i"}})
		salesProjectObject(out, r, "enderecoAlternativo", []salesField{{"endereco_alternativo_id_origem", "idOrigem", "i"}, {"endereco_alternativo_endereco", "endereco", ""}, {"endereco_alternativo_endereco_nro", "enderecoNro", ""}, {"endereco_alternativo_complemento", "complemento", ""}, {"endereco_alternativo_bairro", "bairro", ""}, {"endereco_alternativo_municipio", "municipio", ""}, {"endereco_alternativo_cep", "cep", ""}, {"endereco_alternativo_uf", "uf", ""}, {"endereco_alternativo_fone", "fone", ""}, {"endereco_alternativo_nome_destinatario", "nomeDestinatario", ""}, {"endereco_alternativo_tipo", "tipo", ""}, {"endereco_alternativo_cpf_cnpj", "cpfCnpj", ""}, {"endereco_alternativo_tipo_pessoa", "tipoPessoa", ""}, {"endereco_alternativo_ie", "ie", ""}})
		salesProjectObject(out, r, "condicoesGerais", []salesField{{"condicoes_gerais_validade", "validade", "i"}, {"condicoes_gerais_data_prevista_entrega", "dataPrevistaEntrega", ""}, {"condicoes_gerais_descricao_prazo_entrega", "descricaoPrazoEntrega", ""}})
		salesProjectObject(out, r, "extras", []salesField{{"extras_descricao", "descricao", ""}, {"extras_total_cents", "total", "m"}, {"extras_desconto_cents", "desconto", "m"}, {"extras_frete_cents", "frete", "m"}, {"extras_peso_liq", "pesoLiq", "f"}, {"extras_peso_bruto", "pesoBruto", "f"}})
		cond := map[string]any{}
		salesProjectColumns(cond, r, []salesField{{"condicoes_comerciais_tipo", "tipo", ""}, {"condicoes_comerciais_texto_livre", "textoLivre", ""}})
		parcelas := map[string]any{}
		salesPutText(parcelas, r, "condicoes_comerciais_parcelas_condicao", "condicao")
		for _, spec := range []struct{ table, col, key string }{{"quote_payment_days", "dia", "dias"}, {"quote_payment_notes", "obs", "obs"}} {
			rows, err := salesQueryChildren(ctx, reader.database, "SELECT "+spec.col+" FROM "+spec.table+" WHERE account_id = ? AND quote_id = ? ORDER BY position", account, id)
			if err != nil {
				return nil, err
			}
			var values []any
			for _, v := range rows {
				if v[spec.col] != nil {
					values = append(values, v[spec.col])
				}
			}
			if len(values) > 0 {
				parcelas[spec.key] = values
			}
		}
		if len(parcelas) > 0 {
			cond["parcelas"] = parcelas
		}
		if len(cond) > 0 {
			out["condicoesComerciais"] = cond
		}
		err := reader.salesProjectChildren(ctx, account, id, out, "quote_items", "quote_id", "position", "itens", []salesField{{"product_id", "produto", "r"}, {"quantidade", "quantidade", "f"}, {"valor_unitario_cents", "valorUnitario", "m"}, {"descr_complementar", "descrComplementarOrc", ""}, {"prazo_disponibilidade", "prazoDisponibilidade", "i"}})
		return out, err
	}
}
func (reader *Reader) salesProjectChildren(ctx context.Context, account string, id int64, out map[string]any, table, parent, order, key string, fields []salesField) error {
	rows, err := salesQueryChildren(ctx, reader.database, "SELECT * FROM "+table+" WHERE account_id = ? AND "+parent+" = ? ORDER BY "+order, account, id)
	if err != nil {
		return err
	}
	var items []any
	for _, r := range rows {
		x := map[string]any{}
		if table == "invoice_items" {
			x["idItem"] = nil
		}
		salesProjectColumns(x, r, fields)
		items = append(items, x)
	}
	if len(items) > 0 {
		out[key] = items
	}
	return nil
}

// salesProjectColumns uses salesPutMoney to convert cents to reais for documented numeric amounts.
func init() {
	register("orcamentos", projection{list: salesProjectQuote(false), detail: salesProjectQuote(true)})
}

func salesInt(row map[string]any, key string) (int64, bool) {
	switch v := row[key].(type) {
	case int64:
		return v, true
	case float64:
		return int64(v), true
	}
	return 0, false
}
func salesPutInt(out, row map[string]any, col, key string) {
	if v, ok := salesInt(row, col); ok {
		out[key] = v
	}
}
func salesPutFloat(out, row map[string]any, col, key string) {
	switch v := row[col].(type) {
	case int64:
		out[key] = float64(v)
	case float64:
		out[key] = v
	}
}

// Monetary values stored in cents are projected as reais.
func salesPutMoney(out, row map[string]any, col, key string) {
	if v, ok := salesInt(row, col); ok {
		out[key] = float64(v) / 100
	}
}
func salesPutText(out, row map[string]any, col, key string) {
	if v, ok := row[col].(string); ok {
		out[key] = v
	}
}
func salesPutRef(out, row map[string]any, col, key string) {
	if v, ok := salesInt(row, col); ok {
		out[key] = map[string]any{"id": v}
	}
}
func salesRemoteText(v any) (string, bool) {
	switch x := v.(type) {
	case int64:
		return strconv.FormatInt(x, 10), true
	case string:
		return x, x != ""
	}
	return "", false
}
func salesQueryChildren(ctx context.Context, db *sql.DB, query string, args ...any) ([]map[string]any, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var result []map[string]any
	for rows.Next() {
		values := make([]any, len(columns))
		ptrs := make([]any, len(columns))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		item := make(map[string]any, len(columns))
		for i, k := range columns {
			if v, ok := values[i].([]byte); ok {
				item[k] = string(v)
			} else {
				item[k] = values[i]
			}
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
