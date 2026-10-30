package replicaread

import (
	"context"
	"database/sql"
	"fmt"
)

// This file rebuilds the "full" view in the Olist detail shape: the JSON
// object that GET /produtos/{id} (and the contact and order equivalents)
// returns, with the same keys, nesting and value types. Money stored as
// integer cents comes back as JSON numbers in reais, stored 0/1 flags come
// back as JSON booleans, and stored timestamps come back verbatim. A key is
// present only when its column (or child row) is stored; empty arrays and
// empty objects are omitted because the writer stores nothing for them.
// Sync bookkeeping never appears: only mapped columns are selected.

// fullFields loads the detail-shaped object for one record.
func (reader *Reader) fullFields(ctx context.Context, account, table string, id int64) (map[string]any, error) {
	if reader == nil || reader.database == nil {
		return nil, fmt.Errorf("replicaread: nil database")
	}
	switch table {
	case "products":
		return reader.fullProduct(ctx, account, id)
	case "contacts":
		return reader.fullContact(ctx, account, id)
	default:
		return reader.fullOrder(ctx, account, id)
	}
}

// queryOneRow returns the first row of query as a column map, or false when
// the query matches nothing. Every query filters by account_id.
func queryOneRow(ctx context.Context, database *sql.DB, query string, args ...any) (map[string]any, bool, error) {
	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("replicaread: query full row: %w", err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, false, fmt.Errorf("replicaread: read columns: %w", err)
	}
	if !rows.Next() {
		if err := rows.Close(); err != nil {
			return nil, false, fmt.Errorf("replicaread: read full row: %w", err)
		}
		return nil, false, nil
	}
	record, err := scanRecord(rows, columns)
	if err != nil {
		return nil, false, err
	}
	if err := rows.Close(); err != nil {
		return nil, false, fmt.Errorf("replicaread: read full row: %w", err)
	}
	return record, true, nil
}

// queryChildRows returns every row of a child query in its ORDER BY order.
func queryChildRows(ctx context.Context, database *sql.DB, query string, args ...any) ([]map[string]any, error) {
	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("replicaread: query full children: %w", err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("replicaread: read columns: %w", err)
	}
	var out []map[string]any
	for rows.Next() {
		record, err := scanRecord(rows, columns)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("replicaread: read full children: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("replicaread: read full children: %w", err)
	}
	return out, nil
}

// intColumn reads an INTEGER column as int64.
func intColumn(record map[string]any, column string) (int64, bool) {
	value, ok := record[column]
	if !ok || value == nil {
		return 0, false
	}
	switch amount := value.(type) {
	case int64:
		return amount, true
	case float64:
		return int64(amount), true
	default:
		return 0, false
	}
}

// floatColumn reads a REAL (or INTEGER) column as float64.
func floatColumn(record map[string]any, column string) (float64, bool) {
	value, ok := record[column]
	if !ok || value == nil {
		return 0, false
	}
	switch amount := value.(type) {
	case float64:
		return amount, true
	case int64:
		return float64(amount), true
	default:
		return 0, false
	}
}

// putText copies a TEXT column under key when non-NULL.
func putText(out, record map[string]any, column, key string) {
	if value, ok := record[column]; ok && value != nil {
		if text, ok := stringValue(value); ok {
			out[key] = text
		}
	}
}

// putInt copies an INTEGER column under key when non-NULL.
func putInt(out, record map[string]any, column, key string) {
	if amount, ok := intColumn(record, column); ok {
		out[key] = amount
	}
}

// putFloat copies a REAL column under key when non-NULL.
func putFloat(out, record map[string]any, column, key string) {
	if amount, ok := floatColumn(record, column); ok {
		out[key] = amount
	}
}

// putMoney copies an integer-cents column as reais under key when non-NULL.
func putMoney(out, record map[string]any, column, key string) {
	if amount, ok := intColumn(record, column); ok {
		out[key] = float64(amount) / 100
	}
}

// putFlag copies a 0/1 column as a JSON boolean under key when non-NULL.
func putFlag(out, record map[string]any, column, key string) {
	if amount, ok := intColumn(record, column); ok {
		out[key] = amount == 1
	}
}

// putRef copies an id column as a nested {"id"} object when non-NULL.
func putRef(out, record map[string]any, column, key string) {
	if amount, ok := intColumn(record, column); ok {
		out[key] = map[string]any{"id": amount}
	}
}

// refObject returns the nested {"id"} object for a non-NULL id column.
func refObject(record map[string]any, column string) (map[string]any, bool) {
	if amount, ok := intColumn(record, column); ok {
		return map[string]any{"id": amount}, true
	}
	return nil, false
}

// productMainColumns selects every products column the detail shape can
// carry. Sync bookkeeping is excluded by construction, not filtered later.
const productMainColumns = "id, sku, gtin, descricao, descricao_complementar, tipo, " +
	"tipo_variacao, situacao, unidade, unidade_por_caixa, ncm, origem, " +
	"codigo_lista_servicos, garantia, observacoes, categoria_id, marca_id, produto_pai_id, " +
	"preco_cents, preco_custo_cents, preco_custo_medio_cents, preco_promocional_cents, " +
	"estoque_controlar, estoque_dias_preparacao, estoque_localizacao, estoque_maximo, " +
	"estoque_minimo, estoque_quantidade, estoque_sob_encomenda, " +
	"dimensao_altura, dimensao_comprimento, dimensao_diametro, dimensao_largura, " +
	"dimensao_peso_bruto, dimensao_peso_liquido, dimensao_quantidade_volumes, " +
	"dimensao_embalagem_id, dimensao_embalagem_tipo, dimensao_embalagem_descricao, " +
	"seo_descricao, seo_link_video, seo_slug, seo_titulo, " +
	"tributacao_classe_ipi, tributacao_gtin_embalagem, tributacao_valor_ipi_fixo_cents, " +
	"data_criacao, data_alteracao"

// fullProduct rebuilds the GET /produtos/{id} detail object from the
// products row and its child tables in stable order.
func (reader *Reader) fullProduct(ctx context.Context, account string, id int64) (map[string]any, error) {
	record, found, err := queryOneRow(ctx, reader.database,
		"SELECT "+productMainColumns+" FROM products WHERE account_id = ? AND id = ?", account, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("replicaread: product %d not found", id)
	}
	out := map[string]any{}
	putInt(out, record, "id", "id")
	putText(out, record, "sku", "sku")
	putText(out, record, "descricao", "descricao")
	putText(out, record, "descricao_complementar", "descricaoComplementar")
	putText(out, record, "tipo", "tipo")
	putText(out, record, "situacao", "situacao")
	putRef(out, record, "produto_pai_id", "produtoPai")
	putText(out, record, "unidade", "unidade")
	putText(out, record, "unidade_por_caixa", "unidadePorCaixa")
	putText(out, record, "ncm", "ncm")
	putText(out, record, "gtin", "gtin")
	putText(out, record, "origem", "origem")
	putText(out, record, "garantia", "garantia")
	putText(out, record, "observacoes", "observacoes")
	putRef(out, record, "categoria_id", "categoria")
	putRef(out, record, "marca_id", "marca")
	if prices := productPrices(record); len(prices) > 0 {
		out["precos"] = prices
	}
	if stock := productStock(record); len(stock) > 0 {
		out["estoque"] = stock
	}
	if dimensions := productDimensions(record); len(dimensions) > 0 {
		out["dimensoes"] = dimensions
	}
	if seo := reader.productSEO(ctx, account, id, record); len(seo) > 0 {
		out["seo"] = seo
	}
	if taxation := productTaxation(record); len(taxation) > 0 {
		out["tributacao"] = taxation
	}
	putText(out, record, "codigo_lista_servicos", "codigoListaServicos")
	putText(out, record, "tipo_variacao", "tipoVariacao")
	putText(out, record, "data_criacao", "dataCriacao")
	putText(out, record, "data_alteracao", "dataAlteracao")
	if suppliers, err := reader.productSuppliers(ctx, account, id); err != nil {
		return nil, err
	} else if len(suppliers) > 0 {
		out["fornecedores"] = suppliers
	}
	if variations, err := reader.productVariations(ctx, account, id); err != nil {
		return nil, err
	} else if len(variations) > 0 {
		out["variacoes"] = variations
	}
	if kit, err := reader.productComponents(ctx, account, id, "product_kit_items"); err != nil {
		return nil, err
	} else if len(kit) > 0 {
		out["kit"] = kit
	}
	if production, err := reader.productProduction(ctx, account, id); err != nil {
		return nil, err
	} else if len(production) > 0 {
		out["producao"] = production
	}
	if attachments, err := reader.productAttachments(ctx, account, id); err != nil {
		return nil, err
	} else if len(attachments) > 0 {
		out["anexos"] = attachments
	}
	if tags, err := reader.productTags(ctx, account, id); err != nil {
		return nil, err
	} else if len(tags) > 0 {
		out["tags"] = tags
	}
	if costs, err := reader.productCosts(ctx, account, id); err != nil {
		return nil, err
	} else if len(costs) > 0 {
		out["custos"] = costs
	}
	return out, nil
}

// productPrices rebuilds precos from the products money columns.
func productPrices(record map[string]any) map[string]any {
	prices := map[string]any{}
	putMoney(prices, record, "preco_cents", "preco")
	putMoney(prices, record, "preco_promocional_cents", "precoPromocional")
	putMoney(prices, record, "preco_custo_cents", "precoCusto")
	putMoney(prices, record, "preco_custo_medio_cents", "precoCustoMedio")
	return prices
}

// productStock rebuilds estoque from the products stock columns.
func productStock(record map[string]any) map[string]any {
	stock := map[string]any{}
	putFlag(stock, record, "estoque_controlar", "controlar")
	putFlag(stock, record, "estoque_sob_encomenda", "sobEncomenda")
	putInt(stock, record, "estoque_dias_preparacao", "diasPreparacao")
	putText(stock, record, "estoque_localizacao", "localizacao")
	putFloat(stock, record, "estoque_minimo", "minimo")
	putFloat(stock, record, "estoque_maximo", "maximo")
	putFloat(stock, record, "estoque_quantidade", "quantidade")
	return stock
}

// productDimensions rebuilds dimensoes from the products dimension columns.
func productDimensions(record map[string]any) map[string]any {
	dimensions := map[string]any{}
	putFloat(dimensions, record, "dimensao_altura", "altura")
	putFloat(dimensions, record, "dimensao_comprimento", "comprimento")
	putFloat(dimensions, record, "dimensao_diametro", "diametro")
	putFloat(dimensions, record, "dimensao_largura", "largura")
	putFloat(dimensions, record, "dimensao_peso_bruto", "pesoBruto")
	putFloat(dimensions, record, "dimensao_peso_liquido", "pesoLiquido")
	putInt(dimensions, record, "dimensao_quantidade_volumes", "quantidadeVolumes")
	packaging := map[string]any{}
	putInt(packaging, record, "dimensao_embalagem_id", "id")
	putInt(packaging, record, "dimensao_embalagem_tipo", "tipo")
	putText(packaging, record, "dimensao_embalagem_descricao", "descricao")
	if len(packaging) > 0 {
		dimensions["embalagem"] = packaging
	}
	return dimensions
}

// productSEO rebuilds seo from the products SEO columns plus the
// product_seo_keywords child rows in position order.
func (reader *Reader) productSEO(ctx context.Context, account string, id int64, record map[string]any) map[string]any {
	seo := map[string]any{}
	putText(seo, record, "seo_descricao", "descricao")
	putText(seo, record, "seo_link_video", "linkVideo")
	putText(seo, record, "seo_slug", "slug")
	putText(seo, record, "seo_titulo", "titulo")
	children, err := queryChildRows(ctx, reader.database,
		"SELECT keyword FROM product_seo_keywords WHERE account_id = ? AND product_id = ? ORDER BY position",
		account, id)
	if err == nil {
		var keywords []any
		for _, child := range children {
			if text, ok := child["keyword"]; ok && text != nil {
				if keyword, ok := stringValue(text); ok {
					keywords = append(keywords, keyword)
				}
			}
		}
		if len(keywords) > 0 {
			seo["keywords"] = keywords
		}
	}
	return seo
}

// productTaxation rebuilds tributacao from the products tax columns.
func productTaxation(record map[string]any) map[string]any {
	taxation := map[string]any{}
	putText(taxation, record, "tributacao_classe_ipi", "classeIPI")
	putText(taxation, record, "tributacao_gtin_embalagem", "gtinEmbalagem")
	putMoney(taxation, record, "tributacao_valor_ipi_fixo_cents", "valorIPIFixo")
	return taxation
}

// productSuppliers rebuilds fornecedores[] in position order.
func (reader *Reader) productSuppliers(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT supplier_contact_id, supplier_nome, codigo_produto_no_fornecedor "+
			"FROM product_suppliers WHERE account_id = ? AND product_id = ? ORDER BY position",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		supplier := map[string]any{}
		putInt(supplier, child, "supplier_contact_id", "id")
		putText(supplier, child, "supplier_nome", "nome")
		putText(supplier, child, "codigo_produto_no_fornecedor", "codigoProdutoNoFornecedor")
		out = append(out, supplier)
	}
	return out, nil
}

// productVariations rebuilds variacoes[] by variation id with each
// variation's grade[] in position order.
func (reader *Reader) productVariations(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT variation_id, descricao, sku, gtin, preco_cents, preco_custo_cents, "+
			"preco_custo_medio_cents, preco_promocional_cents, estoque_controlar, "+
			"estoque_dias_preparacao, estoque_localizacao, estoque_maximo, estoque_minimo, "+
			"estoque_quantidade, estoque_sob_encomenda "+
			"FROM product_variations WHERE account_id = ? AND product_id = ? ORDER BY variation_id",
		account, id)
	if err != nil {
		return nil, err
	}
	grades, err := queryChildRows(ctx, reader.database,
		"SELECT variation_id, chave, valor FROM variation_grades "+
			"WHERE account_id = ? AND product_id = ? ORDER BY variation_id, position",
		account, id)
	if err != nil {
		return nil, err
	}
	gradesByVariation := map[int64][]any{}
	for _, grade := range grades {
		variationID, ok := intColumn(grade, "variation_id")
		if !ok {
			continue
		}
		entry := map[string]any{}
		putText(entry, grade, "chave", "chave")
		putText(entry, grade, "valor", "valor")
		gradesByVariation[variationID] = append(gradesByVariation[variationID], entry)
	}
	var out []any
	for _, child := range children {
		variationID, ok := intColumn(child, "variation_id")
		if !ok {
			continue
		}
		variation := map[string]any{"id": variationID}
		putText(variation, child, "descricao", "descricao")
		putText(variation, child, "sku", "sku")
		putText(variation, child, "gtin", "gtin")
		if prices := productPrices(child); len(prices) > 0 {
			variation["precos"] = prices
		}
		if stock := productStock(child); len(stock) > 0 {
			variation["estoque"] = stock
		}
		if grade, ok := gradesByVariation[variationID]; ok {
			variation["grade"] = grade
		}
		out = append(out, variation)
	}
	return out, nil
}

// productComponents rebuilds kit[] (and producao.produtos[]) from a
// component child table in position order.
func (reader *Reader) productComponents(ctx context.Context, account string, id int64, table string) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT component_product_id, quantidade FROM "+table+" "+
			"WHERE account_id = ? AND product_id = ? ORDER BY position",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		component := map[string]any{}
		if product, ok := refObject(child, "component_product_id"); ok {
			component["produto"] = product
		}
		putFloat(component, child, "quantidade", "quantidade")
		out = append(out, component)
	}
	return out, nil
}

// productProduction rebuilds producao from the production steps and items
// child tables in position order.
func (reader *Reader) productProduction(ctx context.Context, account string, id int64) (map[string]any, error) {
	production := map[string]any{}
	steps, err := queryChildRows(ctx, reader.database,
		"SELECT etapa FROM product_production_steps WHERE account_id = ? AND product_id = ? ORDER BY position",
		account, id)
	if err != nil {
		return nil, err
	}
	var etapas []any
	for _, step := range steps {
		if text, ok := step["etapa"]; ok && text != nil {
			if stage, ok := stringValue(text); ok {
				etapas = append(etapas, stage)
			}
		}
	}
	if len(etapas) > 0 {
		production["etapas"] = etapas
	}
	items, err := reader.productComponents(ctx, account, id, "product_production_items")
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		production["produtos"] = items
	}
	return production, nil
}

// productAttachments rebuilds anexos[] by attachment id.
func (reader *Reader) productAttachments(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT attachment_id, externo, url FROM product_attachments "+
			"WHERE account_id = ? AND product_id = ? ORDER BY attachment_id",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		attachmentID, ok := intColumn(child, "attachment_id")
		if !ok {
			continue
		}
		attachment := map[string]any{"id": attachmentID}
		putFlag(attachment, child, "externo", "externo")
		putText(attachment, child, "url", "url")
		out = append(out, attachment)
	}
	return out, nil
}

// productTags rebuilds tags[] by tag id.
func (reader *Reader) productTags(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT tag_id, tag_nome, tag_group_id, tag_group_nome FROM product_tags "+
			"WHERE account_id = ? AND product_id = ? ORDER BY tag_id",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		tagID, ok := intColumn(child, "tag_id")
		if !ok {
			continue
		}
		tag := map[string]any{"id": tagID}
		putText(tag, child, "tag_nome", "nome")
		putInt(tag, child, "tag_group_id", "idGrupoTag")
		putText(tag, child, "tag_group_nome", "nomeGrupoTag")
		out = append(out, tag)
	}
	return out, nil
}

// productCosts rebuilds custos[] from the cost history in recorded_on order.
func (reader *Reader) productCosts(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT recorded_on, cost_cents, sale_price_cents, average_cost_cents, "+
			"recoverable_taxes_cents, balance_before, balance_after "+
			"FROM product_cost_history WHERE account_id = ? AND product_id = ? ORDER BY recorded_on",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		point := map[string]any{}
		putText(point, child, "recorded_on", "data")
		putMoney(point, child, "cost_cents", "precoCusto")
		putMoney(point, child, "sale_price_cents", "precoVenda")
		putMoney(point, child, "average_cost_cents", "custoMedio")
		putMoney(point, child, "recoverable_taxes_cents", "impostosRecuperaveis")
		putFloat(point, child, "balance_before", "saldoAnterior")
		putFloat(point, child, "balance_after", "saldoAtual")
		out = append(out, point)
	}
	return out, nil
}

// contactMainColumns selects every contacts column the detail shape can
// carry. Sync bookkeeping is excluded by construction, not filtered later.
const contactMainColumns = "id, codigo, nome, fantasia, cpf_cnpj, rg, inscricao_estadual, " +
	"inscricao_municipal, email, email_nfe, celular, telefone, telefone_adicional, site, " +
	"tipo_pessoa, situacao, status_crm, seller_id, " +
	"endereco_logradouro, endereco_numero, endereco_complemento, endereco_bairro, " +
	"endereco_municipio, endereco_uf, endereco_cep, endereco_pais, " +
	"endereco_cobranca_logradouro, endereco_cobranca_numero, endereco_cobranca_complemento, " +
	"endereco_cobranca_bairro, endereco_cobranca_municipio, endereco_cobranca_uf, " +
	"endereco_cobranca_cep, endereco_cobranca_pais, " +
	"cpf_mae, cpf_pai, nome_mae, nome_pai, data_nascimento, estado_civil, naturalidade, " +
	"profissao, sexo, limite_credito_cents, regime_tributario, observacoes, " +
	"observacoes_do_contato, data_criacao, data_atualizacao"

// fullContact rebuilds the GET /contatos/{id} detail object from the
// contacts row and its child tables in stable order.
func (reader *Reader) fullContact(ctx context.Context, account string, id int64) (map[string]any, error) {
	record, found, err := queryOneRow(ctx, reader.database,
		"SELECT "+contactMainColumns+" FROM contacts WHERE account_id = ? AND id = ?", account, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("replicaread: contact %d not found", id)
	}
	out := map[string]any{}
	putInt(out, record, "id", "id")
	putText(out, record, "codigo", "codigo")
	putText(out, record, "nome", "nome")
	putText(out, record, "fantasia", "fantasia")
	putText(out, record, "cpf_cnpj", "cpfCnpj")
	putText(out, record, "rg", "rg")
	putText(out, record, "inscricao_estadual", "inscricaoEstadual")
	putText(out, record, "inscricao_municipal", "inscricaoMunicipal")
	putText(out, record, "email", "email")
	putText(out, record, "email_nfe", "emailNfe")
	putText(out, record, "celular", "celular")
	putText(out, record, "telefone", "telefone")
	putText(out, record, "telefone_adicional", "telefoneAdicional")
	putText(out, record, "site", "site")
	putText(out, record, "tipo_pessoa", "tipoPessoa")
	putText(out, record, "situacao", "situacao")
	putText(out, record, "status_crm", "statusCrm")
	if address := contactAddress(record, false); len(address) > 0 {
		out["endereco"] = address
	}
	if billing := contactAddress(record, true); len(billing) > 0 {
		out["enderecoCobranca"] = billing
	}
	putRef(out, record, "seller_id", "vendedor")
	putText(out, record, "cpf_mae", "cpfMae")
	putText(out, record, "cpf_pai", "cpfPai")
	putText(out, record, "nome_mae", "nomeMae")
	putText(out, record, "nome_pai", "nomePai")
	putText(out, record, "data_nascimento", "dataNascimento")
	putInt(out, record, "estado_civil", "estadoCivil")
	putText(out, record, "naturalidade", "naturalidade")
	putText(out, record, "profissao", "profissao")
	putText(out, record, "sexo", "sexo")
	putMoney(out, record, "limite_credito_cents", "limiteCredito")
	putInt(out, record, "regime_tributario", "regimeTributario")
	putText(out, record, "observacoes", "observacoes")
	putText(out, record, "observacoes_do_contato", "observacoesDoContato")
	putText(out, record, "data_criacao", "dataCriacao")
	putText(out, record, "data_atualizacao", "dataAtualizacao")
	if persons, err := reader.contactPersons(ctx, account, id); err != nil {
		return nil, err
	} else if len(persons) > 0 {
		out["contatos"] = persons
	}
	if types, err := reader.contactTypes(ctx, account, id); err != nil {
		return nil, err
	} else if len(types) > 0 {
		out["tipos"] = types
	}
	return out, nil
}

// contactAddress rebuilds endereco (or enderecoCobranca when billing) from
// the inlined address columns sharing one prefix.
func contactAddress(record map[string]any, billing bool) map[string]any {
	prefix := "endereco_"
	if billing {
		prefix = "endereco_cobranca_"
	}
	address := map[string]any{}
	putText(address, record, prefix+"logradouro", "endereco")
	putText(address, record, prefix+"numero", "numero")
	putText(address, record, prefix+"complemento", "complemento")
	putText(address, record, prefix+"bairro", "bairro")
	putText(address, record, prefix+"municipio", "municipio")
	putText(address, record, prefix+"uf", "uf")
	putText(address, record, prefix+"cep", "cep")
	putText(address, record, prefix+"pais", "pais")
	return address
}

// contactPersons rebuilds contatos[] by person id.
func (reader *Reader) contactPersons(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT person_id, nome, email, telefone, ramal, setor FROM contact_persons "+
			"WHERE account_id = ? AND contact_id = ? ORDER BY person_id",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		personID, ok := intColumn(child, "person_id")
		if !ok {
			continue
		}
		person := map[string]any{"id": personID}
		putText(person, child, "nome", "nome")
		putText(person, child, "email", "email")
		putText(person, child, "telefone", "telefone")
		putText(person, child, "ramal", "ramal")
		putText(person, child, "setor", "setor")
		out = append(out, person)
	}
	return out, nil
}

// contactTypes rebuilds tipos[] by type id, carrying the display name the
// writer stored on the contact_types stub or real row.
func (reader *Reader) contactTypes(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT l.type_id, t.nome FROM contact_type_links AS l "+
			"LEFT JOIN contact_types AS t ON t.account_id = l.account_id AND t.id = l.type_id "+
			"WHERE l.account_id = ? AND l.contact_id = ? ORDER BY l.type_id",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		typeID, ok := intColumn(child, "type_id")
		if !ok {
			continue
		}
		entry := map[string]any{"id": typeID}
		putText(entry, child, "nome", "descricao")
		out = append(out, entry)
	}
	return out, nil
}

// orderMainColumns selects every orders column the detail shape can carry.
// The list-only valor_text and data_criacao columns are excluded: they are
// not part of the GET /pedidos/{id} detail. Sync bookkeeping is excluded
// by construction, not filtered later.
const orderMainColumns = "id, numero_pedido, situacao, origem_pedido, data, data_entrega, " +
	"data_envio, data_faturamento, data_prevista, cliente_id, vendedor_id, deposito_id, " +
	"ecommerce_id, ecommerce_numero_pedido_canal_venda, ecommerce_numero_pedido_ecommerce, " +
	"intermediador_id, lista_preco_id, natureza_operacao_id, transportador_id, " +
	"transportador_codigo_rastreamento, transportador_url_rastreamento, " +
	"transportador_frete_por_conta, transportador_forma_envio_id, transportador_forma_frete_id, " +
	"pagamento_condicao, pagamento_categoria_id, pagamento_forma_recebimento_id, " +
	"pagamento_meio_pagamento_id, " +
	"endereco_entrega_bairro, endereco_entrega_cep, endereco_entrega_complemento, " +
	"endereco_entrega_cpf_cnpj, endereco_entrega_endereco, endereco_entrega_inscricao_estadual, " +
	"endereco_entrega_municipio, endereco_entrega_nome_destinatario, endereco_entrega_numero, " +
	"endereco_entrega_pais, endereco_entrega_telefone, endereco_entrega_tipo_pessoa, " +
	"endereco_entrega_uf, " +
	"nota_id, nota_numero, nota_serie, nota_chave_acesso, nota_data_emissao, nota_hora_emissao, " +
	"nota_situacao, nota_valor_cents, id_nota_fiscal, numero_ordem_compra, observacoes, " +
	"observacoes_internas, valor_desconto_cents, valor_frete_cents, " +
	"valor_frete_pago_empresa_cents, valor_outras_despesas_cents, valor_total_pedido_cents, " +
	"valor_total_produtos_cents"

// fullOrder rebuilds the GET /pedidos/{idPedido} detail object from the
// orders row and its child tables in stable order.
func (reader *Reader) fullOrder(ctx context.Context, account string, id int64) (map[string]any, error) {
	record, found, err := queryOneRow(ctx, reader.database,
		"SELECT "+orderMainColumns+" FROM orders WHERE account_id = ? AND id = ?", account, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("replicaread: order %d not found", id)
	}
	out := map[string]any{}
	putInt(out, record, "id", "id")
	putInt(out, record, "numero_pedido", "numeroPedido")
	putInt(out, record, "id_nota_fiscal", "idNotaFiscal")
	putText(out, record, "data_faturamento", "dataFaturamento")
	putMoney(out, record, "valor_total_produtos_cents", "valorTotalProdutos")
	putMoney(out, record, "valor_total_pedido_cents", "valorTotalPedido")
	putRef(out, record, "lista_preco_id", "listaPreco")
	putRef(out, record, "cliente_id", "cliente")
	if address := orderDeliveryAddress(record); len(address) > 0 {
		out["enderecoEntrega"] = address
	}
	if ecommerce := orderEcommerce(record); len(ecommerce) > 0 {
		out["ecommerce"] = ecommerce
	}
	if carrier := orderCarrier(record); len(carrier) > 0 {
		out["transportador"] = carrier
	}
	putRef(out, record, "deposito_id", "deposito")
	putRef(out, record, "vendedor_id", "vendedor")
	putRef(out, record, "natureza_operacao_id", "naturezaOperacao")
	putRef(out, record, "intermediador_id", "intermediador")
	if payment, err := reader.orderPayment(ctx, account, id, record); err != nil {
		return nil, err
	} else if len(payment) > 0 {
		out["pagamento"] = payment
	}
	if items, err := reader.orderItems(ctx, account, id); err != nil {
		return nil, err
	} else if len(items) > 0 {
		out["itens"] = items
	}
	if integrated, err := reader.orderIntegratedPayments(ctx, account, id); err != nil {
		return nil, err
	} else if len(integrated) > 0 {
		out["pagamentosIntegrados"] = integrated
	}
	putInt(out, record, "situacao", "situacao")
	putText(out, record, "data", "data")
	putText(out, record, "data_entrega", "dataEntrega")
	putText(out, record, "numero_ordem_compra", "numeroOrdemCompra")
	putMoney(out, record, "valor_desconto_cents", "valorDesconto")
	putMoney(out, record, "valor_frete_cents", "valorFrete")
	putMoney(out, record, "valor_frete_pago_empresa_cents", "valorFretePagoEmpresa")
	putMoney(out, record, "valor_outras_despesas_cents", "valorOutrasDespesas")
	putText(out, record, "data_prevista", "dataPrevista")
	putText(out, record, "data_envio", "dataEnvio")
	putText(out, record, "observacoes", "observacoes")
	putText(out, record, "observacoes_internas", "observacoesInternas")
	putInt(out, record, "origem_pedido", "origemPedido")
	if invoice := orderInvoice(record); len(invoice) > 0 {
		out["notaFiscal"] = invoice
	}
	if markers, err := reader.orderMarkers(ctx, account, id); err != nil {
		return nil, err
	} else if len(markers) > 0 {
		out["marcadores"] = markers
	}
	return out, nil
}

// orderDeliveryAddress rebuilds enderecoEntrega from its inlined columns.
func orderDeliveryAddress(record map[string]any) map[string]any {
	address := map[string]any{}
	putText(address, record, "endereco_entrega_endereco", "endereco")
	putText(address, record, "endereco_entrega_numero", "numero")
	putText(address, record, "endereco_entrega_complemento", "complemento")
	putText(address, record, "endereco_entrega_bairro", "bairro")
	putText(address, record, "endereco_entrega_municipio", "municipio")
	putText(address, record, "endereco_entrega_cep", "cep")
	putText(address, record, "endereco_entrega_uf", "uf")
	putText(address, record, "endereco_entrega_pais", "pais")
	putText(address, record, "endereco_entrega_nome_destinatario", "nomeDestinatario")
	putText(address, record, "endereco_entrega_cpf_cnpj", "cpfCnpj")
	putText(address, record, "endereco_entrega_tipo_pessoa", "tipoPessoa")
	putText(address, record, "endereco_entrega_telefone", "telefone")
	putText(address, record, "endereco_entrega_inscricao_estadual", "inscricaoEstadual")
	return address
}

// orderEcommerce rebuilds ecommerce from its reference plus the two stored
// channel order numbers.
func orderEcommerce(record map[string]any) map[string]any {
	ecommerce, ok := refObject(record, "ecommerce_id")
	if !ok {
		return map[string]any{}
	}
	putText(ecommerce, record, "ecommerce_numero_pedido_ecommerce", "numeroPedidoEcommerce")
	putText(ecommerce, record, "ecommerce_numero_pedido_canal_venda", "numeroPedidoCanalVenda")
	return ecommerce
}

// orderCarrier rebuilds transportador from its reference, tracking strings
// and method references.
func orderCarrier(record map[string]any) map[string]any {
	carrier, ok := refObject(record, "transportador_id")
	if !ok {
		return map[string]any{}
	}
	putText(carrier, record, "transportador_codigo_rastreamento", "codigoRastreamento")
	putText(carrier, record, "transportador_url_rastreamento", "urlRastreamento")
	putText(carrier, record, "transportador_frete_por_conta", "fretePorConta")
	if envio, ok := refObject(record, "transportador_forma_envio_id"); ok {
		carrier["formaEnvio"] = envio
	}
	if frete, ok := refObject(record, "transportador_forma_frete_id"); ok {
		carrier["formaFrete"] = frete
	}
	return carrier
}

// orderInvoice rebuilds notaFiscal from its reference plus the stored
// inline invoice fields.
func orderInvoice(record map[string]any) map[string]any {
	invoice := map[string]any{}
	putInt(invoice, record, "nota_id", "id")
	putText(invoice, record, "nota_numero", "numero")
	putText(invoice, record, "nota_serie", "serie")
	putText(invoice, record, "nota_chave_acesso", "chaveAcesso")
	putText(invoice, record, "nota_data_emissao", "dataEmissao")
	putText(invoice, record, "nota_hora_emissao", "horaEmissao")
	putMoney(invoice, record, "nota_valor_cents", "valor")
	putText(invoice, record, "nota_situacao", "situacao")
	return invoice
}

// orderPayment rebuilds pagamento from its condition, references and the
// order_installments child rows in installment order.
func (reader *Reader) orderPayment(ctx context.Context, account string, id int64, record map[string]any) (map[string]any, error) {
	payment := map[string]any{}
	putText(payment, record, "pagamento_condicao", "condicaoPagamento")
	if category, ok := refObject(record, "pagamento_categoria_id"); ok {
		payment["categoria"] = category
	}
	if receipt, ok := refObject(record, "pagamento_forma_recebimento_id"); ok {
		payment["formaRecebimento"] = receipt
	}
	if means, ok := refObject(record, "pagamento_meio_pagamento_id"); ok {
		payment["meioPagamento"] = means
	}
	children, err := queryChildRows(ctx, reader.database,
		"SELECT data, dias, valor_cents, observacoes, forma_recebimento_id, meio_pagamento_id, "+
			"transacao_id_externo, transacao_id_pagamento_externo FROM order_installments "+
			"WHERE account_id = ? AND order_id = ? ORDER BY installment",
		account, id)
	if err != nil {
		return nil, err
	}
	var installments []any
	for _, child := range children {
		installment := map[string]any{}
		putText(installment, child, "data", "data")
		putInt(installment, child, "dias", "dias")
		putMoney(installment, child, "valor_cents", "valor")
		putText(installment, child, "observacoes", "observacoes")
		if receipt, ok := refObject(child, "forma_recebimento_id"); ok {
			installment["formaRecebimento"] = receipt
		}
		if means, ok := refObject(child, "meio_pagamento_id"); ok {
			installment["meioPagamento"] = means
		}
		transaction := map[string]any{}
		putText(transaction, child, "transacao_id_externo", "idExterno")
		putText(transaction, child, "transacao_id_pagamento_externo", "idPagamentoExterno")
		if len(transaction) > 0 {
			installment["transacao"] = transaction
		}
		installments = append(installments, installment)
	}
	if len(installments) > 0 {
		payment["parcelas"] = installments
	}
	return payment, nil
}

// orderItems rebuilds itens[] in position order.
func (reader *Reader) orderItems(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT product_id, quantidade, valor_unitario_cents, info_adicional FROM order_items "+
			"WHERE account_id = ? AND order_id = ? ORDER BY position",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		item := map[string]any{}
		if product, ok := refObject(child, "product_id"); ok {
			item["produto"] = product
		}
		putFloat(item, child, "quantidade", "quantidade")
		putMoney(item, child, "valor_unitario_cents", "valorUnitario")
		putText(item, child, "info_adicional", "infoAdicional")
		out = append(out, item)
	}
	return out, nil
}

// orderIntegratedPayments rebuilds pagamentosIntegrados[] in position order.
func (reader *Reader) orderIntegratedPayments(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT tipo_pagamento, codigo_bandeira, codigo_autorizacao, cnpj_intermediador, "+
			"valor_cents FROM order_integrated_payments WHERE account_id = ? AND order_id = ? "+
			"ORDER BY position",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		integrated := map[string]any{}
		putInt(integrated, child, "tipo_pagamento", "tipoPagamento")
		putInt(integrated, child, "codigo_bandeira", "codigoBandeira")
		putText(integrated, child, "codigo_autorizacao", "codigoAutorizacao")
		putText(integrated, child, "cnpj_intermediador", "cnpjIntermediador")
		putMoney(integrated, child, "valor_cents", "valor")
		out = append(out, integrated)
	}
	return out, nil
}

// orderMarkers rebuilds marcadores[] in position order.
func (reader *Reader) orderMarkers(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT descricao FROM order_markers WHERE account_id = ? AND order_id = ? ORDER BY position",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		marker := map[string]any{}
		putText(marker, child, "descricao", "descricao")
		out = append(out, marker)
	}
	return out, nil
}
