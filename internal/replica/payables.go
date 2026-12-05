package replica

const (
	ListPayables      = "ListarContasPagarAction"
	GetPayable        = "ObterContaPagarAction"
	GetPayableMarkers = "ObterMarcadoresContaPagarAction"
)

var PayableAccount = FinancialAccount{
	Resource: Payables, ListOperation: ListPayables, DetailOperation: GetPayable, MarkerOperation: GetPayableMarkers,
	detailContact: "contato",
}

var payableForm = paymentFormCodes.field(typedField{
	column: "payment_form_code", detailPath: "formaPagamento", detailOnly: true,
	transform: func(value string) string { return "replica.payable_form_code(" + value + ")" },
})
