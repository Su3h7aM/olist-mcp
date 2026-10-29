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
	o, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	id, ok := optID(o, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("purchase order without id")
	}
	r := &purchaseRecord{id: *id, values: map[string]any{}}
	known := map[string]bool{"id": true, "numero": true, "numeroPedido": true, "data": true, "dataPrevista": true, "situacao": true, "contato": true, "categoria": true, "frete": true, "pvFrete": true, "fretePorConta": true, "desconto": true, "totalProdutos": true, "totalPedidoCompra": true, "observacoes": true, "observacoesInternas": true, "notaFiscal": true, "itens": true, "parcelas": true}
	for _, k := range unknownTop(o, known) {
		res.add(k)
	}
	for _, f := range []struct{ key, col, kind string }{{"numero", "order_number", "s"}, {"numeroPedido", "numero_pedido", "s"}, {"data", "order_date", "t"}, {"dataPrevista", "expected_date", "t"}, {"frete", "freight_cents", "m"}, {"pvFrete", "pv_frete_cents", "m"}, {"desconto", "discount_text", "s"}, {"totalProdutos", "products_total_cents", "m"}, {"totalPedidoCompra", "order_total_cents", "m"}, {"observacoes", "observacoes", "s"}, {"observacoesInternas", "observacoes_internas", "s"}} {
		if !detail && (f.key == "numeroPedido" || f.key == "pvFrete") {
			if _, ok := o[f.key]; ok {
				res.add(f.key)
			}
			continue
		}
		purchaseField(o, &res, "", f.key, f.col, f.kind, r.values)
	}
	for _, e := range []struct {
		key, col string
		allowed  map[string]bool
	}{{"situacao", "situacao", map[string]bool{"0": true, "1": true, "2": true, "3": true}}, {"fretePorConta", "freight_paid_by", map[string]bool{"R": true, "D": true, "T": true, "3": true, "4": true, "S": true}}} {
		if v, ok := purchaseEnum(o, &res, "", e.key); ok {
			if err := checkEnum(e.key, *v, e.allowed); err != nil {
				return nil, res, err
			}
			r.values[e.col] = v
		}
	}
	for _, p := range []struct{ key, col, table, text string }{{"contato", "supplier_contact_id", "contacts", "nome"}, {"categoria", "category_id", "categories", "descricao"}} {
		if sub, ok := optObj(o, &res, "", p.key); ok {
			if v, ok := optID(sub, &res, p.key+".", "id"); ok {
				r.values[p.col] = v
				r.stubs = append(r.stubs, Stub{Table: p.table, ID: *v})
			}
			for _, k := range unknownTop(sub, map[string]bool{"id": true}) {
				res.add(p.key + "." + k)
			}
		}
	}
	if sub, ok := optObj(o, &res, "", "notaFiscal"); ok {
		for _, f := range []struct{ key, col, kind string }{{"id", "invoice_id", "i"}, {"numero", "invoice_number", "s"}, {"natureza", "invoice_nature", "s"}, {"dataEmissao", "invoice_date", "t"}, {"valor", "invoice_total_cents", "m"}} {
			purchaseField(sub, &res, "notaFiscal.", f.key, f.col, f.kind, r.values)
		}
		for _, k := range unknownTop(sub, map[string]bool{"id": true, "numero": true, "natureza": true, "dataEmissao": true, "valor": true}) {
			res.add("notaFiscal." + k)
		}
	}
	if !detail {
		if _, ok := o["itens"]; ok {
			res.add("itens")
		}
		if _, ok := o["parcelas"]; ok {
			res.add("parcelas")
		}
		return r, res.finish(), nil
	}
	if arr, ok := optArray(o, &res, "", "itens"); ok {
		for i, raw := range arr {
			sub, err := asObject(raw)
			if err != nil {
				res.add("itens")
				continue
			}
			c := purchaseChild{position: i, values: map[string]any{}}
			for _, f := range []struct{ key, col, kind string }{{"quantidade", "quantity", "q"}, {"preco", "unit_price_cents", "m"}, {"ipi", "ipi_cents", "m"}, {"gtin", "gtin", "s"}} {
				purchaseField(sub, &res, "itens.", f.key, f.col, f.kind, c.values)
			}
			if p, ok := optObj(sub, &res, "itens.", "produto"); ok {
				if id, ok := optID(p, &res, "itens.produto.", "id"); ok {
					c.values["product_id"] = id
					r.stubs = append(r.stubs, Stub{Table: "products", ID: *id})
				}
				for _, k := range unknownTop(p, map[string]bool{"id": true}) {
					res.add("itens.produto." + k)
				}
			}
			for _, k := range unknownTop(sub, map[string]bool{"quantidade": true, "preco": true, "ipi": true, "gtin": true, "produto": true}) {
				res.add("itens." + k)
			}
			r.items = append(r.items, c)
		}
	}
	if arr, ok := optArray(o, &res, "", "parcelas"); ok {
		for _, raw := range arr {
			sub, err := asObject(raw)
			if err != nil {
				res.add("parcelas")
				continue
			}
			n, ok := optInt(sub, &res, "parcelas.", "numero")
			if !ok {
				res.add("parcelas.numero")
				continue
			}
			c := purchaseChild{position: int(*n), values: map[string]any{}}
			for _, f := range []struct{ key, col, kind string }{{"id", "installment_id", "i"}, {"dataVencimento", "due_date", "t"}, {"dias", "days", "i"}, {"valor", "amount_cents", "m"}, {"observacoes", "notes", "s"}} {
				purchaseField(sub, &res, "parcelas.", f.key, f.col, f.kind, c.values)
			}
			if v, ok := purchaseEnum(sub, &res, "parcelas.", "meioPagamento"); ok {
				allowed := map[string]bool{}
				for _, s := range strings.Fields("1 2 3 4 5 10 11 12 13 14 15 16 17 18 19 20 90 99") {
					allowed[s] = true
				}
				if err := checkEnum("parcelas.meioPagamento", *v, allowed); err != nil {
					return nil, res, err
				}
				c.values["payment_method"] = v
			}
			if a, ok := optObj(sub, &res, "parcelas.", "contaContabil"); ok {
				if id, ok := optID(a, &res, "parcelas.contaContabil.", "id"); ok {
					c.values["accounting_account_id"] = id
					r.stubs = append(r.stubs, Stub{Table: "accounting_accounts", ID: *id})
				}
				for _, k := range unknownTop(a, map[string]bool{"id": true}) {
					res.add("parcelas.contaContabil." + k)
				}
			}
			for _, k := range unknownTop(sub, map[string]bool{"numero": true, "id": true, "dataVencimento": true, "dias": true, "valor": true, "observacoes": true, "meioPagamento": true, "contaContabil": true}) {
				res.add("parcelas." + k)
			}
			r.installments = append(r.installments, c)
		}
	}
	return r, res.finish(), nil
}
func purchaseEnum(o rawObj, res *Result, prefix, key string) (*string, bool) {
	raw, ok := o[key]
	if !ok || isNull(raw) {
		return nil, false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var n int64
		if json.Unmarshal(raw, &n) != nil {
			res.add(prefix + key)
			return nil, false
		}
		s = strconv.FormatInt(n, 10)
	}
	return &s, true
}
func purchaseField(o rawObj, res *Result, prefix, key, col, kind string, values map[string]any) {
	switch kind {
	case "s":
		if v, ok := optString(o, res, prefix, key); ok {
			values[col] = v
		}
	case "t":
		if v, ok := optTime(o, res, prefix, key); ok {
			values[col] = v
		}
	case "m":
		if v, ok := optMoney(o, res, prefix, key); ok {
			values[col] = v
		} else {
			res.add(prefix + key)
		}
	case "i":
		if v, ok := optInt(o, res, prefix, key); ok {
			values[col] = v
		}
	case "q":
		if v, ok := optQty(o, res, prefix, key); ok {
			values[col] = v
		}
	}
}
func purchaseWrite(ctx context.Context, db *sql.DB, account string, raw json.RawMessage, now time.Time, detail bool) (Result, error) {
	if account == "" {
		return Result{}, fmt.Errorf("account id required")
	}
	r, res, err := purchaseMap(raw, detail)
	if err != nil {
		return res, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	stamp := nowText(now)
	if err = ensureStubs(ctx, tx, account, r.stubs, stamp); err != nil {
		return res, err
	}
	names := []string{"account_id", "id"}
	args := []any{account, r.id}
	var cols []string
	for c := range r.values {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	sets := []string{}
	for _, c := range cols {
		names = append(names, c)
		args = append(args, r.values[c])
		sets = append(sets, c+"=excluded."+c)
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
	q := "INSERT INTO purchase_order(" + strings.Join(names, ",") + ") VALUES(" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ") ON CONFLICT(account_id,id) DO UPDATE SET " + strings.Join(sets, ",")
	if _, err = tx.ExecContext(ctx, q, args...); err != nil {
		return res, err
	}
	if detail {
		for _, part := range []struct {
			table, key string
			children   []purchaseChild
		}{{"purchase_order_item", "position", r.items}, {"purchase_order_installment", "number", r.installments}} {
			if err = deleteChildren(ctx, tx, account, part.table, "purchase_order_id", r.id); err != nil {
				return res, err
			}
			for _, c := range part.children {
				names := []string{"account_id", "purchase_order_id", part.key}
				args := []any{account, r.id, c.position}
				cols := []string{}
				for k := range c.values {
					cols = append(cols, k)
				}
				sort.Strings(cols)
				for _, k := range cols {
					names = append(names, k)
					args = append(args, c.values[k])
				}
				q := "INSERT INTO " + part.table + "(" + strings.Join(names, ",") + ") VALUES(" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ")"
				if _, err = tx.ExecContext(ctx, q, args...); err != nil {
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
