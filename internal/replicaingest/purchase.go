package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

type purchaseRecord struct {
	id           int64
	values       map[string]any
	stubs        []Stub
	items        []purchaseChild
	installments []purchaseChild
	stubFields   map[string]map[string]any
	hasItems     bool
}
type purchaseChild struct {
	position int
	values   map[string]any
}

func purchaseMap(raw json.RawMessage, detail bool) (*purchaseRecord, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("purchase order without id")
	}
	row := &purchaseRecord{id: *id, values: map[string]any{}, stubFields: map[string]map[string]any{}}
	known := map[string]bool{"id": true, "numero": true, "numeroPedido": true, "data": true, "dataPrevista": true, "situacao": true, "contato": true, "categoria": true, "frete": true, "pvFrete": true, "fretePorConta": true, "desconto": true, "totalProdutos": true, "totalPedidoCompra": true, "observacoes": true, "observacoesInternas": true, "notaFiscal": true, "itens": true, "parcelas": true}
	for _, key := range unknownTop(object, known) {
		res.add(key)
	}
	for _, field := range []struct{ key, col, kind string }{{"numero", "order_number", "s"}, {"numeroPedido", "numero_pedido", "s"}, {"data", "order_date", "t"}, {"dataPrevista", "expected_date", "t"}, {"frete", "freight_cents", "m"}, {"pvFrete", "pv_frete_cents", "m"}, {"desconto", "discount_text", "s"}, {"totalProdutos", "products_total_cents", "m"}, {"totalPedidoCompra", "order_total_cents", "m"}, {"observacoes", "observacoes", "s"}, {"observacoesInternas", "observacoes_internas", "s"}} {
		if !detail && (field.key == "numeroPedido" || field.key == "pvFrete") {
			if _, ok := object[field.key]; ok {
				res.add(field.key)
			}
			continue
		}
		purchaseField(object, &res, "", field.key, field.col, field.kind, row.values)
	}
	for _, entry := range []struct {
		key, col string
		allowed  map[string]bool
	}{{"situacao", "situacao", map[string]bool{"0": true, "1": true, "2": true, "3": true}}, {"fretePorConta", "freight_paid_by", map[string]bool{"R": true, "D": true, "T": true, "3": true, "4": true, "S": true}}} {
		if value, ok := purchaseEnum(object, &res, "", entry.key); ok {
			if err := checkEnum(entry.key, *value, entry.allowed); err != nil {
				return nil, res, err
			}
			row.values[entry.col] = value
		}
	}
	for _, item := range []struct{ key, col, table, text string }{{"contato", "supplier_contact_id", "contacts", "nome"}, {"categoria", "category_id", "categories", "descricao"}} {
		if sub, ok := optObj(object, &res, "", item.key); ok {
			if idValue, ok := optID(sub, &res, item.key+".", "id"); ok {
				row.values[item.col] = idValue
				row.stubs = append(row.stubs, Stub{Table: item.table, ID: *idValue})
				fields := map[string]any{}
				mapping := map[string]string{"nome": "descricao", "caminhoCompleto": "caminho_completo"}
				if item.table == "contacts" {
					mapping = map[string]string{"nome": "nome", "codigo": "codigo", "fantasia": "fantasia", "tipoPessoa": "tipo_pessoa", "cpfCnpj": "cpf_cnpj", "inscricaoEstadual": "inscricao_estadual", "rg": "rg", "telefone": "telefone", "celular": "celular", "email": "email"}
				}
				knownSub := map[string]bool{"id": true}
				for key, col := range mapping {
					knownSub[key] = true
					if value, ok := optString(sub, &res, item.key+".", key); ok {
						fields[col] = *value
					}
				}
				if item.table == "contacts" {
					knownSub["endereco"] = true
					if address, ok := optObj(sub, &res, "contato.", "endereco"); ok {
						for key, col := range map[string]string{"endereco": "endereco_logradouro", "numero": "endereco_numero", "complemento": "endereco_complemento", "bairro": "endereco_bairro", "municipio": "endereco_municipio", "cep": "endereco_cep", "uf": "endereco_uf", "pais": "endereco_pais"} {
							if value, ok := optString(address, &res, "contato.endereco.", key); ok {
								fields[col] = *value
							}
						}
					}
				}
				row.stubFields[item.table] = fields
				for _, key := range unknownTop(sub, knownSub) {
					res.add(item.key + "." + key)
				}
			}
		}
	}
	if sub, ok := optObj(object, &res, "", "notaFiscal"); ok {
		for _, field := range []struct{ key, col, kind string }{{"id", "invoice_id", "i"}, {"numero", "invoice_number", "s"}, {"natureza", "invoice_nature", "s"}, {"dataEmissao", "invoice_date", "t"}, {"valor", "invoice_total_cents", "m"}} {
			purchaseField(sub, &res, "notaFiscal.", field.key, field.col, field.kind, row.values)
		}
		for _, key := range unknownTop(sub, map[string]bool{"id": true, "numero": true, "natureza": true, "dataEmissao": true, "valor": true}) {
			res.add("notaFiscal." + key)
		}
	}
	if arr, ok := optArray(object, &res, "", "itens"); ok {
		row.hasItems = true
		for index, raw := range arr {
			sub, err := asObject(raw)
			if err != nil {
				res.add("itens")
				continue
			}
			lineItem := purchaseChild{position: index, values: map[string]any{}}
			for _, field := range []struct{ key, col, kind string }{{"quantidade", "quantity", "q"}, {"preco", "unit_price_cents", "m"}, {"ipi", "ipi_cents", "m"}, {"gtin", "gtin", "s"}} {
				purchaseField(sub, &res, "itens.", field.key, field.col, field.kind, lineItem.values)
			}
			if produto, ok := optObj(sub, &res, "itens.", "produto"); ok {
				if tipo, ok := optString(produto, &res, "itens.produto.", "tipo"); ok {
					if err := checkEnum("itens.produto.tipo", *tipo, map[string]bool{"P": true, "S": true}); err != nil {
						return nil, res, err
					}
					lineItem.values["produto_tipo"] = *tipo
				}
				if id, ok := optID(produto, &res, "itens.produto.", "id"); ok {
					lineItem.values["product_id"] = id
					stub := Stub{Table: "products", ID: *id, Texts: map[string]string{}}
					for _, key := range []string{"sku", "descricao"} {
						if value, ok := optString(produto, &res, "itens.produto.", key); ok {
							stub.Texts[key] = *value
						}
					}
					row.stubs = append(row.stubs, stub)
				}
				for _, key := range unknownTop(produto, map[string]bool{"id": true, "sku": true, "descricao": true, "tipo": true}) {
					res.add("itens.produto." + key)
				}
			}
			for _, key := range unknownTop(sub, map[string]bool{"quantidade": true, "preco": true, "ipi": true, "gtin": true, "produto": true}) {
				res.add("itens." + key)
			}
			row.items = append(row.items, lineItem)
		}
	}
	if arr, ok := optArray(object, &res, "", "parcelas"); ok && detail {
		for _, raw := range arr {
			sub, err := asObject(raw)
			if err != nil {
				res.add("parcelas")
				continue
			}
			count, ok := optInt(sub, &res, "parcelas.", "numero")
			if !ok {
				res.add("parcelas.numero")
				continue
			}
			installment := purchaseChild{position: int(*count), values: map[string]any{}}
			for _, field := range []struct{ key, col, kind string }{{"id", "installment_id", "i"}, {"dataVencimento", "due_date", "t"}, {"dias", "days", "i"}, {"valor", "amount_cents", "m"}, {"observacoes", "notes", "s"}} {
				purchaseField(sub, &res, "parcelas.", field.key, field.col, field.kind, installment.values)
			}
			if meioPagamento, ok := purchaseEnum(sub, &res, "parcelas.", "meioPagamento"); ok {
				allowed := map[string]bool{}
				for _, code := range strings.Fields("1 2 3 4 5 10 11 12 13 14 15 16 17 18 19 20 90 99") {
					allowed[code] = true
				}
				if err := checkEnum("parcelas.meioPagamento", *meioPagamento, allowed); err != nil {
					return nil, res, err
				}
				installment.values["payment_method"] = meioPagamento
			}
			if contaContabil, ok := optObj(sub, &res, "parcelas.", "contaContabil"); ok {
				if id, ok := optID(contaContabil, &res, "parcelas.contaContabil.", "id"); ok {
					installment.values["accounting_account_id"] = id
					row.stubs = append(row.stubs, Stub{Table: "accounting_accounts", ID: *id})
				}
				for _, key := range unknownTop(contaContabil, map[string]bool{"id": true}) {
					res.add("parcelas.contaContabil." + key)
				}
			}
			for _, key := range unknownTop(sub, map[string]bool{"numero": true, "id": true, "dataVencimento": true, "dias": true, "valor": true, "observacoes": true, "meioPagamento": true, "contaContabil": true}) {
				res.add("parcelas." + key)
			}
			row.installments = append(row.installments, installment)
		}
	}
	return row, res.finish(), nil
}
func purchaseEnum(object rawObj, res *Result, prefix, key string) (*string, bool) {
	raw, ok := object[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var number int64
		if json.Unmarshal(raw, &number) != nil {
			res.add(prefix + key)
			return nil, false
		}
		text = strconv.FormatInt(number, 10)
	}
	return &text, true
}
func purchaseField(object rawObj, res *Result, prefix, key, col, kind string, values map[string]any) {
	switch kind {
	case "s":
		if value, ok := optString(object, res, prefix, key); ok {
			values[col] = value
		}
	case "t":
		if value, ok := optTime(object, res, prefix, key); ok {
			values[col] = value
		}
	case "m":
		if value, ok := optMoney(object, res, prefix, key); ok {
			values[col] = value
		} else {
			res.add(prefix + key)
		}
	case "i":
		if value, ok := optInt(object, res, prefix, key); ok {
			values[col] = value
		}
	case "q":
		if value, ok := optQty(object, res, prefix, key); ok {
			values[col] = value
		}
	}
}
func purchaseWrite(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time, detail bool) (Result, error) {
	if account == "" {
		return Result{}, fmt.Errorf("account id required")
	}
	record, res, err := purchaseMap(raw, detail)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	stamp := nowText(now)
	if err = ensureStubs(ctx, tx, account, record.stubs, stamp); err != nil {
		return res, err
	}
	for _, stub := range record.stubs {
		for column, value := range record.stubFields[stub.Table] {
			query := "UPDATE " + stub.Table + " SET " + column + "=COALESCE(" + column + ", ?) WHERE account_id=? AND id=? AND is_stub=1"
			if _, err = tx.ExecContext(ctx, query, value, account, stub.ID); err != nil {
				return res, err
			}
		}
	}
	names := []string{"account_id", "id"}
	args := []any{account, record.id}
	var cols []string
	for column := range record.values {
		cols = append(cols, column)
	}
	sort.Strings(cols)
	sets := []string{}
	for _, column := range cols {
		names = append(names, column)
		args = append(args, record.values[column])
		sets = append(sets, column+"=excluded."+column)
	}
	names = append(names, "synced_at", "is_stub")
	args = append(args, stamp, 0)
	sets = append(sets, "synced_at=excluded.synced_at", "is_stub=0")
	if detail {
		names = append(names, "detail_state", "detail_synced_at")
		args = append(args, "detail", stamp)
		sets = append(sets, "detail_state=excluded.detail_state", "detail_synced_at=excluded.detail_synced_at")
	} else {
		names = append(names, "list_seen_at")
		args = append(args, stamp)
		sets = append(sets, "list_seen_at=excluded.list_seen_at")
	}
	query := "INSERT INTO purchase_order(" + strings.Join(names, ",") + ") VALUES(" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ") ON CONFLICT(account_id,id) DO UPDATE SET " + strings.Join(sets, ",")
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return res, err
	}
	if detail || record.hasItems {
		for _, part := range []struct {
			table, key string
			children   []purchaseChild
		}{{"purchase_order_item", "position", record.items}, {"purchase_order_installment", "number", record.installments}} {
			if !detail && part.table == "purchase_order_installment" {
				continue
			}
			if err = deleteChildren(ctx, tx, account, part.table, "purchase_order_id", record.id); err != nil {
				return res, err
			}
			for _, child := range part.children {
				names := []string{"account_id", "purchase_order_id", part.key}
				args := []any{account, record.id, child.position}
				cols := []string{}
				for column := range child.values {
					cols = append(cols, column)
				}
				sort.Strings(cols)
				for _, column := range cols {
					names = append(names, column)
					args = append(args, child.values[column])
				}
				query := "INSERT INTO " + part.table + "(" + strings.Join(names, ",") + ") VALUES(" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ")"
				if _, err = tx.ExecContext(ctx, query, args...); err != nil {
					return res, err
				}
			}
		}
	}
	return res, tx.Commit()
}
func WriteReferencePurchaseOrder(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return purchaseWrite(ctx, db, account, raw, now, false)
}
func purchaseWriteDetail(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return purchaseWrite(ctx, db, account, raw, now, true)
}
