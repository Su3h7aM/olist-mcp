package replicaingest

import (
	"encoding/json"
	"fmt"
)

// ProductRow matches the products table columns. Every column except the
// key is nullable; Present records which columns this payload carried with
// a usable value, so a list write updates only those.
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

func (r *ProductRow) set(col string) {
	r.Present[col] = true
}

// productColumns lists every mapped products column in a stable order.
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
func (r *ProductRow) value(col string) any {
	switch col {
	case "sku":
		return r.SKU
	case "gtin":
		return r.GTIN
	case "descricao":
		return r.Descricao
	case "descricao_complementar":
		return r.DescricaoComplementar
	case "tipo":
		return r.Tipo
	case "tipo_variacao":
		return r.TipoVariacao
	case "situacao":
		return r.Situacao
	case "unidade":
		return r.Unidade
	case "unidade_por_caixa":
		return r.UnidadePorCaixa
	case "ncm":
		return r.NCM
	case "origem":
		return r.Origem
	case "codigo_lista_servicos":
		return r.CodigoListaServicos
	case "garantia":
		return r.Garantia
	case "observacoes":
		return r.Observacoes
	case "categoria_id":
		return r.CategoriaID
	case "marca_id":
		return r.MarcaID
	case "produto_pai_id":
		return r.ProdutoPaiID
	case "preco_cents":
		return r.PrecoCents
	case "preco_custo_cents":
		return r.PrecoCustoCents
	case "preco_custo_medio_cents":
		return r.PrecoCustoMedioCents
	case "preco_promocional_cents":
		return r.PrecoPromocionalCents
	case "estoque_controlar":
		return r.EstoqueControlar
	case "estoque_dias_preparacao":
		return r.EstoqueDiasPreparacao
	case "estoque_localizacao":
		return r.EstoqueLocalizacao
	case "estoque_maximo":
		return r.EstoqueMaximo
	case "estoque_minimo":
		return r.EstoqueMinimo
	case "estoque_quantidade":
		return r.EstoqueQuantidade
	case "estoque_sob_encomenda":
		return r.EstoqueSobEncomenda
	case "dimensao_altura":
		return r.DimensaoAltura
	case "dimensao_comprimento":
		return r.DimensaoComprimento
	case "dimensao_diametro":
		return r.DimensaoDiametro
	case "dimensao_largura":
		return r.DimensaoLargura
	case "dimensao_peso_bruto":
		return r.DimensaoPesoBruto
	case "dimensao_peso_liquido":
		return r.DimensaoPesoLiquido
	case "dimensao_quantidade_volumes":
		return r.DimensaoQuantidadeVolumes
	case "dimensao_embalagem_id":
		return r.DimensaoEmbalagemID
	case "dimensao_embalagem_tipo":
		return r.DimensaoEmbalagemTipo
	case "dimensao_embalagem_descricao":
		return r.DimensaoEmbalagemDescricao
	case "seo_descricao":
		return r.SEODescricao
	case "seo_link_video":
		return r.SEOLinkVideo
	case "seo_slug":
		return r.SEOSlug
	case "seo_titulo":
		return r.SEOTitulo
	case "tributacao_classe_ipi":
		return r.TributacaoClasseIPI
	case "tributacao_gtin_embalagem":
		return r.TributacaoGTINEmbalagem
	case "tributacao_valor_ipi_fixo_cents":
		return r.TributacaoValorIPIFixoCents
	case "data_criacao":
		return r.DataCriacao
	case "data_alteracao":
		return r.DataAlteracao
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

func mapProductBase(o rawObj, res *Result, row *ProductRow, prefix string) error {
	if v, ok := optString(o, res, prefix, "sku"); ok {
		row.SKU = v
		row.set("sku")
	}
	if v, ok := optString(o, res, prefix, "gtin"); ok {
		row.GTIN = v
		row.set("gtin")
	}
	if v, ok := optString(o, res, prefix, "descricao"); ok {
		row.Descricao = v
		row.set("descricao")
	}
	if v, ok := optString(o, res, prefix, "tipo"); ok {
		if err := checkEnum(prefix+"tipo", *v, productTipoSet); err != nil {
			return err
		}
		row.Tipo = v
		row.set("tipo")
	}
	if v, ok := optString(o, res, prefix, "tipoVariacao"); ok {
		if err := checkEnum(prefix+"tipoVariacao", *v, productTipoVariacaoSet); err != nil {
			return err
		}
		row.TipoVariacao = v
		row.set("tipo_variacao")
	}
	if v, ok := optString(o, res, prefix, "situacao"); ok {
		if err := checkEnum(prefix+"situacao", *v, productSituacaoSet); err != nil {
			return err
		}
		row.Situacao = v
		row.set("situacao")
	}
	if v, ok := optString(o, res, prefix, "unidade"); ok {
		row.Unidade = v
		row.set("unidade")
	}
	if v, ok := optTime(o, res, prefix, "dataCriacao"); ok {
		row.DataCriacao = v
		row.set("data_criacao")
	}
	if v, ok := optTime(o, res, prefix, "dataAlteracao"); ok {
		row.DataAlteracao = v
		row.set("data_alteracao")
	}
	if precos, ok := optObj(o, res, prefix, "precos"); ok {
		for _, k := range unknownTop(precos, map[string]bool{"preco": true, "precoPromocional": true, "precoCusto": true, "precoCustoMedio": true}) {
			res.add(prefix + "precos." + k)
		}
		if v, ok := optMoney(precos, res, prefix+"precos.", "preco"); ok {
			row.PrecoCents = v
			row.set("preco_cents")
		}
		if v, ok := optMoney(precos, res, prefix+"precos.", "precoCusto"); ok {
			row.PrecoCustoCents = v
			row.set("preco_custo_cents")
		}
		if v, ok := optMoney(precos, res, prefix+"precos.", "precoCustoMedio"); ok {
			row.PrecoCustoMedioCents = v
			row.set("preco_custo_medio_cents")
		}
		if v, ok := optMoney(precos, res, prefix+"precos.", "precoPromocional"); ok {
			row.PrecoPromocionalCents = v
			row.set("preco_promocional_cents")
		}
	}
	return nil
}

// MapProductList maps one /produtos list item (ListagemProdutosResponseModel).
func MapProductList(raw json.RawMessage) (*ProductList, Result, error) {
	var res Result
	o, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, k := range unknownTop(o, productListKnown) {
		res.add(k)
	}
	id, ok := optID(o, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: product list item without id")
	}
	row := newProductRow(*id)
	if err := mapProductBase(o, &res, row, ""); err != nil {
		return nil, res, err
	}
	if estoque, ok := optObj(o, &res, "", "estoque"); ok {
		// EstoqueListagemResponseModel carries only localizacao.
		for _, k := range unknownTop(estoque, map[string]bool{"localizacao": true}) {
			res.add("estoque." + k)
		}
		if v, ok := optString(estoque, &res, "estoque.", "localizacao"); ok {
			row.EstoqueLocalizacao = v
			row.set("estoque_localizacao")
		}
	}
	return &ProductList{Row: row}, res.finish(), nil
}

func mapProductDetailRow(o rawObj, res *Result, row *ProductRow, stubs *[]Stub) error {
	if err := mapProductBase(o, res, row, ""); err != nil {
		return err
	}
	if v, ok := optString(o, res, "", "descricaoComplementar"); ok {
		row.DescricaoComplementar = v
		row.set("descricao_complementar")
	}
	if v, ok := optString(o, res, "", "unidadePorCaixa"); ok {
		row.UnidadePorCaixa = v
		row.set("unidade_por_caixa")
	}
	if v, ok := optString(o, res, "", "ncm"); ok {
		row.NCM = v
		row.set("ncm")
	}
	if v, ok := optString(o, res, "", "codigoListaServicos"); ok {
		row.CodigoListaServicos = v
		row.set("codigo_lista_servicos")
	}
	if v, ok := optString(o, res, "", "garantia"); ok {
		row.Garantia = v
		row.set("garantia")
	}
	if v, ok := optString(o, res, "", "observacoes"); ok {
		row.Observacoes = v
		row.set("observacoes")
	}
	if vv, ok, err := origemToText(o, res, ""); err != nil {
		return err
	} else if ok {
		row.Origem = vv
		row.set("origem")
	}
	if cat, ok := optObj(o, res, "", "categoria"); ok {
		for _, k := range unknownTop(cat, map[string]bool{"id": true, "nome": true, "caminhoCompleto": true}) {
			res.add("categoria." + k)
		}
		if id, ok := optID(cat, res, "categoria.", "id"); ok {
			row.CategoriaID = id
			row.set("categoria_id")
			texts := map[string]string{}
			if nome, ok := optString(cat, res, "categoria.", "nome"); ok {
				texts["descricao"] = *nome
			}
			if cc, ok := optString(cat, res, "categoria.", "caminhoCompleto"); ok {
				texts["caminho_completo"] = *cc
			}
			*stubs = append(*stubs, Stub{Table: "categories", ID: *id, Texts: texts})
		}
	}
	if marca, ok := optObj(o, res, "", "marca"); ok {
		for _, k := range unknownTop(marca, map[string]bool{"id": true, "nome": true}) {
			res.add("marca." + k)
		}
		if id, ok := optID(marca, res, "marca.", "id"); ok {
			row.MarcaID = id
			row.set("marca_id")
			texts := map[string]string{}
			if nome, ok := optString(marca, res, "marca.", "nome"); ok {
				texts["descricao"] = *nome
			}
			*stubs = append(*stubs, Stub{Table: "brands", ID: *id, Texts: texts})
		}
	}
	if pai, ok := optObj(o, res, "", "produtoPai"); ok {
		// ProdutoResponseModel: id, sku, descricao, tipo (P/S here).
		for _, k := range unknownTop(pai, map[string]bool{"id": true, "sku": true, "descricao": true, "tipo": true}) {
			res.add("produtoPai." + k)
		}
		if id, ok := optID(pai, res, "produtoPai.", "id"); ok {
			row.ProdutoPaiID = id
			row.set("produto_pai_id")
			*stubs = append(*stubs, Stub{Table: "products", ID: *id})
		}
	}
	if estoque, ok := optObj(o, res, "", "estoque"); ok {
		for _, k := range unknownTop(estoque, map[string]bool{"controlar": true, "sobEncomenda": true, "diasPreparacao": true, "localizacao": true, "minimo": true, "maximo": true, "quantidade": true}) {
			res.add("estoque." + k)
		}
		if v, ok := optBool(estoque, res, "estoque.", "controlar"); ok {
			row.EstoqueControlar = v
			row.set("estoque_controlar")
		}
		if v, ok := optBool(estoque, res, "estoque.", "sobEncomenda"); ok {
			row.EstoqueSobEncomenda = v
			row.set("estoque_sob_encomenda")
		}
		if v, ok := optInt(estoque, res, "estoque.", "diasPreparacao"); ok {
			row.EstoqueDiasPreparacao = v
			row.set("estoque_dias_preparacao")
		}
		if v, ok := optString(estoque, res, "estoque.", "localizacao"); ok {
			row.EstoqueLocalizacao = v
			row.set("estoque_localizacao")
		}
		if v, ok := optQty(estoque, res, "estoque.", "minimo"); ok {
			row.EstoqueMinimo = v
			row.set("estoque_minimo")
		}
		if v, ok := optQty(estoque, res, "estoque.", "maximo"); ok {
			row.EstoqueMaximo = v
			row.set("estoque_maximo")
		}
		if v, ok := optQty(estoque, res, "estoque.", "quantidade"); ok {
			row.EstoqueQuantidade = v
			row.set("estoque_quantidade")
		}
	}
	if dim, ok := optObj(o, res, "", "dimensoes"); ok {
		for _, k := range unknownTop(dim, map[string]bool{"altura": true, "comprimento": true, "diametro": true, "embalagem": true, "largura": true, "pesoBruto": true, "pesoLiquido": true, "quantidadeVolumes": true}) {
			res.add("dimensoes." + k)
		}
		if v, ok := optQty(dim, res, "dimensoes.", "altura"); ok {
			row.DimensaoAltura = v
			row.set("dimensao_altura")
		}
		if v, ok := optQty(dim, res, "dimensoes.", "comprimento"); ok {
			row.DimensaoComprimento = v
			row.set("dimensao_comprimento")
		}
		if v, ok := optQty(dim, res, "dimensoes.", "diametro"); ok {
			row.DimensaoDiametro = v
			row.set("dimensao_diametro")
		}
		if v, ok := optQty(dim, res, "dimensoes.", "largura"); ok {
			row.DimensaoLargura = v
			row.set("dimensao_largura")
		}
		if v, ok := optQty(dim, res, "dimensoes.", "pesoBruto"); ok {
			row.DimensaoPesoBruto = v
			row.set("dimensao_peso_bruto")
		}
		if v, ok := optQty(dim, res, "dimensoes.", "pesoLiquido"); ok {
			row.DimensaoPesoLiquido = v
			row.set("dimensao_peso_liquido")
		}
		if v, ok := optInt(dim, res, "dimensoes.", "quantidadeVolumes"); ok {
			row.DimensaoQuantidadeVolumes = v
			row.set("dimensao_quantidade_volumes")
		}
		if emb, ok := optObj(dim, res, "dimensoes.", "embalagem"); ok {
			for _, k := range unknownTop(emb, map[string]bool{"descricao": true, "id": true, "tipo": true}) {
				res.add("dimensoes.embalagem." + k)
			}
			if v, ok := optInt(emb, res, "dimensoes.embalagem.", "id"); ok {
				row.DimensaoEmbalagemID = v
				row.set("dimensao_embalagem_id")
			}
			if v, ok := optInt(emb, res, "dimensoes.embalagem.", "tipo"); ok {
				if err := checkIntEnum("dimensoes.embalagem.tipo", *v, embalagemTipoSet); err != nil {
					return err
				}
				row.DimensaoEmbalagemTipo = v
				row.set("dimensao_embalagem_tipo")
			}
			if v, ok := optString(emb, res, "dimensoes.embalagem.", "descricao"); ok {
				row.DimensaoEmbalagemDescricao = v
				row.set("dimensao_embalagem_descricao")
			}
		}
	}
	if seo, ok := optObj(o, res, "", "seo"); ok {
		for _, k := range unknownTop(seo, map[string]bool{"descricao": true, "keywords": true, "linkVideo": true, "slug": true, "titulo": true}) {
			res.add("seo." + k)
		}
		if v, ok := optString(seo, res, "seo.", "descricao"); ok {
			row.SEODescricao = v
			row.set("seo_descricao")
		}
		if v, ok := optString(seo, res, "seo.", "linkVideo"); ok {
			row.SEOLinkVideo = v
			row.set("seo_link_video")
		}
		if v, ok := optString(seo, res, "seo.", "slug"); ok {
			row.SEOSlug = v
			row.set("seo_slug")
		}
		if v, ok := optString(seo, res, "seo.", "titulo"); ok {
			row.SEOTitulo = v
			row.set("seo_titulo")
		}
	}
	if trib, ok := optObj(o, res, "", "tributacao"); ok {
		for _, k := range unknownTop(trib, map[string]bool{"classeIPI": true, "gtinEmbalagem": true, "valorIPIFixo": true}) {
			res.add("tributacao." + k)
		}
		if v, ok := optString(trib, res, "tributacao.", "classeIPI"); ok {
			row.TributacaoClasseIPI = v
			row.set("tributacao_classe_ipi")
		}
		if v, ok := optString(trib, res, "tributacao.", "gtinEmbalagem"); ok {
			row.TributacaoGTINEmbalagem = v
			row.set("tributacao_gtin_embalagem")
		}
		if v, ok := optMoney(trib, res, "tributacao.", "valorIPIFixo"); ok {
			row.TributacaoValorIPIFixoCents = v
			row.set("tributacao_valor_ipi_fixo_cents")
		}
	}
	return nil
}

func mapVariation(raw json.RawMessage, res *Result, prefix string, stubs *[]Stub) (*ProductVariation, []VariationGrade, error) {
	o, err := asObject(raw)
	if err != nil {
		return nil, nil, err
	}
	for _, k := range unknownTop(o, map[string]bool{"descricao": true, "estoque": true, "grade": true, "gtin": true, "id": true, "precos": true, "sku": true}) {
		res.add(prefix + k)
	}
	id, ok := optID(o, res, prefix, "id")
	if !ok {
		res.add(prefix + "id")
		return nil, nil, fmt.Errorf("replicaingest: variation without id")
	}
	v := &ProductVariation{VariationID: *id}
	if s, ok := optString(o, res, prefix, "descricao"); ok {
		v.Descricao = s
	}
	if s, ok := optString(o, res, prefix, "sku"); ok {
		v.SKU = s
	}
	if s, ok := optString(o, res, prefix, "gtin"); ok {
		v.GTIN = s
	}
	if precos, ok := optObj(o, res, prefix, "precos"); ok {
		for _, k := range unknownTop(precos, map[string]bool{"preco": true, "precoPromocional": true, "precoCusto": true, "precoCustoMedio": true}) {
			res.add(prefix + "precos." + k)
		}
		if c, ok := optMoney(precos, res, prefix+"precos.", "preco"); ok {
			v.PrecoCents = c
		}
		if c, ok := optMoney(precos, res, prefix+"precos.", "precoCusto"); ok {
			v.PrecoCustoCents = c
		}
		if c, ok := optMoney(precos, res, prefix+"precos.", "precoCustoMedio"); ok {
			v.PrecoCustoMedioCents = c
		}
		if c, ok := optMoney(precos, res, prefix+"precos.", "precoPromocional"); ok {
			v.PrecoPromocionalCents = c
		}
	}
	if estoque, ok := optObj(o, res, prefix, "estoque"); ok {
		for _, k := range unknownTop(estoque, map[string]bool{"controlar": true, "sobEncomenda": true, "diasPreparacao": true, "localizacao": true, "minimo": true, "maximo": true, "quantidade": true}) {
			res.add(prefix + "estoque." + k)
		}
		if b, ok := optBool(estoque, res, prefix+"estoque.", "controlar"); ok {
			v.EstoqueControlar = b
		}
		if b, ok := optBool(estoque, res, prefix+"estoque.", "sobEncomenda"); ok {
			v.EstoqueSobEncomenda = b
		}
		if n, ok := optInt(estoque, res, prefix+"estoque.", "diasPreparacao"); ok {
			v.EstoqueDiasPreparacao = n
		}
		if s, ok := optString(estoque, res, prefix+"estoque.", "localizacao"); ok {
			v.EstoqueLocalizacao = s
		}
		if f, ok := optQty(estoque, res, prefix+"estoque.", "minimo"); ok {
			v.EstoqueMinimo = f
		}
		if f, ok := optQty(estoque, res, prefix+"estoque.", "maximo"); ok {
			v.EstoqueMaximo = f
		}
		if f, ok := optQty(estoque, res, prefix+"estoque.", "quantidade"); ok {
			v.EstoqueQuantidade = f
		}
	}
	var grades []VariationGrade
	if arr, ok := optArray(o, res, prefix, "grade"); ok {
		for i, item := range arr {
			go_, err := asObject(item)
			if err != nil {
				res.add(prefix + "grade")
				continue
			}
			for _, k := range unknownTop(go_, map[string]bool{"chave": true, "valor": true}) {
				res.add(prefix + "grade." + k)
			}
			g := VariationGrade{VariationID: *id, Position: i}
			if s, ok := optString(go_, res, prefix+"grade.", "chave"); ok {
				g.Chave = s
			}
			if s, ok := optString(go_, res, prefix+"grade.", "valor"); ok {
				g.Valor = s
			}
			grades = append(grades, g)
		}
	}
	_ = stubs
	return v, grades, nil
}

func mapComponent(raw json.RawMessage, res *Result, prefix string, stubs *[]Stub) (*ProductComponent, error) {
	o, err := asObject(raw)
	if err != nil {
		return nil, err
	}
	for _, k := range unknownTop(o, map[string]bool{"produto": true, "quantidade": true}) {
		res.add(prefix + k)
	}
	c := &ProductComponent{}
	if prod, ok := optObj(o, res, prefix, "produto"); ok {
		for _, k := range unknownTop(prod, map[string]bool{"id": true, "sku": true, "descricao": true, "tipo": true}) {
			res.add(prefix + "produto." + k)
		}
		if id, ok := optID(prod, res, prefix+"produto.", "id"); ok {
			c.ComponentProductID = id
			*stubs = append(*stubs, Stub{Table: "products", ID: *id})
		}
	}
	if q, ok := optQty(o, res, prefix, "quantidade"); ok {
		c.Quantidade = q
	}
	return c, nil
}

// MapProductDetail maps one GET /produtos/{id} detail
// (ObterProdutoModelResponse).
func MapProductDetail(raw json.RawMessage) (*ProductDetail, Result, error) {
	var res Result
	o, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, k := range unknownTop(o, productDetailKnown) {
		res.add(k)
	}
	id, ok := optID(o, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: product detail without id")
	}
	d := &ProductDetail{Row: newProductRow(*id)}
	if err := mapProductDetailRow(o, &res, d.Row, &d.Stubs); err != nil {
		return nil, res, err
	}
	if arr, ok := optArray(o, &res, "", "fornecedores"); ok {
		for i, item := range arr {
			fo, err := asObject(item)
			if err != nil {
				res.add("fornecedores")
				continue
			}
			for _, k := range unknownTop(fo, map[string]bool{"codigoProdutoNoFornecedor": true, "id": true, "nome": true}) {
				res.add("fornecedores." + k)
			}
			s := ProductSupplier{Position: i}
			if fid, ok := optID(fo, &res, "fornecedores.", "id"); ok {
				s.SupplierContactID = fid
				texts := map[string]string{}
				if nome, ok := optString(fo, &res, "fornecedores.", "nome"); ok {
					s.SupplierNome = nome
					texts["nome"] = *nome
				}
				d.Stubs = append(d.Stubs, Stub{Table: "contacts", ID: *fid, Texts: texts})
			} else if nome, ok := optString(fo, &res, "fornecedores.", "nome"); ok {
				s.SupplierNome = nome
			}
			if c, ok := optString(fo, &res, "fornecedores.", "codigoProdutoNoFornecedor"); ok {
				s.CodigoProdutoNoFornecedor = c
			}
			d.Suppliers = append(d.Suppliers, s)
		}
	}
	if arr, ok := optArray(o, &res, "", "variacoes"); ok {
		for _, item := range arr {
			v, grades, err := mapVariation(item, &res, "variacoes.", &d.Stubs)
			if err != nil {
				res.add("variacoes.id")
				continue
			}
			d.Variations = append(d.Variations, *v)
			d.Grades = append(d.Grades, grades...)
		}
	}
	if arr, ok := optArray(o, &res, "", "kit"); ok {
		for i, item := range arr {
			c, err := mapComponent(item, &res, "kit.", &d.Stubs)
			if err != nil {
				res.add("kit")
				continue
			}
			c.Position = i
			d.Kit = append(d.Kit, *c)
		}
	}
	if prod, ok := optObj(o, &res, "", "producao"); ok {
		for _, k := range unknownTop(prod, map[string]bool{"etapas": true, "produtos": true}) {
			res.add("producao." + k)
		}
		if arr, ok := optArray(prod, &res, "producao.", "etapas"); ok {
			for _, item := range arr {
				var s string
				if err := json.Unmarshal(item, &s); err != nil {
					res.add("producao.etapas")
					continue
				}
				d.ProductionSteps = append(d.ProductionSteps, s)
			}
		}
		if arr, ok := optArray(prod, &res, "producao.", "produtos"); ok {
			for i, item := range arr {
				c, err := mapComponent(item, &res, "producao.produtos.", &d.Stubs)
				if err != nil {
					res.add("producao.produtos")
					continue
				}
				c.Position = i
				d.ProductionItems = append(d.ProductionItems, *c)
			}
		}
	}
	if arr, ok := optArray(o, &res, "", "anexos"); ok {
		for _, item := range arr {
			ao, err := asObject(item)
			if err != nil {
				res.add("anexos")
				continue
			}
			for _, k := range unknownTop(ao, map[string]bool{"externo": true, "id": true, "url": true}) {
				res.add("anexos." + k)
			}
			aid, ok := optID(ao, &res, "anexos.", "id")
			if !ok {
				res.add("anexos.id")
				continue
			}
			a := ProductAttachment{AttachmentID: *aid}
			if b, ok := optBool(ao, &res, "anexos.", "externo"); ok {
				a.Externo = b
			}
			if u, ok := optString(ao, &res, "anexos.", "url"); ok {
				a.URL = u
			}
			d.Attachments = append(d.Attachments, a)
		}
	}
	if arr, ok := optArray(o, &res, "", "tags"); ok {
		for _, item := range arr {
			to, err := asObject(item)
			if err != nil {
				res.add("tags")
				continue
			}
			for _, k := range unknownTop(to, map[string]bool{"id": true, "idGrupoTag": true, "nome": true, "nomeGrupoTag": true}) {
				res.add("tags." + k)
			}
			tid, ok := optID(to, &res, "tags.", "id")
			if !ok {
				res.add("tags.id")
				continue
			}
			t := ProductTag{TagID: *tid}
			texts := map[string]string{}
			if nome, ok := optString(to, &res, "tags.", "nome"); ok {
				t.TagNome = nome
				texts["nome"] = *nome
			}
			d.Stubs = append(d.Stubs, Stub{Table: "tags", ID: *tid, Texts: texts})
			if gid, ok := optID(to, &res, "tags.", "idGrupoTag"); ok {
				t.TagGroupID = gid
				gtexts := map[string]string{}
				if gn, ok := optString(to, &res, "tags.", "nomeGrupoTag"); ok {
					t.TagGroupNome = gn
					gtexts["nome"] = *gn
				}
				d.Stubs = append(d.Stubs, Stub{Table: "tag_groups", ID: *gid, Texts: gtexts})
			} else if gn, ok := optString(to, &res, "tags.", "nomeGrupoTag"); ok {
				t.TagGroupNome = gn
			}
			d.Tags = append(d.Tags, t)
		}
	}
	if seo, ok := optObj(o, &res, "", "seo"); ok {
		if arr, ok := optArray(seo, &res, "seo.", "keywords"); ok {
			for _, item := range arr {
				var s string
				if err := json.Unmarshal(item, &s); err != nil {
					res.add("seo.keywords")
					continue
				}
				d.Keywords = append(d.Keywords, s)
			}
		}
	}
	if arr, ok := optArray(o, &res, "", "custos"); ok {
		for _, item := range arr {
			cp, ok := mapCostItem(item, &res, "custos.")
			if ok {
				d.Costs = append(d.Costs, cp)
			}
		}
	}
	return d, res.finish(), nil
}
