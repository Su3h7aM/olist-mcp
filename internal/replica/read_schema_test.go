package replica

import "testing"

func TestReadMoneyFlags(t *testing.T) {
	// The OpenAPI numeric types do not encode units. Review quantities,
	// dimensions and rates by upstream path. A new numeric field must either
	// carry money or have a reviewed exception here.
	nonMoney := map[string]bool{
		"acrescimoDesconto": true, "alqComissao": true, "disponivel": true,
		"estoque,maximo": true, "estoque,minimo": true, "estoque,quantidade": true,
		"percentualICMSPartilhaDestino": true, "pesoBruto": true, "pesoLiq": true, "pesoLiquido": true,
		"extras,pesoBruto": true, "extras,pesoLiq": true, "quantidade": true, "quantidadeObjetos": true, "reservado": true,
		"totalLancamentos": true, "totalLancamentosConciliados": true,
		"volume,altura": true, "volume,comprimento": true, "volume,diametro": true,
		"volume,largura": true, "volume,pesoBruto": true, "volume,quantidadeVolumes": true,
	}
	for _, spec := range Registry() {
		for _, field := range spec.typedFields {
			if field.cast != "numeric" {
				continue
			}
			path := field.detailPath
			if field.listOnly && field.listPath != "" {
				path = field.listPath
			}
			// Separate financial balances from stock quantities, which share
			// the upstream name saldo. Purchase item IPI is a tax rate.
			quantityOrRate := nonMoney[path] ||
				path == "saldo" && (spec.Resource == StockItems || spec.Resource == StockItemDeposits) ||
				path == "ipi" && spec.Resource == purchaseOrderItems
			if field.money == quantityOrRate {
				t.Errorf("%s.%s (%s) has money=%t, want %t", spec.TableName(), field.column, path, field.money, !quantityOrRate)
			}
		}
	}
}
