package replica

const (
	GetReceivableReceipts = "ObterRecebimentosContaReceberAction"
	GetPayableReceipts    = "ObterRecebimentosContaPagarAction"
)

var (
	ReceivableReceipts = Resource{Name: "receivable_receipts", Label: "Receivable receipts"}
	PayableReceipts    = Resource{Name: "payable_receipts", Label: "Payable receipts"}
)

var receiptTypedFields = []typedField{
	{column: "date", cast: "date", detailPath: "data"},
	{column: "type", detailPath: "tipo"},
	{column: "paid_amount", cast: "numeric", detailPath: "valorPago"},
	{column: "fee_amount", cast: "numeric", detailPath: "valorTaxa"},
	{column: "interest_amount", cast: "numeric", detailPath: "valorJuro"},
	{column: "discount_amount", cast: "numeric", detailPath: "valorDesconto"},
	{column: "addition_amount", cast: "numeric", detailPath: "valorAcrescimo"},
}

func registryG() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: ReceivableReceipts, Parent: Receivables, typedFields: receiptTypedFields,
			Detail: DetailPolicy{
				Operation:        GetReceivableReceipts,
				Store:            ReceivableReceipts.storeReceiptDetail,
				StoreChild:       ReceivableReceipts.storeReceiptCollection,
				EmptyOnNoContent: true,
			},
			Relations: []ResourceRelation{{"receivable_id", Receivables}},
		},
		{
			Resource: PayableReceipts, Parent: Payables, typedFields: receiptTypedFields,
			Detail: DetailPolicy{
				Operation:        GetPayableReceipts,
				Store:            PayableReceipts.storeReceiptDetail,
				StoreChild:       PayableReceipts.storeReceiptCollection,
				EmptyOnNoContent: true,
			},
			Relations: []ResourceRelation{{"payable_id", Payables}},
		},
	}
}
