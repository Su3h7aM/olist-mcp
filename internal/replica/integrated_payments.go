package replica

import (
	"context"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

var (
	orderIntegratedPayments   = Resource{Name: "order_integrated_payments"}
	invoiceIntegratedPayments = Resource{Name: "invoice_integrated_payments"}
)

// integratedPaymentRelation is the reviewed relation name of every integrated
// payment collection.
const integratedPaymentRelation = "integrated_payments"

const integratedPaymentsPath = "pagamentosIntegrados"

// integratedPaymentFields are the columns of an integrated payment of an order
// or an invoice. The payment type (the instrument) and the card brand are
// separate Olist codes. The contract documents no value set for them, so they
// have no foreign key.
var integratedPaymentFields = []typedField{
	{column: "amount", detailPath: "valor", cast: "numeric", money: true},
	{column: "payment_instrument_code", detailPath: "tipoPagamento", cast: "bigint"},
	{column: "intermediary_tax_id", detailPath: "cnpjIntermediador"},
	{column: "authorization_code", detailPath: "codigoAutorizacao"},
	{column: "card_brand_code", detailPath: "codigoBandeira", cast: "bigint"},
}

func integratedPaymentCollection(child Resource) Collection {
	return Collection{Child: child, Column: integratedPaymentRelation}
}

func integratedPaymentSpecs() []ResourceSpec {
	return []ResourceSpec{
		{Resource: orderIntegratedPayments, Parent: Orders,
			Relations: []ResourceRelation{{"order_id", Orders}}, typedFields: integratedPaymentFields},
		{Resource: invoiceIntegratedPayments, Parent: invoices,
			Relations: []ResourceRelation{{"invoice_id", invoices}}, typedFields: integratedPaymentFields},
	}
}

// storeIntegratedPayments replaces the integrated payments that one parent
// detail carries. It runs in the same transaction as the parent upsert, after it
// returns a row. An absent or null field keeps the stored rows.
func (r Resource) storeIntegratedPayments(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	payments, err := item.collection(integratedPaymentsPath)
	if err != nil || !payments.Present() {
		return err
	}
	collection, ok := r.spec().collectionNamed(integratedPaymentRelation)
	if !ok {
		return telemetry.NewCause("undeclared integrated payment collection")
	}
	return collection.Child.replaceChildLinks(ctx, tx, account, id, revision, revision, payments.Rows(), authoritativeObservation,
		snapshotRow(collection.Child))
}
