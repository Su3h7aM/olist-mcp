package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"
)

type InvoiceRow struct {
	ID        int64
	Present   map[string]bool
	Snapshots map[string]*string

	Numero           *string
	Serie            *string
	Tipo             *string
	Situacao         *string
	Finalidade       *string
	RegimeTributario *int64
	DataEmissao      *string
	DataInclusao     *string
	DataPrevista     *string
	ClienteID        *int64
	VendedorID       *int64

	TransportadorNome      *string
	TransportadorCpfCnpj   *string
	TransportadorEndereco  *string
	TransportadorIE        *string
	TransportadorMunicipio *string
	TransportadorUF        *string

	CodigoRastreamento *string
	URLRastreamento    *string
	FretePorConta      *string

	FormaEnvioID        *int64
	FormaFreteID        *int64
	FormaPagamentoID    *int64
	MeioPagamentoID     *int64
	IntermediadorID     *int64
	NaturezaOperacaoID  *int64
	EcommerceID         *int64
	EcommerceNome       *string
	EcommerceCanalVenda *string

	EcommerceNumeroPedidoCanalVenda *string
	EcommerceNumeroPedidoEcommerce  *string

	EnderecoEntregaBairro            *string
	EnderecoEntregaCEP               *string
	EnderecoEntregaComplemento       *string
	EnderecoEntregaCpfCnpj           *string
	EnderecoEntregaEndereco          *string
	EnderecoEntregaInscricaoEstadual *string
	EnderecoEntregaMunicipio         *string
	EnderecoEntregaNomeDestinatario  *string
	EnderecoEntregaNumero            *string
	EnderecoEntregaPais              *string
	EnderecoEntregaTelefone          *string
	EnderecoEntregaTipoPessoa        *string
	EnderecoEntregaUF                *string

	CondicaoPagamento *string

	BaseIcmsCents   *int64
	BaseIcmsStCents *int64

	PercentualIcmsPartilhaDestino *float64
	PesoBruto                     *float64
	PesoLiquido                   *float64
	QtdVolumes                    *int64

	ChaveAcesso *string
	Observacoes *string
	OrigemID    *string
	OrigemTipo  *string

	TipoNotaCredito *string
	TipoNotaDebito  *string

	ValorCents                    *int64
	ValorBaseDiferimentoCents     *int64
	ValorDescontoCents            *int64
	ValorFaturadoCents            *int64
	ValorFreteCents               *int64
	ValorIpiDevolvidoCents        *int64
	ValorIcmsCents                *int64
	ValorIcmsStCents              *int64
	ValorIpiCents                 *int64
	ValorIssqnCents               *int64
	ValorNotaComImpostosCents     *int64
	ValorOutrasCents              *int64
	ValorProdutosCents            *int64
	ValorSeguroCents              *int64
	ValorServicosCents            *int64
	ValorTotalBciBscbsCents       *int64
	ValorTotalCbsCents            *int64
	ValorTotalIbsUfCents          *int64
	ValorTotalIcmsFcpDestinoCents *int64
}

func newInvoiceRow(id int64) *InvoiceRow {
	return &InvoiceRow{ID: id, Present: map[string]bool{}, Snapshots: map[string]*string{}}
}

func (row *InvoiceRow) set(col string) {
	row.Present[col] = true
}

var invoiceColumns = []string{
	"cliente_nome",
	"cliente_codigo",
	"cliente_fantasia",
	"cliente_tipo_pessoa",
	"cliente_cpf_cnpj",
	"cliente_inscricao_estadual",
	"cliente_rg",
	"cliente_telefone",
	"cliente_celular",
	"cliente_email",
	"cliente_endereco_endereco",
	"cliente_endereco_numero",
	"cliente_endereco_complemento",
	"cliente_endereco_bairro",
	"cliente_endereco_municipio",
	"cliente_endereco_cep",
	"cliente_endereco_uf",
	"cliente_endereco_pais",
	"vendedor_nome",
	"numero", "serie", "tipo", "situacao", "finalidade", "regime_tributario",
	"data_emissao", "data_inclusao", "data_prevista",
	"cliente_id", "vendedor_id",
	"transportador_nome", "transportador_cpf_cnpj", "transportador_endereco",
	"transportador_ie", "transportador_municipio", "transportador_uf",
	"codigo_rastreamento", "url_rastreamento", "frete_por_conta",
	"forma_envio_id", "forma_frete_id", "forma_pagamento_id", "meio_pagamento_id",
	"intermediador_id", "natureza_operacao_id", "ecommerce_id",
	"ecommerce_nome", "ecommerce_canal_venda",
	"ecommerce_numero_pedido_canal_venda", "ecommerce_numero_pedido_ecommerce",
	"endereco_entrega_bairro", "endereco_entrega_cep", "endereco_entrega_complemento",
	"endereco_entrega_cpf_cnpj", "endereco_entrega_endereco",
	"endereco_entrega_inscricao_estadual", "endereco_entrega_municipio",
	"endereco_entrega_nome_destinatario", "endereco_entrega_numero",
	"endereco_entrega_pais", "endereco_entrega_telefone",
	"endereco_entrega_tipo_pessoa", "endereco_entrega_uf",
	"condicao_pagamento",
	"base_icms_cents", "base_icms_st_cents", "percentual_icms_partilha_destino",
	"peso_bruto", "peso_liquido", "qtd_volumes",
	"chave_acesso", "observacoes", "origem_id", "origem_tipo",
	"tipo_nota_credito", "tipo_nota_debito",
	"valor_cents", "valor_base_diferimento_cents", "valor_desconto_cents",
	"valor_faturado_cents", "valor_frete_cents", "valor_ipi_devolvido_cents",
	"valor_icms_cents", "valor_icms_st_cents", "valor_ipi_cents", "valor_issqn_cents",
	"valor_nota_com_impostos_cents", "valor_outras_cents", "valor_produtos_cents",
	"valor_seguro_cents", "valor_servicos_cents", "valor_total_bci_bscbs_cents",
	"valor_total_cbs_cents", "valor_total_ibs_uf_cents",
	"valor_total_icms_fcp_destino_cents",
}

var invoiceListColumns = map[string]bool{
	"cliente_nome":                 true,
	"cliente_codigo":               true,
	"cliente_fantasia":             true,
	"cliente_tipo_pessoa":          true,
	"cliente_cpf_cnpj":             true,
	"cliente_inscricao_estadual":   true,
	"cliente_rg":                   true,
	"cliente_telefone":             true,
	"cliente_celular":              true,
	"cliente_email":                true,
	"cliente_endereco_endereco":    true,
	"cliente_endereco_numero":      true,
	"cliente_endereco_complemento": true,
	"cliente_endereco_bairro":      true,
	"cliente_endereco_municipio":   true,
	"cliente_endereco_cep":         true,
	"cliente_endereco_uf":          true,
	"cliente_endereco_pais":        true,
	"vendedor_nome":                true,
	"numero":                       true, "serie": true, "tipo": true, "situacao": true,
	"data_emissao": true, "data_prevista": true,
	"cliente_id": true, "vendedor_id": true,
	"codigo_rastreamento": true, "url_rastreamento": true, "frete_por_conta": true,
	"forma_envio_id": true, "forma_frete_id": true,
	"ecommerce_id":   true,
	"ecommerce_nome": true, "ecommerce_canal_venda": true,
	"ecommerce_numero_pedido_canal_venda": true, "ecommerce_numero_pedido_ecommerce": true,
	"endereco_entrega_bairro": true, "endereco_entrega_cep": true,
	"endereco_entrega_complemento": true, "endereco_entrega_cpf_cnpj": true,
	"endereco_entrega_endereco": true, "endereco_entrega_inscricao_estadual": true,
	"endereco_entrega_municipio": true, "endereco_entrega_nome_destinatario": true,
	"endereco_entrega_numero": true, "endereco_entrega_pais": true,
	"endereco_entrega_telefone": true, "endereco_entrega_tipo_pessoa": true,
	"endereco_entrega_uf": true,
	"chave_acesso":        true, "origem_id": true, "origem_tipo": true,
	"peso_bruto": true, "peso_liquido": true, "qtd_volumes": true,
	"valor_cents": true, "valor_produtos_cents": true, "valor_frete_cents": true,
}

func (row *InvoiceRow) value(col string) any {
	if value, ok := row.Snapshots[col]; ok {
		return value
	}
	switch col {
	case "numero":
		return row.Numero
	case "serie":
		return row.Serie
	case "tipo":
		return row.Tipo
	case "situacao":
		return row.Situacao
	case "finalidade":
		return row.Finalidade
	case "regime_tributario":
		return row.RegimeTributario
	case "data_emissao":
		return row.DataEmissao
	case "data_inclusao":
		return row.DataInclusao
	case "data_prevista":
		return row.DataPrevista
	case "cliente_id":
		return row.ClienteID
	case "vendedor_id":
		return row.VendedorID
	case "transportador_nome":
		return row.TransportadorNome
	case "transportador_cpf_cnpj":
		return row.TransportadorCpfCnpj
	case "transportador_endereco":
		return row.TransportadorEndereco
	case "transportador_ie":
		return row.TransportadorIE
	case "transportador_municipio":
		return row.TransportadorMunicipio
	case "transportador_uf":
		return row.TransportadorUF
	case "codigo_rastreamento":
		return row.CodigoRastreamento
	case "url_rastreamento":
		return row.URLRastreamento
	case "frete_por_conta":
		return row.FretePorConta
	case "forma_envio_id":
		return row.FormaEnvioID
	case "forma_frete_id":
		return row.FormaFreteID
	case "forma_pagamento_id":
		return row.FormaPagamentoID
	case "meio_pagamento_id":
		return row.MeioPagamentoID
	case "intermediador_id":
		return row.IntermediadorID
	case "natureza_operacao_id":
		return row.NaturezaOperacaoID
	case "ecommerce_id":
		return row.EcommerceID
	case "ecommerce_nome":
		return row.EcommerceNome
	case "ecommerce_canal_venda":
		return row.EcommerceCanalVenda
	case "ecommerce_numero_pedido_canal_venda":
		return row.EcommerceNumeroPedidoCanalVenda
	case "ecommerce_numero_pedido_ecommerce":
		return row.EcommerceNumeroPedidoEcommerce
	case "endereco_entrega_bairro":
		return row.EnderecoEntregaBairro
	case "endereco_entrega_cep":
		return row.EnderecoEntregaCEP
	case "endereco_entrega_complemento":
		return row.EnderecoEntregaComplemento
	case "endereco_entrega_cpf_cnpj":
		return row.EnderecoEntregaCpfCnpj
	case "endereco_entrega_endereco":
		return row.EnderecoEntregaEndereco
	case "endereco_entrega_inscricao_estadual":
		return row.EnderecoEntregaInscricaoEstadual
	case "endereco_entrega_municipio":
		return row.EnderecoEntregaMunicipio
	case "endereco_entrega_nome_destinatario":
		return row.EnderecoEntregaNomeDestinatario
	case "endereco_entrega_numero":
		return row.EnderecoEntregaNumero
	case "endereco_entrega_pais":
		return row.EnderecoEntregaPais
	case "endereco_entrega_telefone":
		return row.EnderecoEntregaTelefone
	case "endereco_entrega_tipo_pessoa":
		return row.EnderecoEntregaTipoPessoa
	case "endereco_entrega_uf":
		return row.EnderecoEntregaUF
	case "condicao_pagamento":
		return row.CondicaoPagamento
	case "base_icms_cents":
		return row.BaseIcmsCents
	case "base_icms_st_cents":
		return row.BaseIcmsStCents
	case "percentual_icms_partilha_destino":
		return row.PercentualIcmsPartilhaDestino
	case "peso_bruto":
		return row.PesoBruto
	case "peso_liquido":
		return row.PesoLiquido
	case "qtd_volumes":
		return row.QtdVolumes
	case "chave_acesso":
		return row.ChaveAcesso
	case "observacoes":
		return row.Observacoes
	case "origem_id":
		return row.OrigemID
	case "origem_tipo":
		return row.OrigemTipo
	case "tipo_nota_credito":
		return row.TipoNotaCredito
	case "tipo_nota_debito":
		return row.TipoNotaDebito
	case "valor_cents":
		return row.ValorCents
	case "valor_base_diferimento_cents":
		return row.ValorBaseDiferimentoCents
	case "valor_desconto_cents":
		return row.ValorDescontoCents
	case "valor_faturado_cents":
		return row.ValorFaturadoCents
	case "valor_frete_cents":
		return row.ValorFreteCents
	case "valor_ipi_devolvido_cents":
		return row.ValorIpiDevolvidoCents
	case "valor_icms_cents":
		return row.ValorIcmsCents
	case "valor_icms_st_cents":
		return row.ValorIcmsStCents
	case "valor_ipi_cents":
		return row.ValorIpiCents
	case "valor_issqn_cents":
		return row.ValorIssqnCents
	case "valor_nota_com_impostos_cents":
		return row.ValorNotaComImpostosCents
	case "valor_outras_cents":
		return row.ValorOutrasCents
	case "valor_produtos_cents":
		return row.ValorProdutosCents
	case "valor_seguro_cents":
		return row.ValorSeguroCents
	case "valor_servicos_cents":
		return row.ValorServicosCents
	case "valor_total_bci_bscbs_cents":
		return row.ValorTotalBciBscbsCents
	case "valor_total_cbs_cents":
		return row.ValorTotalCbsCents
	case "valor_total_ibs_uf_cents":
		return row.ValorTotalIbsUfCents
	case "valor_total_icms_fcp_destino_cents":
		return row.ValorTotalIcmsFcpDestinoCents
	}
	return nil
}

type InvoiceItem struct {
	Position                   int
	ItemID                     *int64
	Codigo                     *string
	Descricao                  *string
	Cfop                       *string
	NaturezaOperacao           *string
	Ncm                        *string
	Unidade                    *string
	Quantidade                 *float64
	ValorUnitarioCents         *int64
	ValorTotalCents            *int64
	ProductID                  *int64
	Tipo                       *string
	PesoBruto                  *float64
	PesoLiq                    *float64
	InfoAdicional              *string
	Obs                        *string
	Origem                     *string
	NumeroPedidoCompra         *string
	NumeroItemPedidoCompra     *int64
	Gtin                       *string
	GtinEmbalagem              *string
	ValorFreteCents            *int64
	ValorTotalComImpostosCents *int64
	CofinsValorImpostoCents    *int64
	PisValorImpostoCents       *int64
	IpiValorImpostoCents       *int64
	IcmsValorImpostoCents      *int64
	SimplesValorImpostoCents   *int64
	IbsCbsIsCClassTrib         *string
	IbsCbsIsCst                *string
	IbsCbsIsValorCbsCents      *int64
	IbsCbsIsValorIbsUfCents    *int64
}

type InvoiceInstallment struct {
	Position          int
	Data              *string
	Dias              *int64
	ValorCents        *int64
	Observacoes       *string
	FormaPagamentoRef *string
	MeioPagamentoRef  *string
}

type InvoiceIntegratedPayment struct {
	Position          int
	TipoPagamento     *int64
	CodigoBandeira    *int64
	CodigoAutorizacao *string
	CnpjIntermediador *string
	ValorCents        *int64
}

type InvoiceMarker struct {
	Position  int
	Descricao *string
	Cor       *string
}

type InvoiceList struct {
	Row   *InvoiceRow
	Items []InvoiceItem
	Stubs []Stub
}

type InvoiceDetail struct {
	Row                *InvoiceRow
	Items              []InvoiceItem
	Installments       []InvoiceInstallment
	IntegratedPayments []InvoiceIntegratedPayment
	Markers            []InvoiceMarker
	Stubs              []Stub
}

var invoiceTipoSet = map[string]bool{"E": true, "S": true}

var invoiceSituacaoSet = map[string]bool{
	"1": true, "2": true, "3": true, "4": true, "5": true,
	"6": true, "7": true, "8": true, "9": true, "10": true,
}

var invoiceOrigemTipoSet = map[string]bool{
	"pedido_compra": true, "venda": true, "notafiscal": true,
	"ordemservico": true, "cobranca": true, "devolucao": true,
}

var invoiceItemTipoSet = map[string]bool{"P": true, "S": true}

var invoiceRegimeTributarioSet = map[int64]bool{1: true, 2: true, 3: true, 4: true}

var invoiceListKnown = map[string]bool{
	"id": true, "numero": true, "serie": true, "tipo": true, "situacao": true,
	"chaveAcesso": true, "dataEmissao": true, "dataPrevista": true,
	"cliente": true, "enderecoEntrega": true, "valor": true, "valorProdutos": true,
	"valorFrete": true, "vendedor": true, "idFormaEnvio": true, "idFormaFrete": true,
	"codigoRastreamento": true, "urlRastreamento": true, "fretePorConta": true,
	"qtdVolumes": true, "pesoBruto": true, "pesoLiquido": true,
	"ecommerce": true, "origem": true, "itens": true,
}

var invoiceDetailKnown = map[string]bool{
	"id": true, "numero": true, "serie": true, "tipo": true, "situacao": true,
	"chaveAcesso": true, "dataEmissao": true, "dataPrevista": true,
	"cliente": true, "enderecoEntrega": true, "valor": true, "valorProdutos": true,
	"valorFrete": true, "vendedor": true, "idFormaEnvio": true, "idFormaFrete": true,
	"codigoRastreamento": true, "urlRastreamento": true, "fretePorConta": true,
	"qtdVolumes": true, "pesoBruto": true, "pesoLiquido": true,
	"ecommerce": true, "origem": true, "itens": true,
	"finalidade": true, "regimeTributario": true, "dataInclusao": true,
	"baseIcms": true, "valorIcms": true, "baseIcmsSt": true, "valorIcmsSt": true,
	"valorServicos": true, "valorSeguro": true, "valorOutras": true,
	"valorIpi": true, "valorIssqn": true, "valorDesconto": true, "valorFaturado": true,
	"idIntermediador": true, "idNaturezaOperacao": true,
	"idFormaPagamento": true, "idMeioPagamento": true,
	"observacoes": true, "condicaoPagamento": true, "valorNotaComImpostos": true,
	"valorBaseDiferimento": true, "percentualICMSPartilhaDestino": true,
	"valorTotalICMSFCPDestino": true, "valorIPIDevolvido": true,
	"tipoNotaCredito": true, "tipoNotaDebito": true,
	"valorTotalBCIBSCBS": true, "valorTotalIBSUF": true, "valorTotalCBS": true,
	"parcelas": true, "pagamentosIntegrados": true, "marcadores": true,
	"transportador": true,
}

var invoiceItemKnown = map[string]bool{
	"idItem": true, "idProduto": true, "codigo": true, "ncm": true,
	"descricao": true, "unidade": true, "quantidade": true,
	"valorUnitario": true, "valorTotal": true, "valorFrete": true,
	"valorTotalComImpostos": true, "cfop": true, "naturezaOperacao": true,
	"origem": true, "gtin": true, "gtinEmbalagem": true, "tipo": true,
	"numeroPedidoCompra": true, "numeroItemPedidoCompra": true,
	"pesoLiq": true, "pesoBruto": true, "infoAdicional": true, "obs": true,
	"pis": true, "icms": true, "cofins": true, "simples": true, "ipi": true,
	"ibsCbsIs": true,
}

var invoiceItemTaxKnown = map[string]bool{"valorImposto": true}

var invoiceIbsCbsIsKnown = map[string]bool{
	"cstIbsCbs": true, "cClassTribIbsCbs": true,
	"valorImpostoCbs": true, "valorImpostoIbsUf": true,
}

var invoiceInstallmentKnown = map[string]bool{
	"dias": true, "data": true, "valor": true, "observacoes": true,
	"idFormaPagamento": true, "idMeioPagamento": true,
}

var invoiceIntegratedKnown = map[string]bool{
	"valor": true, "tipoPagamento": true, "cnpjIntermediador": true,
	"codigoAutorizacao": true, "codigoBandeira": true,
}

var invoiceMarkerKnown = map[string]bool{"descricao": true, "cor": true}

var invoiceEnderecoEntregaKnown = map[string]bool{
	"endereco": true, "numero": true, "complemento": true, "bairro": true,
	"municipio": true, "cep": true, "uf": true, "pais": true,
	"nomeDestinatario": true, "cpfCnpj": true, "tipoPessoa": true,
	"telefone": true, "inscricaoEstadual": true,
}

var invoiceTransportadorKnown = map[string]bool{
	"nome": true, "cpfCnpj": true, "ie": true,
	"endereco": true, "municipio": true, "uf": true,
}

var invoiceEcommerceKnown = map[string]bool{
	"id": true, "nome": true, "numeroPedidoEcommerce": true,
	"numeroPedidoCanalVenda": true, "canalVenda": true,
}

var invoiceOrigemKnown = map[string]bool{"id": true, "tipo": true}

var invoiceClienteKnown = map[string]bool{
	"id": true, "nome": true, "codigo": true, "fantasia": true,
	"tipoPessoa": true, "cpfCnpj": true, "inscricaoEstadual": true,
	"rg": true, "telefone": true, "celular": true, "email": true,
	"endereco": true,
}

// markInvoiceSnapshotNulls distinguishes explicit null from an absent key.
func markInvoiceSnapshotNulls(obj rawObj, row *InvoiceRow) {
	groups := map[string]map[string]string{
		"cliente":         {"id": "cliente_id", "nome": "cliente_nome", "codigo": "cliente_codigo", "fantasia": "cliente_fantasia", "tipoPessoa": "cliente_tipo_pessoa", "cpfCnpj": "cliente_cpf_cnpj", "inscricaoEstadual": "cliente_inscricao_estadual", "rg": "cliente_rg", "telefone": "cliente_telefone", "celular": "cliente_celular", "email": "cliente_email"},
		"vendedor":        {"id": "vendedor_id", "nome": "vendedor_nome"},
		"enderecoEntrega": {"bairro": "endereco_entrega_bairro", "cep": "endereco_entrega_cep", "complemento": "endereco_entrega_complemento", "cpfCnpj": "endereco_entrega_cpf_cnpj", "endereco": "endereco_entrega_endereco", "inscricaoEstadual": "endereco_entrega_inscricao_estadual", "municipio": "endereco_entrega_municipio", "nomeDestinatario": "endereco_entrega_nome_destinatario", "numero": "endereco_entrega_numero", "pais": "endereco_entrega_pais", "telefone": "endereco_entrega_telefone", "tipoPessoa": "endereco_entrega_tipo_pessoa", "uf": "endereco_entrega_uf"},
		"transportador":   {"nome": "transportador_nome", "cpfCnpj": "transportador_cpf_cnpj", "endereco": "transportador_endereco", "ie": "transportador_ie", "municipio": "transportador_municipio", "uf": "transportador_uf"},
		"ecommerce":       {"id": "ecommerce_id", "nome": "ecommerce_nome", "canalVenda": "ecommerce_canal_venda", "numeroPedidoCanalVenda": "ecommerce_numero_pedido_canal_venda", "numeroPedidoEcommerce": "ecommerce_numero_pedido_ecommerce"},
		"origem":          {"id": "origem_id", "tipo": "origem_tipo"},
	}
	address := map[string]string{"endereco": "cliente_endereco_endereco", "numero": "cliente_endereco_numero", "complemento": "cliente_endereco_complemento", "bairro": "cliente_endereco_bairro", "municipio": "cliente_endereco_municipio", "cep": "cliente_endereco_cep", "uf": "cliente_endereco_uf", "pais": "cliente_endereco_pais"}
	mark := func(col string) { row.set(col) }
	for name, fields := range groups {
		raw, exists := obj[name]
		if !exists {
			continue
		}
		if isNull(raw) {
			for _, col := range fields {
				mark(col)
			}
			if name == "cliente" {
				for _, col := range address {
					mark(col)
				}
			}
			continue
		}
		nested, err := asObject(raw)
		if err != nil {
			continue
		}
		for key, col := range fields {
			if v, ok := nested[key]; ok && isNull(v) {
				mark(col)
			}
		}
		if name == "cliente" {
			if v, ok := nested["endereco"]; ok {
				if isNull(v) {
					for _, col := range address {
						mark(col)
					}
				} else if a, err := asObject(v); err == nil {
					for key, col := range address {
						if value, ok := a[key]; ok && isNull(value) {
							mark(col)
						}
					}
				}
			}
		}
	}
}

func invoiceCodeToText(obj rawObj, res *Result, prefix, key string, allowed map[string]bool) (*string, bool, error) {
	raw, present := obj[key]
	if !present || isNull(raw) {
		return nil, false, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		var num int64
		if err := json.Unmarshal(raw, &num); err != nil {
			var flt float64
			if err := json.Unmarshal(raw, &flt); err != nil || flt != math.Trunc(flt) {
				res.add(prefix + key)
				return nil, false, nil
			}
			num = int64(flt)
		}
		text = strconv.FormatInt(num, 10)
	}
	if err := checkEnum(prefix+key, text, allowed); err != nil {
		return nil, false, err
	}
	return &text, true, nil
}

func invoiceRawID(obj rawObj, res *Result, prefix, key string) (*string, bool) {
	raw, present := obj[key]
	if !present || isNull(raw) {
		return nil, false
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		var num int64
		if err := json.Unmarshal(raw, &num); err != nil {
			res.add(prefix + key)
			return nil, false
		}
		text = strconv.FormatInt(num, 10)
	}
	if text == "" {
		return nil, false
	}
	return &text, true
}

func invoiceBareRef(obj rawObj, res *Result, key, table, col string, row *InvoiceRow, stubs *[]Stub) {
	refID, present := optInt(obj, res, "", key)
	if !present {
		return
	}
	switch col {
	case "forma_envio_id":
		row.FormaEnvioID = refID
	case "forma_frete_id":
		row.FormaFreteID = refID
	case "forma_pagamento_id":
		row.FormaPagamentoID = refID
	case "meio_pagamento_id":
		row.MeioPagamentoID = refID
	case "intermediador_id":
		row.IntermediadorID = refID
	case "natureza_operacao_id":
		row.NaturezaOperacaoID = refID
	default:
		res.add(key)
		return
	}
	row.set(col)
	*stubs = append(*stubs, Stub{Table: table, ID: *refID})
}

func mapInvoiceEnderecoEntrega(endereco rawObj, res *Result, prefix string, row *InvoiceRow) {
	for _, key := range unknownTop(endereco, invoiceEnderecoEntregaKnown) {
		res.add(prefix + key)
	}
	set := func(col string, text *string, present bool) {
		if present {
			switch col {
			case "endereco_entrega_bairro":
				row.EnderecoEntregaBairro = text
			case "endereco_entrega_cep":
				row.EnderecoEntregaCEP = text
			case "endereco_entrega_complemento":
				row.EnderecoEntregaComplemento = text
			case "endereco_entrega_cpf_cnpj":
				row.EnderecoEntregaCpfCnpj = text
			case "endereco_entrega_endereco":
				row.EnderecoEntregaEndereco = text
			case "endereco_entrega_inscricao_estadual":
				row.EnderecoEntregaInscricaoEstadual = text
			case "endereco_entrega_municipio":
				row.EnderecoEntregaMunicipio = text
			case "endereco_entrega_nome_destinatario":
				row.EnderecoEntregaNomeDestinatario = text
			case "endereco_entrega_numero":
				row.EnderecoEntregaNumero = text
			case "endereco_entrega_pais":
				row.EnderecoEntregaPais = text
			case "endereco_entrega_telefone":
				row.EnderecoEntregaTelefone = text
			case "endereco_entrega_tipo_pessoa":
				row.EnderecoEntregaTipoPessoa = text
			case "endereco_entrega_uf":
				row.EnderecoEntregaUF = text
			}
			row.set(col)
		}
	}
	if text, present := optString(endereco, res, prefix, "endereco"); present {
		set("endereco_entrega_endereco", text, present)
	}
	if text, present := optString(endereco, res, prefix, "numero"); present {
		set("endereco_entrega_numero", text, present)
	}
	if text, present := optString(endereco, res, prefix, "complemento"); present {
		set("endereco_entrega_complemento", text, present)
	}
	if text, present := optString(endereco, res, prefix, "bairro"); present {
		set("endereco_entrega_bairro", text, present)
	}
	if text, present := optString(endereco, res, prefix, "municipio"); present {
		set("endereco_entrega_municipio", text, present)
	}
	if text, present := optString(endereco, res, prefix, "cep"); present {
		set("endereco_entrega_cep", text, present)
	}
	if text, present := optString(endereco, res, prefix, "uf"); present {
		set("endereco_entrega_uf", text, present)
	}
	if text, present := optString(endereco, res, prefix, "pais"); present {
		set("endereco_entrega_pais", text, present)
	}
	if text, present := optString(endereco, res, prefix, "nomeDestinatario"); present {
		set("endereco_entrega_nome_destinatario", text, present)
	}
	if text, present := optString(endereco, res, prefix, "cpfCnpj"); present {
		set("endereco_entrega_cpf_cnpj", text, present)
	}
	if text, present := optString(endereco, res, prefix, "tipoPessoa"); present {
		set("endereco_entrega_tipo_pessoa", text, present)
	}
	if text, present := optString(endereco, res, prefix, "telefone"); present {
		set("endereco_entrega_telefone", text, present)
	}
	if text, present := optString(endereco, res, prefix, "inscricaoEstadual"); present {
		set("endereco_entrega_inscricao_estadual", text, present)
	}
}

func mapInvoiceBase(obj rawObj, res *Result, row *InvoiceRow, prefix string, stubs *[]Stub) error {
	if text, present := optString(obj, res, prefix, "numero"); present {
		row.Numero = text
		row.set("numero")
	}
	if text, present := optString(obj, res, prefix, "serie"); present {
		row.Serie = text
		row.set("serie")
	}
	if text, present := optString(obj, res, prefix, "tipo"); present {
		if err := checkEnum(prefix+"tipo", *text, invoiceTipoSet); err != nil {
			return err
		}
		row.Tipo = text
		row.set("tipo")
	}
	if text, present, err := invoiceCodeToText(obj, res, prefix, "situacao", invoiceSituacaoSet); err != nil {
		return err
	} else if present {
		row.Situacao = text
		row.set("situacao")
	}
	if text, present := optString(obj, res, prefix, "chaveAcesso"); present {
		row.ChaveAcesso = text
		row.set("chave_acesso")
	}
	if when, present := optTime(obj, res, prefix, "dataEmissao"); present {
		row.DataEmissao = when
		row.set("data_emissao")
	}
	if when, present := optTime(obj, res, prefix, "dataPrevista"); present {
		row.DataPrevista = when
		row.set("data_prevista")
	}
	if cliente, present := optObj(obj, res, prefix, "cliente"); present {
		for _, key := range unknownTop(cliente, invoiceClienteKnown) {
			res.add(prefix + "cliente." + key)
		}
		if contactID, present := optID(cliente, res, prefix+"cliente.", "id"); present {
			row.ClienteID = contactID
			row.set("cliente_id")
			*stubs = append(*stubs, Stub{Table: "contacts", ID: *contactID})
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "nome"); present {
			row.Snapshots["cliente_nome"] = value
			row.set("cliente_nome")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "codigo"); present {
			row.Snapshots["cliente_codigo"] = value
			row.set("cliente_codigo")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "fantasia"); present {
			row.Snapshots["cliente_fantasia"] = value
			row.set("cliente_fantasia")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "tipoPessoa"); present {
			row.Snapshots["cliente_tipo_pessoa"] = value
			row.set("cliente_tipo_pessoa")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "cpfCnpj"); present {
			row.Snapshots["cliente_cpf_cnpj"] = value
			row.set("cliente_cpf_cnpj")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "inscricaoEstadual"); present {
			row.Snapshots["cliente_inscricao_estadual"] = value
			row.set("cliente_inscricao_estadual")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "rg"); present {
			row.Snapshots["cliente_rg"] = value
			row.set("cliente_rg")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "telefone"); present {
			row.Snapshots["cliente_telefone"] = value
			row.set("cliente_telefone")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "celular"); present {
			row.Snapshots["cliente_celular"] = value
			row.set("cliente_celular")
		}
		if value, present := optString(cliente, res, prefix+"cliente.", "email"); present {
			row.Snapshots["cliente_email"] = value
			row.set("cliente_email")
		}
		if endereco, present := optObj(cliente, res, prefix+"cliente.", "endereco"); present {
			for _, key := range unknownTop(endereco, map[string]bool{"endereco": true, "numero": true, "complemento": true, "bairro": true, "municipio": true, "cep": true, "uf": true, "pais": true}) {
				res.add(prefix + "cliente.endereco." + key)
			}
			if value, present := optString(endereco, res, prefix+"cliente.endereco.", "endereco"); present {
				row.Snapshots["cliente_endereco_endereco"] = value
				row.set("cliente_endereco_endereco")
			}
			if value, present := optString(endereco, res, prefix+"cliente.endereco.", "numero"); present {
				row.Snapshots["cliente_endereco_numero"] = value
				row.set("cliente_endereco_numero")
			}
			if value, present := optString(endereco, res, prefix+"cliente.endereco.", "complemento"); present {
				row.Snapshots["cliente_endereco_complemento"] = value
				row.set("cliente_endereco_complemento")
			}
			if value, present := optString(endereco, res, prefix+"cliente.endereco.", "bairro"); present {
				row.Snapshots["cliente_endereco_bairro"] = value
				row.set("cliente_endereco_bairro")
			}
			if value, present := optString(endereco, res, prefix+"cliente.endereco.", "municipio"); present {
				row.Snapshots["cliente_endereco_municipio"] = value
				row.set("cliente_endereco_municipio")
			}
			if value, present := optString(endereco, res, prefix+"cliente.endereco.", "cep"); present {
				row.Snapshots["cliente_endereco_cep"] = value
				row.set("cliente_endereco_cep")
			}
			if value, present := optString(endereco, res, prefix+"cliente.endereco.", "uf"); present {
				row.Snapshots["cliente_endereco_uf"] = value
				row.set("cliente_endereco_uf")
			}
			if value, present := optString(endereco, res, prefix+"cliente.endereco.", "pais"); present {
				row.Snapshots["cliente_endereco_pais"] = value
				row.set("cliente_endereco_pais")
			}
		}
	}
	if endereco, present := optObj(obj, res, prefix, "enderecoEntrega"); present {
		mapInvoiceEnderecoEntrega(endereco, res, prefix+"enderecoEntrega.", row)
	}
	if cents, present := optMoney(obj, res, prefix, "valor"); present {
		row.ValorCents = cents
		row.set("valor_cents")
	}
	if cents, present := optMoney(obj, res, prefix, "valorProdutos"); present {
		row.ValorProdutosCents = cents
		row.set("valor_produtos_cents")
	}
	if cents, present := optMoney(obj, res, prefix, "valorFrete"); present {
		row.ValorFreteCents = cents
		row.set("valor_frete_cents")
	}
	if vendedor, present := optObj(obj, res, prefix, "vendedor"); present {
		for _, key := range unknownTop(vendedor, map[string]bool{"id": true, "nome": true}) {
			res.add(prefix + "vendedor." + key)
		}
		if sellerID, present := optID(vendedor, res, prefix+"vendedor.", "id"); present {
			row.VendedorID = sellerID
			row.set("vendedor_id")
			*stubs = append(*stubs, Stub{Table: "sellers", ID: *sellerID})
		}
		if name, present := optString(vendedor, res, prefix+"vendedor.", "nome"); present {
			row.Snapshots["vendedor_nome"] = name
			row.set("vendedor_nome")
		}
	}
	invoiceBareRef(obj, res, "idFormaEnvio", "shipping_methods", "forma_envio_id", row, stubs)
	invoiceBareRef(obj, res, "idFormaFrete", "freight_methods", "forma_frete_id", row, stubs)
	if text, present := optString(obj, res, prefix, "codigoRastreamento"); present {
		row.CodigoRastreamento = text
		row.set("codigo_rastreamento")
	}
	if text, present := optString(obj, res, prefix, "urlRastreamento"); present {
		row.URLRastreamento = text
		row.set("url_rastreamento")
	}
	if text, present := optString(obj, res, prefix, "fretePorConta"); present {
		row.FretePorConta = text
		row.set("frete_por_conta")
	}
	if num, present := optInt(obj, res, prefix, "qtdVolumes"); present {
		row.QtdVolumes = num
		row.set("qtd_volumes")
	}
	if qty, present := optQty(obj, res, prefix, "pesoBruto"); present {
		row.PesoBruto = qty
		row.set("peso_bruto")
	}
	if qty, present := optQty(obj, res, prefix, "pesoLiquido"); present {
		row.PesoLiquido = qty
		row.set("peso_liquido")
	}
	if ecommerce, present := optObj(obj, res, prefix, "ecommerce"); present {
		for _, key := range unknownTop(ecommerce, invoiceEcommerceKnown) {
			res.add(prefix + "ecommerce." + key)
		}
		texts := map[string]string{}
		if name, present := optString(ecommerce, res, prefix+"ecommerce.", "nome"); present {
			texts["nome"] = *name
			row.EcommerceNome = name
			row.set("ecommerce_nome")
		}
		if value, present := optString(ecommerce, res, prefix+"ecommerce.", "canalVenda"); present {
			row.EcommerceCanalVenda = value
			row.set("ecommerce_canal_venda")
		}
		if channelID, present := optID(ecommerce, res, prefix+"ecommerce.", "id"); present {
			row.EcommerceID = channelID
			row.set("ecommerce_id")
			*stubs = append(*stubs, Stub{Table: "sales_channels", ID: *channelID, Texts: texts})
		}
		if text, present := optString(ecommerce, res, prefix+"ecommerce.", "numeroPedidoCanalVenda"); present {
			row.EcommerceNumeroPedidoCanalVenda = text
			row.set("ecommerce_numero_pedido_canal_venda")
		}
		if text, present := optString(ecommerce, res, prefix+"ecommerce.", "numeroPedidoEcommerce"); present {
			row.EcommerceNumeroPedidoEcommerce = text
			row.set("ecommerce_numero_pedido_ecommerce")
		}
	}
	if origem, present := optObj(obj, res, prefix, "origem"); present {
		for _, key := range unknownTop(origem, invoiceOrigemKnown) {
			res.add(prefix + "origem." + key)
		}
		if text, present := invoiceRawID(origem, res, prefix+"origem.", "id"); present {
			row.OrigemID = text
			row.set("origem_id")
		}
		if raw, carried := origem["tipo"]; carried && !isNull(raw) {
			var tipo string
			if err := json.Unmarshal(raw, &tipo); err != nil || tipo == "" {
				res.add(prefix + "origem.tipo")
			} else if err := checkEnum(prefix+"origem.tipo", tipo, invoiceOrigemTipoSet); err != nil {
				return err
			} else {
				row.OrigemTipo = &tipo
				row.set("origem_tipo")
			}
		}
	}
	return nil
}

// MapInvoiceList maps one /notas list item, including documented items.
func MapInvoiceList(raw json.RawMessage) (*InvoiceList, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(obj, invoiceListKnown) {
		res.add(key)
	}
	id, present := optID(obj, &res, "", "id")
	if !present {
		return nil, res, fmt.Errorf("replicaingest: invoice list item without id")
	}
	mapped := &InvoiceList{Row: newInvoiceRow(*id)}
	if err := mapInvoiceBase(obj, &res, mapped.Row, "", &mapped.Stubs); err != nil {
		return nil, res, err
	}
	if itens, present := optArray(obj, &res, "", "itens"); present {
		for position, rawItem := range itens {
			if item, ok := mapInvoiceItem(rawItem, &res, &mapped.Stubs, position); ok {
				mapped.Items = append(mapped.Items, *item)
			}
		}
	}
	markInvoiceSnapshotNulls(obj, mapped.Row)
	return mapped, res.finish(), nil
}

func mapInvoiceItemTax(itemObj rawObj, res *Result, key string) *int64 {
	nest, present := optObj(itemObj, res, "itens.", key)
	if !present {
		return nil
	}
	for _, nestKey := range unknownTop(nest, invoiceItemTaxKnown) {
		res.add("itens." + key + "." + nestKey)
	}
	if cents, present := optMoney(nest, res, "itens."+key+".", "valorImposto"); present {
		return cents
	}
	return nil
}

func mapInvoiceItem(raw json.RawMessage, res *Result, stubs *[]Stub, position int) (*InvoiceItem, bool) {
	itemObj, err := asObject(raw)
	if err != nil {
		res.add("itens")
		return nil, false
	}
	for _, key := range unknownTop(itemObj, invoiceItemKnown) {
		res.add("itens." + key)
	}
	id, _ := optID(itemObj, res, "itens.", "idItem")
	item := &InvoiceItem{ItemID: id, Position: position}
	if text, present := optString(itemObj, res, "itens.", "codigo"); present {
		item.Codigo = text
	}
	if text, present := optString(itemObj, res, "itens.", "descricao"); present {
		item.Descricao = text
	}
	if text, present := optString(itemObj, res, "itens.", "cfop"); present {
		item.Cfop = text
	}
	if text, present := optString(itemObj, res, "itens.", "naturezaOperacao"); present {
		item.NaturezaOperacao = text
	}
	if text, present := optString(itemObj, res, "itens.", "ncm"); present {
		item.Ncm = text
	}
	if text, present := optString(itemObj, res, "itens.", "unidade"); present {
		item.Unidade = text
	}
	if qty, present := optQty(itemObj, res, "itens.", "quantidade"); present {
		item.Quantidade = qty
	}
	if cents, present := optMoney(itemObj, res, "itens.", "valorUnitario"); present {
		item.ValorUnitarioCents = cents
	}
	if cents, present := optMoney(itemObj, res, "itens.", "valorTotal"); present {
		item.ValorTotalCents = cents
	}
	if cents, present := optMoney(itemObj, res, "itens.", "valorFrete"); present {
		item.ValorFreteCents = cents
	}
	if cents, present := optMoney(itemObj, res, "itens.", "valorTotalComImpostos"); present {
		item.ValorTotalComImpostosCents = cents
	}
	if productID, present := optID(itemObj, res, "itens.", "idProduto"); present {
		item.ProductID = productID
		texts := map[string]string{}
		if item.Descricao != nil {
			texts["descricao"] = *item.Descricao
		}
		*stubs = append(*stubs, Stub{Table: "products", ID: *productID, Texts: texts})
	}
	if text, present := optString(itemObj, res, "itens.", "tipo"); present {
		item.Tipo = text
	}
	if qty, present := optQty(itemObj, res, "itens.", "pesoBruto"); present {
		item.PesoBruto = qty
	}
	if qty, present := optQty(itemObj, res, "itens.", "pesoLiq"); present {
		item.PesoLiq = qty
	}
	if text, present := optString(itemObj, res, "itens.", "infoAdicional"); present {
		item.InfoAdicional = text
	}
	if text, present := optString(itemObj, res, "itens.", "obs"); present {
		item.Obs = text
	}
	if text, present := optString(itemObj, res, "itens.", "origem"); present {
		item.Origem = text
	}
	if text, present := optString(itemObj, res, "itens.", "numeroPedidoCompra"); present {
		item.NumeroPedidoCompra = text
	}
	if num, present := optInt(itemObj, res, "itens.", "numeroItemPedidoCompra"); present {
		item.NumeroItemPedidoCompra = num
	}
	if text, present := optString(itemObj, res, "itens.", "gtin"); present {
		item.Gtin = text
	}
	if text, present := optString(itemObj, res, "itens.", "gtinEmbalagem"); present {
		item.GtinEmbalagem = text
	}
	item.CofinsValorImpostoCents = mapInvoiceItemTax(itemObj, res, "cofins")
	item.PisValorImpostoCents = mapInvoiceItemTax(itemObj, res, "pis")
	item.IpiValorImpostoCents = mapInvoiceItemTax(itemObj, res, "ipi")
	item.IcmsValorImpostoCents = mapInvoiceItemTax(itemObj, res, "icms")
	item.SimplesValorImpostoCents = mapInvoiceItemTax(itemObj, res, "simples")
	if ibsCbsIs, present := optObj(itemObj, res, "itens.", "ibsCbsIs"); present {
		for _, key := range unknownTop(ibsCbsIs, invoiceIbsCbsIsKnown) {
			res.add("itens.ibsCbsIs." + key)
		}
		if text, present := optString(ibsCbsIs, res, "itens.ibsCbsIs.", "cClassTribIbsCbs"); present {
			item.IbsCbsIsCClassTrib = text
		}
		if text, present := optString(ibsCbsIs, res, "itens.ibsCbsIs.", "cstIbsCbs"); present {
			item.IbsCbsIsCst = text
		}
		if cents, present := optMoney(ibsCbsIs, res, "itens.ibsCbsIs.", "valorImpostoCbs"); present {
			item.IbsCbsIsValorCbsCents = cents
		}
		if cents, present := optMoney(ibsCbsIs, res, "itens.ibsCbsIs.", "valorImpostoIbsUf"); present {
			item.IbsCbsIsValorIbsUfCents = cents
		}
	}
	return item, true
}

// MapInvoiceDetail maps one GET /notas/{idNota} detail.
func insertInvoiceItems(ctx context.Context, tx *sql.Tx, accountID string, invoiceID int64, items []InvoiceItem) error {
	if err := deleteChildren(ctx, tx, accountID, "invoice_items", "invoice_id", invoiceID); err != nil {
		return err
	}
	for _, item := range items {
		_, err := tx.ExecContext(ctx, `INSERT INTO invoice_items(account_id, invoice_id, position, item_id, product_id, codigo, descricao, cfop, natureza_operacao, ncm, unidade, quantidade, valor_unitario_cents, valor_total_cents) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, accountID, invoiceID, item.Position, item.ItemID, item.ProductID, item.Codigo, item.Descricao, item.Cfop, item.NaturezaOperacao, item.Ncm, item.Unidade, item.Quantidade, item.ValorUnitarioCents, item.ValorTotalCents)
		if err != nil {
			return fmt.Errorf("replicaingest: insert invoice item: %w", err)
		}
	}
	return nil
}

func MapInvoiceDetail(raw json.RawMessage) (*InvoiceDetail, Result, error) {
	var res Result
	obj, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(obj, invoiceDetailKnown) {
		res.add(key)
	}
	id, present := optID(obj, &res, "", "id")
	if !present {
		return nil, res, fmt.Errorf("replicaingest: invoice detail without id")
	}
	mapped := &InvoiceDetail{Row: newInvoiceRow(*id)}
	if err := mapInvoiceBase(obj, &res, mapped.Row, "", &mapped.Stubs); err != nil {
		return nil, res, err
	}
	if text, present, err := invoiceCodeToText(obj, &res, "", "finalidade", invoiceSituacaoSet); err != nil {
		return nil, res, err
	} else if present {
		mapped.Row.Finalidade = text
		mapped.Row.set("finalidade")
	}
	if num, present := optInt(obj, &res, "", "regimeTributario"); present {
		if err := checkIntEnum("regimeTributario", *num, invoiceRegimeTributarioSet); err != nil {
			return nil, res, err
		}
		mapped.Row.RegimeTributario = num
		mapped.Row.set("regime_tributario")
	}
	if when, present := optTime(obj, &res, "", "dataInclusao"); present {
		mapped.Row.DataInclusao = when
		mapped.Row.set("data_inclusao")
	}
	if cents, present := optMoney(obj, &res, "", "baseIcms"); present {
		mapped.Row.BaseIcmsCents = cents
		mapped.Row.set("base_icms_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorIcms"); present {
		mapped.Row.ValorIcmsCents = cents
		mapped.Row.set("valor_icms_cents")
	}
	if cents, present := optMoney(obj, &res, "", "baseIcmsSt"); present {
		mapped.Row.BaseIcmsStCents = cents
		mapped.Row.set("base_icms_st_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorIcmsSt"); present {
		mapped.Row.ValorIcmsStCents = cents
		mapped.Row.set("valor_icms_st_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorServicos"); present {
		mapped.Row.ValorServicosCents = cents
		mapped.Row.set("valor_servicos_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorSeguro"); present {
		mapped.Row.ValorSeguroCents = cents
		mapped.Row.set("valor_seguro_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorOutras"); present {
		mapped.Row.ValorOutrasCents = cents
		mapped.Row.set("valor_outras_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorIpi"); present {
		mapped.Row.ValorIpiCents = cents
		mapped.Row.set("valor_ipi_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorIssqn"); present {
		mapped.Row.ValorIssqnCents = cents
		mapped.Row.set("valor_issqn_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorDesconto"); present {
		mapped.Row.ValorDescontoCents = cents
		mapped.Row.set("valor_desconto_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorFaturado"); present {
		mapped.Row.ValorFaturadoCents = cents
		mapped.Row.set("valor_faturado_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorNotaComImpostos"); present {
		mapped.Row.ValorNotaComImpostosCents = cents
		mapped.Row.set("valor_nota_com_impostos_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorBaseDiferimento"); present {
		mapped.Row.ValorBaseDiferimentoCents = cents
		mapped.Row.set("valor_base_diferimento_cents")
	}
	if qty, present := optQty(obj, &res, "", "percentualICMSPartilhaDestino"); present {
		mapped.Row.PercentualIcmsPartilhaDestino = qty
		mapped.Row.set("percentual_icms_partilha_destino")
	}
	if cents, present := optMoney(obj, &res, "", "valorTotalICMSFCPDestino"); present {
		mapped.Row.ValorTotalIcmsFcpDestinoCents = cents
		mapped.Row.set("valor_total_icms_fcp_destino_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorIPIDevolvido"); present {
		mapped.Row.ValorIpiDevolvidoCents = cents
		mapped.Row.set("valor_ipi_devolvido_cents")
	}
	if text, present := optString(obj, &res, "", "tipoNotaCredito"); present {
		mapped.Row.TipoNotaCredito = text
		mapped.Row.set("tipo_nota_credito")
	}
	if text, present := optString(obj, &res, "", "tipoNotaDebito"); present {
		mapped.Row.TipoNotaDebito = text
		mapped.Row.set("tipo_nota_debito")
	}
	if cents, present := optMoney(obj, &res, "", "valorTotalBCIBSCBS"); present {
		mapped.Row.ValorTotalBciBscbsCents = cents
		mapped.Row.set("valor_total_bci_bscbs_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorTotalIBSUF"); present {
		mapped.Row.ValorTotalIbsUfCents = cents
		mapped.Row.set("valor_total_ibs_uf_cents")
	}
	if cents, present := optMoney(obj, &res, "", "valorTotalCBS"); present {
		mapped.Row.ValorTotalCbsCents = cents
		mapped.Row.set("valor_total_cbs_cents")
	}
	if text, present := optString(obj, &res, "", "observacoes"); present {
		mapped.Row.Observacoes = text
		mapped.Row.set("observacoes")
	}
	if text, present := optString(obj, &res, "", "condicaoPagamento"); present {
		mapped.Row.CondicaoPagamento = text
		mapped.Row.set("condicao_pagamento")
	}
	invoiceBareRef(obj, &res, "idIntermediador", "intermediaries", "intermediador_id", mapped.Row, &mapped.Stubs)
	invoiceBareRef(obj, &res, "idNaturezaOperacao", "operation_natures", "natureza_operacao_id", mapped.Row, &mapped.Stubs)
	invoiceBareRef(obj, &res, "idFormaPagamento", "payment_methods", "forma_pagamento_id", mapped.Row, &mapped.Stubs)
	invoiceBareRef(obj, &res, "idMeioPagamento", "payment_means", "meio_pagamento_id", mapped.Row, &mapped.Stubs)
	if transportador, present := optObj(obj, &res, "", "transportador"); present {
		for _, key := range unknownTop(transportador, invoiceTransportadorKnown) {
			res.add("transportador." + key)
		}
		if text, present := optString(transportador, &res, "transportador.", "nome"); present {
			mapped.Row.TransportadorNome = text
			mapped.Row.set("transportador_nome")
		}
		if text, present := optString(transportador, &res, "transportador.", "cpfCnpj"); present {
			mapped.Row.TransportadorCpfCnpj = text
			mapped.Row.set("transportador_cpf_cnpj")
		}
		if text, present := optString(transportador, &res, "transportador.", "endereco"); present {
			mapped.Row.TransportadorEndereco = text
			mapped.Row.set("transportador_endereco")
		}
		if text, present := optString(transportador, &res, "transportador.", "ie"); present {
			mapped.Row.TransportadorIE = text
			mapped.Row.set("transportador_ie")
		}
		if text, present := optString(transportador, &res, "transportador.", "municipio"); present {
			mapped.Row.TransportadorMunicipio = text
			mapped.Row.set("transportador_municipio")
		}
		if text, present := optString(transportador, &res, "transportador.", "uf"); present {
			mapped.Row.TransportadorUF = text
			mapped.Row.set("transportador_uf")
		}
	}
	if itens, present := optArray(obj, &res, "", "itens"); present {
		for position, rawItem := range itens {
			item, mappedItem := mapInvoiceItem(rawItem, &res, &mapped.Stubs, position)
			if !mappedItem {
				continue
			}
			if item.Tipo != nil {
				if err := checkEnum("itens.tipo", *item.Tipo, invoiceItemTipoSet); err != nil {
					return nil, res, err
				}
			}
			mapped.Items = append(mapped.Items, *item)
		}
	}
	if parcelas, present := optArray(obj, &res, "", "parcelas"); present {
		for position, rawParcela := range parcelas {
			parcela, err := asObject(rawParcela)
			if err != nil {
				res.add("parcelas")
				continue
			}
			for _, key := range unknownTop(parcela, invoiceInstallmentKnown) {
				res.add("parcelas." + key)
			}
			installment := InvoiceInstallment{Position: position}
			if when, present := optTime(parcela, &res, "parcelas.", "data"); present {
				installment.Data = when
			}
			if num, present := optInt(parcela, &res, "parcelas.", "dias"); present {
				installment.Dias = num
			}
			if cents, present := optMoney(parcela, &res, "parcelas.", "valor"); present {
				installment.ValorCents = cents
			}
			if text, present := optString(parcela, &res, "parcelas.", "observacoes"); present {
				installment.Observacoes = text
			}
			if text, present := optString(parcela, &res, "parcelas.", "idFormaPagamento"); present {
				installment.FormaPagamentoRef = text
			}
			if text, present := optString(parcela, &res, "parcelas.", "idMeioPagamento"); present {
				installment.MeioPagamentoRef = text
			}
			mapped.Installments = append(mapped.Installments, installment)
		}
	}
	if integrados, present := optArray(obj, &res, "", "pagamentosIntegrados"); present {
		for position, rawPagamento := range integrados {
			pagamento, err := asObject(rawPagamento)
			if err != nil {
				res.add("pagamentosIntegrados")
				continue
			}
			for _, key := range unknownTop(pagamento, invoiceIntegratedKnown) {
				res.add("pagamentosIntegrados." + key)
			}
			integrated := InvoiceIntegratedPayment{Position: position}
			if cents, present := optMoney(pagamento, &res, "pagamentosIntegrados.", "valor"); present {
				integrated.ValorCents = cents
			}
			if num, present := optInt(pagamento, &res, "pagamentosIntegrados.", "tipoPagamento"); present {
				integrated.TipoPagamento = num
			}
			if text, present := optString(pagamento, &res, "pagamentosIntegrados.", "cnpjIntermediador"); present {
				integrated.CnpjIntermediador = text
			}
			if text, present := optString(pagamento, &res, "pagamentosIntegrados.", "codigoAutorizacao"); present {
				integrated.CodigoAutorizacao = text
			}
			if num, present := optInt(pagamento, &res, "pagamentosIntegrados.", "codigoBandeira"); present {
				integrated.CodigoBandeira = num
			}
			mapped.IntegratedPayments = append(mapped.IntegratedPayments, integrated)
		}
	}
	if marcadores, present := optArray(obj, &res, "", "marcadores"); present {
		for position, rawMarcador := range marcadores {
			marcador, err := asObject(rawMarcador)
			if err != nil {
				res.add("marcadores")
				continue
			}
			for _, key := range unknownTop(marcador, invoiceMarkerKnown) {
				res.add("marcadores." + key)
			}
			marker := InvoiceMarker{Position: position}
			if text, present := optString(marcador, &res, "marcadores.", "descricao"); present {
				marker.Descricao = text
			}
			if value, present := optString(marcador, &res, "marcadores.", "cor"); present {
				marker.Cor = value
			}
			mapped.Markers = append(mapped.Markers, marker)
		}
	}
	markInvoiceSnapshotNulls(obj, mapped.Row)
	return mapped, res.finish(), nil
}

func carriedInvoiceCols(row *InvoiceRow) []string {
	var cols []string
	for _, col := range invoiceColumns {
		if row.Present[col] {
			cols = append(cols, col)
		}
	}
	return cols
}

func carriedInvoiceListCols(row *InvoiceRow) []string {
	var cols []string
	for _, col := range invoiceColumns {
		if invoiceListColumns[col] && row.Present[col] {
			cols = append(cols, col)
		}
	}
	return cols
}

func upsertInvoiceRow(ctx context.Context, tx *sql.Tx, accountID string, row *InvoiceRow, cols []string, nowStr string, detail bool) error {
	names := []string{"account_id", "id"}
	vals := []string{"?", "?"}
	args := []any{accountID, row.ID}
	for _, col := range cols {
		names = append(names, col)
		vals = append(vals, "?")
		args = append(args, row.value(col))
	}
	names = append(names, "synced_at", "is_stub")
	vals = append(vals, "?", "0")
	args = append(args, nowStr)
	sets := make([]string, 0, len(cols)+3)
	for _, col := range cols {
		sets = append(sets, col+" = excluded."+col)
	}
	if detail {
		names = append(names, "detail_state", "detail_synced_at")
		vals = append(vals, "'detail'", "?")
		args = append(args, nowStr)
		sets = append(sets, "detail_state = 'detail'", "detail_synced_at = excluded.detail_synced_at")
	} else {
		names = append(names, "list_seen_at")
		vals = append(vals, "?")
		args = append(args, nowStr)
		sets = append(sets, "list_seen_at = excluded.list_seen_at")
	}
	sets = append(sets, "synced_at = excluded.synced_at", "is_stub = 0")
	query := fmt.Sprintf("INSERT INTO invoices(%s) VALUES(%s) ON CONFLICT(account_id, id) DO UPDATE SET %s",
		invoiceJoinCols(names), invoiceJoinCols(vals), invoiceJoinCols(sets))
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: upsert invoice %d: %w", row.ID, err)
	}
	return nil
}

func invoiceJoinCols(parts []string) string {
	joined := ""
	for index, part := range parts {
		if index > 0 {
			joined += ", "
		}
		joined += part
	}
	return joined
}

func invoiceWriteListTx(ctx context.Context, tx *sql.Tx, accountID string, mapped *InvoiceList, nowStr string) error {
	if err := ensureStubs(ctx, tx, accountID, mapped.Stubs, nowStr); err != nil {
		return err
	}
	if err := upsertInvoiceRow(ctx, tx, accountID, mapped.Row, carriedInvoiceListCols(mapped.Row), nowStr, false); err != nil {
		return err
	}
	return insertInvoiceItems(ctx, tx, accountID, mapped.Row.ID, mapped.Items)
}

// WriteInvoiceList replaces documented items atomically with the header.
func WriteInvoiceList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapInvoiceList(item)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	if err := invoiceWriteListTx(ctx, tx, accountID, mapped, nowStr); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return res, fmt.Errorf("replicaingest: rollback invoice list %d (%v): %w", mapped.Row.ID, err, rollbackErr)
		}
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit invoice list: %w", err)
	}
	return res, nil
}

func invoiceWriteDetailTx(ctx context.Context, tx *sql.Tx, accountID string, mapped *InvoiceDetail, nowStr string) error {
	if err := ensureStubs(ctx, tx, accountID, mapped.Stubs, nowStr); err != nil {
		return err
	}
	if err := upsertInvoiceRow(ctx, tx, accountID, mapped.Row, carriedInvoiceCols(mapped.Row), nowStr, true); err != nil {
		return err
	}
	invoiceID := mapped.Row.ID
	for _, child := range []struct{ table, col string }{
		{"invoice_installments", "invoice_id"},
		{"invoice_integrated_payments", "invoice_id"},
		{"invoice_markers", "invoice_id"},
	} {
		if err := deleteChildren(ctx, tx, accountID, child.table, child.col, invoiceID); err != nil {
			return err
		}
	}
	if err := insertInvoiceItems(ctx, tx, accountID, invoiceID, mapped.Items); err != nil {
		return err
	}
	for _, installment := range mapped.Installments {
		query := `INSERT INTO invoice_installments(account_id, invoice_id, position, data, dias, valor_cents, observacoes, forma_pagamento_ref, meio_pagamento_ref) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, accountID, invoiceID, installment.Position, installment.Data, installment.Dias, installment.ValorCents, installment.Observacoes, installment.FormaPagamentoRef, installment.MeioPagamentoRef); err != nil {
			return fmt.Errorf("replicaingest: insert invoice installment: %w", err)
		}
	}
	for _, integrated := range mapped.IntegratedPayments {
		query := `INSERT INTO invoice_integrated_payments(account_id, invoice_id, position, tipo_pagamento, codigo_bandeira, codigo_autorizacao, cnpj_intermediador, valor_cents) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, accountID, invoiceID, integrated.Position, integrated.TipoPagamento, integrated.CodigoBandeira, integrated.CodigoAutorizacao, integrated.CnpjIntermediador, integrated.ValorCents); err != nil {
			return fmt.Errorf("replicaingest: insert invoice integrated payment: %w", err)
		}
	}
	for _, marker := range mapped.Markers {
		query := `INSERT INTO invoice_markers(account_id, invoice_id, position, descricao, cor) VALUES(?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(ctx, query, accountID, invoiceID, marker.Position, marker.Descricao, marker.Cor); err != nil {
			return fmt.Errorf("replicaingest: insert invoice marker: %w", err)
		}
	}
	return nil
}

// WriteInvoiceDetail writes one GET /notas/{idNota} detail in one transaction: the carried columns with detail_state = 'detail', plus a replace of the owned children (items by item_id, installments, integrated payments and markers by position).
func WriteInvoiceDetail(ctx context.Context, db *sql.DB, accountID string, detail json.RawMessage, now time.Time) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	mapped, res, err := MapInvoiceDetail(detail)
	if err != nil {
		return res, err
	}
	nowStr := nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	if err := invoiceWriteDetailTx(ctx, tx, accountID, mapped, nowStr); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return res, fmt.Errorf("replicaingest: rollback invoice detail %d (%v): %w", mapped.Row.ID, err, rollbackErr)
		}
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("replicaingest: commit invoice detail: %w", err)
	}
	return res, nil
}
