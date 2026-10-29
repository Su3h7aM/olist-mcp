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
	row := &purchaseRecord{id: *id, values: map[string]any{}}
	known := map[string]bool{"id": true, "numero": true, "numeroPedido": true, "data": true, "dataPrevista": true, "situacao": true, "contato": true, "categoria": true, "frete": true, "pvFrete": true, "fretePorConta": true, "desconto": true, "totalProdutos": true, "totalPedidoCompra": true, "observacoes": true, "observacoesInternas": true, "notaFiscal": true, "itens": true, "parcelas": true}
	for _, key2 := range unknownTop(object, known) {
		res.add(key2)
	}
	for _, file := range []struct{ key, col, kind string }{{"numero", "order_number", "s"}, {"numeroPedido", "numero_pedido", "s"}, {"data", "order_date", "t"}, {"dataPrevista", "expected_date", "t"}, {"frete", "freight_cents", "m"}, {"pvFrete", "pv_frete_cents", "m"}, {"desconto", "discount_text", "s"}, {"totalProdutos", "products_total_cents", "m"}, {"totalPedidoCompra", "order_total_cents", "m"}, {"observacoes", "observacoes", "s"}, {"observacoesInternas", "observacoes_internas", "s"}} {
		if !detail && (file.key == "numeroPedido" || file.key == "pvFrete") {
			if _, ok := object[file.key]; ok {
				res.add(file.key)
			}
			continue
		}
		purchaseField(object, &res, "", file.key, file.col, file.kind, row.values)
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
			}
			for _, key3 := range unknownTop(sub, map[string]bool{"id": true}) {
				res.add(item.key + "." + key3)
			}
		}
	}
	if sub, ok := optObj(object, &res, "", "notaFiscal"); ok {
		for _, file2 := range []struct{ key, col, kind string }{{"id", "invoice_id", "i"}, {"numero", "invoice_number", "s"}, {"natureza", "invoice_nature", "s"}, {"dataEmissao", "invoice_date", "t"}, {"valor", "invoice_total_cents", "m"}} {
			purchaseField(sub, &res, "notaFiscal.", file2.key, file2.col, file2.kind, row.values)
		}
		for _, key4 := range unknownTop(sub, map[string]bool{"id": true, "numero": true, "natureza": true, "dataEmissao": true, "valor": true}) {
			res.add("notaFiscal." + key4)
		}
	}
	if !detail {
		if _, ok := object["itens"]; ok {
			res.add("itens")
		}
		if _, ok := object["parcelas"]; ok {
			res.add("parcelas")
		}
		return row, res.finish(), nil
	}
	if arr, ok := optArray(object, &res, "", "itens"); ok {
		for index, raw := range arr {
			sub, err := asObject(raw)
			if err != nil {
				res.add("itens")
				continue
			}
			item2 := purchaseChild{position: index, values: map[string]any{}}
			for _, file3 := range []struct{ key, col, kind string }{{"quantidade", "quantity", "q"}, {"preco", "unit_price_cents", "m"}, {"ipi", "ipi_cents", "m"}, {"gtin", "gtin", "s"}} {
				purchaseField(sub, &res, "itens.", file3.key, file3.col, file3.kind, item2.values)
			}
			if produto, ok := optObj(sub, &res, "itens.", "produto"); ok {
				if id, ok := optID(produto, &res, "itens.produto.", "id"); ok {
					item2.values["product_id"] = id
					row.stubs = append(row.stubs, Stub{Table: "products", ID: *id})
				}
				for _, key5 := range unknownTop(produto, map[string]bool{"id": true}) {
					res.add("itens.produto." + key5)
				}
			}
			for _, key6 := range unknownTop(sub, map[string]bool{"quantidade": true, "preco": true, "ipi": true, "gtin": true, "produto": true}) {
				res.add("itens." + key6)
			}
			row.items = append(row.items, item2)
		}
	}
	if arr, ok := optArray(object, &res, "", "parcelas"); ok {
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
			item4 := purchaseChild{position: int(*count), values: map[string]any{}}
			for _, file4 := range []struct{ key, col, kind string }{{"id", "installment_id", "i"}, {"dataVencimento", "due_date", "t"}, {"dias", "days", "i"}, {"valor", "amount_cents", "m"}, {"observacoes", "notes", "s"}} {
				purchaseField(sub, &res, "parcelas.", file4.key, file4.col, file4.kind, item4.values)
			}
			if meioPagamento, ok := purchaseEnum(sub, &res, "parcelas.", "meioPagamento"); ok {
				allowed := map[string]bool{}
				for _, text2 := range strings.Fields("1 2 3 4 5 10 11 12 13 14 15 16 17 18 19 20 90 99") {
					allowed[text2] = true
				}
				if err := checkEnum("parcelas.meioPagamento", *meioPagamento, allowed); err != nil {
					return nil, res, err
				}
				item4.values["payment_method"] = meioPagamento
			}
			if contaContabil, ok := optObj(sub, &res, "parcelas.", "contaContabil"); ok {
				if id, ok := optID(contaContabil, &res, "parcelas.contaContabil.", "id"); ok {
					item4.values["accounting_account_id"] = id
					row.stubs = append(row.stubs, Stub{Table: "accounting_accounts", ID: *id})
				}
				for _, key7 := range unknownTop(contaContabil, map[string]bool{"id": true}) {
					res.add("parcelas.contaContabil." + key7)
				}
			}
			for _, key8 := range unknownTop(sub, map[string]bool{"numero": true, "id": true, "dataVencimento": true, "dias": true, "valor": true, "observacoes": true, "meioPagamento": true, "contaContabil": true}) {
				res.add("parcelas." + key8)
			}
			row.installments = append(row.installments, item4)
		}
	}
	return row, res.finish(), nil
}
func purchaseEnum(object2 rawObj, res *Result, prefix, key string) (*string, bool) {
	raw, ok := object2[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var text3 string
	if json.Unmarshal(raw, &text3) != nil {
		var count2 int64
		if json.Unmarshal(raw, &count2) != nil {
			res.add(prefix + key)
			return nil, false
		}
		text3 = strconv.FormatInt(count2, 10)
	}
	return &text3, true
}
func purchaseField(object3 rawObj, res *Result, prefix, key, col, kind string, values map[string]any) {
	switch kind {
	case "s":
		if value4, ok := optString(object3, res, prefix, key); ok {
			values[col] = value4
		}
	case "t":
		if value5, ok := optTime(object3, res, prefix, key); ok {
			values[col] = value5
		}
	case "m":
		if value6, ok := optMoney(object3, res, prefix, key); ok {
			values[col] = value6
		} else {
			res.add(prefix + key)
		}
	case "i":
		if value7, ok := optInt(object3, res, prefix, key); ok {
			values[col] = value7
		}
	case "q":
		if value8, ok := optQty(object3, res, prefix, key); ok {
			values[col] = value8
		}
	}
}
func purchaseWrite(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time, detail bool) (Result, error) {
	if account == "" {
		return Result{}, fmt.Errorf("account id required")
	}
	row2, res, err := purchaseMap(raw, detail)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	stamp := nowText(now)
	if err = ensureStubs(ctx, tx, account, row2.stubs, stamp); err != nil {
		return res, err
	}
	names := []string{"account_id", "id"}
	args := []any{account, row2.id}
	var cols []string
	for item6 := range row2.values {
		cols = append(cols, item6)
	}
	sort.Strings(cols)
	sets := []string{}
	for _, item7 := range cols {
		names = append(names, item7)
		args = append(args, row2.values[item7])
		sets = append(sets, item7+"=excluded."+item7)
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
	if detail {
		for _, part := range []struct {
			table, key string
			children   []purchaseChild
		}{{"purchase_order_item", "position", row2.items}, {"purchase_order_installment", "number", row2.installments}} {
			if err = deleteChildren(ctx, tx, account, part.table, "purchase_order_id", row2.id); err != nil {
				return res, err
			}
			for _, item8 := range part.children {
				names := []string{"account_id", "purchase_order_id", part.key}
				args := []any{account, row2.id, item8.position}
				cols := []string{}
				for key9 := range item8.values {
					cols = append(cols, key9)
				}
				sort.Strings(cols)
				for _, key10 := range cols {
					names = append(names, key10)
					args = append(args, item8.values[key10])
				}
				query2 := "INSERT INTO " + part.table + "(" + strings.Join(names, ",") + ") VALUES(" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ")"
				if _, err = tx.ExecContext(ctx, query2, args...); err != nil {
					return res, err
				}
			}
		}
	}
	return res, tx.Commit()
}
func purchaseWriteList(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return purchaseWrite(ctx, db, account, raw, now, false)
}
func purchaseWriteDetail(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time) (Result, error) {
	return purchaseWrite(ctx, db, account, raw, now, true)
}
