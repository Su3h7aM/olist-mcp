package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// WriteInvoiceItemDetail refreshes one documented invoice item.
func WriteInvoiceItemDetail(ctx context.Context, db *sql.DB, account string, invoiceID, itemID int64, raw json.RawMessage, now time.Time) (Result, error) {
	if account == "" || invoiceID <= 0 || itemID <= 0 {
		return Result{}, fmt.Errorf("replicaingest: invalid invoice item identity")
	}
	var result Result
	var stubs []Stub
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return result, err
	}
	object["idItem"] = object["id"]
	delete(object, "id")
	mappedRaw, err := json.Marshal(object)
	if err != nil {
		return result, err
	}
	item, ok := mapInvoiceItem(mappedRaw, &result, &stubs, 0)
	if !ok || item.ItemID == nil || *item.ItemID != itemID {
		return result, fmt.Errorf("replicaingest: invoice item id mismatch")
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = ensureStubs(ctx, tx, account, stubs, nowText(now)); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM invoice_item_details WHERE account_id=? AND invoice_id=? AND item_id=?`, account, invoiceID, itemID); err != nil {
		return result, err
	}
	query := `INSERT INTO invoice_item_details(account_id, invoice_id, item_id, codigo, descricao, cfop, natureza_operacao, ncm, unidade, quantidade, valor_unitario_cents, valor_total_cents, product_id, tipo, peso_bruto, peso_liq, info_adicional, obs, origem, numero_pedido_compra, numero_item_pedido_compra, gtin, gtin_embalagem, valor_frete_cents, valor_total_com_impostos_cents, cofins_valor_imposto_cents, pis_valor_imposto_cents, ipi_valor_imposto_cents, icms_valor_imposto_cents, simples_valor_imposto_cents, ibscbsis_c_class_trib, ibscbsis_cst, ibscbsis_valor_cbs_cents, ibscbsis_valor_ibs_uf_cents,detail_state,detail_synced_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'detail', ?)`
	_, err = tx.ExecContext(ctx, query, account, invoiceID, item.ItemID, item.Codigo, item.Descricao, item.Cfop, item.NaturezaOperacao, item.Ncm, item.Unidade, item.Quantidade, item.ValorUnitarioCents, item.ValorTotalCents, item.ProductID, item.Tipo, item.PesoBruto, item.PesoLiq, item.InfoAdicional, item.Obs, item.Origem, item.NumeroPedidoCompra, item.NumeroItemPedidoCompra, item.Gtin, item.GtinEmbalagem, item.ValorFreteCents, item.ValorTotalComImpostosCents, item.CofinsValorImpostoCents, item.PisValorImpostoCents, item.IpiValorImpostoCents, item.IcmsValorImpostoCents, item.SimplesValorImpostoCents, item.IbsCbsIsCClassTrib, item.IbsCbsIsCst, item.IbsCbsIsValorCbsCents, item.IbsCbsIsValorIbsUfCents, nowText(now))
	if err != nil {
		return result, err
	}
	return result.finish(), tx.Commit()
}
