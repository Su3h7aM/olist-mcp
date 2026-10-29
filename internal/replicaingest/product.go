package replicaingest

import (
	"encoding/json"
	"fmt"
)

// ProductRow matches the products table columns. Every column except the key is nullable; Present records which columns this payload carried with a usable value, so a list write updates only those.
type ProductRow struct {
	ID      int64
	Present map[string]bool

	SKU                   *string
	GTIN                  *string
	Descricao             *string
	DescricaoComplementar *string
	Tipo                  *string
	TipoVariacao          *string
	Situacao              *string
	Unidade               *string
	UnidadePorCaixa       *string
	NCM                   *string
	Origem                *string
	CodigoListaServicos   *string
	Garantia              *string
	Observacoes           *string
	CategoriaID           *int64
	MarcaID               *int64
	ProdutoPaiID          *int64

	PrecoCents            *int64
	PrecoCustoCents       *int64
	PrecoCustoMedioCents  *int64
	PrecoPromocionalCents *int64

	EstoqueControlar      *int
	EstoqueDiasPreparacao *int64
	EstoqueLocalizacao    *string
	EstoqueMaximo         *float64
	EstoqueMinimo         *float64
	EstoqueQuantidade     *float64
	EstoqueSobEncomenda   *int

	DimensaoAltura             *float64
	DimensaoComprimento        *float64
	DimensaoDiametro           *float64
	DimensaoLargura            *float64
	DimensaoPesoBruto          *float64
	DimensaoPesoLiquido        *float64
	DimensaoQuantidadeVolumes  *int64
	DimensaoEmbalagemID        *int64
	DimensaoEmbalagemTipo      *int64
	DimensaoEmbalagemDescricao *string

	SEODescricao *string
	SEOLinkVideo *string
	SEOSlug      *string
	SEOTitulo    *string

	TributacaoClasseIPI         *string
	TributacaoGTINEmbalagem     *string
	TributacaoValorIPIFixoCents *int64

	DataCriacao   *string
	DataAlteracao *string
}

func newProductRow(id int64) *ProductRow {
	return &ProductRow{ID: id, Present: map[string]bool{}}
}

func (row *ProductRow) set(col string) {
	row.Present[col] = true
}

var productColumns = []string{
	"sku", "gtin", "descricao", "descricao_complementar", "tipo", "tipo_variacao", "situacao",
	"unidade", "unidade_por_caixa", "ncm", "origem", "codigo_lista_servicos", "garantia", "observacoes",
	"categoria_id", "marca_id", "produto_pai_id",
	"preco_cents", "preco_custo_cents", "preco_custo_medio_cents", "preco_promocional_cents",
	"estoque_controlar", "estoque_dias_preparacao", "estoque_localizacao", "estoque_maximo", "estoque_minimo", "estoque_quantidade", "estoque_sob_encomenda",
	"dimensao_altura", "dimensao_comprimento", "dimensao_diametro", "dimensao_largura", "dimensao_peso_bruto", "dimensao_peso_liquido", "dimensao_quantidade_volumes", "dimensao_embalagem_id", "dimensao_embalagem_tipo", "dimensao_embalagem_descricao",
	"seo_descricao", "seo_link_video", "seo_slug", "seo_titulo",
	"tributacao_classe_ipi", "tributacao_gtin_embalagem", "tributacao_valor_ipi_fixo_cents",
	"data_criacao", "data_alteracao",
}

// productListColumns is the set of columns the /produtos list item carries
// (ListagemProdutosResponseModel with PrecoProdutoResponseModel and the
// localizacao-only EstoqueListagemResponseModel).
var productListColumns = map[string]bool{
	"sku": true, "gtin": true, "descricao": true, "tipo": true, "tipo_variacao": true,
	"situacao": true, "unidade": true,
	"preco_cents": true, "preco_custo_cents": true, "preco_custo_medio_cents": true,
	"preco_promocional_cents": true,
	"estoque_localizacao":     true,
	"data_criacao":            true, "data_alteracao": true,
}

// value returns the column value for SQL (typed nil pointers become NULL).
func (row *ProductRow) value(col string) any {
	switch col {
	case "sku":
		return row.SKU
	case "gtin":
		return row.GTIN
	case "descricao":
		return row.Descricao
	case "descricao_complementar":
		return row.DescricaoComplementar
	case "tipo":
		return row.Tipo
	case "tipo_variacao":
		return row.TipoVariacao
	case "situacao":
		return row.Situacao
	case "unidade":
		return row.Unidade
	case "unidade_por_caixa":
		return row.UnidadePorCaixa
	case "ncm":
		return row.NCM
	case "origem":
		return row.Origem
	case "codigo_lista_servicos":
		return row.CodigoListaServicos
	case "garantia":
		return row.Garantia
	case "observacoes":
		return row.Observacoes
	case "categoria_id":
		return row.CategoriaID
	case "marca_id":
		return row.MarcaID
	case "produto_pai_id":
		return row.ProdutoPaiID
	case "preco_cents":
		return row.PrecoCents
	case "preco_custo_cents":
		return row.PrecoCustoCents
	case "preco_custo_medio_cents":
		return row.PrecoCustoMedioCents
	case "preco_promocional_cents":
		return row.PrecoPromocionalCents
	case "estoque_controlar":
		return row.EstoqueControlar
	case "estoque_dias_preparacao":
		return row.EstoqueDiasPreparacao
	case "estoque_localizacao":
		return row.EstoqueLocalizacao
	case "estoque_maximo":
		return row.EstoqueMaximo
	case "estoque_minimo":
		return row.EstoqueMinimo
	case "estoque_quantidade":
		return row.EstoqueQuantidade
	case "estoque_sob_encomenda":
		return row.EstoqueSobEncomenda
	case "dimensao_altura":
		return row.DimensaoAltura
	case "dimensao_comprimento":
		return row.DimensaoComprimento
	case "dimensao_diametro":
		return row.DimensaoDiametro
	case "dimensao_largura":
		return row.DimensaoLargura
	case "dimensao_peso_bruto":
		return row.DimensaoPesoBruto
	case "dimensao_peso_liquido":
		return row.DimensaoPesoLiquido
	case "dimensao_quantidade_volumes":
		return row.DimensaoQuantidadeVolumes
	case "dimensao_embalagem_id":
		return row.DimensaoEmbalagemID
	case "dimensao_embalagem_tipo":
		return row.DimensaoEmbalagemTipo
	case "dimensao_embalagem_descricao":
		return row.DimensaoEmbalagemDescricao
	case "seo_descricao":
		return row.SEODescricao
	case "seo_link_video":
		return row.SEOLinkVideo
	case "seo_slug":
		return row.SEOSlug
	case "seo_titulo":
		return row.SEOTitulo
	case "tributacao_classe_ipi":
		return row.TributacaoClasseIPI
	case "tributacao_gtin_embalagem":
		return row.TributacaoGTINEmbalagem
	case "tributacao_valor_ipi_fixo_cents":
		return row.TributacaoValorIPIFixoCents
	case "data_criacao":
		return row.DataCriacao
	case "data_alteracao":
		return row.DataAlteracao
	}
	return nil
}

// ProductVariation matches product_variations.
type ProductVariation struct {
	VariationID           int64
	Descricao             *string
	SKU                   *string
	GTIN                  *string
	PrecoCents            *int64
	PrecoCustoCents       *int64
	PrecoCustoMedioCents  *int64
	PrecoPromocionalCents *int64
	EstoqueControlar      *int
	EstoqueDiasPreparacao *int64
	EstoqueLocalizacao    *string
	EstoqueMaximo         *float64
	EstoqueMinimo         *float64
	EstoqueQuantidade     *float64
	EstoqueSobEncomenda   *int
}

// VariationGrade matches variation_grades.
type VariationGrade struct {
	VariationID int64
	Position    int
	Chave       *string
	Valor       *string
}

// ProductSupplier matches product_suppliers.
type ProductSupplier struct {
	Position                  int
	SupplierContactID         *int64
	SupplierNome              *string
	CodigoProdutoNoFornecedor *string
}

// ProductComponent matches product_kit_items and product_production_items.
type ProductComponent struct {
	Position           int
	ComponentProductID *int64
	Quantidade         *float64
}

// ProductAttachment matches product_attachments.
type ProductAttachment struct {
	AttachmentID int64
	Externo      *int
	URL          *string
}

// ProductTag matches product_tags.
type ProductTag struct {
	TagID        int64
	TagNome      *string
	TagGroupID   *int64
	TagGroupNome *string
}

// CostPoint matches product_cost_history.
type CostPoint struct {
	RecordedOn            string
	CostCents             *int64
	SalePriceCents        *int64
	AverageCostCents      *int64
	RecoverableTaxesCents *int64
	BalanceBefore         *float64
	BalanceAfter          *float64
}

// ProductList is one mapped /produtos list item.
type ProductList struct {
	Row   *ProductRow
	Stubs []Stub
}

// ProductDetail is one mapped /produtos/{id} detail.
type ProductDetail struct {
	Row             *ProductRow
	Variations      []ProductVariation
	Grades          []VariationGrade
	Suppliers       []ProductSupplier
	Kit             []ProductComponent
	ProductionItems []ProductComponent
	ProductionSteps []string
	Attachments     []ProductAttachment
	Tags            []ProductTag
	Keywords        []string
	Costs           []CostPoint
	Stubs           []Stub
}

var productListKnown = map[string]bool{
	"id": true, "sku": true, "descricao": true, "tipo": true, "situacao": true,
	"dataCriacao": true, "dataAlteracao": true, "unidade": true, "gtin": true,
	"precos": true, "estoque": true, "tipoVariacao": true,
}

var productDetailKnown = map[string]bool{
	"id": true, "sku": true, "descricao": true, "descricaoComplementar": true,
	"tipo": true, "situacao": true, "produtoPai": true, "unidade": true,
	"unidadePorCaixa": true, "ncm": true, "gtin": true, "origem": true,
	"garantia": true, "observacoes": true, "categoria": true, "marca": true,
	"dimensoes": true, "precos": true, "estoque": true, "fornecedores": true,
	"seo": true, "tributacao": true, "anexos": true, "variacoes": true,
	"kit": true, "producao": true, "codigoListaServicos": true,
	"tipoVariacao": true, "tags": true, "custos": true,
	// Carried on the list shape and accepted here when present.
	"dataCriacao": true, "dataAlteracao": true,
}

func mapProductBase(object rawObj, res *Result, row *ProductRow, prefix string) error {
	if value, ok := optString(object, res, prefix, "sku"); ok {
		row.SKU = value
		row.set("sku")
	}
	if gtinValue, ok := optString(object, res, prefix, "gtin"); ok {
		row.GTIN = gtinValue
		row.set("gtin")
	}
	if descricaoValue, ok := optString(object, res, prefix, "descricao"); ok {
		row.Descricao = descricaoValue
		row.set("descricao")
	}
	if tipoValue, ok := optString(object, res, prefix, "tipo"); ok {
		if err := checkEnum(prefix+"tipo", *tipoValue, productTipoSet); err != nil {
			return err
		}
		row.Tipo = tipoValue
		row.set("tipo")
	}
	if tipoVariacaoValue, ok := optString(object, res, prefix, "tipoVariacao"); ok {
		if err := checkEnum(prefix+"tipoVariacao", *tipoVariacaoValue, productTipoVariacaoSet); err != nil {
			return err
		}
		row.TipoVariacao = tipoVariacaoValue
		row.set("tipo_variacao")
	}
	if situacaoValue, ok := optString(object, res, prefix, "situacao"); ok {
		if err := checkEnum(prefix+"situacao", *situacaoValue, productSituacaoSet); err != nil {
			return err
		}
		row.Situacao = situacaoValue
		row.set("situacao")
	}
	if unidadeValue, ok := optString(object, res, prefix, "unidade"); ok {
		row.Unidade = unidadeValue
		row.set("unidade")
	}
	if dataCriacaoValue, ok := optTime(object, res, prefix, "dataCriacao"); ok {
		row.DataCriacao = dataCriacaoValue
		row.set("data_criacao")
	}
	if dataAlteracaoValue, ok := optTime(object, res, prefix, "dataAlteracao"); ok {
		row.DataAlteracao = dataAlteracaoValue
		row.set("data_alteracao")
	}
	if prices, ok := optObj(object, res, prefix, "precos"); ok {
		for _, key := range unknownTop(prices, map[string]bool{"preco": true, "precoPromocional": true, "precoCusto": true, "precoCustoMedio": true}) {
			res.add(prefix + "precos." + key)
		}
		if precoValue, ok := optMoney(prices, res, prefix+"precos.", "preco"); ok {
			row.PrecoCents = precoValue
			row.set("preco_cents")
		}
		if precoCustoValue, ok := optMoney(prices, res, prefix+"precos.", "precoCusto"); ok {
			row.PrecoCustoCents = precoCustoValue
			row.set("preco_custo_cents")
		}
		if precoCustoMedioValue, ok := optMoney(prices, res, prefix+"precos.", "precoCustoMedio"); ok {
			row.PrecoCustoMedioCents = precoCustoMedioValue
			row.set("preco_custo_medio_cents")
		}
		if precoPromocionalValue, ok := optMoney(prices, res, prefix+"precos.", "precoPromocional"); ok {
			row.PrecoPromocionalCents = precoPromocionalValue
			row.set("preco_promocional_cents")
		}
	}
	return nil
}

// MapProductList maps one /produtos list item (ListagemProdutosResponseModel).
func MapProductList(raw json.RawMessage) (*ProductList, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, productListKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: product list item without id")
	}
	row := newProductRow(*id)
	if err := mapProductBase(object, &res, row, ""); err != nil {
		return nil, res, err
	}
	if stock, ok := optObj(object, &res, "", "estoque"); ok {
		// EstoqueListagemResponseModel carries only localizacao.
		for _, stockKey := range unknownTop(stock, map[string]bool{"localizacao": true}) {
			res.add("estoque." + stockKey)
		}
		if value, ok := optString(stock, &res, "estoque.", "localizacao"); ok {
			row.EstoqueLocalizacao = value
			row.set("estoque_localizacao")
		}
	}
	return &ProductList{Row: row}, res.finish(), nil
}

func mapProductDetailRow(object rawObj, res *Result, row *ProductRow, stubs *[]Stub) error {
	if err := mapProductBase(object, res, row, ""); err != nil {
		return err
	}
	if value, ok := optString(object, res, "", "descricaoComplementar"); ok {
		row.DescricaoComplementar = value
		row.set("descricao_complementar")
	}
	if unidadePorCaixaValue, ok := optString(object, res, "", "unidadePorCaixa"); ok {
		row.UnidadePorCaixa = unidadePorCaixaValue
		row.set("unidade_por_caixa")
	}
	if ncmValue, ok := optString(object, res, "", "ncm"); ok {
		row.NCM = ncmValue
		row.set("ncm")
	}
	if codigoListaServicosValue, ok := optString(object, res, "", "codigoListaServicos"); ok {
		row.CodigoListaServicos = codigoListaServicosValue
		row.set("codigo_lista_servicos")
	}
	if garantiaValue, ok := optString(object, res, "", "garantia"); ok {
		row.Garantia = garantiaValue
		row.set("garantia")
	}
	if observacoesValue, ok := optString(object, res, "", "observacoes"); ok {
		row.Observacoes = observacoesValue
		row.set("observacoes")
	}
	if originText, ok, err := origemToText(object, res, ""); err != nil {
		return err
	} else if ok {
		row.Origem = originText
		row.set("origem")
	}
	if category, ok := optObj(object, res, "", "categoria"); ok {
		for _, key := range unknownTop(category, map[string]bool{"id": true, "nome": true, "caminhoCompleto": true}) {
			res.add("categoria." + key)
		}
		if id, ok := optID(category, res, "categoria.", "id"); ok {
			row.CategoriaID = id
			row.set("categoria_id")
			texts := map[string]string{}
			if nome, ok := optString(category, res, "categoria.", "nome"); ok {
				texts["descricao"] = *nome
			}
			if categoryPath, ok := optString(category, res, "categoria.", "caminhoCompleto"); ok {
				texts["caminho_completo"] = *categoryPath
			}
			*stubs = append(*stubs, Stub{Table: "categories", ID: *id, Texts: texts})
		}
	}
	if brand, ok := optObj(object, res, "", "marca"); ok {
		for _, brandKey := range unknownTop(brand, map[string]bool{"id": true, "nome": true}) {
			res.add("marca." + brandKey)
		}
		if id, ok := optID(brand, res, "marca.", "id"); ok {
			row.MarcaID = id
			row.set("marca_id")
			texts := map[string]string{}
			if nome, ok := optString(brand, res, "marca.", "nome"); ok {
				texts["descricao"] = *nome
			}
			*stubs = append(*stubs, Stub{Table: "brands", ID: *id, Texts: texts})
		}
	}
	if parent, ok := optObj(object, res, "", "produtoPai"); ok {
		// ProdutoResponseModel: id, sku, descricao, tipo (P/S here).
		for _, parentKey := range unknownTop(parent, map[string]bool{"id": true, "sku": true, "descricao": true, "tipo": true}) {
			res.add("produtoPai." + parentKey)
		}
		if id, ok := optID(parent, res, "produtoPai.", "id"); ok {
			row.ProdutoPaiID = id
			row.set("produto_pai_id")
			*stubs = append(*stubs, Stub{Table: "products", ID: *id})
		}
	}
	if stock, ok := optObj(object, res, "", "estoque"); ok {
		for _, stockKey := range unknownTop(stock, map[string]bool{"controlar": true, "sobEncomenda": true, "diasPreparacao": true, "localizacao": true, "minimo": true, "maximo": true, "quantidade": true}) {
			res.add("estoque." + stockKey)
		}
		if controlarValue, ok := optBool(stock, res, "estoque.", "controlar"); ok {
			row.EstoqueControlar = controlarValue
			row.set("estoque_controlar")
		}
		if sobEncomendaValue, ok := optBool(stock, res, "estoque.", "sobEncomenda"); ok {
			row.EstoqueSobEncomenda = sobEncomendaValue
			row.set("estoque_sob_encomenda")
		}
		if diasPreparacaoValue, ok := optInt(stock, res, "estoque.", "diasPreparacao"); ok {
			row.EstoqueDiasPreparacao = diasPreparacaoValue
			row.set("estoque_dias_preparacao")
		}
		if localizacaoValue, ok := optString(stock, res, "estoque.", "localizacao"); ok {
			row.EstoqueLocalizacao = localizacaoValue
			row.set("estoque_localizacao")
		}
		if minimoValue, ok := optQty(stock, res, "estoque.", "minimo"); ok {
			row.EstoqueMinimo = minimoValue
			row.set("estoque_minimo")
		}
		if maximoValue, ok := optQty(stock, res, "estoque.", "maximo"); ok {
			row.EstoqueMaximo = maximoValue
			row.set("estoque_maximo")
		}
		if quantidadeValue, ok := optQty(stock, res, "estoque.", "quantidade"); ok {
			row.EstoqueQuantidade = quantidadeValue
			row.set("estoque_quantidade")
		}
	}
	if dimensions, ok := optObj(object, res, "", "dimensoes"); ok {
		for _, dimensionKey := range unknownTop(dimensions, map[string]bool{"altura": true, "comprimento": true, "diametro": true, "embalagem": true, "largura": true, "pesoBruto": true, "pesoLiquido": true, "quantidadeVolumes": true}) {
			res.add("dimensoes." + dimensionKey)
		}
		if alturaValue, ok := optQty(dimensions, res, "dimensoes.", "altura"); ok {
			row.DimensaoAltura = alturaValue
			row.set("dimensao_altura")
		}
		if comprimentoValue, ok := optQty(dimensions, res, "dimensoes.", "comprimento"); ok {
			row.DimensaoComprimento = comprimentoValue
			row.set("dimensao_comprimento")
		}
		if diametroValue, ok := optQty(dimensions, res, "dimensoes.", "diametro"); ok {
			row.DimensaoDiametro = diametroValue
			row.set("dimensao_diametro")
		}
		if larguraValue, ok := optQty(dimensions, res, "dimensoes.", "largura"); ok {
			row.DimensaoLargura = larguraValue
			row.set("dimensao_largura")
		}
		if pesoBrutoValue, ok := optQty(dimensions, res, "dimensoes.", "pesoBruto"); ok {
			row.DimensaoPesoBruto = pesoBrutoValue
			row.set("dimensao_peso_bruto")
		}
		if pesoLiquidoValue, ok := optQty(dimensions, res, "dimensoes.", "pesoLiquido"); ok {
			row.DimensaoPesoLiquido = pesoLiquidoValue
			row.set("dimensao_peso_liquido")
		}
		if quantidadeVolumesValue, ok := optInt(dimensions, res, "dimensoes.", "quantidadeVolumes"); ok {
			row.DimensaoQuantidadeVolumes = quantidadeVolumesValue
			row.set("dimensao_quantidade_volumes")
		}
		if packaging, ok := optObj(dimensions, res, "dimensoes.", "embalagem"); ok {
			for _, packagingKey := range unknownTop(packaging, map[string]bool{"descricao": true, "id": true, "tipo": true}) {
				res.add("dimensoes.embalagem." + packagingKey)
			}
			if idValue, ok := optInt(packaging, res, "dimensoes.embalagem.", "id"); ok {
				row.DimensaoEmbalagemID = idValue
				row.set("dimensao_embalagem_id")
			}
			if tipoValue, ok := optInt(packaging, res, "dimensoes.embalagem.", "tipo"); ok {
				if err := checkIntEnum("dimensoes.embalagem.tipo", *tipoValue, embalagemTipoSet); err != nil {
					return err
				}
				row.DimensaoEmbalagemTipo = tipoValue
				row.set("dimensao_embalagem_tipo")
			}
			if descricaoValue, ok := optString(packaging, res, "dimensoes.embalagem.", "descricao"); ok {
				row.DimensaoEmbalagemDescricao = descricaoValue
				row.set("dimensao_embalagem_descricao")
			}
		}
	}
	if seo, ok := optObj(object, res, "", "seo"); ok {
		for _, seoKey := range unknownTop(seo, map[string]bool{"descricao": true, "keywords": true, "linkVideo": true, "slug": true, "titulo": true}) {
			res.add("seo." + seoKey)
		}
		if seoDescription, ok := optString(seo, res, "seo.", "descricao"); ok {
			row.SEODescricao = seoDescription
			row.set("seo_descricao")
		}
		if linkVideoValue, ok := optString(seo, res, "seo.", "linkVideo"); ok {
			row.SEOLinkVideo = linkVideoValue
			row.set("seo_link_video")
		}
		if slugValue, ok := optString(seo, res, "seo.", "slug"); ok {
			row.SEOSlug = slugValue
			row.set("seo_slug")
		}
		if tituloValue, ok := optString(seo, res, "seo.", "titulo"); ok {
			row.SEOTitulo = tituloValue
			row.set("seo_titulo")
		}
	}
	if tax, ok := optObj(object, res, "", "tributacao"); ok {
		for _, taxKey := range unknownTop(tax, map[string]bool{"classeIPI": true, "gtinEmbalagem": true, "valorIPIFixo": true}) {
			res.add("tributacao." + taxKey)
		}
		if classeIPIValue, ok := optString(tax, res, "tributacao.", "classeIPI"); ok {
			row.TributacaoClasseIPI = classeIPIValue
			row.set("tributacao_classe_ipi")
		}
		if gtinEmbalagemValue, ok := optString(tax, res, "tributacao.", "gtinEmbalagem"); ok {
			row.TributacaoGTINEmbalagem = gtinEmbalagemValue
			row.set("tributacao_gtin_embalagem")
		}
		if valorIPIFixoValue, ok := optMoney(tax, res, "tributacao.", "valorIPIFixo"); ok {
			row.TributacaoValorIPIFixoCents = valorIPIFixoValue
			row.set("tributacao_valor_ipi_fixo_cents")
		}
	}
	return nil
}

func mapVariation(raw json.RawMessage, res *Result, prefix string, stubs *[]Stub) (*ProductVariation, []VariationGrade, error) {
	object, err := asObject(raw)
	if err != nil {
		return nil, nil, err
	}
	for _, key := range unknownTop(object, map[string]bool{"descricao": true, "estoque": true, "grade": true, "gtin": true, "id": true, "precos": true, "sku": true}) {
		res.add(prefix + key)
	}
	id, ok := optID(object, res, prefix, "id")
	if !ok {
		res.add(prefix + "id")
		return nil, nil, fmt.Errorf("replicaingest: variation without id")
	}
	variation := &ProductVariation{VariationID: *id}
	if description, ok := optString(object, res, prefix, "descricao"); ok {
		variation.Descricao = description
	}
	if skuText, ok := optString(object, res, prefix, "sku"); ok {
		variation.SKU = skuText
	}
	if gtinText, ok := optString(object, res, prefix, "gtin"); ok {
		variation.GTIN = gtinText
	}
	if prices, ok := optObj(object, res, prefix, "precos"); ok {
		for _, priceKey := range unknownTop(prices, map[string]bool{"preco": true, "precoPromocional": true, "precoCusto": true, "precoCustoMedio": true}) {
			res.add(prefix + "precos." + priceKey)
		}
		if priceCents, ok := optMoney(prices, res, prefix+"precos.", "preco"); ok {
			variation.PrecoCents = priceCents
		}
		if precoCustoColumn, ok := optMoney(prices, res, prefix+"precos.", "precoCusto"); ok {
			variation.PrecoCustoCents = precoCustoColumn
		}
		if precoCustoMedioColumn, ok := optMoney(prices, res, prefix+"precos.", "precoCustoMedio"); ok {
			variation.PrecoCustoMedioCents = precoCustoMedioColumn
		}
		if precoPromocionalColumn, ok := optMoney(prices, res, prefix+"precos.", "precoPromocional"); ok {
			variation.PrecoPromocionalCents = precoPromocionalColumn
		}
	}
	if stock, ok := optObj(object, res, prefix, "estoque"); ok {
		for _, stockKey := range unknownTop(stock, map[string]bool{"controlar": true, "sobEncomenda": true, "diasPreparacao": true, "localizacao": true, "minimo": true, "maximo": true, "quantidade": true}) {
			res.add(prefix + "estoque." + stockKey)
		}
		if controlarValue, ok := optBool(stock, res, prefix+"estoque.", "controlar"); ok {
			variation.EstoqueControlar = controlarValue
		}
		if sobEncomendaValue, ok := optBool(stock, res, prefix+"estoque.", "sobEncomenda"); ok {
			variation.EstoqueSobEncomenda = sobEncomendaValue
		}
		if prepDays, ok := optInt(stock, res, prefix+"estoque.", "diasPreparacao"); ok {
			variation.EstoqueDiasPreparacao = prepDays
		}
		if localizacaoText, ok := optString(stock, res, prefix+"estoque.", "localizacao"); ok {
			variation.EstoqueLocalizacao = localizacaoText
		}
		if minimumQuantity, ok := optQty(stock, res, prefix+"estoque.", "minimo"); ok {
			variation.EstoqueMinimo = minimumQuantity
		}
		if maximumQuantity, ok := optQty(stock, res, prefix+"estoque.", "maximo"); ok {
			variation.EstoqueMaximo = maximumQuantity
		}
		if stockQuantity, ok := optQty(stock, res, prefix+"estoque.", "quantidade"); ok {
			variation.EstoqueQuantidade = stockQuantity
		}
	}
	var grades []VariationGrade
	if arr, ok := optArray(object, res, prefix, "grade"); ok {
		for position, item := range arr {
			gradeObject, err := asObject(item)
			if err != nil {
				res.add(prefix + "grade")
				continue
			}
			for _, gradeKey := range unknownTop(gradeObject, map[string]bool{"chave": true, "valor": true}) {
				res.add(prefix + "grade." + gradeKey)
			}
			grade := VariationGrade{VariationID: *id, Position: position}
			if chaveText, ok := optString(gradeObject, res, prefix+"grade.", "chave"); ok {
				grade.Chave = chaveText
			}
			if valorText, ok := optString(gradeObject, res, prefix+"grade.", "valor"); ok {
				grade.Valor = valorText
			}
			grades = append(grades, grade)
		}
	}
	_ = stubs
	return variation, grades, nil
}

func mapComponent(raw json.RawMessage, res *Result, prefix string, stubs *[]Stub) (*ProductComponent, error) {
	object, err := asObject(raw)
	if err != nil {
		return nil, err
	}
	for _, key := range unknownTop(object, map[string]bool{"produto": true, "quantidade": true}) {
		res.add(prefix + key)
	}
	component := &ProductComponent{}
	if componentProduct, ok := optObj(object, res, prefix, "produto"); ok {
		for _, componentProductKey := range unknownTop(componentProduct, map[string]bool{"id": true, "sku": true, "descricao": true, "tipo": true}) {
			res.add(prefix + "produto." + componentProductKey)
		}
		if id, ok := optID(componentProduct, res, prefix+"produto.", "id"); ok {
			component.ComponentProductID = id
			*stubs = append(*stubs, Stub{Table: "products", ID: *id})
		}
	}
	if quantity, ok := optQty(object, res, prefix, "quantidade"); ok {
		component.Quantidade = quantity
	}
	return component, nil
}

// MapProductDetail maps one GET /produtos/{id} detail (ObterProdutoModelResponse).
func MapProductDetail(raw json.RawMessage) (*ProductDetail, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, productDetailKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: product detail without id")
	}
	detail := &ProductDetail{Row: newProductRow(*id)}
	if err := mapProductDetailRow(object, &res, detail.Row, &detail.Stubs); err != nil {
		return nil, res, err
	}
	if arr, ok := optArray(object, &res, "", "fornecedores"); ok {
		for position, item := range arr {
			supplierObject, err := asObject(item)
			if err != nil {
				res.add("fornecedores")
				continue
			}
			for _, supplierKey := range unknownTop(supplierObject, map[string]bool{"codigoProdutoNoFornecedor": true, "id": true, "nome": true}) {
				res.add("fornecedores." + supplierKey)
			}
			supplier := ProductSupplier{Position: position}
			if supplierID, ok := optID(supplierObject, &res, "fornecedores.", "id"); ok {
				supplier.SupplierContactID = supplierID
				texts := map[string]string{}
				if nome, ok := optString(supplierObject, &res, "fornecedores.", "nome"); ok {
					supplier.SupplierNome = nome
					texts["nome"] = *nome
				}
				detail.Stubs = append(detail.Stubs, Stub{Table: "contacts", ID: *supplierID, Texts: texts})
			} else if nome, ok := optString(supplierObject, &res, "fornecedores.", "nome"); ok {
				supplier.SupplierNome = nome
			}
			if supplierCode, ok := optString(supplierObject, &res, "fornecedores.", "codigoProdutoNoFornecedor"); ok {
				supplier.CodigoProdutoNoFornecedor = supplierCode
			}
			detail.Suppliers = append(detail.Suppliers, supplier)
		}
	}
	if arr, ok := optArray(object, &res, "", "variacoes"); ok {
		for _, item := range arr {
			value, grades, err := mapVariation(item, &res, "variacoes.", &detail.Stubs)
			if err != nil {
				res.add("variacoes.id")
				continue
			}
			detail.Variations = append(detail.Variations, *value)
			detail.Grades = append(detail.Grades, grades...)
		}
	}
	if arr, ok := optArray(object, &res, "", "kit"); ok {
		for kitPosition, item := range arr {
			kitComponent, err := mapComponent(item, &res, "kit.", &detail.Stubs)
			if err != nil {
				res.add("kit")
				continue
			}
			kitComponent.Position = kitPosition
			detail.Kit = append(detail.Kit, *kitComponent)
		}
	}
	if production, ok := optObj(object, &res, "", "producao"); ok {
		for _, productionKey := range unknownTop(production, map[string]bool{"etapas": true, "produtos": true}) {
			res.add("producao." + productionKey)
		}
		if arr, ok := optArray(production, &res, "producao.", "etapas"); ok {
			for _, item := range arr {
				var productionStep string
				if err := json.Unmarshal(item, &productionStep); err != nil {
					res.add("producao.etapas")
					continue
				}
				detail.ProductionSteps = append(detail.ProductionSteps, productionStep)
			}
		}
		if arr, ok := optArray(production, &res, "producao.", "produtos"); ok {
			for productionPosition, item := range arr {
				productionComponent, err := mapComponent(item, &res, "producao.produtos.", &detail.Stubs)
				if err != nil {
					res.add("producao.produtos")
					continue
				}
				productionComponent.Position = productionPosition
				detail.ProductionItems = append(detail.ProductionItems, *productionComponent)
			}
		}
	}
	if arr, ok := optArray(object, &res, "", "anexos"); ok {
		for _, item := range arr {
			attachmentObject, err := asObject(item)
			if err != nil {
				res.add("anexos")
				continue
			}
			for _, attachmentKey := range unknownTop(attachmentObject, map[string]bool{"externo": true, "id": true, "url": true}) {
				res.add("anexos." + attachmentKey)
			}
			attachmentID, ok := optID(attachmentObject, &res, "anexos.", "id")
			if !ok {
				res.add("anexos.id")
				continue
			}
			attachment := ProductAttachment{AttachmentID: *attachmentID}
			if externoValue, ok := optBool(attachmentObject, &res, "anexos.", "externo"); ok {
				attachment.Externo = externoValue
			}
			if urlItem, ok := optString(attachmentObject, &res, "anexos.", "url"); ok {
				attachment.URL = urlItem
			}
			detail.Attachments = append(detail.Attachments, attachment)
		}
	}
	if arr, ok := optArray(object, &res, "", "tags"); ok {
		for _, item := range arr {
			tagObject, err := asObject(item)
			if err != nil {
				res.add("tags")
				continue
			}
			for _, tagKey := range unknownTop(tagObject, map[string]bool{"id": true, "idGrupoTag": true, "nome": true, "nomeGrupoTag": true}) {
				res.add("tags." + tagKey)
			}
			tagID, ok := optID(tagObject, &res, "tags.", "id")
			if !ok {
				res.add("tags.id")
				continue
			}
			tag := ProductTag{TagID: *tagID}
			texts := map[string]string{}
			if nome, ok := optString(tagObject, &res, "tags.", "nome"); ok {
				tag.TagNome = nome
				texts["nome"] = *nome
			}
			detail.Stubs = append(detail.Stubs, Stub{Table: "tags", ID: *tagID, Texts: texts})
			if groupID, ok := optID(tagObject, &res, "tags.", "idGrupoTag"); ok {
				tag.TagGroupID = groupID
				groupTexts := map[string]string{}
				if tagGroupName, ok := optString(tagObject, &res, "tags.", "nomeGrupoTag"); ok {
					tag.TagGroupNome = tagGroupName
					groupTexts["nome"] = *tagGroupName
				}
				detail.Stubs = append(detail.Stubs, Stub{Table: "tag_groups", ID: *groupID, Texts: groupTexts})
			} else if tagGroupName, ok := optString(tagObject, &res, "tags.", "nomeGrupoTag"); ok {
				tag.TagGroupNome = tagGroupName
			}
			detail.Tags = append(detail.Tags, tag)
		}
	}
	if seo, ok := optObj(object, &res, "", "seo"); ok {
		if arr, ok := optArray(seo, &res, "seo.", "keywords"); ok {
			for _, item := range arr {
				var keyword string
				if err := json.Unmarshal(item, &keyword); err != nil {
					res.add("seo.keywords")
					continue
				}
				detail.Keywords = append(detail.Keywords, keyword)
			}
		}
	}
	if arr, ok := optArray(object, &res, "", "custos"); ok {
		for _, item := range arr {
			costPoint, ok := mapCostItem(item, &res, "custos.")
			if ok {
				detail.Costs = append(detail.Costs, costPoint)
			}
		}
	}
	return detail, res.finish(), nil
}
