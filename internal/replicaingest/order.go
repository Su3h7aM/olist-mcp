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
	for _, key2 := range unknownTop(object, known) {
		res.add(key2)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: order list item without id")
	}
	orderList := &OrderList{ID: *id, Present: map[string]any{}}
	set := func(key3 string, value any) { orderList.Present[key3] = value }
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
	if entry, ok := optObj(object, &res, "", "ecommerce"); ok {
		if numeroPedidoCanalVenda, ok := optString(entry, &res, "ecommerce.", "numeroPedidoCanalVenda"); ok {
			orderList.EcommerceNumeroPedidoCanalVenda = numeroPedidoCanalVenda
			set("ecommerce_numero_pedido_canal_venda", numeroPedidoCanalVenda)
		}
		if numeroPedidoEcommerce, ok := optString(entry, &res, "ecommerce.", "numeroPedidoEcommerce"); ok {
			orderList.EcommerceNumeroPedidoEcommerce = numeroPedidoEcommerce
			set("ecommerce_numero_pedido_ecommerce", numeroPedidoEcommerce)
		}
		for _, key4 := range unknownTop(entry, map[string]bool{"id": true, "numeroPedidoCanalVenda": true, "numeroPedidoEcommerce": true}) {
			res.add("ecommerce." + key4)
		}
	}
	if test, ok := optObj(object, &res, "", "transportador"); ok {
		if codigoRastreamento, ok := optString(test, &res, "transportador.", "codigoRastreamento"); ok {
			orderList.TransportadorCodigoRastreamento = codigoRastreamento
			set("transportador_codigo_rastreamento", codigoRastreamento)
		}
		if urlRastreamento, ok := optString(test, &res, "transportador.", "urlRastreamento"); ok {
			orderList.TransportadorURLRastreamento = urlRastreamento
			set("transportador_url_rastreamento", urlRastreamento)
		}
		if fretePorConta, ok := optString(test, &res, "transportador.", "fretePorConta"); ok {
			if err := checkEnum("transportador.fretePorConta", *fretePorConta, map[string]bool{"R": true, "D": true, "T": true, "3": true, "4": true, "S": true}); err != nil {
				return nil, res, err
			}
			orderList.TransportadorFretePorConta = fretePorConta
			set("transportador_frete_por_conta", fretePorConta)
		}
		orderList.TransportadorFormaEnvioID = ref(test, "transportador.", "formaEnvio", "shipping_methods", "transportador_forma_envio_id")
		orderList.TransportadorFormaFreteID = ref(test, "transportador.", "formaFrete", "freight_methods", "transportador_forma_frete_id")
		for _, key5 := range unknownTop(test, map[string]bool{"id": true, "codigoRastreamento": true, "urlRastreamento": true, "fretePorConta": true, "formaEnvio": true, "formaFrete": true}) {
			res.add("transportador." + key5)
		}
	}
	for _, key := range []string{"cliente", "vendedor"} {
		if sub, ok := optObj(object, &res, "", key); ok {
			for _, key6 := range unknownTop(sub, map[string]bool{"id": true}) {
				res.add(key + "." + key6)
			}
		}
	}
	return orderList, res.finish(), nil
}

// WriteOrderList upserts only fields carried by the list response.
func WriteOrderList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	row3, res, err := MapOrderList(item)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	nowStr := nowText(now)
	if err := ensureStubs(ctx, tx, accountID, row3.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertOrder(ctx, tx, accountID, row3, nowStr, false); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

func upsertOrder(ctx context.Context, tx *sql.Tx, accountID string, row4 *OrderList, nowStr string, detail bool) error {
	cols := make([]string, 0, len(row4.Present))
	for item2 := range row4.Present {
		cols = append(cols, item2)
	}
	sort.Strings(cols)
	names := []string{"account_id", "id"}
	vals := []string{"?", "?"}
	args := []any{accountID, row4.ID}
	sets := []string{}
	for _, item3 := range cols {
		names = append(names, item3)
		vals = append(vals, "?")
		args = append(args, row4.Present[item3])
		sets = append(sets, item3+"=excluded."+item3)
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
	object2, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	listKeys := map[string]bool{"id": true, "numeroPedido": true, "situacao": true, "origemPedido": true, "dataCriacao": true, "dataPrevista": true, "valor": true, "cliente": true, "vendedor": true, "ecommerce": true, "transportador": true}
	base := rawObj{}
	for key7, value13 := range object2 {
		if listKeys[key7] {
			base[key7] = value13
		}
	}
	encoded, _ := json.Marshal(base)
	row, row5, err := MapOrderList(encoded)
	if err != nil {
		return nil, row5, err
	}
	res.Skipped = append(res.Skipped, row5.Skipped...)
	detail2 := &OrderDetail{Row: row}
	known := map[string]bool{}
	for key8 := range listKeys {
		known[key8] = true
	}
	for _, key9 := range []string{"idNotaFiscal", "dataFaturamento", "valorTotalProdutos", "valorTotalPedido", "listaPreco", "enderecoEntrega", "deposito", "naturezaOperacao", "intermediador", "pagamento", "itens", "pagamentosIntegrados", "data", "dataEntrega", "numeroOrdemCompra", "valorDesconto", "valorFrete", "valorFretePagoEmpresa", "valorOutrasDespesas", "dataEnvio", "observacoes", "observacoesInternas", "notaFiscal", "marcadores"} {
		known[key9] = true
	}
	for _, key10 := range unknownTop(object2, known) {
		res.add(key10)
	}
	for key, col := range map[string]string{"data": "data", "dataEntrega": "data_entrega", "dataEnvio": "data_envio", "dataFaturamento": "data_faturamento"} {
		if value14, ok := optTime(object2, &res, "", key); ok {
			row.Present[col] = value14
		}
	}
	for key, col := range map[string]string{"numeroOrdemCompra": "numero_ordem_compra", "observacoes": "observacoes", "observacoesInternas": "observacoes_internas"} {
		if value15, ok := optString(object2, &res, "", key); ok {
			row.Present[col] = value15
		}
	}
	for key, col := range map[string]string{"valorDesconto": "valor_desconto_cents", "valorFrete": "valor_frete_cents", "valorFretePagoEmpresa": "valor_frete_pago_empresa_cents", "valorOutrasDespesas": "valor_outras_despesas_cents", "valorTotalPedido": "valor_total_pedido_cents", "valorTotalProdutos": "valor_total_produtos_cents"} {
		value16, ok := optMoney(object2, &res, "", key)
		if ok {
			row.Present[col] = value16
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
		if key == "notaFiscal" {
			for _, key11 := range []string{"numero", "serie", "chaveAcesso", "dataEmissao", "horaEmissao", "valor", "situacao"} {
				known[key11] = true
			}
		}
		for _, key12 := range unknownTop(sub, known) {
			res.add(prefix + key + "." + key12)
		}
	}
	for _, value17 := range [][3]string{{"deposito", "deposits", "deposito_id"}, {"intermediador", "intermediaries", "intermediador_id"}, {"listaPreco", "price_lists", "lista_preco_id"}, {"naturezaOperacao", "operation_natures", "natureza_operacao_id"}, {"notaFiscal", "invoices", "nota_id"}} {
		ref(object2, "", value17[0], value17[1], value17[2], row.Present)
	}
	if id, ok := optID(object2, &res, "", "idNotaFiscal"); ok {
		row.Present["id_nota_fiscal"] = id
		row.Stubs = append(row.Stubs, Stub{Table: "invoices", ID: *id})
	}
	if address, ok := optObj(object2, &res, "", "enderecoEntrega"); ok {
		for key, col := range map[string]string{"bairro": "bairro", "cep": "cep", "complemento": "complemento", "cpfCnpj": "cpf_cnpj", "endereco": "endereco", "inscricaoEstadual": "inscricao_estadual", "municipio": "municipio", "nomeDestinatario": "nome_destinatario", "numero": "numero", "pais": "pais", "telefone": "telefone", "tipoPessoa": "tipo_pessoa", "uf": "uf"} {
			if enderecoEntrega, ok := optString(address, &res, "enderecoEntrega.", key); ok {
				row.Present["endereco_entrega_"+col] = enderecoEntrega
			}
		}
	}
	if note, ok := optObj(object2, &res, "", "notaFiscal"); ok {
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
	if pay, ok := optObj(object2, &res, "", "pagamento"); ok {
		if condicaoPagamento, ok := optString(pay, &res, "pagamento.", "condicaoPagamento"); ok {
			row.Present["pagamento_condicao"] = condicaoPagamento
		}
		for _, value24 := range [][3]string{{"categoria", "revenue_expense_categories", "pagamento_categoria_id"}, {"formaRecebimento", "receipt_methods", "pagamento_forma_recebimento_id"}, {"meioPagamento", "payment_means", "pagamento_meio_pagamento_id"}} {
			ref(pay, "pagamento.", value24[0], value24[1], value24[2], row.Present)
		}
		if arr, ok := optArray(pay, &res, "pagamento.", "parcelas"); ok {
			for index, raw := range arr {
				item4, err := asObject(raw)
				if err != nil {
					res.add("pagamento.parcelas")
					continue
				}
				item5 := OrderChild{Position: index, Values: map[string]any{}}
				if data, ok := optTime(item4, &res, "pagamento.parcelas.", "data"); ok {
					item5.Values["data"] = data
				}
				if dias, ok := optInt(item4, &res, "pagamento.parcelas.", "dias"); ok {
					item5.Values["dias"] = dias
				}
				if value27, ok := optMoney(item4, &res, "pagamento.parcelas.", "valor"); ok {
					item5.Values["valor_cents"] = value27
				} else {
					res.add("pagamento.parcelas.valor")
				}
				if observacoes, ok := optString(item4, &res, "pagamento.parcelas.", "observacoes"); ok {
					item5.Values["observacoes"] = observacoes
				}
				ref(item4, "pagamento.parcelas.", "formaRecebimento", "receipt_methods", "forma_recebimento_id", item5.Values)
				ref(item4, "pagamento.parcelas.", "meioPagamento", "payment_means", "meio_pagamento_id", item5.Values)
				if tr, ok := optObj(item4, &res, "pagamento.parcelas.", "transacao"); ok {
					for key13, col := range map[string]string{"idExterno": "transacao_id_externo", "idPagamentoExterno": "transacao_id_pagamento_externo"} {
						if pagamentoParcelasTransacao, ok := optString(tr, &res, "pagamento.parcelas.transacao.", key13); ok {
							item5.Values[col] = pagamentoParcelasTransacao
						}
					}
				}
				detail2.Installments = append(detail2.Installments, item5)
			}
		}
	}
	if arr, ok := optArray(object2, &res, "", "itens"); ok {
		for index2, raw := range arr {
			item, err := asObject(raw)
			if err != nil {
				res.add("itens")
				continue
			}
			item6 := OrderChild{Position: index2, Values: map[string]any{}}
			ref(item, "itens.", "produto", "products", "product_id", item6.Values)
			if quantidade, ok := optQty(item, &res, "itens.", "quantidade"); ok {
				item6.Values["quantidade"] = quantidade
			}
			if valorUnitario, ok := optMoney(item, &res, "itens.", "valorUnitario"); ok {
				item6.Values["valor_unitario_cents"] = valorUnitario
			} else {
				res.add("itens.valorUnitario")
			}
			if infoAdicional, ok := optString(item, &res, "itens.", "infoAdicional"); ok {
				item6.Values["info_adicional"] = infoAdicional
			}
			detail2.Items = append(detail2.Items, item6)
		}
	}
	if arr, ok := optArray(object2, &res, "", "pagamentosIntegrados"); ok {
		for index3, raw := range arr {
			item7, err := asObject(raw)
			if err != nil {
				res.add("pagamentosIntegrados")
				continue
			}
			item8 := OrderChild{Position: index3, Values: map[string]any{}}
			for key14, col := range map[string]string{"tipoPagamento": "tipo_pagamento", "codigoBandeira": "codigo_bandeira"} {
				if pagamentosIntegrados, ok := optInt(item7, &res, "pagamentosIntegrados.", key14); ok {
					item8.Values[col] = pagamentosIntegrados
				}
			}
			for key15, col := range map[string]string{"codigoAutorizacao": "codigo_autorizacao", "cnpjIntermediador": "cnpj_intermediador"} {
				if pagamentosIntegradosValue, ok := optString(item7, &res, "pagamentosIntegrados.", key15); ok {
					item8.Values[col] = pagamentosIntegradosValue
				}
			}
			if value35, ok := optMoney(item7, &res, "pagamentosIntegrados.", "valor"); ok {
				item8.Values["valor_cents"] = value35
			} else {
				res.add("pagamentosIntegrados.valor")
			}
			detail2.IntegratedPayments = append(detail2.IntegratedPayments, item8)
		}
	}
	if arr, ok := optArray(object2, &res, "", "marcadores"); ok {
		for index4, raw := range arr {
			mapped, err := asObject(raw)
			if err != nil {
				res.add("marcadores")
				continue
			}
			item9 := OrderChild{Position: index4, Values: map[string]any{}}
			if descricao, ok := optString(mapped, &res, "marcadores.", "descricao"); ok {
				item9.Values["descricao"] = descricao
			}
			detail2.Markers = append(detail2.Markers, item9)
		}
	}
	// Report unrecognised nested fields rather than silently discarding them.
	checkKeys := func(obj rawObj, prefix string, keys ...string) {
		known := map[string]bool{}
		for _, key16 := range keys {
			known[key16] = true
		}
		for _, key17 := range unknownTop(obj, known) {
			res.add(prefix + key17)
		}
	}
	if enderecoEntregaItem, ok := optObj(object2, &res, "", "enderecoEntrega"); ok {
		checkKeys(enderecoEntregaItem, "enderecoEntrega.", "bairro", "cep", "complemento", "cpfCnpj", "endereco", "inscricaoEstadual", "municipio", "nomeDestinatario", "numero", "pais", "telefone", "tipoPessoa", "uf")
	}
	if pagamento, ok := optObj(object2, &res, "", "pagamento"); ok {
		checkKeys(pagamento, "pagamento.", "condicaoPagamento", "categoria", "formaRecebimento", "meioPagamento", "parcelas")
		if arr, ok := optArray(pagamento, &res, "pagamento.", "parcelas"); ok {
			for _, raw := range arr {
				if item, entry2 := asObject(raw); entry2 == nil {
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
		if arr, ok := optArray(object2, &res, "", group.key); ok {
			for _, raw := range arr {
				if item, entry3 := asObject(raw); entry3 == nil {
					checkKeys(item, group.key+".", group.keys...)
				}
			}
		}
	}
	return detail2, res.finish(), nil
}

// WriteOrderDetail atomically replaces the order's detail and child rows.
func WriteOrderDetail(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	detail3, res, err := MapOrderDetail(raw)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	nowStr := nowText(now)
	if err := ensureStubs(ctx, tx, accountID, detail3.Row.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertOrder(ctx, tx, accountID, detail3.Row, nowStr, true); err != nil {
		return res, err
	}
	for _, group := range []struct {
		table, key string
		rows       []OrderChild
	}{{"order_items", "position", detail3.Items}, {"order_installments", "installment", detail3.Installments}, {"order_integrated_payments", "position", detail3.IntegratedPayments}, {"order_markers", "position", detail3.Markers}} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+group.table+" WHERE account_id=? AND order_id=?", accountID, detail3.Row.ID); err != nil {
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
			args := []any{accountID, detail3.Row.ID, child.Position}
			for _, col := range cols {
				names = append(names, col)
				marks = append(marks, "?")
				args = append(args, child.Values[col])
			}
			iNSERTINTOSSVALUESS := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", group.table, strings.Join(names, ","), strings.Join(marks, ","))
			if _, err := tx.ExecContext(ctx, iNSERTINTOSSVALUESS, args...); err != nil {
				return res, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}
