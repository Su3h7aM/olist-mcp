package replica

import "strings"

const (
	ListPayables      = "ListarContasPagarAction"
	GetPayable        = "ObterContaPagarAction"
	GetPayableMarkers = "ObterMarcadoresContaPagarAction"
)

var PayableAccount = FinancialAccount{
	Resource: Payables, ListOperation: ListPayables, DetailOperation: GetPayable, MarkerOperation: GetPayableMarkers,
	listFields:    strings.Fields(financialListFields + " marcadores"),
	detailFields:  strings.Fields(financialDetailFields + " contato formaPagamento marcadores"),
	detailContact: "contato", methodField: "formaPagamento", methodResource: "forma_pagamento", methodColumn: "payment_type_id", trackDetailCheck: true,
}
