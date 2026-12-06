package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListOrders      = "ListarPedidosAction"
	GetOrder        = "ObterPedidoAction"
	GetOrderMarkers = "ObterMarcadoresPedidoAction"
)

type fields map[string]json.RawMessage

func (f fields) id(name string) int64 {
	var id int64
	if json.Unmarshal(f[name], &id) != nil {
		return 0
	}
	return id
}

func (f fields) nested(name string) fields {
	var value fields
	_ = json.Unmarshal(f[name], &value)
	return value
}

// orderFields reads one order record. It checks the identity and the order
// number, not the key set: the stored JSON keeps a key that the contract does not list
// (0109 rule 1).
func orderFields(body []byte) (fields, int64, error) {
	f, id, err := decodeIdentified(body, telemetry.NewCause("invalid order record"))
	if err != nil {
		return nil, 0, err
	}
	if len(f["numeroPedido"]) == 0 {
		return nil, 0, telemetry.NewCause("invalid order record")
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

// StoreOrderPage saves list observations. scan is nonzero for an unfiltered
// sweep. updated is true for the incremental updates selected by Olist.
func StoreOrderPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	typed := Orders.typedProjection(false, "p", "list_item")
	const changed = "p.revision < excluded.revision AND (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)"
	keepItems := keepOrderItemObservation("NOT (" + changed + ")")
	for i, body := range page.Items {
		f, id, err := orderFields(body)
		if err != nil {
			return err
		}
		references, err := orderDoc.references(f, false)
		if err != nil {
			return err
		}
		refs, err := storeReferences(ctx, tx, account, references, revision)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO replica.orders AS p (account_id, olist_id, list_item, revision, list_revision, detail_pending,
 contact_id, carrier_contact_id, seller_id, ecommerce_channel_id`+typed.columns+`)
SELECT $1, $2, $3, $4, $4, true, $5, $6, $7, $8`+typed.values+` FROM (SELECT $3::jsonb r) s
ON CONFLICT (account_id, olist_id) DO UPDATE SET
 list_item = excluded.list_item, list_revision = excluded.list_revision`+typed.assignments+`,
 `+referenceAssignment("p", "contact_id", "list_item", "cliente")+`,
 `+referenceAssignment("p", "carrier_contact_id", "list_item", "transportador")+`,
 `+referenceAssignment("p", "seller_id", "list_item", "vendedor")+`,
 `+referenceAssignment("p", "ecommerce_channel_id", "list_item", "ecommerce")+`,
 detail_pending = p.detail_pending OR (`+changed+`)`+keepItems+`,
 reference_item = CASE WHEN p.detail IS NULL THEN NULL ELSE p.reference_item END,
 revision = CASE WHEN p.detail IS NULL THEN excluded.revision ELSE p.revision END,
 synced_at = excluded.synced_at, deleted_at = NULL, missed_scans=0
WHERE p.write_revision <= excluded.revision AND (p.deleted_at IS NULL OR p.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(p.list_revision, 0), excluded.list_revision, NULL, NULL)`,
			account, id, body, revision, refs["contact_id"], refs["carrier_contact_id"], refs["seller_id"], refs["ecommerce_channel_id"]); err != nil {
			return err
		}
		if scan != 0 {
			if err := Orders.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	return Orders.mergeListPage(ctx, tx, account, page, revision, scan)
}

// StoreOrderDetail saves the detail and replaces its items in the same transaction.
func StoreOrderDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	f, id, err := orderFields(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid order detail")
	}
	items, err := f.collection("itens")
	if err != nil {
		return err
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	references, err := orderDoc.references(f, true)
	if err != nil {
		return err
	}
	refs, err := storeReferences(ctx, tx, account, references, revision)
	if err != nil {
		return err
	}
	columns, values, assignments := []string{}, []string{}, []string{}
	// A detail that carries no marker array is no marker observation, so it keeps
	// the stored markers. An empty array is an observation that clears them.
	markers := f["marcadores"]
	markersObserved := validMarkers(markers)
	args := []any{account, id, body, revision, markersObserved}
	for _, ref := range references {
		column := ref.column
		columns = append(columns, column)
		args = append(args, refs[column])
		values = append(values, fmt.Sprintf("$%d", len(args)))
		if ref.value.Present() {
			assignments = append(assignments, ","+column+"=excluded."+column)
		}
	}
	typed := Orders.typedProjection(true, "p", "detail")
	var localID int64
	// A newer marker observation keeps its markers, so the typed rows follow the
	// column only when this detail wrote it.
	var markersApplied bool
	err = tx.QueryRow(ctx, `INSERT INTO replica.orders AS p (account_id, olist_id, detail, revision, markers_present, markers_revision, `+strings.Join(columns, ",")+typed.columns+`,detail_checked_at)
SELECT $1,$2,$3,$4,$5,CASE WHEN $5 THEN $4::bigint END,`+strings.Join(values, ",")+typed.values+`,statement_timestamp() FROM (SELECT $3::jsonb r) s
ON CONFLICT (account_id,olist_id) DO UPDATE SET detail=excluded.detail, reference_item=NULL, revision=excluded.revision,
 synced_at=excluded.synced_at, deleted_at=NULL, missed_scans=0, detail_pending=false, items_pending=false,
 markers_present=p.markers_present OR (excluded.markers_present AND COALESCE(p.markers_revision,0) <= excluded.revision),
 markers_revision=GREATEST(p.markers_revision,excluded.markers_revision)`+
		keepOrderItemObservation("p.deleted_at IS NULL AND (p.detail - 'itens') = (excluded.detail - 'itens')")+
		strings.Join(assignments, "")+typed.assignments+`,detail_checked_at=excluded.detail_checked_at
WHERE p.write_revision <= excluded.revision AND COALESCE(p.list_revision,0) <= excluded.revision
 AND (replica.observation_is_current(p.revision, excluded.revision, p.olist_updated_at, excluded.olist_updated_at)
 OR (p.detail IS NULL AND p.deleted_at IS NULL AND excluded.revision = p.revision))
RETURNING id, p.markers_revision IS NOT DISTINCT FROM $4`, args...).Scan(&localID, &markersApplied)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if markersObserved && markersApplied {
		if err := Orders.storeMarkerRows(ctx, tx, account, id, revision, revision, markers, authoritativeObservation); err != nil {
			return err
		}
	}
	// Only an array replaces the rows and records a new items observation.
	if items.Present() {
		for ordinal, item := range items.Rows() {
			var row fields
			if json.Unmarshal(item, &row) != nil || row == nil {
				return telemetry.NewCause("invalid order item")
			}
			productRef, err := olistReference(row["produto"])
			if err != nil {
				return err
			}
			link, err := storeCatalogueReference(ctx, tx, account, revision, productRef, itemType(productRef.Body()))
			if err != nil {
				return err
			}
			// An item that omits the product keeps the stored one; a present 0
			// clears it.
			if _, err := tx.Exec(ctx, `INSERT INTO replica.order_items AS oi (account_id,order_id,product_id,ordinal,raw,revision,service_id`+orderItemProjection.columns+`)
 SELECT $1,$2,CASE WHEN $7 THEN $3::bigint END,$4,$5,$6,CASE WHEN $7 THEN $8::bigint END`+orderItemProjection.values+` FROM (SELECT $5::jsonb r) item
 ON CONFLICT (order_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 `+catalogueObserved("oi", "$7")+`,
 quantity=excluded.quantity,unit_price_amount=excluded.unit_price_amount
 WHERE replica.observation_is_current(oi.revision,excluded.revision,NULL,NULL)`,
				account, localID, link.product, ordinal, item, revision, productRef.Present(), link.service); err != nil {
				return err
			}
		}
		// An item that the collection no longer carries is gone.
		if _, err := tx.Exec(ctx, `DELETE FROM replica.order_items WHERE order_id=$1 AND ordinal >= $2`,
			localID, len(items.Rows())); err != nil {
			return err
		}
		if err := markCollectionObserved(ctx, tx, Orders, account, id, orderItemCollection, revision); err != nil {
			return err
		}
	}
	if err := storeOrderInstallments(ctx, tx, account, id, revision, f); err != nil {
		return err
	}
	return Orders.storeIntegratedPayments(ctx, tx, account, id, revision, f)
}

// orderItemFields are the numeric columns of an order item. They pass the
// shared numeric cast like every other number (0109 rule 3).
var orderItemFields = []typedField{
	{column: "quantity", cast: "numeric", detailPath: "quantidade"},
	{column: "unit_price_amount", cast: "numeric", detailPath: "valorUnitario"},
}

var orderItemProjection = projectInsert(orderItemFields)

// validMarkers reports whether body is a marker array whose items carry the
// documented description. A key that the contract does not list stays in the JSON
// (0109 rule 1). A null body is no observation: it must not replace the markers
// that the replica holds.
func validMarkers(body []byte) bool {
	var markers []fields
	if json.Unmarshal(body, &markers) != nil || markers == nil {
		return false
	}
	return !slices.ContainsFunc(markers, func(f fields) bool {
		return f == nil || f["descricao"] == nil
	})
}

// StoreMarkers stores the independent order markers response, which has its own revision.
func StoreMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return Orders.storeMarkers(ctx, tx, account, id, revision, body, " AND p.write_revision <= excluded.markers_revision")
}

type reference struct {
	column, resource string
	// value is the decoded reference: its presence decides whether a store
	// assigns the foreign key, and only the decoder builds one.
	value decoded.Reference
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

// orderDoc names the references of the order list and the order detail.
var orderDoc = &document{Resource: Orders, identify: orderFields, refs: []docRef{
	// A list item can carry a partial summary without an identity, which names no
	// row and keeps the stored key (decoded.Optional).
	{column: "contact_id", target: Contacts, list: "cliente", optional: true, optionalDetail: true},
	{column: "carrier_contact_id", target: Contacts, list: "transportador", optional: true, optionalDetail: true},
	{column: "seller_id", target: sellers, list: "vendedor", optional: true, optionalDetail: true},
	{column: "ecommerce_channel_id", target: ecommerce, list: "ecommerce", optional: true, optionalDetail: true},
	{column: "deposit_id", target: deposits, detail: "deposito"},
	{column: "shipping_method_id", target: shippingMethods, detail: "transportador,formaEnvio"},
	{column: "freight_method_id", target: freightMethods, detail: "transportador,formaFrete"},
	{column: "price_list_id", target: priceLists, detail: "listaPreco"},
	{column: "transaction_type_id", target: transactionTypes, detail: "naturezaOperacao"},
	{column: "intermediary_id", target: intermediaries, detail: "intermediador"},
	{column: "payment_form_id", target: PaymentForms, detail: "pagamento,formaRecebimento"},
	{column: "payment_channel_id", target: paymentChannels, detail: "pagamento,meioPagamento"},
	{column: "revenue_expense_category_id", target: revenueExpenseCategories, detail: "pagamento,categoria"},
	{column: "invoice_id", target: invoices, read: readOrderInvoice},
}, itemDeps: orderItemDeps}

// storeReferences keeps the rows that the columns of a payload name, so that
// the foreign keys can point at them.
func storeReferences(ctx context.Context, tx Tx, account string, references []reference, revision int64) (map[string]*int64, error) {
	refs := make(map[string]*int64)
	for _, ref := range references {
		id, err := ref.store(ctx, tx, account, revision)
		if err != nil {
			return nil, err
		}
		refs[ref.column] = id
	}
	return refs, nil
}

// A freight observation carries document data as well as a contact identity.
func (ref reference) store(ctx context.Context, tx Tx, account string, revision int64) (*int64, error) {
	value := ref.value
	if target, _ := ResourceByName(ref.resource); !target.Reference {
		// A target with typed rows of its own is linked only when the replica holds it:
		// a placeholder would not carry the typed columns that D0067 requires.
		if value.ID() <= 0 {
			return nil, nil
		}
		var key int64
		err := tx.QueryRow(ctx, "SELECT id FROM "+target.Table()+" WHERE account_id=$1 AND olist_id=$2", account, value.ID()).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return &key, err
	}
	if ref.column == "carrier_contact_id" && value.ID() > 0 {
		var carrier fields
		if err := json.Unmarshal(value.Body(), &carrier); err != nil {
			return nil, err
		}
		identity := fields{"id": carrier["id"]}
		if name := carrier["nome"]; name != nil {
			identity["nome"] = name
		}
		body, err := json.Marshal(identity)
		if err != nil {
			return nil, err
		}
		value, err = wholeReference(body)
		if err != nil {
			return nil, err
		}
		return storeReference(ctx, tx, account, ref.resource, revision, value, false, true)
	}
	return StoreReference(ctx, tx, account, ref.resource, revision, value, false)
}

// Dependency identifies an upstream resource used by an order.
type Dependency struct {
	Resource string
	ID       int64
}

// OrderDependencies finds referenced rows with standalone detail operations.
func OrderDependencies(body []byte) ([]Dependency, error) { return orderDoc.dependencies(body) }

// orderItemDeps adds the products of the items and the forms of the installments.
func orderItemDeps(f fields, add func(string, json.RawMessage)) error {
	items, err := f.collection("itens")
	if err != nil {
		return err
	}
	for _, item := range items.Rows() {
		var row fields
		if json.Unmarshal(item, &row) != nil {
			continue
		}
		catalogueDependency(add, row["produto"])
	}
	rows, err := orderInstallmentRows(f)
	if err != nil {
		return err
	}
	for _, row := range rows {
		var entry fields
		if json.Unmarshal(row, &entry) != nil {
			return telemetry.NewCause("invalid order installments")
		}
		add(PaymentForms.Name, entry["formaRecebimento"])
		add(paymentChannels.Name, entry["meioPagamento"])
	}
	return nil
}

// StoreRecord stores a record that a caller already holds in the shape of the
// response, such as a resource detail. The identity is validated and a text
// identity is normalized, so the record reaches the store like any reference.
func StoreRecord(ctx context.Context, tx Tx, account, resource string, revision int64, body []byte, detail bool) (*int64, error) {
	value, err := wholeReference(body)
	if err != nil {
		return nil, err
	}
	return StoreReference(ctx, tx, account, resource, revision, value, detail)
}

// storeParentObservation stores a whole record that a follow-up write depends on,
// and returns the body that the row holds. A text identity is normalized once, so
// the follow-up guard compares like with like instead of missing the row.
func storeParentObservation(ctx context.Context, tx Tx, account, resource string, revision int64, body []byte) ([]byte, error) {
	value, err := wholeReference(body)
	if err != nil {
		return nil, err
	}
	if _, err := StoreReference(ctx, tx, account, resource, revision, value, true); err != nil {
		return nil, err
	}
	return []byte(value.Body()), nil
}

// ReferenceID extracts the upstream identity from a referenced record.
func ReferenceID(body []byte) int64 {
	var f fields
	_ = json.Unmarshal(body, &f)
	return f.id("id")
}

// ReferenceLoaded reports whether an order dependency has a standalone detail.
func ReferenceLoaded(ctx context.Context, db Tx, account string, dep Dependency) (bool, error) {
	spec, ok := ResourceByName(dep.Resource)
	if !ok || !spec.Reference {
		return false, telemetry.NewCause("unknown order reference resource")
	}
	if dep.Resource == Products.Name {
		// A service has no product detail to load.
		if service, err := isService(ctx, db, account, dep.ID); err != nil || service {
			return service, err
		}
	}
	var loaded bool
	guard := ""
	if spec.Detail.Store != nil {
		guard = " AND NOT detail_pending AND missed_scans=0"
	}
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+spec.Table()+" WHERE account_id=$1 AND olist_id=$2 AND detail_loaded AND deleted_at IS NULL"+guard+")", account, dep.ID).Scan(&loaded)
	return loaded, err
}

// StoreReference can fill an identity from an order or store a standalone
// record. An embedded observation cannot replace a standalone record.
func StoreReference(ctx context.Context, tx Tx, account, resource string, revision int64, value decoded.Reference, detail bool) (*int64, error) {
	return storeReference(ctx, tx, account, resource, revision, value, detail, false)
}

func storeReference(ctx context.Context, tx Tx, account, resource string, revision int64, value decoded.Reference, detail, contactIdentity bool) (*int64, error) {
	spec, ok := ResourceByName(resource)
	if !ok {
		return nil, telemetry.NewCause("unknown order reference resource")
	}
	if !spec.Reference {
		return nil, telemetry.NewCause("unknown order reference resource")
	}
	// An absent key, or a present reference that names no row, is no identity.
	if !value.Present() || value.Body() == nil {
		if detail {
			return nil, telemetry.NewCause("invalid order reference")
		}
		return nil, nil
	}
	body := value.Body()
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		if f.id("id") < 0 {
			// A negative identity is a malformed reference, not an absent one.
			return nil, telemetry.NewCause("invalid order reference")
		}
		if detail {
			return nil, telemetry.NewCause("invalid order reference")
		}
		return nil, nil
	}
	if detail {
		if err := lockResource(ctx, tx, account); err != nil {
			return nil, err
		}
	}
	if resource == Products.Name {
		// A service is also a /produtos record. It has no product row.
		if service, err := isService(ctx, tx, account, f.id("id")); err != nil || service {
			return nil, err
		}
	}
	payload, err := spec.referencePayload(detail)
	if err != nil {
		return nil, err
	}
	var updated *time.Time
	typed := projectFields(spec.typedFields, detail, "r0", payload)
	columns, values, assignments := typed.columns, typed.values, typed.assignments
	guard := ""
	switch payload {
	case "raw":
		columns, values = columns+",raw", values+",r"
		assignments += ",raw=" + spec.referenceUpdate("raw", contactIdentity)
	default:
		if spec.Detail.Operation != "" {
			// An embedded observation clears a detail that is no longer loaded.
			columns, values = columns+",detail", values+",CASE WHEN $5 THEN r END"
			assignments += ",detail=excluded.detail"
		}
		// An embedded observation replaces what the row holds beyond its list item
		// and detail; a detail replaces it with nothing.
		columns, values = columns+",reference_item", values+",CASE WHEN NOT $5 THEN r END"
		assignments += ",reference_item=" + spec.referenceUpdate("reference_item", contactIdentity)
	}
	if spec.Detail.Store != nil {
		if detail && spec.Detail.UpdateField != "" {
			updated = referenceUpdatedAt(f, spec.Detail.UpdateField)
		}
		if resource == crmSubjects.Name {
			var err error
			updated, err = crmSubjectUpdatedAt(f)
			if err != nil {
				return nil, err
			}
		}
		columns += ",detail_checked_at"
		values += ",CASE WHEN $5 THEN statement_timestamp() END"
		assignments += ",detail_checked_at=CASE WHEN $5 THEN excluded.detail_checked_at ELSE r0.detail_checked_at END,detail_pending=CASE WHEN $5 THEN false ELSE r0.detail_pending END"
	}
	if spec.ListOperation != "" {
		// A standalone list is stronger evidence than an order's embedded summary.
		guard = " AND ($5 OR r0.deleted_at IS NULL AND r0.list_revision IS NULL)"
		assignments += ",missed_scans=CASE WHEN $5 THEN 0 ELSE r0.missed_scans END"
	}
	table := spec.Table()
	if contactIdentity {
		// The carrier can fill a missing name without replacing other contact fields.
		guard += " AND r0.name IS NULL AND excluded.name IS NOT NULL"
	}
	currentUpdatedAt := "r0.olist_updated_at"
	updatedAtAssignment := "COALESCE(excluded.olist_updated_at,r0.olist_updated_at)"
	if spec.Detail.UpdateField != "" {
		// List and detail timestamps can differ for the same contact. Use the
		// revision to order detail writes and keep the newest upstream timestamp.
		currentUpdatedAt = "CASE WHEN $5 THEN NULL ELSE r0.olist_updated_at END"
		updatedAtAssignment = "CASE WHEN $5 THEN GREATEST(excluded.olist_updated_at,r0.olist_updated_at) ELSE " + updatedAtAssignment + " END"
	}
	var id int64
	var applied bool
	err = tx.QueryRow(ctx, fmt.Sprintf(`INSERT INTO %s AS r0 (account_id,olist_id,revision,detail_loaded,olist_updated_at%s)
 SELECT $1,$2,$4,$5,$6%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET revision=excluded.revision,
 detail_loaded=excluded.detail_loaded,synced_at=excluded.synced_at,deleted_at=NULL,
 olist_updated_at=%s%s
 WHERE (NOT r0.detail_loaded OR excluded.detail_loaded)
 AND replica.observation_is_current(r0.revision, excluded.revision, %s, excluded.olist_updated_at)%s
 RETURNING id,revision=$4`, table, columns, values, updatedAtAssignment, assignments, currentUpdatedAt, guard), account, f.id("id"), body, revision, detail, updated).Scan(&id, &applied)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, "SELECT id FROM "+table+" WHERE account_id=$1 AND olist_id=$2", account, f.id("id")).Scan(&id)
	}
	if err != nil {
		return &id, err
	}
	if applied {
		if detail && spec.onReferenceDetail != nil {
			if err := spec.onReferenceDetail(ctx, tx, account, f.id("id"), revision, body); err != nil {
				return &id, err
			}
		}
		switch resource {
		case Tags.Name:
			if err := storeTagFields(ctx, tx, account, f.id("id"), revision, body, "revision"); err != nil {
				return &id, err
			}
		case Products.Name:
			if detail {
				if err := storeProductCatalogueReferences(ctx, tx, account, revision, body); err != nil {
					return &id, err
				}
			}
		case ProductCategories.Name:
			if detail {
				if err := storeCategoryDetailReferences(ctx, tx, account, f.id("id"), revision, body); err != nil {
					return &id, err
				}
			}
		}
	}
	return &id, nil
}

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
	{column: "amount", detailPath: "valor", cast: "numeric"},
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
		collection.Child.snapshotWriter(0))
}

// Parity group J holds price lists with their exceptions and the installments
// of an order. A price list grows from a reference row to a full resource with
// a list sweep and a detail. Exceptions and installments have no Olist
// identity: the position in the parent is the key, in the shared child
// collection store (D0069, D0073).
const (
	ListPriceLists = "ListarListasDePrecosAction"
	GetPriceList   = "ObterListaDePrecosAction"
)

var (
	priceListExceptions = Resource{Name: "price_list_exceptions"}
	orderInstallments   = Resource{Name: "order_installments"}
)

var priceListTypedFields = []typedField{
	descriptionWithEmbeddedName,
	{column: "markup_discount_percentage", detailPath: "acrescimoDesconto", cast: "numeric"},
}

var priceListExceptionTypedFields = []typedField{
	{column: "price_amount", detailPath: "preco", cast: "numeric"},
	{column: "promotional_price_amount", detailPath: "precoPromocional", cast: "numeric"},
}

var orderInstallmentTypedFields = []typedField{
	{column: "days", detailPath: "dias", cast: "bigint"},
	{column: "date", detailPath: "data", cast: "date"},
	{column: "amount", detailPath: "valor", cast: "numeric"},
	{column: "notes", detailPath: "observacoes"},
	{column: "external_id", detailPath: "transacao,idExterno"},
	{column: "external_payment_id", detailPath: "transacao,idPagamentoExterno"},
}

func priceListSpecs() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: priceLists, Reference: true, typedFields: priceListTypedFields,
			ListOperation: ListPriceLists, DecodePage: pageDecoder(priceListFields), StorePage: priceLists.storeStandaloneReferencePage,
			onReferenceDetail: storePriceListExceptions,
			Detail: DetailPolicy{Operation: GetPriceList, PendingPredicate: detailPending,
				MissingFields: ",detail_loaded=false",
				Dependencies:  priceListDependencies, Store: priceLists.StoreReferenceDetail},
		},
		{
			Resource: priceListExceptions, Parent: priceLists, typedFields: priceListExceptionTypedFields,
			Relations: []ResourceRelation{{"price_list_id", priceLists}, {"product_id", Products}, {"service_id", Services}},
		},
		{
			Resource: orderInstallments, Parent: Orders, typedFields: orderInstallmentTypedFields,
			Relations: []ResourceRelation{{"order_id", Orders}, {"payment_form_id", PaymentForms}, {"payment_channel_id", paymentChannels}},
		},
	}
}

// priceListFields accepts keys that the contract does not document: Olist adds
// fields, and the stored JSON keeps them.
func priceListFields(body []byte) (fields, int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid price list identity")
	}
	return item, item.id("id"), nil
}

// priceListDependencies finds the products that the exceptions of a price list
// name, so the sync loads their details first.
func priceListDependencies(body []byte) ([]Dependency, error) {
	item, _, err := priceListFields(body)
	if err != nil {
		return nil, err
	}
	rows, err := priceListExceptionRows(item)
	if err != nil {
		return nil, err
	}
	var deps []Dependency
	seen := make(map[Dependency]bool)
	for _, row := range rows {
		var entry fields
		if json.Unmarshal(row, &entry) != nil {
			return nil, telemetry.NewCause("invalid price list exception")
		}
		product, err := olistReference(entry["idProduto"])
		if err != nil {
			return nil, err
		}
		dep := Dependency{Resource: Products.Name, ID: product.ID()}
		if dep.ID <= 0 {
			continue
		}
		if !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	return deps, nil
}

// priceListExceptionRows returns the exceptions of a price list detail. The
// contract pins excecoes as one ExcecaoListaPrecoModel object, but the live
// detail returns an array of them: the shared helper reads both (0109 rule 4).
func priceListExceptionRows(item fields) ([]json.RawMessage, error) {
	rows, err := item.collection("excecoes")
	if err != nil {
		return nil, telemetry.NewCause("invalid price list exceptions")
	}
	return rows.Rows(), nil
}

// storePriceListExceptions replaces the exceptions of one price list
// observation. It runs as the onReferenceDetail of the price list, so a list
// first loaded through an order detail gets its exceptions too.
func storePriceListExceptions(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := priceListFields(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid price list detail")
	}
	rows, err := priceListExceptionRows(item)
	if err != nil {
		return err
	}
	if rows == nil {
		return nil
	}
	// A newer observation owns the parent; the shared store checks the fence.
	return priceListExceptions.replaceChildLinks(ctx, tx, account, id, revision, revision, rows, authoritativeObservation,
		storePriceListExceptionRow)
}

var storePriceListExceptionRow = priceListExceptions.ordinalRow(errChildEntry, observedRow, rowLink{key: "idProduto"})

// orderInstallmentRows returns the installments of an order detail. A missing
// or null field means no collection; an empty array is an empty collection.
func orderInstallmentRows(item fields) ([]json.RawMessage, error) {
	payment := item.nested("pagamento")
	if payment == nil {
		return nil, nil
	}
	rows, err := payment.collection("parcelas")
	if err != nil {
		return nil, telemetry.NewCause("invalid order installments")
	}
	return rows.Rows(), nil
}

var storeOrderInstallmentRow = orderInstallments.ordinalRow(errChildEntry, unscopedKey,
	plainLink("payment_form_id", "formaRecebimento", PaymentForms), plainLink("payment_channel_id", "meioPagamento", paymentChannels))

// storeOrderInstallments replaces the installments of one order detail. It runs
// in the same transaction as the parent upsert, after it returns a row.
func storeOrderInstallments(ctx context.Context, tx Tx, account string, orderID, revision int64, item fields) error {
	rows, err := orderInstallmentRows(item)
	if err != nil {
		return err
	}
	if rows == nil {
		return nil
	}
	return orderInstallments.replaceChildLinks(ctx, tx, account, orderID, revision, revision, rows, authoritativeObservation,
		storeOrderInstallmentRow)
}

// Orders is the order list with the order details.
var Orders = Resource{Name: OrdersName, Label: "Orders", Cadence: cadenceChanges}

var (
	orderItems          = Resource{Name: "order_items"}
	priceLists          = Resource{Name: "price_lists", Label: "Price lists", Cadence: cadenceReference}
	orderItemCollection = Collection{Child: orderItems, Column: "items"}
)

const orderOriginPath = "origemPedido"

func orderSpec() ResourceSpec {
	return ResourceSpec{
		Resource: Orders, Collections: []Collection{orderItemCollection, integratedPaymentCollection(orderIntegratedPayments)}, typedFields: []typedField{
			{column: "order_number", cast: "bigint", detailPath: "numeroPedido"},
			{column: "status", cast: "bigint", detailPath: "situacao", enum: schemaProperties + "ObterPedidoModelResponse/properties/situacao", lookup: orderStatusCodes.Table},
			orderOriginCodes.field(typedField{column: "origin", cast: "bigint", detailPath: orderOriginPath}),
			{column: "total_amount", cast: "numeric", detailPath: "valorTotalPedido", listPath: "valor"},
			{column: "order_date", detailPath: "data", listPath: "dataCriacao", transform: orderCalendarDate},
			{column: "ecommerce_order_number", detailPath: "ecommerce,numeroPedidoEcommerce"},
			freightPayerCodes.textField(typedField{column: "freight_payer", detailPath: "transportador,fretePorConta", enum: schemaProperties + "TransportadorResponseModel/properties/fretePorConta"}),
			{column: "tracking_code", detailPath: "transportador,codigoRastreamento"},
			{column: "tracking_url", detailPath: "transportador,urlRastreamento"},
		}, ListOperation: ListOrders, UpdateFilter: updateFilter, UpdateLayout: time.DateOnly,
		DecodePage: pageDecoder(orderFields), StorePage: StoreOrderPage, listReferencePaths: orderDoc.listPaths(), MarkerOperation: GetOrderMarkers, StoreMarkers: StoreMarkers,
		Detail: DetailPolicy{Operation: GetOrder, PendingPredicate: "(detail_pending OR items_pending)",
			PendingDate: "order_date", MissingFields: ",markers_present=CASE WHEN markers_revision>$4 THEN markers_present ELSE false END,items_checked_at=NULL,items_revision=NULL,items_pending=false", MissingGuard: " AND write_revision <= $4",
			Dependencies: OrderDependencies, Store: StoreOrderDetail},
		Relations: orderDoc.relations(),
	}
}

func orderItemSpec() ResourceSpec {
	return ResourceSpec{Resource: orderItems, Parent: Orders, typedFields: append(orderItemFields, typedField{column: "total_amount"}), Relations: []ResourceRelation{{"order_id", Orders}, {"product_id", Products}, {"service_id", Services}}}
}
