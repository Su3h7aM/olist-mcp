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

// OrderList is one mapped item returned by GET /pedidos.
type OrderList struct {
	ID                                                                                        int64
	NumeroPedido, Situacao, OrigemPedido                                                      *int64
	DataCriacao, DataPrevista, Valor                                                          *string
	ClienteID, VendedorID, EcommerceID, TransportadorID                                       *int64
	EcommerceNumeroPedidoCanalVenda, EcommerceNumeroPedidoEcommerce                           *string
	TransportadorCodigoRastreamento, TransportadorURLRastreamento, TransportadorFretePorConta *string
	TransportadorFormaEnvioID, TransportadorFormaFreteID                                      *int64
	Present                                                                                   map[string]any
	Stubs                                                                                     []Stub
}

// MapOrderList maps an item of ListagemPedidoModelResponse.
func MapOrderList(raw json.RawMessage) (*OrderList, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	known := map[string]bool{"id": true, "numeroPedido": true, "situacao": true, "origemPedido": true, "dataCriacao": true, "dataPrevista": true, "valor": true, "cliente": true, "vendedor": true, "ecommerce": true, "transportador": true}
	for _, key := range unknownTop(object, known) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: order list item without id")
	}
	orderList := &OrderList{ID: *id, Present: map[string]any{}}
	set := func(column string, value any) { orderList.Present[column] = value }
	if numeroPedido, ok := optInt(object, &res, "", "numeroPedido"); ok {
		orderList.NumeroPedido = numeroPedido
		set("numero_pedido", numeroPedido)
	}
	if situacao, ok := optInt(object, &res, "", "situacao"); ok {
		if err := checkIntEnum("situacao", *situacao, map[int64]bool{8: true, 0: true, 3: true, 4: true, 1: true, 7: true, 5: true, 6: true, 10: true, 2: true, 9: true}); err != nil {
			return nil, res, err
		}
		orderList.Situacao = situacao
		set("situacao", situacao)
	}
	if origemPedido, ok := optInt(object, &res, "", "origemPedido"); ok {
		if err := checkIntEnum("origemPedido", *origemPedido, map[int64]bool{0: true, 1: true}); err != nil {
			return nil, res, err
		}
		orderList.OrigemPedido = origemPedido
		set("origem_pedido", origemPedido)
	}
	if dataCriacao, ok := optTime(object, &res, "", "dataCriacao"); ok {
		orderList.DataCriacao = dataCriacao
		set("data_criacao", dataCriacao)
	}
	if dataPrevista, ok := optTime(object, &res, "", "dataPrevista"); ok {
		orderList.DataPrevista = dataPrevista
		set("data_prevista", dataPrevista)
	}
	if valor, ok := optString(object, &res, "", "valor"); ok {
		orderList.Valor = valor
		set("valor_text", valor)
	}
	ref := func(obj rawObj, prefix, key, table, col string) *int64 {
		sub, ok := optObj(obj, &res, prefix, key)
		if !ok {
			return nil
		}
		id, ok := optID(sub, &res, prefix+key+".", "id")
		if !ok {
			return nil
		}
		set(col, id)
		orderList.Stubs = append(orderList.Stubs, Stub{Table: table, ID: *id})
		return id
	}
	orderList.ClienteID = ref(object, "", "cliente", "contacts", "cliente_id")
	orderList.VendedorID = ref(object, "", "vendedor", "sellers", "vendedor_id")
	orderList.EcommerceID = ref(object, "", "ecommerce", "sales_channels", "ecommerce_id")
	orderList.TransportadorID = ref(object, "", "transportador", "carriers", "transportador_id")
	snapshot := func(obj rawObj, prefix, key, col string, dest map[string]any) {
		if raw, ok := obj[key]; ok && isNull(raw) {
			dest[col] = nil
		} else if value, ok := optString(obj, &res, prefix, key); ok {
			dest[col] = value
		}
	}
	if entry, ok := optObj(object, &res, "", "ecommerce"); ok {
		snapshot(entry, "ecommerce.", "nome", "ecommerce_nome", orderList.Present)
		snapshot(entry, "ecommerce.", "canalVenda", "ecommerce_canal_venda", orderList.Present)
		if numeroPedidoCanalVenda, ok := optString(entry, &res, "ecommerce.", "numeroPedidoCanalVenda"); ok {
			orderList.EcommerceNumeroPedidoCanalVenda = numeroPedidoCanalVenda
			set("ecommerce_numero_pedido_canal_venda", numeroPedidoCanalVenda)
		}
		if numeroPedidoEcommerce, ok := optString(entry, &res, "ecommerce.", "numeroPedidoEcommerce"); ok {
			orderList.EcommerceNumeroPedidoEcommerce = numeroPedidoEcommerce
			set("ecommerce_numero_pedido_ecommerce", numeroPedidoEcommerce)
		}
		for _, key := range unknownTop(entry, map[string]bool{"id": true, "nome": true, "canalVenda": true, "numeroPedidoCanalVenda": true, "numeroPedidoEcommerce": true}) {
			res.add("ecommerce." + key)
		}
	}
	if carrier, ok := optObj(object, &res, "", "transportador"); ok {
		snapshot(carrier, "transportador.", "nome", "transportador_nome", orderList.Present)
		for key, col := range map[string]string{"formaEnvio": "transportador_forma_envio_nome", "formaFrete": "transportador_forma_frete_nome"} {
			if sub, ok := optObj(carrier, &res, "transportador.", key); ok {
				snapshot(sub, "transportador."+key+".", "nome", col, orderList.Present)
			}
		}
		if codigoRastreamento, ok := optString(carrier, &res, "transportador.", "codigoRastreamento"); ok {
			orderList.TransportadorCodigoRastreamento = codigoRastreamento
			set("transportador_codigo_rastreamento", codigoRastreamento)
		}
		if urlRastreamento, ok := optString(carrier, &res, "transportador.", "urlRastreamento"); ok {
			orderList.TransportadorURLRastreamento = urlRastreamento
			set("transportador_url_rastreamento", urlRastreamento)
		}
		if fretePorConta, ok := optString(carrier, &res, "transportador.", "fretePorConta"); ok {
			if err := checkEnum("transportador.fretePorConta", *fretePorConta, map[string]bool{"R": true, "D": true, "T": true, "3": true, "4": true, "S": true}); err != nil {
				return nil, res, err
			}
			orderList.TransportadorFretePorConta = fretePorConta
			set("transportador_frete_por_conta", fretePorConta)
		}
		orderList.TransportadorFormaEnvioID = ref(carrier, "transportador.", "formaEnvio", "shipping_methods", "transportador_forma_envio_id")
		orderList.TransportadorFormaFreteID = ref(carrier, "transportador.", "formaFrete", "freight_methods", "transportador_forma_frete_id")
		for _, key := range unknownTop(carrier, map[string]bool{"id": true, "nome": true, "codigoRastreamento": true, "urlRastreamento": true, "fretePorConta": true, "formaEnvio": true, "formaFrete": true}) {
			res.add("transportador." + key)
		}
	}
	customerFields := map[string]string{"nome": "cliente_nome", "codigo": "cliente_codigo", "fantasia": "cliente_fantasia", "tipoPessoa": "cliente_tipo_pessoa", "cpfCnpj": "cliente_cpf_cnpj", "inscricaoEstadual": "cliente_inscricao_estadual", "rg": "cliente_rg", "telefone": "cliente_telefone", "celular": "cliente_celular", "email": "cliente_email"}
	addressFields := map[string]string{"endereco": "cliente_endereco_endereco", "numero": "cliente_endereco_numero", "complemento": "cliente_endereco_complemento", "bairro": "cliente_endereco_bairro", "municipio": "cliente_endereco_municipio", "cep": "cliente_endereco_cep", "uf": "cliente_endereco_uf", "pais": "cliente_endereco_pais"}
	mapTextFields := func(obj rawObj, prefix string, fields map[string]string) {
		for key, col := range fields {
			if raw, exists := obj[key]; exists && isNull(raw) {
				set(col, nil)
			} else if value, present := optString(obj, &res, prefix, key); present {
				set(col, value)
			}
		}
	}
	if raw, exists := object["cliente"]; exists && isNull(raw) {
		set("cliente_id", nil)
		for _, col := range customerFields {
			set(col, nil)
		}
		for _, col := range addressFields {
			set(col, nil)
		}
	} else if customer, ok := optObj(object, &res, "", "cliente"); ok {
		if raw, exists := customer["id"]; exists && isNull(raw) {
			set("cliente_id", nil)
		}
		mapTextFields(customer, "cliente.", customerFields)
		if raw, exists := customer["endereco"]; exists && isNull(raw) {
			for _, col := range addressFields {
				set(col, nil)
			}
		} else if address, ok := optObj(customer, &res, "cliente.", "endereco"); ok {
			mapTextFields(address, "cliente.endereco.", addressFields)
			known := map[string]bool{}
			for key := range addressFields {
				known[key] = true
			}
			for _, key := range unknownTop(address, known) {
				res.add("cliente.endereco." + key)
			}
		}
		known := map[string]bool{"id": true, "endereco": true}
		for key := range customerFields {
			known[key] = true
		}
		for _, key := range unknownTop(customer, known) {
			res.add("cliente." + key)
		}
	}
	if sub, ok := optObj(object, &res, "", "vendedor"); ok {
		snapshot(sub, "vendedor.", "nome", "vendedor_nome", orderList.Present)
		for _, field := range unknownTop(sub, map[string]bool{"id": true, "nome": true}) {
			res.add("vendedor." + field)
		}
	}
	for key, cols := range map[string][]string{"ecommerce": {"ecommerce_nome", "ecommerce_canal_venda"}, "vendedor": {"vendedor_nome"}, "transportador": {"transportador_nome", "transportador_forma_envio_nome", "transportador_forma_frete_nome"}} {
		if raw, ok := object[key]; ok && isNull(raw) {
			for _, col := range cols {
				set(col, nil)
			}
		}
	}
	if carrier, ok := optObj(object, &res, "", "transportador"); ok {
		for key, col := range map[string]string{"formaEnvio": "transportador_forma_envio_nome", "formaFrete": "transportador_forma_frete_nome"} {
			if raw, exists := carrier[key]; exists && isNull(raw) {
				set(col, nil)
			}
		}
	}

	return orderList, res.finish(), nil
}

// WriteOrderList upserts only fields carried by the list response.
func WriteOrderList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	order, res, err := MapOrderList(item)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	nowStr := nowText(now)
	if err := ensureStubs(ctx, tx, accountID, order.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertOrder(ctx, tx, accountID, order, nowStr, false); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

func upsertOrder(ctx context.Context, tx *sql.Tx, accountID string, order *OrderList, nowStr string, detail bool) error {
	cols := make([]string, 0, len(order.Present))
	for column := range order.Present {
		cols = append(cols, column)
	}
	sort.Strings(cols)
	names := []string{"account_id", "id"}
	vals := []string{"?", "?"}
	args := []any{accountID, order.ID}
	sets := []string{}
	for _, column := range cols {
		names = append(names, column)
		vals = append(vals, "?")
		args = append(args, order.Present[column])
		sets = append(sets, column+"=excluded."+column)
	}
	names = append(names, "synced_at", "is_stub")
	vals = append(vals, "?", "0")
	args = append(args, nowStr)
	sets = append(sets, "synced_at=excluded.synced_at", "is_stub=0")
	if detail {
		names = append(names, "detail_state", "detail_synced_at")
		vals = append(vals, "'detail'", "?")
		args = append(args, nowStr)
		sets = append(sets, "detail_state='detail'", "detail_synced_at=excluded.detail_synced_at")
	} else {
		names = append(names, "list_seen_at")
		vals = append(vals, "?")
		args = append(args, nowStr)
		sets = append(sets, "list_seen_at=excluded.list_seen_at")
	}
	query := fmt.Sprintf("INSERT INTO orders (%s) VALUES (%s) ON CONFLICT(account_id,id) DO UPDATE SET %s", strings.Join(names, ","), strings.Join(vals, ","), strings.Join(sets, ","))
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return err
	}
	return nil
}

// OrderChild is an array-positioned row from an order detail.
type OrderChild struct {
	Position int
	Values   map[string]any
}

// OrderDetail is the detail row and its replaceable children.
type OrderDetail struct {
	Row                                              *OrderList
	Items, Installments, IntegratedPayments, Markers []OrderChild
}

// MapOrderDetail maps GET /pedidos/{idPedido}, including its marker array.
func MapOrderDetail(raw json.RawMessage) (*OrderDetail, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	listKeys := map[string]bool{"id": true, "numeroPedido": true, "situacao": true, "origemPedido": true, "dataCriacao": true, "dataPrevista": true, "valor": true, "cliente": true, "vendedor": true, "ecommerce": true, "transportador": true}
	base := rawObj{}
	for key, value := range object {
		if listKeys[key] {
			base[key] = value
		}
	}
	encoded, _ := json.Marshal(base)
	row, listResult, err := MapOrderList(encoded)
	if err != nil {
		return nil, listResult, err
	}
	res.Skipped = append(res.Skipped, listResult.Skipped...)
	detail := &OrderDetail{Row: row}
	known := map[string]bool{}
	for key := range listKeys {
		known[key] = true
	}
	for _, key := range []string{"idNotaFiscal", "dataFaturamento", "valorTotalProdutos", "valorTotalPedido", "listaPreco", "enderecoEntrega", "deposito", "naturezaOperacao", "intermediador", "pagamento", "itens", "pagamentosIntegrados", "data", "dataEntrega", "numeroOrdemCompra", "valorDesconto", "valorFrete", "valorFretePagoEmpresa", "valorOutrasDespesas", "dataEnvio", "observacoes", "observacoesInternas", "notaFiscal", "marcadores"} {
		known[key] = true
	}
	for _, key := range unknownTop(object, known) {
		res.add(key)
	}
	for key, col := range map[string]string{"data": "data", "dataEntrega": "data_entrega", "dataEnvio": "data_envio", "dataFaturamento": "data_faturamento"} {
		if value, ok := optTime(object, &res, "", key); ok {
			row.Present[col] = value
		}
	}
	for key, col := range map[string]string{"numeroOrdemCompra": "numero_ordem_compra", "observacoes": "observacoes", "observacoesInternas": "observacoes_internas"} {
		if value, ok := optString(object, &res, "", key); ok {
			row.Present[col] = value
		}
	}
	for key, col := range map[string]string{"valorDesconto": "valor_desconto_cents", "valorFrete": "valor_frete_cents", "valorFretePagoEmpresa": "valor_frete_pago_empresa_cents", "valorOutrasDespesas": "valor_outras_despesas_cents", "valorTotalPedido": "valor_total_pedido_cents", "valorTotalProdutos": "valor_total_produtos_cents"} {
		value, ok := optMoney(object, &res, "", key)
		if ok {
			row.Present[col] = value
		} else {
			res.add(key)
			row.Present[col] = nil
		}
	}
	ref := func(obj rawObj, prefix, key, table, col string, dest map[string]any) {
		sub, ok := optObj(obj, &res, prefix, key)
		if !ok {
			return
		}
		if id, ok := optID(sub, &res, prefix+key+".", "id"); ok {
			dest[col] = id
			row.Stubs = append(row.Stubs, Stub{Table: table, ID: *id})
		}
		known := map[string]bool{"id": true}
		for jsonKey, column := range map[string]string{"nome": col + "_nome", "descricao": col + "_descricao", "sku": col + "_sku", "tipo": col + "_tipo"} {
			if (key == "formaRecebimento" || key == "meioPagamento") && jsonKey == "nome" || key == "categoria" && jsonKey == "descricao" || key == "produto" && (jsonKey == "sku" || jsonKey == "descricao" || jsonKey == "tipo") {
				known[jsonKey] = true
				column = strings.TrimSuffix(col, "_id") + "_" + jsonKey
				if key == "produto" {
					column = "produto_" + jsonKey
				}
				if raw, ok := sub[jsonKey]; ok && isNull(raw) {
					dest[column] = nil
				} else if value, ok := optString(sub, &res, prefix+key+".", jsonKey); ok {
					dest[column] = value
				}
			}
		}
		if key == "notaFiscal" {
			for _, field := range []string{"numero", "serie", "chaveAcesso", "dataEmissao", "horaEmissao", "valor", "situacao"} {
				known[field] = true
			}
		}
		for _, field := range unknownTop(sub, known) {
			res.add(prefix + key + "." + field)
		}
	}
	for _, mapping := range [][3]string{{"deposito", "deposits", "deposito_id"}, {"intermediador", "intermediaries", "intermediador_id"}, {"listaPreco", "price_lists", "lista_preco_id"}, {"naturezaOperacao", "operation_natures", "natureza_operacao_id"}, {"notaFiscal", "invoices", "nota_id"}} {
		ref(object, "", mapping[0], mapping[1], mapping[2], row.Present)
	}
	if id, ok := optID(object, &res, "", "idNotaFiscal"); ok {
		row.Present["id_nota_fiscal"] = id
		row.Stubs = append(row.Stubs, Stub{Table: "invoices", ID: *id})
	}
	if address, ok := optObj(object, &res, "", "enderecoEntrega"); ok {
		for key, col := range map[string]string{"bairro": "bairro", "cep": "cep", "complemento": "complemento", "cpfCnpj": "cpf_cnpj", "endereco": "endereco", "inscricaoEstadual": "inscricao_estadual", "municipio": "municipio", "nomeDestinatario": "nome_destinatario", "numero": "numero", "pais": "pais", "telefone": "telefone", "tipoPessoa": "tipo_pessoa", "uf": "uf"} {
			if enderecoEntrega, ok := optString(address, &res, "enderecoEntrega.", key); ok {
				row.Present["endereco_entrega_"+col] = enderecoEntrega
			}
		}
	}
	if note, ok := optObj(object, &res, "", "notaFiscal"); ok {
		for key, col := range map[string]string{"numero": "numero", "serie": "serie", "chaveAcesso": "chave_acesso", "horaEmissao": "hora_emissao"} {
			if notaFiscal, ok := optString(note, &res, "notaFiscal.", key); ok {
				row.Present["nota_"+col] = notaFiscal
			}
		}
		if dataEmissao, ok := optTime(note, &res, "notaFiscal.", "dataEmissao"); ok {
			row.Present["nota_data_emissao"] = dataEmissao
		}
		if valorValue, ok := optMoney(note, &res, "notaFiscal.", "valor"); ok {
			row.Present["nota_valor_cents"] = valorValue
		}
		if situacaoValue, ok := optString(note, &res, "notaFiscal.", "situacao"); ok {
			if err := checkEnum("notaFiscal.situacao", *situacaoValue, map[string]bool{"1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true, "8": true, "9": true, "10": true}); err != nil {
				return nil, res, err
			}
			row.Present["nota_situacao"] = situacaoValue
		}
	}
	if raw, exists := object["pagamento"]; exists && isNull(raw) {
		for _, col := range []string{"pagamento_categoria_descricao", "pagamento_forma_recebimento_nome", "pagamento_meio_pagamento_nome"} {
			row.Present[col] = nil
		}
	}
	if pay, ok := optObj(object, &res, "", "pagamento"); ok {
		for key, col := range map[string]string{"categoria": "pagamento_categoria_descricao", "formaRecebimento": "pagamento_forma_recebimento_nome", "meioPagamento": "pagamento_meio_pagamento_nome"} {
			if raw, exists := pay[key]; exists && isNull(raw) {
				row.Present[col] = nil
			}
		}
		if condicaoPagamento, ok := optString(pay, &res, "pagamento.", "condicaoPagamento"); ok {
			row.Present["pagamento_condicao"] = condicaoPagamento
		}
		for _, mapping := range [][3]string{{"categoria", "revenue_expense_categories", "pagamento_categoria_id"}, {"formaRecebimento", "receipt_methods", "pagamento_forma_recebimento_id"}, {"meioPagamento", "payment_means", "pagamento_meio_pagamento_id"}} {
			ref(pay, "pagamento.", mapping[0], mapping[1], mapping[2], row.Present)
		}
		if arr, ok := optArray(pay, &res, "pagamento.", "parcelas"); ok {
			for index, raw := range arr {
				parcel, err := asObject(raw)
				if err != nil {
					res.add("pagamento.parcelas")
					continue
				}
				installment := OrderChild{Position: index, Values: map[string]any{}}
				if data, ok := optTime(parcel, &res, "pagamento.parcelas.", "data"); ok {
					installment.Values["data"] = data
				}
				if dias, ok := optInt(parcel, &res, "pagamento.parcelas.", "dias"); ok {
					installment.Values["dias"] = dias
				}
				if amount, ok := optMoney(parcel, &res, "pagamento.parcelas.", "valor"); ok {
					installment.Values["valor_cents"] = amount
				} else {
					res.add("pagamento.parcelas.valor")
				}
				if observacoes, ok := optString(parcel, &res, "pagamento.parcelas.", "observacoes"); ok {
					installment.Values["observacoes"] = observacoes
				}
				ref(parcel, "pagamento.parcelas.", "formaRecebimento", "receipt_methods", "forma_recebimento_id", installment.Values)
				ref(parcel, "pagamento.parcelas.", "meioPagamento", "payment_means", "meio_pagamento_id", installment.Values)
				if tr, ok := optObj(parcel, &res, "pagamento.parcelas.", "transacao"); ok {
					for key, col := range map[string]string{"idExterno": "transacao_id_externo", "idPagamentoExterno": "transacao_id_pagamento_externo"} {
						if pagamentoParcelasTransacao, ok := optString(tr, &res, "pagamento.parcelas.transacao.", key); ok {
							installment.Values[col] = pagamentoParcelasTransacao
						}
					}
				}
				detail.Installments = append(detail.Installments, installment)
			}
		}
	}
	if arr, ok := optArray(object, &res, "", "itens"); ok {
		for index, raw := range arr {
			item, err := asObject(raw)
			if err != nil {
				res.add("itens")
				continue
			}
			lineItem := OrderChild{Position: index, Values: map[string]any{}}
			ref(item, "itens.", "produto", "products", "product_id", lineItem.Values)
			if quantidade, ok := optQty(item, &res, "itens.", "quantidade"); ok {
				lineItem.Values["quantidade"] = quantidade
			}
			if valorUnitario, ok := optMoney(item, &res, "itens.", "valorUnitario"); ok {
				lineItem.Values["valor_unitario_cents"] = valorUnitario
			} else {
				res.add("itens.valorUnitario")
			}
			if infoAdicional, ok := optString(item, &res, "itens.", "infoAdicional"); ok {
				lineItem.Values["info_adicional"] = infoAdicional
			}
			detail.Items = append(detail.Items, lineItem)
		}
	}
	if arr, ok := optArray(object, &res, "", "pagamentosIntegrados"); ok {
		for index, raw := range arr {
			payment, err := asObject(raw)
			if err != nil {
				res.add("pagamentosIntegrados")
				continue
			}
			integratedPayment := OrderChild{Position: index, Values: map[string]any{}}
			for key, col := range map[string]string{"tipoPagamento": "tipo_pagamento", "codigoBandeira": "codigo_bandeira"} {
				if code, ok := optInt(payment, &res, "pagamentosIntegrados.", key); ok {
					integratedPayment.Values[col] = code
				}
			}
			for key, col := range map[string]string{"codigoAutorizacao": "codigo_autorizacao", "cnpjIntermediador": "cnpj_intermediador"} {
				if text, ok := optString(payment, &res, "pagamentosIntegrados.", key); ok {
					integratedPayment.Values[col] = text
				}
			}
			if amount, ok := optMoney(payment, &res, "pagamentosIntegrados.", "valor"); ok {
				integratedPayment.Values["valor_cents"] = amount
			} else {
				res.add("pagamentosIntegrados.valor")
			}
			detail.IntegratedPayments = append(detail.IntegratedPayments, integratedPayment)
		}
	}
	if arr, ok := optArray(object, &res, "", "marcadores"); ok {
		for index, raw := range arr {
			mapped, err := asObject(raw)
			if err != nil {
				res.add("marcadores")
				continue
			}
			marker := OrderChild{Position: index, Values: map[string]any{}}
			if descricao, ok := optString(mapped, &res, "marcadores.", "descricao"); ok {
				marker.Values["descricao"] = descricao
			}
			detail.Markers = append(detail.Markers, marker)
		}
	}
	// Report unrecognised nested fields rather than silently discarding them.
	checkKeys := func(obj rawObj, prefix string, keys ...string) {
		known := map[string]bool{}
		for _, key := range keys {
			known[key] = true
		}
		for _, key := range unknownTop(obj, known) {
			res.add(prefix + key)
		}
	}
	if enderecoEntregaItem, ok := optObj(object, &res, "", "enderecoEntrega"); ok {
		checkKeys(enderecoEntregaItem, "enderecoEntrega.", "bairro", "cep", "complemento", "cpfCnpj", "endereco", "inscricaoEstadual", "municipio", "nomeDestinatario", "numero", "pais", "telefone", "tipoPessoa", "uf")
	}
	if pagamento, ok := optObj(object, &res, "", "pagamento"); ok {
		checkKeys(pagamento, "pagamento.", "condicaoPagamento", "categoria", "formaRecebimento", "meioPagamento", "parcelas")
		if arr, ok := optArray(pagamento, &res, "pagamento.", "parcelas"); ok {
			for _, raw := range arr {
				if item, parseErr := asObject(raw); parseErr == nil {
					checkKeys(item, "pagamento.parcelas.", "data", "dias", "valor", "observacoes", "formaRecebimento", "meioPagamento", "transacao")
					if tr, ok := optObj(item, &res, "pagamento.parcelas.", "transacao"); ok {
						checkKeys(tr, "pagamento.parcelas.transacao.", "idExterno", "idPagamentoExterno")
					}
				}
			}
		}
	}
	for _, group := range []struct {
		key  string
		keys []string
	}{{"itens", []string{"produto", "quantidade", "valorUnitario", "infoAdicional"}}, {"pagamentosIntegrados", []string{"tipoPagamento", "codigoBandeira", "codigoAutorizacao", "cnpjIntermediador", "valor"}}, {"marcadores", []string{"descricao"}}} {
		if arr, ok := optArray(object, &res, "", group.key); ok {
			for _, raw := range arr {
				if item, parseErr := asObject(raw); parseErr == nil {
					checkKeys(item, group.key+".", group.keys...)
				}
			}
		}
	}
	return detail, res.finish(), nil
}

// WriteOrderDetail atomically replaces the order's detail and child rows.
func WriteOrderDetail(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	detail, res, err := MapOrderDetail(raw)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	nowStr := nowText(now)
	if err := ensureStubs(ctx, tx, accountID, detail.Row.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertOrder(ctx, tx, accountID, detail.Row, nowStr, true); err != nil {
		return res, err
	}
	for _, group := range []struct {
		table, key string
		rows       []OrderChild
	}{{"order_items", "position", detail.Items}, {"order_installments", "installment", detail.Installments}, {"order_integrated_payments", "position", detail.IntegratedPayments}, {"order_markers", "position", detail.Markers}} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+group.table+" WHERE account_id=? AND order_id=?", accountID, detail.Row.ID); err != nil {
			return res, err
		}
		for _, child := range group.rows {
			cols := make([]string, 0, len(child.Values))
			for col := range child.Values {
				cols = append(cols, col)
			}
			sort.Strings(cols)
			names := []string{"account_id", "order_id", group.key}
			marks := []string{"?", "?", "?"}
			args := []any{accountID, detail.Row.ID, child.Position}
			for _, col := range cols {
				names = append(names, col)
				marks = append(marks, "?")
				args = append(args, child.Values[col])
			}
			query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", group.table, strings.Join(names, ","), strings.Join(marks, ","))
			if _, err := tx.ExecContext(ctx, query, args...); err != nil {
				return res, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}
