package replica

const (
	ListPayables      = "ListarContasPagarAction"
	GetPayable        = "ObterContaPagarAction"
	GetPayableMarkers = "ObterMarcadoresContaPagarAction"
)

var PayableAccount = FinancialAccount{
	Resource: Payables, ListOperation: ListPayables, DetailOperation: GetPayable, MarkerOperation: GetPayableMarkers,
	detailContact: "contato", methodField: "formaPagamento", methodResource: paymentTypes.Name, methodColumn: "payment_type_id",
}
