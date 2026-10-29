package replicaingest

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/su3h7am/olist-mcp/internal/replica"
)

// StockDeposit is one depositos[] entry of a /estoque item (DepositoModel: id, nome, desconsiderar, saldo, reservado, disponivel, empresa). empresa has no column and is counted as skipped; the product-level saldo/reservado/disponivel totals are derived from these rows and are not stored twice.
type StockDeposit struct {
	DepositID     int64
	Nome          *string
	Desconsiderar *int
	Saldo         *float64
	Reservado     *float64
	Disponivel    *float64
}

// StockItem is one mapped /estoque list item (ListagemEstoqueItemResponseModel).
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
	object, err := asObject(raw)
	if err != nil {
		return nil, nil, res, err
	}
	for _, key := range unknownTop(object, stockItemKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "idProduto")
	if !ok {
		return nil, nil, res, fmt.Errorf("replicaingest: stock item without idProduto")
	}
	stockItem := &StockItem{ProductID: *id}
	if value, ok := optString(object, &res, "", "sku"); ok {
		stockItem.SKU = value
	}
	if nomeValue, ok := optString(object, &res, "", "nome"); ok {
		stockItem.Nome = nomeValue
	}
	if localizacaoValue, ok := optString(object, &res, "", "localizacao"); ok {
		stockItem.Localizacao = localizacaoValue
	}
	// Product-level totals: derived from the per-deposit rows, not stored.
	for _, derivedTotalKey := range []string{"saldo", "reservado", "disponivel"} {
		if raw, ok := object[derivedTotalKey]; ok && !isNull(raw) {
			res.add(derivedTotalKey)
		}
	}
	if arr, ok := optArray(object, &res, "", "depositos"); ok {
		for _, item := range arr {
			depositObject, err := asObject(item)
			if err != nil {
				res.add("depositos")
				continue
			}
			for _, depositKey := range unknownTop(depositObject, stockDepositKnown) {
				res.add("depositos." + depositKey)
			}
			depositID, ok := optID(depositObject, &res, "depositos.", "id")
			if !ok {
				res.add("depositos.id")
				continue
			}
			deposit := StockDeposit{DepositID: *depositID}
			texts := map[string]string{}
			if nome, ok := optString(depositObject, &res, "depositos.", "nome"); ok {
				deposit.Nome = nome
				texts["descricao"] = *nome
			}
			stubs = append(stubs, Stub{Table: "deposits", ID: *depositID, Texts: texts})
			if desconsiderarValue, ok := optBool(depositObject, &res, "depositos.", "desconsiderar"); ok {
				deposit.Desconsiderar = desconsiderarValue
			}
			if balance, ok := optQty(depositObject, &res, "depositos.", "saldo"); ok {
				deposit.Saldo = balance
			}
			if reservedQuantity, ok := optQty(depositObject, &res, "depositos.", "reservado"); ok {
				deposit.Reservado = reservedQuantity
			}
			if availableQuantity, ok := optQty(depositObject, &res, "depositos.", "disponivel"); ok {
				deposit.Disponivel = availableQuantity
			}
			// empresa names the owning company; stock_balance has no
			// column for it.
			if _, ok := optString(depositObject, &res, "depositos.", "empresa"); ok {
				res.add("depositos.empresa")
			}
			stockItem.Deposits = append(stockItem.Deposits, deposit)
		}
	}
	return stockItem, stubs, res.finish(), nil
}

var costItemKnown = map[string]bool{
	"custoMedio": true, "data": true, "impostosRecuperaveis": true,
	"precoCusto": true, "precoVenda": true, "saldoAnterior": true, "saldoAtual": true,
}

// mapCostItem maps one cost-history item (ListagemProdutoCustosResponseModel,
// also nested as custos[] in the product detail). It reports false when the
// item has no usable date key and must be skipped.
func mapCostItem(raw json.RawMessage, res *Result, prefix string) (CostPoint, bool) {
	var costPoint CostPoint
	object, err := asObject(raw)
	if err != nil {
		res.add(strings.TrimSuffix(prefix, "."))
		return costPoint, false
	}
	for _, key := range unknownTop(object, costItemKnown) {
		res.add(prefix + key)
	}
	// data is a date or timestamp; ParseTimestamp keeps Y-m-d as DATE.
	var recorded *string
	if raw, ok := object["data"]; ok && !isNull(raw) {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil || text == "" {
			res.add(prefix + "data")
			return costPoint, false
		}
		parsed, err := replica.ParseTimestamp(text)
		if err != nil {
			res.add(prefix + "data")
			return costPoint, false
		}
		if parsed == "" {
			res.add(prefix + "data")
			return costPoint, false
		}
		recorded = &parsed
	} else {
		res.add(prefix + "data")
		return costPoint, false
	}
	costPoint.RecordedOn = *recorded
	if value, ok := optMoney(object, res, prefix, "precoCusto"); ok {
		costPoint.CostCents = value
	}
	if precoVendaValue, ok := optMoney(object, res, prefix, "precoVenda"); ok {
		costPoint.SalePriceCents = precoVendaValue
	}
	if custoMedioValue, ok := optMoney(object, res, prefix, "custoMedio"); ok {
		costPoint.AverageCostCents = custoMedioValue
	}
	if impostosRecuperaveisValue, ok := optMoney(object, res, prefix, "impostosRecuperaveis"); ok {
		costPoint.RecoverableTaxesCents = impostosRecuperaveisValue
	}
	if saldoAnteriorValue, ok := optQty(object, res, prefix, "saldoAnterior"); ok {
		costPoint.BalanceBefore = saldoAnteriorValue
	}
	if saldoAtualValue, ok := optQty(object, res, prefix, "saldoAtual"); ok {
		costPoint.BalanceAfter = saldoAtualValue
	}
	return costPoint, true
}

// MapCostItem maps one GET /produtos/{id}/custos item.
func MapCostItem(raw json.RawMessage) (CostPoint, Result, error) {
	var res Result
	costPoint, ok := mapCostItem(raw, &res, "")
	if !ok {
		return costPoint, res.finish(), fmt.Errorf("replicaingest: cost item without usable data")
	}
	return costPoint, res.finish(), nil
}
