package replicaread

import "context"

// productListProjection builds the list item; detail and registration remain pending.
func productListProjection(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for column, key := range map[string]string{
		"id": "id", "sku": "sku", "descricao": "descricao", "tipo": "tipo",
		"situacao": "situacao", "data_criacao": "dataCriacao", "data_alteracao": "dataAlteracao",
		"unidade": "unidade", "gtin": "gtin", "tipo_variacao": "tipoVariacao",
	} {
		if value := row[column]; value != nil {
			out[key] = value
		}
	}
	prices := map[string]any{}
	for column, key := range map[string]string{"preco_cents": "preco", "preco_promocional_cents": "precoPromocional", "preco_custo_cents": "precoCusto", "preco_custo_medio_cents": "precoCustoMedio"} {
		// The API returns prices in reais; the replica stores integer cents.
		if value, ok := centsToReais(row[column]); ok {
			prices[key] = value
		}
	}
	if len(prices) > 0 {
		out["precos"] = prices
	}
	if value := row["estoque_localizacao"]; value != nil {
		out["estoque"] = map[string]any{"localizacao": value}
	}
	return out, nil
}

func productDetailProjection(ctx context.Context, r *Reader, account string, row map[string]any) (map[string]any, error) {
	out := map[string]any{}
	copyOrderFields(out, row, map[string]string{"id": "id", "sku": "sku", "descricao": "descricao", "descricao_complementar": "descricaoComplementar", "tipo": "tipo", "situacao": "situacao", "unidade": "unidade", "unidade_por_caixa": "unidadePorCaixa", "ncm": "ncm", "gtin": "gtin", "origem": "origem", "garantia": "garantia", "observacoes": "observacoes", "codigo_lista_servicos": "codigoListaServicos", "tipo_variacao": "tipoVariacao"})
	orderRefs(out, row, map[string]string{"produto_pai_id": "produtoPai", "categoria_id": "categoria", "marca_id": "marca"})
	productPriceStock(out, row)
	dim := map[string]any{}
	copyOrderFields(dim, row, map[string]string{"dimensao_largura": "largura", "dimensao_altura": "altura", "dimensao_comprimento": "comprimento", "dimensao_diametro": "diametro", "dimensao_peso_liquido": "pesoLiquido", "dimensao_peso_bruto": "pesoBruto", "dimensao_quantidade_volumes": "quantidadeVolumes"})
	pack := map[string]any{}
	copyOrderFields(pack, row, map[string]string{"dimensao_embalagem_id": "id", "dimensao_embalagem_tipo": "tipo", "dimensao_embalagem_descricao": "descricao"})
	if len(pack) > 0 {
		dim["embalagem"] = pack
	}
	if len(dim) > 0 {
		out["dimensoes"] = dim
	}
	seo := map[string]any{}
	copyOrderFields(seo, row, map[string]string{"seo_titulo": "titulo", "seo_descricao": "descricao", "seo_link_video": "linkVideo", "seo_slug": "slug"})
	tax := map[string]any{}
	copyOrderFields(tax, row, map[string]string{"tributacao_classe_ipi": "classeIPI", "tributacao_gtin_embalagem": "gtinEmbalagem"})
	orderMoney(tax, row, map[string]string{"tributacao_valor_ipi_fixo_cents": "valorIPIFixo"})
	if len(tax) > 0 {
		out["tributacao"] = tax
	}
	production := map[string]any{}
	for _, group := range []struct {
		table, order, key   string
		fields, refs, money map[string]string
	}{
		{"product_suppliers", "position", "fornecedores", map[string]string{"supplier_contact_id": "id", "supplier_nome": "nome", "codigo_produto_no_fornecedor": "codigoProdutoNoFornecedor"}, nil, nil},
		{"product_variations", "variation_id", "variacoes", map[string]string{"variation_id": "id", "descricao": "descricao", "sku": "sku", "gtin": "gtin"}, nil, nil},
		{"product_kit_items", "position", "kit", map[string]string{"quantidade": "quantidade"}, map[string]string{"component_product_id": "produto"}, nil},
		{"product_production_items", "position", "produtos", map[string]string{"quantidade": "quantidade"}, map[string]string{"component_product_id": "produto"}, nil},
		{"product_attachments", "attachment_id", "anexos", map[string]string{"attachment_id": "id", "url": "url"}, nil, nil},
		{"product_tags", "tag_id", "tags", map[string]string{"tag_id": "id", "tag_nome": "nome", "tag_group_id": "idGrupoTag", "tag_group_nome": "nomeGrupoTag"}, nil, nil},
		{"product_cost_history", "recorded_on", "custos", map[string]string{"recorded_on": "data", "balance_before": "saldoAnterior", "balance_after": "saldoAtual"}, nil, map[string]string{"cost_cents": "precoCusto", "sale_price_cents": "precoVenda", "average_cost_cents": "custoMedio", "recoverable_taxes_cents": "impostosRecuperaveis"}},
	} {
		children, err := queryChildRows(ctx, r.database, "SELECT * FROM "+group.table+" WHERE account_id = ? AND product_id = ? ORDER BY "+group.order, account, row["id"])
		if err != nil {
			return nil, err
		}
		var entries []any
		for _, child := range children {
			entry := map[string]any{}
			copyOrderFields(entry, child, group.fields)
			orderRefs(entry, child, group.refs)
			orderMoney(entry, child, group.money)
			if group.table == "product_attachments" {
				productBool(entry, child, "externo", "externo")
			}
			if group.table == "product_variations" {
				productPriceStock(entry, child)
				grades, err := queryChildRows(ctx, r.database, "SELECT * FROM variation_grades WHERE account_id = ? AND product_id = ? AND variation_id = ? ORDER BY position", account, row["id"], child["variation_id"])
				if err != nil {
					return nil, err
				}
				var values []any
				for _, grade := range grades {
					g := map[string]any{}
					copyOrderFields(g, grade, map[string]string{"chave": "chave", "valor": "valor"})
					values = append(values, g)
				}
				if len(values) > 0 {
					entry["grade"] = values
				}
			}
			entries = append(entries, entry)
		}
		if len(entries) > 0 {
			if group.table == "product_production_items" {
				production[group.key] = entries
			} else {
				out[group.key] = entries
			}
		}
	}
	for _, group := range []struct {
		table, column, key string
		dest               map[string]any
	}{{"product_seo_keywords", "keyword", "keywords", seo}, {"product_production_steps", "etapa", "etapas", production}} {
		children, err := queryChildRows(ctx, r.database, "SELECT * FROM "+group.table+" WHERE account_id = ? AND product_id = ? ORDER BY position", account, row["id"])
		if err != nil {
			return nil, err
		}
		var values []any
		for _, child := range children {
			if v := child[group.column]; v != nil {
				values = append(values, v)
			}
		}
		if len(values) > 0 {
			group.dest[group.key] = values
		}
	}
	if len(seo) > 0 {
		out["seo"] = seo
	}
	if len(production) > 0 {
		out["producao"] = production
	}
	return out, nil
}

func productBool(out, row map[string]any, column, key string) {
	if value, ok := row[column].(int64); ok {
		out[key] = value == 1
	}
}
func productPriceStock(out, row map[string]any) {
	price := map[string]any{}
	orderMoney(price, row, map[string]string{"preco_cents": "preco", "preco_promocional_cents": "precoPromocional", "preco_custo_cents": "precoCusto", "preco_custo_medio_cents": "precoCustoMedio"})
	if len(price) > 0 {
		out["precos"] = price
	}
	stock := map[string]any{}
	copyOrderFields(stock, row, map[string]string{"estoque_dias_preparacao": "diasPreparacao", "estoque_localizacao": "localizacao", "estoque_minimo": "minimo", "estoque_maximo": "maximo", "estoque_quantidade": "quantidade"})
	productBool(stock, row, "estoque_controlar", "controlar")
	productBool(stock, row, "estoque_sob_encomenda", "sobEncomenda")
	if len(stock) > 0 {
		out["estoque"] = stock
	}
}

func init() {
	register("produtos", projection{list: productListProjection, detail: productDetailProjection, refs: []refSpec{
		{path: []string{"produtoPai"}, idKey: "id", target: "produtos"},
		{path: []string{"categoria"}, idKey: "id", target: "categorias/todas"},
		{path: []string{"marca"}, idKey: "id", target: "brands"},
		{path: []string{"fornecedores"}, idKey: "id", target: "contatos"},
		{path: []string{"kit", "produto"}, idKey: "id", target: "produtos"},
		{path: []string{"producao", "produtos", "produto"}, idKey: "id", target: "produtos"},
	}})
}
