package replica

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListOrders      = "ListarPedidosAction"
	GetOrder        = "ObterPedidoAction"
	GetOrderMarkers = "ObterMarcadoresPedidoAction"
)

// Orders is the order list with the order details.
var Orders = Resource{Name: OrdersName, Label: "Orders", Cadence: cadenceChanges}

var (
	orderItems        = Resource{Name: "order_items"}
	orderInstallments = Resource{Name: "order_installments"}

	orderIntegratedPayments   = Resource{Name: "order_integrated_payments"}
	invoiceIntegratedPayments = Resource{Name: "invoice_integrated_payments"}
)

// orderFields reads one order record. It checks the identity and the order
// number, not the key set: the stored JSON keeps a key that the contract does not list
// (0109 rule 1).
func orderFields(body []byte) (fields, int64, error) {
	invalid := telemetry.NewCause("invalid order record")
	f, id, err := decodeIdentified(body, invalid)
	if err != nil || len(f["numeroPedido"]) == 0 {
		return nil, 0, invalid
	}
	return f, id, nil
}

// keepOrderItemObservation preserves the proof only while the parent observation
// it describes is still current.
func keepOrderItemObservation(condition string) string {
	return ",items_checked_at=CASE WHEN " + condition + " THEN p.items_checked_at END" +
		",items_revision=CASE WHEN " + condition + " THEN p.items_revision END"
}

// ConfirmOrderWrite fences observations that started before this Olist success.
// If read-back fails, the next detail read or sync still sees a pending record.
func ConfirmOrderWrite(ctx context.Context, tx Tx, account string, id, revision int64) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO replica.orders AS p (account_id, olist_id, revision, write_revision, detail_pending)
 VALUES ($1,$2,$3,$3,true)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET write_revision=excluded.write_revision,
 detail_pending=p.detail_pending OR p.revision < excluded.write_revision,
 markers_present=CASE WHEN p.markers_revision >= excluded.write_revision THEN p.markers_present ELSE false END`+
		keepOrderItemObservation("p.items_revision >= excluded.write_revision")+`
 WHERE p.write_revision < excluded.write_revision`, account, id, revision)
	if err != nil {
		return err
	}
	return Orders.ConfirmListWrite(ctx, tx, account, id, revision)
}

// readOrderInvoice reads the invoice of an order detail. It arrives as a record or
// as a bare ID, and a present 0 is an explicit unset reference that clears the
// stored one.
func readOrderInvoice(f fields) (decoded.Reference, error) {
	invoice, err := olistReference(f["notaFiscal"])
	if err != nil || invoice.ID() > 0 {
		return invoice, err
	}
	bare, err := olistReference(f["idNotaFiscal"])
	if err == nil && bare.Present() {
		return bare, nil
	}
	return invoice, err
}

// storeOrderMarkers keeps the markers that a detail carries. A detail without a
// marker array is no marker observation; an empty array clears them.
func storeOrderMarkers(ctx context.Context, tx Tx, r record) error {
	markers := r.item["marcadores"]
	if !validMarkers(markers) {
		return nil
	}
	return Orders.storeMarkerArray(ctx, tx, r.account, r.id, r.revision, markers, "", authoritativeObservation)
}

// orderItemDeps adds the products of the items and the forms of the installments.
func orderItemDeps(f fields, add func(string, json.RawMessage)) error {
	items, err := f.collection("itens")
	if err != nil {
		return err
	}
	for _, item := range items.Rows() {
		var row fields
		if json.Unmarshal(item, &row) == nil {
			catalogueDependency(add, row["produto"])
		}
	}
	invalid := telemetry.NewCause("invalid order installments")
	rows, err := decoded.CollectionOf(rawAt(f, orderInstallmentsPath), nil)
	if err != nil {
		return invalid
	}
	for _, row := range rows.Rows() {
		var entry fields
		if json.Unmarshal(row, &entry) != nil {
			return invalid
		}
		add(PaymentForms.Name, entry["formaRecebimento"])
		add(paymentChannels.Name, entry["meioPagamento"])
	}
	return nil
}

const (
	orderOriginPath        = "origemPedido"
	orderInstallmentsPath  = "pagamento,parcelas"
	integratedPaymentsPath = "pagamentosIntegrados"
)

func orderTable() *Table {
	// A list item can carry a partial summary without an identity, which names no
	// row and keeps the stored key (decoded.Optional).
	t := &Table{
		Resource: Orders,
		Collections: []Collection{
			{Child: orderItems, Column: "items", path: "itens", IDIsData: true},
			{Child: orderInstallments, path: orderInstallmentsPath},
			integratedPaymentCollection(orderIntegratedPayments),
		},
		typedFields: columns(
			integers("order_number:numeroPedido"),
			one(orderStatusCodes.column("status", "situacao").cast64()),
			one(orderOriginCodes.column("origin", orderOriginPath).cast64()),
			[]typedField{
				{column: "total_amount", cast: "numeric", detailPath: "valorTotalPedido", listPath: "valor"},
				{column: "order_date", detailPath: "data", listPath: "dataCriacao", transform: orderCalendarDate},
				freightPayerCodes.column("freight_payer", "transportador,fretePorConta"),
			},
			text("ecommerce_order_number:ecommerce,numeroPedidoEcommerce tracking_code:transportador,codigoRastreamento tracking_url:transportador,urlRastreamento"),
		),
		Relations: []ResourceRelation{
			ref("contact_id", Contacts, "cliente").optional(),
			ref("carrier_contact_id", Contacts, "transportador").optional().asName(),
			ref("seller_id", sellers, "vendedor").optional(),
			ref("ecommerce_channel_id", ecommerce, "ecommerce").optional(),
			detailRef("deposit_id", deposits, "deposito"),
			detailRef("shipping_method_id", shippingMethods, "transportador,formaEnvio"),
			detailRef("freight_method_id", freightMethods, "transportador,formaFrete"),
			detailRef("price_list_id", priceLists, "listaPreco"),
			detailRef("transaction_type_id", transactionTypes, "naturezaOperacao"),
			detailRef("intermediary_id", intermediaries, "intermediador"),
			detailRef("payment_form_id", PaymentForms, "pagamento,formaRecebimento"),
			detailRef("payment_channel_id", paymentChannels, "pagamento,meioPagamento"),
			detailRef("revenue_expense_category_id", revenueExpenseCategories, "pagamento,categoria"),
			detailRef("invoice_id", invoices, "notaFiscal").readBy(readOrderInvoice),
		},
		ListOperation: ListOrders, UpdateFilter: updateFilter, UpdateLayout: time.DateOnly,
		MarkerOperation: GetOrderMarkers, StoreMarkers: Orders.markerRoute(" AND p.write_revision <= excluded.markers_revision"),
		hook: storeOrderMarkers,
		doc: &document{
			identify: orderFields, badDetail: telemetry.NewCause("invalid order detail"), merge: true, itemDeps: orderItemDeps,
			// A write fences every read that started before it, and the items proof
			// lasts only while the record that carried the items is unchanged.
			listRevision: "CASE WHEN p.detail IS NULL THEN excluded.revision ELSE p.revision END",
			listSet:      keepOrderItemObservation("NOT (p.revision < excluded.revision AND (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item))"),
			listWhere:    "p.write_revision <= excluded.revision AND ",
			detailSet:    ",items_pending=false" + keepOrderItemObservation("p.deleted_at IS NULL AND (p.detail - 'itens') = (excluded.detail - 'itens')"),
			detailWhere: `p.write_revision <= excluded.revision AND COALESCE(p.list_revision,0) <= excluded.revision
 AND (replica.observation_is_current(p.revision, excluded.revision, p.olist_updated_at, excluded.olist_updated_at)
 OR (p.detail IS NULL AND p.deleted_at IS NULL AND excluded.revision = p.revision))`,
		},
	}
	t.Detail = DetailPolicy{Operation: GetOrder, PendingPredicate: "(detail_pending OR items_pending)",
		PendingDate: "order_date", MissingFields: ",markers_present=CASE WHEN markers_revision>$4 THEN markers_present ELSE false END,items_checked_at=NULL,items_revision=NULL,items_pending=false", MissingGuard: " AND write_revision <= $4",
		Dependencies: t.doc.dependencies}
	return t
}

func orderItemTable() *Table {
	return &Table{Resource: orderItems, Key: KeyPosition, Parent: Orders, rows: snapshotRows | unscopedKey | hardDelete,
		invalid: telemetry.NewCause("invalid order item"),
		// The numbers pass the shared numeric cast like every other number (0109 rule 3).
		typedFields: append(numeric("quantity:quantidade unit_price_amount:valorUnitario"), typedField{column: "total_amount", generated: true}),
		Relations:   relations(rel("order_id", Orders), catalogueRefs("produto"))}
}

// The payment type (the instrument) and the card brand of an integrated payment
// are separate Olist codes. The contract documents no value set for them, so they
// have no foreign key.
var integratedPaymentFields = columns(
	numeric("amount:valor"),
	integers("payment_instrument_code:tipoPagamento"),
	text("intermediary_tax_id:cnpjIntermediador authorization_code:codigoAutorizacao"),
	integers("card_brand_code:codigoBandeira"),
)

func integratedPaymentCollection(child Resource) Collection {
	return Collection{Child: child, Column: "integrated_payments", path: integratedPaymentsPath}
}

func integratedPaymentTables() []*Table {
	table := func(child, parent Resource, column string) *Table {
		return &Table{Resource: child, Key: KeyPosition, Parent: parent, rows: snapshotRows,
			Relations: []ResourceRelation{rel(column, parent)}, typedFields: integratedPaymentFields}
	}
	return []*Table{table(orderIntegratedPayments, Orders, "order_id"), table(invoiceIntegratedPayments, invoices, "invoice_id")}
}

func orderCalendarDate(value string) string { return "replica.order_date(" + value + ")" }
