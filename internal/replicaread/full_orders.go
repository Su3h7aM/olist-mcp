package replicaread

import "context"

// orderListProjection builds the documented list item independently of the
// legacy order reader. Detail and registration are still pending.
func orderListProjection(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for column, key := range map[string]string{
		"id": "id", "situacao": "situacao", "numero_pedido": "numeroPedido",
		"data_criacao": "dataCriacao", "data_prevista": "dataPrevista",
		"valor_text": "valor", "origem_pedido": "origemPedido",
	} {
		if v := row[column]; v != nil {
			out[key] = v
		}
	}
	for column, key := range map[string]string{
		"cliente_id": "cliente", "vendedor_id": "vendedor",
	} {
		if v := row[column]; v != nil {
			out[key] = map[string]any{"id": v}
		}
	}
	for _, spec := range []struct {
		key    string
		fields map[string]string
	}{
		{"ecommerce", map[string]string{"ecommerce_id": "id", "ecommerce_nome": "nome", "ecommerce_canal_venda": "canalVenda", "ecommerce_numero_pedido_ecommerce": "numeroPedidoEcommerce", "ecommerce_numero_pedido_canal_venda": "numeroPedidoCanalVenda"}},
		{"transportador", map[string]string{"transportador_id": "id", "transportador_nome": "nome", "transportador_frete_por_conta": "fretePorConta", "transportador_codigo_rastreamento": "codigoRastreamento", "transportador_url_rastreamento": "urlRastreamento", "transportador_forma_envio_id": "formaEnvio", "transportador_forma_frete_id": "formaFrete"}},
	} {
		obj := map[string]any{}
		for col, key := range spec.fields {
			if v := row[col]; v != nil {
				if key == "formaEnvio" || key == "formaFrete" {
					obj[key] = map[string]any{"id": v}
				} else {
					obj[key] = v
				}
			}
		}
		if len(obj) > 0 {
			out[spec.key] = obj
		}
	}
	return out, nil
}

// orderDetailProjection reconstructs the detail response from account-scoped rows.
func orderDetailProjection(ctx context.Context, r *Reader, account string, row map[string]any) (map[string]any, error) {
	out := map[string]any{}
	copyOrderFields(out, row, map[string]string{
		"id": "id", "numero_pedido": "numeroPedido", "id_nota_fiscal": "idNotaFiscal", "data_faturamento": "dataFaturamento", "situacao": "situacao", "data": "data", "data_entrega": "dataEntrega", "numero_ordem_compra": "numeroOrdemCompra", "data_prevista": "dataPrevista", "data_envio": "dataEnvio", "observacoes": "observacoes", "observacoes_internas": "observacoesInternas", "origem_pedido": "origemPedido",
	})
	orderMoney(out, row, map[string]string{"valor_total_produtos_cents": "valorTotalProdutos", "valor_total_pedido_cents": "valorTotalPedido", "valor_desconto_cents": "valorDesconto", "valor_frete_cents": "valorFrete", "valor_frete_pago_empresa_cents": "valorFretePagoEmpresa", "valor_outras_despesas_cents": "valorOutrasDespesas"})
	orderRefs(out, row, map[string]string{"lista_preco_id": "listaPreco", "cliente_id": "cliente", "deposito_id": "deposito", "vendedor_id": "vendedor", "natureza_operacao_id": "naturezaOperacao", "intermediador_id": "intermediador"})
	out["cliente"] = documentContact(row)
	address := map[string]any{}
	copyOrderFields(address, row, map[string]string{"endereco_entrega_endereco": "endereco", "endereco_entrega_numero": "numero", "endereco_entrega_complemento": "complemento", "endereco_entrega_bairro": "bairro", "endereco_entrega_municipio": "municipio", "endereco_entrega_cep": "cep", "endereco_entrega_uf": "uf", "endereco_entrega_pais": "pais", "endereco_entrega_nome_destinatario": "nomeDestinatario", "endereco_entrega_cpf_cnpj": "cpfCnpj", "endereco_entrega_tipo_pessoa": "tipoPessoa", "endereco_entrega_telefone": "telefone", "endereco_entrega_inscricao_estadual": "inscricaoEstadual"})
	if len(address) > 0 {
		out["enderecoEntrega"] = address
	}
	list, _ := orderListProjection(ctx, r, account, row)
	for _, ref := range []struct{ key, id, name string }{{"formaEnvio", "transportador_forma_envio_id", "transportador_forma_envio_nome"}, {"formaFrete", "transportador_forma_frete_id", "transportador_forma_frete_nome"}} {
		if row[ref.id] != nil || row[ref.name] != nil {
			transport, ok := list["transportador"].(map[string]any)
			if !ok {
				transport = map[string]any{}
				list["transportador"] = transport
			}
			transport[ref.key] = map[string]any{"id": row[ref.id], "nome": row[ref.name]}
		}
	}
	if row["vendedor_id"] != nil || row["vendedor_nome"] != nil {
		out["vendedor"] = map[string]any{"id": row["vendedor_id"], "nome": row["vendedor_nome"]}
	}
	for _, key := range []string{"ecommerce", "transportador"} {
		if v, ok := list[key]; ok {
			out[key] = v
		}
	}
	invoice := map[string]any{}
	copyOrderFields(invoice, row, map[string]string{"nota_id": "id", "nota_numero": "numero", "nota_serie": "serie", "nota_chave_acesso": "chaveAcesso", "nota_data_emissao": "dataEmissao", "nota_situacao": "situacao"})
	orderMoney(invoice, row, map[string]string{"nota_valor_cents": "valor"})
	if len(invoice) > 0 {
		out["notaFiscal"] = invoice
	}
	payment := map[string]any{}
	copyOrderFields(payment, row, map[string]string{"pagamento_condicao": "condicaoPagamento"})
	orderRefs(payment, row, map[string]string{"pagamento_categoria_id": "categoria", "pagamento_forma_recebimento_id": "formaRecebimento", "pagamento_meio_pagamento_id": "meioPagamento"})
	for _, ref := range []struct{ key, id, value, field string }{{"categoria", "pagamento_categoria_id", "pagamento_categoria_descricao", "descricao"}, {"formaRecebimento", "pagamento_forma_recebimento_id", "pagamento_forma_recebimento_nome", "nome"}, {"meioPagamento", "pagamento_meio_pagamento_id", "pagamento_meio_pagamento_nome", "nome"}} {
		if row[ref.id] != nil || row[ref.value] != nil {
			payment[ref.key] = map[string]any{"id": row[ref.id], ref.field: row[ref.value]}
		}
	}
	for _, group := range []struct {
		table, order, key   string
		fields, refs, money map[string]string
	}{
		{"order_installments", "installment", "parcelas", map[string]string{"data": "data", "dias": "dias", "observacoes": "observacoes"}, map[string]string{"forma_recebimento_id": "formaRecebimento", "meio_pagamento_id": "meioPagamento"}, map[string]string{"valor_cents": "valor"}},
		{"order_items", "position", "itens", map[string]string{"quantidade": "quantidade", "info_adicional": "infoAdicional"}, map[string]string{"product_id": "produto"}, map[string]string{"valor_unitario_cents": "valorUnitario"}},
		{"order_integrated_payments", "position", "pagamentosIntegrados", map[string]string{"tipo_pagamento": "tipoPagamento", "codigo_bandeira": "codigoBandeira", "codigo_autorizacao": "codigoAutorizacao", "cnpj_intermediador": "cnpjIntermediador"}, nil, map[string]string{"valor_cents": "valor"}},
		{"order_markers", "position", "marcadores", map[string]string{"descricao": "descricao"}, nil, nil},
	} {
		children, err := queryChildRows(ctx, r.database, "SELECT * FROM "+group.table+" WHERE account_id = ? AND order_id = ? ORDER BY "+group.order, account, row["id"])
		if err != nil {
			return nil, err
		}
		var items []any
		for _, child := range children {
			item := map[string]any{}
			copyOrderFields(item, child, group.fields)
			orderRefs(item, child, group.refs)
			orderMoney(item, child, group.money)
			if group.table == "order_items" && (child["product_id"] != nil || child["produto_sku"] != nil || child["produto_descricao"] != nil || child["produto_tipo"] != nil) {
				item["produto"] = map[string]any{"id": child["product_id"], "sku": child["produto_sku"], "descricao": child["produto_descricao"], "tipo": child["produto_tipo"]}
			}
			if group.table == "order_installments" {
				for _, ref := range []struct{ key, id, name string }{{"formaRecebimento", "forma_recebimento_id", "forma_recebimento_nome"}, {"meioPagamento", "meio_pagamento_id", "meio_pagamento_nome"}} {
					if child[ref.id] != nil || child[ref.name] != nil {
						item[ref.key] = map[string]any{"id": child[ref.id], "nome": child[ref.name]}
					}
				}
				transaction := map[string]any{}
				copyOrderFields(transaction, child, map[string]string{"transacao_id_externo": "idExterno", "transacao_id_pagamento_externo": "idPagamentoExterno"})
				if len(transaction) > 0 {
					item["transacao"] = transaction
				}
			}
			items = append(items, item)
		}
		if len(items) > 0 {
			if group.key == "parcelas" {
				payment[group.key] = items
			} else {
				out[group.key] = items
			}
		}
	}
	if len(payment) > 0 {
		out["pagamento"] = payment
	}
	return out, nil
}

func copyOrderFields(out, row map[string]any, fields map[string]string) {
	for column, key := range fields {
		if v := row[column]; v != nil {
			out[key] = v
		}
	}
}
func orderRefs(out, row map[string]any, fields map[string]string) {
	for column, key := range fields {
		if v := row[column]; v != nil {
			out[key] = map[string]any{"id": v}
		}
	}
}
func orderMoney(out, row map[string]any, fields map[string]string) {
	for column, key := range fields { // API amounts are reais; replica amounts are integer cents.
		if v, ok := centsToReais(row[column]); ok {
			out[key] = v
		}
	}
}

func init() {
	register("pedidos", projection{list: orderListProjection, detail: orderDetailProjection})
}
