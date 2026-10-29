package replicaingest

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/su3h7am/olist-mcp/internal/replica"
)

// StockDeposit is one depositos[] entry of a /estoque item (DepositoModel:
// id, nome, desconsiderar, saldo, reservado, disponivel, empresa).
// empresa has no column and is counted as skipped; the product-level
// saldo/reservado/disponivel totals are derived from these rows and are
// not stored twice.
type StockDeposit struct {
	DepositID     int64
	Nome          *string
	Desconsiderar *int
	Saldo         *float64
	Reservado     *float64
	Disponivel    *float64
}

// StockItem is one mapped /estoque list item
// (ListagemEstoqueItemResponseModel).
type StockItem struct {
	ProductID   int64
	SKU         *string
	Nome        *string
	Localizacao *string
	Deposits    []StockDeposit
}

var stockItemKnown = map[string]bool{
	"depositos": true, "disponivel": true, "idProduto": true, "localizacao": true,
	"nome": true, "reservado": true, "saldo": true, "sku": true,
}

var stockDepositKnown = map[string]bool{
	"id": true, "nome": true, "desconsiderar": true, "saldo": true,
	"reservado": true, "disponivel": true, "empresa": true,
}

// MapStockItem maps one /estoque list item.
func MapStockItem(raw json.RawMessage) (*StockItem, []Stub, Result, error) {
	var res Result
	var stubs []Stub
	o, err := asObject(raw)
	if err != nil {
		return nil, nil, res, err
	}
	for _, k := range unknownTop(o, stockItemKnown) {
		res.add(k)
	}
	id, ok := optID(o, &res, "", "idProduto")
	if !ok {
		return nil, nil, res, fmt.Errorf("replicaingest: stock item without idProduto")
	}
	it := &StockItem{ProductID: *id}
	if v, ok := optString(o, &res, "", "sku"); ok {
		it.SKU = v
	}
	if v, ok := optString(o, &res, "", "nome"); ok {
		it.Nome = v
	}
	if v, ok := optString(o, &res, "", "localizacao"); ok {
		it.Localizacao = v
	}
	// Product-level totals: derived from the per-deposit rows, not stored.
	for _, k := range []string{"saldo", "reservado", "disponivel"} {
		if raw, ok := o[k]; ok && !isNull(raw) {
			res.add(k)
		}
	}
	if arr, ok := optArray(o, &res, "", "depositos"); ok {
		for _, item := range arr {
			do, err := asObject(item)
			if err != nil {
				res.add("depositos")
				continue
			}
			for _, k := range unknownTop(do, stockDepositKnown) {
				res.add("depositos." + k)
			}
			did, ok := optID(do, &res, "depositos.", "id")
			if !ok {
				res.add("depositos.id")
				continue
			}
			dep := StockDeposit{DepositID: *did}
			texts := map[string]string{}
			if nome, ok := optString(do, &res, "depositos.", "nome"); ok {
				dep.Nome = nome
				texts["descricao"] = *nome
			}
			stubs = append(stubs, Stub{Table: "deposits", ID: *did, Texts: texts})
			if b, ok := optBool(do, &res, "depositos.", "desconsiderar"); ok {
				dep.Desconsiderar = b
			}
			if f, ok := optQty(do, &res, "depositos.", "saldo"); ok {
				dep.Saldo = f
			}
			if f, ok := optQty(do, &res, "depositos.", "reservado"); ok {
				dep.Reservado = f
			}
			if f, ok := optQty(do, &res, "depositos.", "disponivel"); ok {
				dep.Disponivel = f
			}
			// empresa names the owning company; stock_balance has no
			// column for it.
			if _, ok := optString(do, &res, "depositos.", "empresa"); ok {
				res.add("depositos.empresa")
			}
			it.Deposits = append(it.Deposits, dep)
		}
	}
	return it, stubs, res.finish(), nil
}

var costItemKnown = map[string]bool{
	"custoMedio": true, "data": true, "impostosRecuperaveis": true,
	"precoCusto": true, "precoVenda": true, "saldoAnterior": true, "saldoAtual": true,
}

// mapCostItem maps one cost-history item (ListagemProdutoCustosResponseModel,
// also nested as custos[] in the product detail). It reports false when the
// item has no usable date key and must be skipped.
func mapCostItem(raw json.RawMessage, res *Result, prefix string) (CostPoint, bool) {
	var cp CostPoint
	o, err := asObject(raw)
	if err != nil {
		res.add(strings.TrimSuffix(prefix, "."))
		return cp, false
	}
	for _, k := range unknownTop(o, costItemKnown) {
		res.add(prefix + k)
	}
	// data is a date or timestamp; ParseTimestamp keeps Y-m-d as DATE.
	var recorded *string
	if raw, ok := o["data"]; ok && !isNull(raw) {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil || s == "" {
			res.add(prefix + "data")
			return cp, false
		}
		got, err := replica.ParseTimestamp(s)
		if err != nil {
			res.add(prefix + "data")
			return cp, false
		}
		if got == "" {
			res.add(prefix + "data")
			return cp, false
		}
		recorded = &got
	} else {
		res.add(prefix + "data")
		return cp, false
	}
	cp.RecordedOn = *recorded
	if v, ok := optMoney(o, res, prefix, "precoCusto"); ok {
		cp.CostCents = v
	}
	if v, ok := optMoney(o, res, prefix, "precoVenda"); ok {
		cp.SalePriceCents = v
	}
	if v, ok := optMoney(o, res, prefix, "custoMedio"); ok {
		cp.AverageCostCents = v
	}
	if v, ok := optMoney(o, res, prefix, "impostosRecuperaveis"); ok {
		cp.RecoverableTaxesCents = v
	}
	if v, ok := optQty(o, res, prefix, "saldoAnterior"); ok {
		cp.BalanceBefore = v
	}
	if v, ok := optQty(o, res, prefix, "saldoAtual"); ok {
		cp.BalanceAfter = v
	}
	return cp, true
}

// MapCostItem maps one GET /produtos/{id}/custos item.
func MapCostItem(raw json.RawMessage) (CostPoint, Result, error) {
	var res Result
	cp, ok := mapCostItem(raw, &res, "")
	if !ok {
		return cp, res.finish(), fmt.Errorf("replicaingest: cost item without usable data")
	}
	return cp, res.finish(), nil
}
