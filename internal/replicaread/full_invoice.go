package replicaread

import "context"

func salesProjectInvoice(full bool) projectionFields {
	return func(ctx context.Context, reader *Reader, account string, r map[string]any) (map[string]any, error) {
		id, _ := salesInt(r, "id")
		out := map[string]any{}
		salesPutInt(out, r, "id", "id")
		salesProjectColumns(out, r, []salesField{{"situacao", "situacao", ""}, {"tipo", "tipo", ""}, {"numero", "numero", ""}, {"serie", "serie", ""}, {"chave_acesso", "chaveAcesso", ""}, {"data_emissao", "dataEmissao", ""}, {"data_prevista", "dataPrevista", ""}, {"cliente_id", "cliente", "r"}, {"valor_cents", "valor", "m"}, {"valor_produtos_cents", "valorProdutos", "m"}, {"valor_frete_cents", "valorFrete", "m"}, {"vendedor_id", "vendedor", "r"}, {"forma_envio_id", "idFormaEnvio", "i"}, {"forma_frete_id", "idFormaFrete", "i"}, {"codigo_rastreamento", "codigoRastreamento", ""}, {"url_rastreamento", "urlRastreamento", ""}, {"frete_por_conta", "fretePorConta", ""}, {"qtd_volumes", "qtdVolumes", "i"}, {"peso_bruto", "pesoBruto", "f"}, {"peso_liquido", "pesoLiquido", "f"}})
		out["cliente"] = documentContact(r)
		if r["vendedor_id"] != nil || r["vendedor_nome"] != nil {
			out["vendedor"] = map[string]any{"id": r["vendedor_id"], "nome": r["vendedor_nome"]}
		}
		salesProjectObject(out, r, "enderecoEntrega", []salesField{{"endereco_entrega_endereco", "endereco", ""}, {"endereco_entrega_numero", "numero", ""}, {"endereco_entrega_complemento", "complemento", ""}, {"endereco_entrega_bairro", "bairro", ""}, {"endereco_entrega_municipio", "municipio", ""}, {"endereco_entrega_cep", "cep", ""}, {"endereco_entrega_uf", "uf", ""}, {"endereco_entrega_pais", "pais", ""}, {"endereco_entrega_nome_destinatario", "nomeDestinatario", ""}, {"endereco_entrega_cpf_cnpj", "cpfCnpj", ""}, {"endereco_entrega_tipo_pessoa", "tipoPessoa", ""}, {"endereco_entrega_telefone", "telefone", ""}, {"endereco_entrega_inscricao_estadual", "inscricaoEstadual", ""}})
		salesProjectObject(out, r, "ecommerce", []salesField{{"ecommerce_id", "id", "i"}, {"ecommerce_nome", "nome", ""}, {"ecommerce_canal_venda", "canalVenda", ""}, {"ecommerce_numero_pedido_ecommerce", "numeroPedidoEcommerce", ""}, {"ecommerce_numero_pedido_canal_venda", "numeroPedidoCanalVenda", ""}})
		salesProjectObject(out, r, "origem", []salesField{{"origem_id", "id", ""}, {"origem_tipo", "tipo", ""}})
		if !full {
			return out, nil
		}
		if err := reader.salesProjectChildren(ctx, account, id, out, "invoice_items", "invoice_id", "position", "itens", []salesField{{"item_id", "idItem", "i"}, {"product_id", "idProduto", "i"}, {"codigo", "codigo", ""}, {"ncm", "ncm", ""}, {"descricao", "descricao", ""}, {"unidade", "unidade", ""}, {"quantidade", "quantidade", "f"}, {"valor_unitario_cents", "valorUnitario", "m"}, {"valor_total_cents", "valorTotal", "m"}, {"cfop", "cfop", ""}, {"natureza_operacao", "naturezaOperacao", ""}}); err != nil {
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

func init() {
	register("notas", projection{list: salesProjectInvoice(false), detail: salesProjectInvoice(true)})
}
