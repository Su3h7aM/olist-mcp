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
		salesProjectColumns(x, r, fields)
		items = append(items, x)
	}
	if len(items) > 0 {
		out[key] = items
	}
	return nil
}
func salesProjectInvoice(full bool) projectionFields {
	return func(ctx context.Context, reader *Reader, account string, r map[string]any) (map[string]any, error) {
		id, _ := salesInt(r, "id")
		out := map[string]any{}
		salesPutInt(out, r, "id", "id")
		salesProjectColumns(out, r, []salesField{{"situacao", "situacao", ""}, {"tipo", "tipo", ""}, {"numero", "numero", ""}, {"serie", "serie", ""}, {"chave_acesso", "chaveAcesso", ""}, {"data_emissao", "dataEmissao", ""}, {"data_prevista", "dataPrevista", ""}, {"cliente_id", "cliente", "r"}, {"valor_cents", "valor", "m"}, {"valor_produtos_cents", "valorProdutos", "m"}, {"valor_frete_cents", "valorFrete", "m"}, {"vendedor_id", "vendedor", "r"}, {"forma_envio_id", "idFormaEnvio", "i"}, {"forma_frete_id", "idFormaFrete", "i"}, {"codigo_rastreamento", "codigoRastreamento", ""}, {"url_rastreamento", "urlRastreamento", ""}, {"frete_por_conta", "fretePorConta", ""}, {"qtd_volumes", "qtdVolumes", "i"}, {"peso_bruto", "pesoBruto", "f"}, {"peso_liquido", "pesoLiquido", "f"}})
		salesProjectObject(out, r, "enderecoEntrega", []salesField{{"endereco_entrega_endereco", "endereco", ""}, {"endereco_entrega_numero", "numero", ""}, {"endereco_entrega_complemento", "complemento", ""}, {"endereco_entrega_bairro", "bairro", ""}, {"endereco_entrega_municipio", "municipio", ""}, {"endereco_entrega_cep", "cep", ""}, {"endereco_entrega_uf", "uf", ""}, {"endereco_entrega_pais", "pais", ""}, {"endereco_entrega_nome_destinatario", "nomeDestinatario", ""}, {"endereco_entrega_cpf_cnpj", "cpfCnpj", ""}, {"endereco_entrega_tipo_pessoa", "tipoPessoa", ""}, {"endereco_entrega_telefone", "telefone", ""}, {"endereco_entrega_inscricao_estadual", "inscricaoEstadual", ""}})
		salesProjectObject(out, r, "ecommerce", []salesField{{"ecommerce_id", "id", "i"}, {"ecommerce_nome", "nome", ""}, {"ecommerce_canal_venda", "canalVenda", ""}, {"ecommerce_numero_pedido_ecommerce", "numeroPedidoEcommerce", ""}, {"ecommerce_numero_pedido_canal_venda", "numeroPedidoCanalVenda", ""}})
		salesProjectObject(out, r, "origem", []salesField{{"origem_id", "id", ""}, {"origem_tipo", "tipo", ""}})
		if !full {
			return out, nil
		}
		if err := reader.salesProjectChildren(ctx, account, id, out, "invoice_items", "invoice_id", "item_id", "itens", []salesField{{"item_id", "idItem", "i"}, {"product_id", "idProduto", "i"}, {"codigo", "codigo", ""}, {"ncm", "ncm", ""}, {"descricao", "descricao", ""}, {"unidade", "unidade", ""}, {"quantidade", "quantidade", "f"}, {"valor_unitario_cents", "valorUnitario", "m"}, {"valor_total_cents", "valorTotal", "m"}, {"cfop", "cfop", ""}, {"natureza_operacao", "naturezaOperacao", ""}}); err != nil {
			return nil, err
		}
		salesProjectColumns(out, r, []salesField{{"finalidade", "finalidade", ""}, {"regime_tributario", "regimeTributario", "i"}, {"data_inclusao", "dataInclusao", ""}, {"base_icms_cents", "baseIcms", "m"}, {"valor_icms_cents", "valorIcms", "m"}, {"base_icms_st_cents", "baseIcmsSt", "m"}, {"valor_icms_st_cents", "valorIcmsSt", "m"}, {"valor_servicos_cents", "valorServicos", "m"}, {"valor_seguro_cents", "valorSeguro", "m"}, {"valor_outras_cents", "valorOutras", "m"}, {"valor_ipi_cents", "valorIpi", "m"}, {"valor_issqn_cents", "valorIssqn", "m"}, {"valor_desconto_cents", "valorDesconto", "m"}, {"valor_faturado_cents", "valorFaturado", "m"}, {"intermediador_id", "idIntermediador", "i"}, {"natureza_operacao_id", "idNaturezaOperacao", "i"}, {"forma_pagamento_id", "idFormaPagamento", "i"}, {"meio_pagamento_id", "idMeioPagamento", "i"}, {"observacoes", "observacoes", ""}, {"condicao_pagamento", "condicaoPagamento", ""}, {"valor_nota_com_impostos_cents", "valorNotaComImpostos", "m"}, {"valor_base_diferimento_cents", "valorBaseDiferimento", "m"}, {"percentual_icms_partilha_destino", "percentualICMSPartilhaDestino", "f"}, {"valor_total_icms_fcp_destino_cents", "valorTotalICMSFCPDestino", "m"}, {"valor_ipi_devolvido_cents", "valorIPIDevolvido", "m"}, {"tipo_nota_credito", "tipoNotaCredito", ""}, {"tipo_nota_debito", "tipoNotaDebito", ""}, {"valor_total_bci_bscbs_cents", "valorTotalBCIBSCBS", "m"}, {"valor_total_ibs_uf_cents", "valorTotalIBSUF", "m"}, {"valor_total_cbs_cents", "valorTotalCBS", "m"}})
		salesProjectObject(out, r, "transportador", []salesField{{"transportador_nome", "nome", ""}, {"transportador_cpf_cnpj", "cpfCnpj", ""}, {"transportador_ie", "ie", ""}, {"transportador_endereco", "endereco", ""}, {"transportador_municipio", "municipio", ""}, {"transportador_uf", "uf", ""}})
		if err := reader.salesProjectChildren(ctx, account, id, out, "invoice_installments", "invoice_id", "position", "parcelas", []salesField{{"dias", "dias", "i"}, {"data", "data", ""}, {"valor_cents", "valor", "m"}, {"observacoes", "observacoes", ""}, {"forma_pagamento_ref", "idFormaPagamento", ""}, {"meio_pagamento_ref", "idMeioPagamento", ""}}); err != nil {
			return nil, err
		}
		if err := reader.salesProjectChildren(ctx, account, id, out, "invoice_integrated_payments", "invoice_id", "position", "pagamentosIntegrados", []salesField{{"valor_cents", "valor", "m"}, {"tipo_pagamento", "tipoPagamento", "i"}, {"cnpj_intermediador", "cnpjIntermediador", ""}, {"codigo_autorizacao", "codigoAutorizacao", ""}, {"codigo_bandeira", "codigoBandeira", "i"}}); err != nil {
			return nil, err
		}
		err := reader.salesProjectChildren(ctx, account, id, out, "invoice_markers", "invoice_id", "position", "marcadores", []salesField{{"descricao", "descricao", ""}, {"cor", "cor", ""}})
		return out, err
	}

}

// salesProjectColumns uses salesPutMoney to convert cents to reais for documented numeric amounts.
func init() {
	register("notas", projection{list: salesProjectInvoice(false), detail: salesProjectInvoice(true), refs: []refSpec{
		{path: []string{"cliente"}, idKey: "id", target: "contatos"},
		{path: []string{"vendedor"}, idKey: "id", target: "sellers"},
		{path: []string{"idFormaEnvio"}, target: "shipping_methods"},
		{path: []string{"idFormaFrete"}, target: "freight_methods"},
		{path: []string{"ecommerce", "id"}, target: "sales_channels"},
		{path: []string{"idFormaPagamento"}, target: "payment_methods"},
		{path: []string{"idIntermediador"}, target: "intermediaries"},
		{path: []string{"idMeioPagamento"}, target: "payment_means"},
		{path: []string{"idNaturezaOperacao"}, target: "operation_natures"},
		{path: []string{"itens", "idProduto"}, target: "produtos"},
	}})
	register("orcamentos", projection{list: salesProjectQuote(false), detail: salesProjectQuote(true), refs: []refSpec{
		{path: []string{"contato"}, idKey: "id", target: "contatos"},
		{path: []string{"itens", "produto"}, idKey: "id", target: "produtos"},
		{path: []string{"listaPreco"}, idKey: "id", target: "price_lists"},
		{path: []string{"naturezaOperacao"}, idKey: "id", target: "operation_natures"},
		{path: []string{"vendedor"}, idKey: "id", target: "sellers"},
		{path: []string{"transportador", "id"}, target: "contatos"},
		{path: []string{"transportador", "idFormaEnvio"}, target: "shipping_methods"},
		{path: []string{"transportador", "idFormaFrete"}, target: "freight_methods"},
	}})
}

// Internal lookup tables have no fetch route; their existing rows alone can resolve.
func init() {
	fields := map[string][]salesField{
		"shipping_methods":  {{"id", "id", "i"}, {"nome", "nome", ""}, {"situacao", "situacao", ""}, {"tipo", "tipo", ""}},
		"freight_methods":   {{"id", "id", "i"}, {"nome", "nome", ""}},
		"operation_natures": {{"id", "id", "i"}, {"nome", "nome", ""}},
		"sales_channels":    {{"id", "id", "i"}, {"nome", "nome", ""}, {"canal_venda", "canalVenda", ""}},
		"intermediaries":    {{"id", "id", "i"}, {"nome", "nome", ""}, {"cnpj", "cnpj", ""}, {"canal_venda", "canalVenda", ""}},
		"price_lists":       {{"id", "id", "i"}, {"descricao", "descricao", ""}, {"acrescimo_desconto", "acrescimoDesconto", "f"}},
		"sellers":           {{"id", "id", "i"}, {"situacao", "situacao", ""}, {"contact_id", "contato", "r"}},
		"purchase_order":    {{"id", "id", "i"}, {"numero_pedido", "numeroPedido", ""}, {"order_date", "data", ""}, {"expected_date", "dataPrevista", ""}, {"situacao", "situacao", ""}, {"supplier_contact_id", "contato", "r"}, {"category_id", "categoria", "r"}, {"discount_text", "desconto", ""}, {"freight_cents", "frete", "m"}, {"pv_frete_cents", "pvFrete", "m"}, {"products_total_cents", "totalProdutos", "m"}, {"order_total_cents", "totalPedidoCompra", "m"}, {"freight_paid_by", "fretePorConta", ""}, {"observacoes", "observacoes", ""}, {"observacoes_internas", "observacoesInternas", ""}},
	}
	for name, columns := range fields {
		name := name
		cols := columns
		project := func(ctx context.Context, reader *Reader, account string, row map[string]any) (map[string]any, error) {
			out := map[string]any{}
			salesProjectColumns(out, row, cols)
			if name == "sellers" {
				if id, ok := salesRemoteText(row["contact_id"]); ok {
					contact, found, err := reader.Record(ctx, account, "contatos", id, false)
					if err != nil {
						return nil, err
					}
					if found {
						out["contato"] = contact.Fields
					}
				}
			}
			if name == "purchase_order" {
				id, _ := salesInt(row, "id")
				salesProjectObject(out, row, "notaFiscal", []salesField{{"invoice_id", "id", "i"}, {"invoice_number", "numero", ""}, {"invoice_date", "dataEmissao", ""}, {"invoice_nature", "natureza", ""}})
				if amount, ok := salesInt(row, "invoice_total_cents"); ok {
					invoice, ok := out["notaFiscal"].(map[string]any)
					if !ok {
						invoice = map[string]any{}
						out["notaFiscal"] = invoice
					}
					// The API declares invoice valor as a string in reais.
					invoice["valor"] = fmt.Sprintf("%.2f", float64(amount)/100)
				}
				items, err := salesQueryChildren(ctx, reader.database, "SELECT * FROM purchase_order_item WHERE account_id = ? AND purchase_order_id = ? ORDER BY position", account, id)
				if err != nil {
					return nil, err
				}
				var projected []any
				for _, item := range items {
					entry := map[string]any{}
					salesProjectColumns(entry, item, []salesField{{"gtin", "gtin", ""}, {"quantity", "quantidade", "f"}, {"unit_price_cents", "preco", "m"}, {"ipi_cents", "ipi", "m"}})
					salesProjectObject(entry, item, "produto", []salesField{{"product_id", "id", "i"}, {"produto_tipo", "tipo", ""}})
					projected = append(projected, entry)
				}
				if len(projected) > 0 {
					out["itens"] = projected
				}
				if err := reader.salesProjectChildren(ctx, account, id, out, "purchase_order_installment", "purchase_order_id", "number", "parcelas", []salesField{{"installment_id", "id", "i"}, {"number", "numero", "i"}, {"days", "dias", "i"}, {"due_date", "dataVencimento", ""}, {"amount_cents", "valor", "m"}, {"payment_method", "meioPagamento", ""}, {"notes", "observacoes", ""}, {"accounting_account_id", "contaContabil", "r"}}); err != nil {
					return nil, err
				}
			}
			return out, nil
		}
		register(name, projection{list: project, detail: project})
	}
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
