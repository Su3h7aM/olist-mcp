package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type reference struct {
	column, resource string
	// value is the decoded reference: its presence decides whether a store
	// assigns the foreign key, and only the decoder builds one.
	value decoded.Reference
}

// orderListReferences are the references that the order list response carries.
var orderListReferences = []payloadRelation{
	{ResourceRelation{"contact_id", Contacts}, "cliente", true},
	{ResourceRelation{"carrier_contact_id", Contacts}, "transportador", true},
	{ResourceRelation{"seller_id", sellers}, "vendedor", true},
	{ResourceRelation{"ecommerce_channel_id", ecommerce}, "ecommerce", true},
}

func orderReferences(f fields, detail bool) ([]reference, error) {
	refs := make([]reference, 0, len(orderListReferences)+11)
	add := func(column, resource string, raw json.RawMessage) error {
		ref, err := referenceOf(column, resource, raw)
		if err != nil {
			return err
		}
		refs = append(refs, ref)
		return nil
	}
	for _, ref := range orderListReferences {
		// A list item can carry a partial summary without an identity, which
		// names no row and keeps the stored key (decoded.Optional).
		value, err := olistReferenceOptional(f[ref.path])
		if err != nil {
			return nil, err
		}
		refs = append(refs, reference{column: ref.Column, resource: ref.Target.Name, value: value})
	}
	if !detail {
		return refs, nil
	}
	freight, payment := f.nested("transportador"), f.nested("pagamento")
	// The invoice arrives as a record or as a bare ID, and a present 0 is an
	// explicit unset reference that clears the stored one.
	invoice, err := olistReference(f["notaFiscal"])
	if err != nil {
		return nil, err
	}
	if invoice.ID() <= 0 {
		bare, err := olistReference(f["idNotaFiscal"])
		if err != nil {
			return nil, err
		}
		if bare.Present() {
			invoice = bare
		}
	}
	for _, pair := range []struct {
		column, resource string
		raw              json.RawMessage
	}{
		{"deposit_id", deposits.Name, f["deposito"]},
		{"shipping_method_id", shippingMethods.Name, freight["formaEnvio"]},
		{"freight_method_id", freightMethods.Name, freight["formaFrete"]},
		{"price_list_id", priceLists.Name, f["listaPreco"]},
		{"transaction_type_id", transactionTypes.Name, f["naturezaOperacao"]},
		{"intermediary_id", intermediaries.Name, f["intermediador"]},
		{"payment_form_id", PaymentForms.Name, payment["formaRecebimento"]},
		{"payment_channel_id", paymentChannels.Name, payment["meioPagamento"]},
		{"revenue_expense_category_id", revenueExpenseCategories.Name, payment["categoria"]},
	} {
		if err := add(pair.column, pair.resource, pair.raw); err != nil {
			return nil, err
		}
	}
	return append(refs, reference{column: "invoice_id", resource: invoices.Name, value: invoice}), nil
}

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
func OrderDependencies(body []byte) ([]Dependency, error) {
	f, _, err := orderFields(body)
	if err != nil {
		return nil, err
	}
	var deps []Dependency
	seen := make(map[Dependency]bool)
	add := func(resource string, raw json.RawMessage) {
		value, err := olistReference(raw)
		if err != nil {
			return
		}
		dep := Dependency{resource, value.ID()}
		if dep.ID > 0 && !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	references, err := orderReferences(f, true)
	if err != nil {
		return nil, err
	}
	for _, ref := range references {
		add(ref.resource, ref.value.Body())
	}
	items, err := f.collection("itens")
	if err != nil {
		return nil, err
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
		return nil, err
	}
	for _, row := range rows {
		var entry fields
		if json.Unmarshal(row, &entry) != nil {
			return nil, telemetry.NewCause("invalid order installments")
		}
		add(PaymentForms.Name, entry["formaRecebimento"])
		add(paymentChannels.Name, entry["meioPagamento"])
	}
	return deps, nil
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
