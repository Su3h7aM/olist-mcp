package replicaread

import (
	"context"
)

func financeListFields(table string, r map[string]any) map[string]any {
	out := map[string]any{}
	putInt(out, r, "id", "id")
	switch table {
	case "payables", "receivables":
		for _, p := range [][2]string{{"situacao", "situacao"}, {"data", "data"}, {"data_vencimento", "dataVencimento"}, {"historico", "historico"}, {"numero_documento", "numeroDocumento"}, {"serie_documento", "serieDocumento"}} {
			putText(out, r, p[0], p[1])
		}
		putMoney(out, r, "valor_cents", "valor")
		putMoney(out, r, "saldo_cents", "saldo")
		putInt(out, r, "contato_id", "cliente")
		if table == "receivables" {
			putText(out, r, "numero_banco", "numeroBanco")
			putText(out, r, "data_atualizacao", "dataAtualizacao")
			putInt(out, r, "quantidade_parcelas_antecipadas", "quantidadeParcelasAntecipadas")
		}
	case "cash_entries":
		for _, p := range [][2]string{{"historico", "historico"}, {"data", "data"}, {"data_competencia", "dataCompetencia"}, {"tipo", "tipo"}} {
			putText(out, r, p[0], p[1])
		}
		putMoney(out, r, "valor_cents", "valor")
		putInt(out, r, "conta_id", "conta")
		putInt(out, r, "contato_id", "contato")
	case "bank_statements":
		putText(out, r, "arquivo", "arquivo")
		putText(out, r, "data", "data")
		putInt(out, r, "conta_id", "conta")
		putInt(out, r, "total_lancamentos", "totalLancamentos")
		putInt(out, r, "total_lancamentos_conciliados", "totalLancamentosConciliados")
	}
	return out
}

func financeDetailFields(ctx context.Context, reader *Reader, account, table string, r map[string]any) (map[string]any, error) {
	id, _ := intColumn(r, "id")
	out := financeListFields(table, r)
	switch table {
	case "payables", "receivables":
		delete(out, "cliente")
		delete(out, "dataAtualizacao")
		for _, p := range [][2]string{{"data_competencia", "dataCompetencia"}, {"data_liquidacao", "dataLiquidacao"}, {"ocorrencia", "ocorrencia"}} {
			putText(out, r, p[0], p[1])
		}
		for _, p := range [][2]string{{"dia_vencimento", "diaVencimento"}, {"dia_semana_vencimento", "diaSemanaVencimento"}, {"quantidade_parcelas", "quantidadeParcelas"}} {
			putInt(out, r, p[0], p[1])
		}
		for _, p := range [][2]string{{"juros_cents", "juros"}, {"multa_cents", "multa"}, {"valor_pago_cents", "valorPago"}} {
			putMoney(out, r, p[0], p[1])
		}
		putInt(out, r, "categoria_id", "categoria")
		if table == "payables" {
			putInt(out, r, "contato_id", "contato")
			putInt(out, r, "forma_pagamento_id", "formaPagamento")
		} else {
			putInt(out, r, "contato_id", "cliente")
			putInt(out, r, "forma_recebimento_id", "formaRecebimento")
			putMoney(out, r, "taxa_cents", "taxa")
			putText(out, r, "link_boleto", "linkBoleto")
		}
	case "cash_entries":
		putInt(out, r, "categoria_id", "categoria")
		children, e := queryChildRows(ctx, reader.database, "SELECT attachment_id, url, externo FROM cash_attachments WHERE account_id = ? AND entry_id = ? ORDER BY attachment_id", account, id)
		if e != nil {
			return nil, e
		}
		var attachments []any
		for _, c := range children {
			a := map[string]any{}
			putInt(a, c, "attachment_id", "id")
			putText(a, c, "url", "url")
			putFlag(a, c, "externo", "externo")
			attachments = append(attachments, a)
		}
		if len(attachments) > 0 {
			out["anexos"] = attachments
		}
		children, e = queryChildRows(ctx, reader.database, "SELECT descricao FROM cash_markers WHERE account_id = ? AND entry_id = ? ORDER BY position", account, id)
		if e != nil {
			return nil, e
		}
		var markers []any
		for _, c := range children {
			m := map[string]any{}
			putText(m, c, "descricao", "descricao")
			markers = append(markers, m)
		}
		if len(markers) > 0 {
			out["marcadores"] = markers
		}
	case "bank_statements":
		delete(out, "totalLancamentos")
		delete(out, "totalLancamentosConciliados")
		children, e := queryChildRows(ctx, reader.database, "SELECT * FROM statement_movements WHERE account_id = ? AND statement_id = ? ORDER BY movement_id", account, id)
		if e != nil {
			return nil, e
		}
		var movements []any
		for _, c := range children {
			m := map[string]any{}
			putInt(m, c, "movement_id", "id")
			for _, p := range [][2]string{{"data", "data"}, {"historico", "historico"}, {"tipo", "tipo"}} {
				putText(m, c, p[0], p[1])
			}
			putMoney(m, c, "valor_cents", "valor")
			putInt(m, c, "situacao", "situacao")
			putInt(m, c, "categoria_id", "categoria")
			putInt(m, c, "contato_id", "contato")
			putInt(m, c, "lancamento_caixa_id", "lancamentoCaixa")
			movements = append(movements, m)
		}
		if len(movements) > 0 {
			out["movimentacoes"] = movements
		}
	}
	return out, nil
}

// financeProjection maps cents columns to reais via putMoney.
func financeProjection(table string, detail bool) projectionFields {
	return func(ctx context.Context, reader *Reader, account string, row map[string]any) (map[string]any, error) {
		if !detail {
			return financeListFields(table, row), nil
		}
		return financeDetailFields(ctx, reader, account, table, row)
	}
}

func init() {
	for target, columns := range map[string]map[string]string{
		"revenue_expense_categories": {"id": "id", "descricao": "descricao", "grupo": "grupo"},
		"payment_methods":            {"id": "id", "nome": "nome", "situacao": "situacao"},
		"receipt_methods":            {"id": "id", "nome": "nome", "situacao": "situacao", "forma": "forma"},
		"financial_accounts":         {"id": "id", "descricao": "descricao", "situacao": "situacao"},
		"payment_means":              {"id": "id", "nome": "nome"},
	} {
		fields := func(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
			out := map[string]any{}
			for column, key := range columns {
				copyPresent(out, row, column, key)
			}
			return out, nil
		}
		register(target, projection{list: fields, detail: fields})
	}
	register("contas-pagar", projection{list: financeProjection("payables", false), detail: financeProjection("payables", true), refs: []refSpec{
		{path: []string{"cliente"}, target: "contatos"}, {path: []string{"contato"}, target: "contatos"},
		{path: []string{"categoria"}, target: "revenue_expense_categories"}, {path: []string{"formaPagamento"}, target: "payment_methods"},
	}})
	register("contas-receber", projection{list: financeProjection("receivables", false), detail: financeProjection("receivables", true), refs: []refSpec{
		{path: []string{"cliente"}, target: "contatos"}, {path: []string{"categoria"}, target: "revenue_expense_categories"}, {path: []string{"formaRecebimento"}, target: "receipt_methods"},
	}})
	register("caixa", projection{list: financeProjection("cash_entries", false), detail: financeProjection("cash_entries", true), refs: []refSpec{
		{path: []string{"conta"}, target: "financial_accounts"}, {path: []string{"contato"}, target: "contatos"}, {path: []string{"categoria"}, target: "revenue_expense_categories"},
	}})
	register("extratos-bancarios", projection{list: financeProjection("bank_statements", false), detail: financeProjection("bank_statements", true), refs: []refSpec{
		{path: []string{"conta"}, target: "financial_accounts"}, {path: []string{"movimentacoes", "categoria"}, target: "revenue_expense_categories"}, {path: []string{"movimentacoes", "contato"}, target: "contatos"}, {path: []string{"movimentacoes", "lancamentoCaixa"}, target: "caixa"},
	}})
}
