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
	o, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	known := map[string]bool{"id": true, "numeroPedido": true, "situacao": true, "origemPedido": true, "dataCriacao": true, "dataPrevista": true, "valor": true, "cliente": true, "vendedor": true, "ecommerce": true, "transportador": true}
	for _, k := range unknownTop(o, known) {
		res.add(k)
	}
	id, ok := optID(o, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: order list item without id")
	}
	r := &OrderList{ID: *id, Present: map[string]any{}}
	set := func(k string, v any) { r.Present[k] = v }
	if v, ok := optInt(o, &res, "", "numeroPedido"); ok {
		r.NumeroPedido = v
		set("numero_pedido", v)
	}
	if v, ok := optInt(o, &res, "", "situacao"); ok {
		if err := checkIntEnum("situacao", *v, map[int64]bool{8: true, 0: true, 3: true, 4: true, 1: true, 7: true, 5: true, 6: true, 10: true, 2: true, 9: true}); err != nil {
			return nil, res, err
		}
		r.Situacao = v
		set("situacao", v)
	}
	if v, ok := optInt(o, &res, "", "origemPedido"); ok {
		if err := checkIntEnum("origemPedido", *v, map[int64]bool{0: true, 1: true}); err != nil {
			return nil, res, err
		}
		r.OrigemPedido = v
		set("origem_pedido", v)
	}
	if v, ok := optTime(o, &res, "", "dataCriacao"); ok {
		r.DataCriacao = v
		set("data_criacao", v)
	}
	if v, ok := optTime(o, &res, "", "dataPrevista"); ok {
		r.DataPrevista = v
		set("data_prevista", v)
	}
	if v, ok := optString(o, &res, "", "valor"); ok {
		r.Valor = v
		set("valor_text", v)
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
		r.Stubs = append(r.Stubs, Stub{Table: table, ID: *id})
		return id
	}
	r.ClienteID = ref(o, "", "cliente", "contacts", "cliente_id")
	r.VendedorID = ref(o, "", "vendedor", "sellers", "vendedor_id")
	r.EcommerceID = ref(o, "", "ecommerce", "sales_channels", "ecommerce_id")
	r.TransportadorID = ref(o, "", "transportador", "carriers", "transportador_id")
	if e, ok := optObj(o, &res, "", "ecommerce"); ok {
		if v, ok := optString(e, &res, "ecommerce.", "numeroPedidoCanalVenda"); ok {
			r.EcommerceNumeroPedidoCanalVenda = v
			set("ecommerce_numero_pedido_canal_venda", v)
		}
		if v, ok := optString(e, &res, "ecommerce.", "numeroPedidoEcommerce"); ok {
			r.EcommerceNumeroPedidoEcommerce = v
			set("ecommerce_numero_pedido_ecommerce", v)
		}
		for _, k := range unknownTop(e, map[string]bool{"id": true, "numeroPedidoCanalVenda": true, "numeroPedidoEcommerce": true}) {
			res.add("ecommerce." + k)
		}
	}
	if t, ok := optObj(o, &res, "", "transportador"); ok {
		if v, ok := optString(t, &res, "transportador.", "codigoRastreamento"); ok {
			r.TransportadorCodigoRastreamento = v
			set("transportador_codigo_rastreamento", v)
		}
		if v, ok := optString(t, &res, "transportador.", "urlRastreamento"); ok {
			r.TransportadorURLRastreamento = v
			set("transportador_url_rastreamento", v)
		}
		if v, ok := optString(t, &res, "transportador.", "fretePorConta"); ok {
			if err := checkEnum("transportador.fretePorConta", *v, map[string]bool{"R": true, "D": true, "T": true, "3": true, "4": true, "S": true}); err != nil {
				return nil, res, err
			}
			r.TransportadorFretePorConta = v
			set("transportador_frete_por_conta", v)
		}
		r.TransportadorFormaEnvioID = ref(t, "transportador.", "formaEnvio", "shipping_methods", "transportador_forma_envio_id")
		r.TransportadorFormaFreteID = ref(t, "transportador.", "formaFrete", "freight_methods", "transportador_forma_frete_id")
		for _, k := range unknownTop(t, map[string]bool{"id": true, "codigoRastreamento": true, "urlRastreamento": true, "fretePorConta": true, "formaEnvio": true, "formaFrete": true}) {
			res.add("transportador." + k)
		}
	}
	for _, key := range []string{"cliente", "vendedor"} {
		if sub, ok := optObj(o, &res, "", key); ok {
			for _, k := range unknownTop(sub, map[string]bool{"id": true}) {
				res.add(key + "." + k)
			}
		}
	}
	return r, res.finish(), nil
}

// WriteOrderList upserts only fields carried by the list response.
func WriteOrderList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	r, res, err := MapOrderList(item)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	nowStr := nowText(now)
	if err := ensureStubs(ctx, tx, accountID, r.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertOrder(ctx, tx, accountID, r, nowStr, false); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

func upsertOrder(ctx context.Context, tx *sql.Tx, accountID string, r *OrderList, nowStr string, detail bool) error {
	cols := make([]string, 0, len(r.Present))
	for c := range r.Present {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	names := []string{"account_id", "id"}
	vals := []string{"?", "?"}
	args := []any{accountID, r.ID}
	sets := []string{}
	for _, c := range cols {
		names = append(names, c)
		vals = append(vals, "?")
		args = append(args, r.Present[c])
		sets = append(sets, c+"=excluded."+c)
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
	q := fmt.Sprintf("INSERT INTO orders (%s) VALUES (%s) ON CONFLICT(account_id,id) DO UPDATE SET %s", strings.Join(names, ","), strings.Join(vals, ","), strings.Join(sets, ","))
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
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
	o, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	listKeys := map[string]bool{"id": true, "numeroPedido": true, "situacao": true, "origemPedido": true, "dataCriacao": true, "dataPrevista": true, "valor": true, "cliente": true, "vendedor": true, "ecommerce": true, "transportador": true}
	base := rawObj{}
	for k, v := range o {
		if listKeys[k] {
			base[k] = v
		}
	}
	encoded, _ := json.Marshal(base)
	row, r, err := MapOrderList(encoded)
	if err != nil {
		return nil, r, err
	}
	res.Skipped = append(res.Skipped, r.Skipped...)
	d := &OrderDetail{Row: row}
	known := map[string]bool{}
	for k := range listKeys {
		known[k] = true
	}
	for _, k := range []string{"idNotaFiscal", "dataFaturamento", "valorTotalProdutos", "valorTotalPedido", "listaPreco", "enderecoEntrega", "deposito", "naturezaOperacao", "intermediador", "pagamento", "itens", "pagamentosIntegrados", "data", "dataEntrega", "numeroOrdemCompra", "valorDesconto", "valorFrete", "valorFretePagoEmpresa", "valorOutrasDespesas", "dataEnvio", "observacoes", "observacoesInternas", "notaFiscal", "marcadores"} {
		known[k] = true
	}
	for _, k := range unknownTop(o, known) {
		res.add(k)
	}
	for key, col := range map[string]string{"data": "data", "dataEntrega": "data_entrega", "dataEnvio": "data_envio", "dataFaturamento": "data_faturamento"} {
		if v, ok := optTime(o, &res, "", key); ok {
			row.Present[col] = v
		}
	}
	for key, col := range map[string]string{"numeroOrdemCompra": "numero_ordem_compra", "observacoes": "observacoes", "observacoesInternas": "observacoes_internas"} {
		if v, ok := optString(o, &res, "", key); ok {
			row.Present[col] = v
		}
	}
	for key, col := range map[string]string{"valorDesconto": "valor_desconto_cents", "valorFrete": "valor_frete_cents", "valorFretePagoEmpresa": "valor_frete_pago_empresa_cents", "valorOutrasDespesas": "valor_outras_despesas_cents", "valorTotalPedido": "valor_total_pedido_cents", "valorTotalProdutos": "valor_total_produtos_cents"} {
		v, ok := optMoney(o, &res, "", key)
		if ok {
			row.Present[col] = v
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
			for _, k := range []string{"numero", "serie", "chaveAcesso", "dataEmissao", "horaEmissao", "valor", "situacao"} {
				known[k] = true
			}
		}
		for _, k := range unknownTop(sub, known) {
			res.add(prefix + key + "." + k)
		}
	}
	for _, v := range [][3]string{{"deposito", "deposits", "deposito_id"}, {"intermediador", "intermediaries", "intermediador_id"}, {"listaPreco", "price_lists", "lista_preco_id"}, {"naturezaOperacao", "operation_natures", "natureza_operacao_id"}, {"notaFiscal", "invoices", "nota_id"}} {
		ref(o, "", v[0], v[1], v[2], row.Present)
	}
	if id, ok := optID(o, &res, "", "idNotaFiscal"); ok {
		row.Present["id_nota_fiscal"] = id
		row.Stubs = append(row.Stubs, Stub{Table: "invoices", ID: *id})
	}
	if address, ok := optObj(o, &res, "", "enderecoEntrega"); ok {
		for key, col := range map[string]string{"bairro": "bairro", "cep": "cep", "complemento": "complemento", "cpfCnpj": "cpf_cnpj", "endereco": "endereco", "inscricaoEstadual": "inscricao_estadual", "municipio": "municipio", "nomeDestinatario": "nome_destinatario", "numero": "numero", "pais": "pais", "telefone": "telefone", "tipoPessoa": "tipo_pessoa", "uf": "uf"} {
			if v, ok := optString(address, &res, "enderecoEntrega.", key); ok {
				row.Present["endereco_entrega_"+col] = v
			}
		}
	}
	if note, ok := optObj(o, &res, "", "notaFiscal"); ok {
		for key, col := range map[string]string{"numero": "numero", "serie": "serie", "chaveAcesso": "chave_acesso", "horaEmissao": "hora_emissao"} {
			if v, ok := optString(note, &res, "notaFiscal.", key); ok {
				row.Present["nota_"+col] = v
			}
		}
		if v, ok := optTime(note, &res, "notaFiscal.", "dataEmissao"); ok {
			row.Present["nota_data_emissao"] = v
		}
		if v, ok := optMoney(note, &res, "notaFiscal.", "valor"); ok {
			row.Present["nota_valor_cents"] = v
		}
		if v, ok := optString(note, &res, "notaFiscal.", "situacao"); ok {
			if err := checkEnum("notaFiscal.situacao", *v, map[string]bool{"1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true, "8": true, "9": true, "10": true}); err != nil {
				return nil, res, err
			}
			row.Present["nota_situacao"] = v
		}
	}
	if pay, ok := optObj(o, &res, "", "pagamento"); ok {
		if v, ok := optString(pay, &res, "pagamento.", "condicaoPagamento"); ok {
			row.Present["pagamento_condicao"] = v
		}
		for _, v := range [][3]string{{"categoria", "revenue_expense_categories", "pagamento_categoria_id"}, {"formaRecebimento", "receipt_methods", "pagamento_forma_recebimento_id"}, {"meioPagamento", "payment_means", "pagamento_meio_pagamento_id"}} {
			ref(pay, "pagamento.", v[0], v[1], v[2], row.Present)
		}
		if arr, ok := optArray(pay, &res, "pagamento.", "parcelas"); ok {
			for i, raw := range arr {
				p, err := asObject(raw)
				if err != nil {
					res.add("pagamento.parcelas")
					continue
				}
				c := OrderChild{Position: i, Values: map[string]any{}}
				if v, ok := optTime(p, &res, "pagamento.parcelas.", "data"); ok {
					c.Values["data"] = v
				}
				if v, ok := optInt(p, &res, "pagamento.parcelas.", "dias"); ok {
					c.Values["dias"] = v
				}
				if v, ok := optMoney(p, &res, "pagamento.parcelas.", "valor"); ok {
					c.Values["valor_cents"] = v
				} else {
					res.add("pagamento.parcelas.valor")
				}
				if v, ok := optString(p, &res, "pagamento.parcelas.", "observacoes"); ok {
					c.Values["observacoes"] = v
				}
				ref(p, "pagamento.parcelas.", "formaRecebimento", "receipt_methods", "forma_recebimento_id", c.Values)
				ref(p, "pagamento.parcelas.", "meioPagamento", "payment_means", "meio_pagamento_id", c.Values)
				if tr, ok := optObj(p, &res, "pagamento.parcelas.", "transacao"); ok {
					for k, col := range map[string]string{"idExterno": "transacao_id_externo", "idPagamentoExterno": "transacao_id_pagamento_externo"} {
						if v, ok := optString(tr, &res, "pagamento.parcelas.transacao.", k); ok {
							c.Values[col] = v
						}
					}
				}
				d.Installments = append(d.Installments, c)
			}
		}
	}
	if arr, ok := optArray(o, &res, "", "itens"); ok {
		for i, raw := range arr {
			item, err := asObject(raw)
			if err != nil {
				res.add("itens")
				continue
			}
			c := OrderChild{Position: i, Values: map[string]any{}}
			ref(item, "itens.", "produto", "products", "product_id", c.Values)
			if v, ok := optQty(item, &res, "itens.", "quantidade"); ok {
				c.Values["quantidade"] = v
			}
			if v, ok := optMoney(item, &res, "itens.", "valorUnitario"); ok {
				c.Values["valor_unitario_cents"] = v
			} else {
				res.add("itens.valorUnitario")
			}
			if v, ok := optString(item, &res, "itens.", "infoAdicional"); ok {
				c.Values["info_adicional"] = v
			}
			d.Items = append(d.Items, c)
		}
	}
	if arr, ok := optArray(o, &res, "", "pagamentosIntegrados"); ok {
		for i, raw := range arr {
			p, err := asObject(raw)
			if err != nil {
				res.add("pagamentosIntegrados")
				continue
			}
			c := OrderChild{Position: i, Values: map[string]any{}}
			for k, col := range map[string]string{"tipoPagamento": "tipo_pagamento", "codigoBandeira": "codigo_bandeira"} {
				if v, ok := optInt(p, &res, "pagamentosIntegrados.", k); ok {
					c.Values[col] = v
				}
			}
			for k, col := range map[string]string{"codigoAutorizacao": "codigo_autorizacao", "cnpjIntermediador": "cnpj_intermediador"} {
				if v, ok := optString(p, &res, "pagamentosIntegrados.", k); ok {
					c.Values[col] = v
				}
			}
			if v, ok := optMoney(p, &res, "pagamentosIntegrados.", "valor"); ok {
				c.Values["valor_cents"] = v
			} else {
				res.add("pagamentosIntegrados.valor")
			}
			d.IntegratedPayments = append(d.IntegratedPayments, c)
		}
	}
	if arr, ok := optArray(o, &res, "", "marcadores"); ok {
		for i, raw := range arr {
			m, err := asObject(raw)
			if err != nil {
				res.add("marcadores")
				continue
			}
			c := OrderChild{Position: i, Values: map[string]any{}}
			if v, ok := optString(m, &res, "marcadores.", "descricao"); ok {
				c.Values["descricao"] = v
			}
			d.Markers = append(d.Markers, c)
		}
	}
	// Report unrecognised nested fields rather than silently discarding them.
	checkKeys := func(obj rawObj, prefix string, keys ...string) {
		known := map[string]bool{}
		for _, k := range keys {
			known[k] = true
		}
		for _, k := range unknownTop(obj, known) {
			res.add(prefix + k)
		}
	}
	if a, ok := optObj(o, &res, "", "enderecoEntrega"); ok {
		checkKeys(a, "enderecoEntrega.", "bairro", "cep", "complemento", "cpfCnpj", "endereco", "inscricaoEstadual", "municipio", "nomeDestinatario", "numero", "pais", "telefone", "tipoPessoa", "uf")
	}
	if p, ok := optObj(o, &res, "", "pagamento"); ok {
		checkKeys(p, "pagamento.", "condicaoPagamento", "categoria", "formaRecebimento", "meioPagamento", "parcelas")
		if arr, ok := optArray(p, &res, "pagamento.", "parcelas"); ok {
			for _, raw := range arr {
				if item, e := asObject(raw); e == nil {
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
		if arr, ok := optArray(o, &res, "", group.key); ok {
			for _, raw := range arr {
				if item, e := asObject(raw); e == nil {
					checkKeys(item, group.key+".", group.keys...)
				}
			}
		}
	}
	return d, res.finish(), nil
}

// WriteOrderDetail atomically replaces the order's detail and child rows.
func WriteOrderDetail(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	d, res, err := MapOrderDetail(raw)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	nowStr := nowText(now)
	if err := ensureStubs(ctx, tx, accountID, d.Row.Stubs, nowStr); err != nil {
		return res, err
	}
	if err := upsertOrder(ctx, tx, accountID, d.Row, nowStr, true); err != nil {
		return res, err
	}
	for _, group := range []struct {
		table, key string
		rows       []OrderChild
	}{{"order_items", "position", d.Items}, {"order_installments", "installment", d.Installments}, {"order_integrated_payments", "position", d.IntegratedPayments}, {"order_markers", "position", d.Markers}} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+group.table+" WHERE account_id=? AND order_id=?", accountID, d.Row.ID); err != nil {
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
			args := []any{accountID, d.Row.ID, child.Position}
			for _, col := range cols {
				names = append(names, col)
				marks = append(marks, "?")
				args = append(args, child.Values[col])
			}
			q := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", group.table, strings.Join(names, ","), strings.Join(marks, ","))
			if _, err := tx.ExecContext(ctx, q, args...); err != nil {
				return res, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}
