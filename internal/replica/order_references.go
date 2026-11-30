package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type reference struct {
	column, resource string
	body             json.RawMessage
}

var orderListReferences = []payloadRelation{
	{ResourceRelation{"customer_id", Contacts}, "cliente", true},
	{ResourceRelation{"carrier_id", carriers}, "transportador", true},
	{ResourceRelation{"seller_id", sellers}, "vendedor", true},
	{ResourceRelation{"ecommerce_id", ecommerce}, "ecommerce", true},
}

func orderReferences(f fields, detail bool) []reference {
	refs := make([]reference, 0, len(orderListReferences))
	for _, ref := range orderListReferences {
		refs = append(refs, reference{ref.Column, ref.Target.Name, f[ref.path]})
	}
	if !detail {
		return refs
	}
	freight, payment := f.nested("transportador"), f.nested("pagamento")
	invoice := f["notaFiscal"]
	if invoice == nil {
		invoice = f["idNotaFiscal"]
	}
	if id := f.id("idNotaFiscal"); id > 0 && f.nested("notaFiscal").id("id") <= 0 {
		invoice, _ = json.Marshal(map[string]int64{"id": id})
	}
	return append(refs,
		reference{"deposit_id", deposits.Name, f["deposito"]},
		reference{"shipping_method_id", shippingMethods.Name, freight["formaEnvio"]},
		reference{"freight_method_id", freightMethods.Name, freight["formaFrete"]},
		reference{"price_list_id", priceLists.Name, f["listaPreco"]},
		reference{"transaction_type_id", transactionTypes.Name, f["naturezaOperacao"]},
		reference{"intermediary_id", intermediaries.Name, f["intermediador"]},
		reference{"receiving_method_id", receivingMethods.Name, payment["formaRecebimento"]},
		reference{"payment_method_id", paymentMethods.Name, payment["meioPagamento"]},
		reference{"revenue_expense_category_id", revenueExpenseCategories.Name, payment["categoria"]},
		reference{"invoice_id", invoices.Name, invoice},
	)
}

// storeReferences keeps the rows that the columns of a payload name, so that
// the foreign keys can point at them.
func storeReferences(ctx context.Context, tx Tx, account string, references []reference, revision int64) (map[string]*int64, error) {
	refs := make(map[string]*int64)
	for _, ref := range references {
		id, err := StoreReference(ctx, tx, account, ref.resource, revision, ref.body, false)
		if err != nil {
			return nil, err
		}
		refs[ref.column] = id
	}
	return refs, nil
}

// Dependency identifies an upstream resource used by an order.
type Dependency struct {
	Resource string
	ID       int64
}

// OrderDependencies finds referenced rows with standalone detail operations.
func OrderDependencies(body []byte) ([]Dependency, error) {
	f, _, err := orderFields(body, detailFields)
	if err != nil {
		return nil, err
	}
	var deps []Dependency
	seen := make(map[Dependency]bool)
	add := func(resource string, value json.RawMessage) {
		var row fields
		if json.Unmarshal(value, &row) != nil {
			return
		}
		dep := Dependency{resource, row.id("id")}
		if dep.ID > 0 && !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	for _, ref := range orderReferences(f, true) {
		add(ref.resource, ref.body)
	}
	var items []fields
	if data := f["itens"]; data != nil && json.Unmarshal(data, &items) != nil {
		return nil, telemetry.NewCause("invalid order items")
	}
	for _, item := range items {
		add(Products.Name, item["produto"])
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
		add(receivingMethods.Name, entry["formaRecebimento"])
		add(paymentMethods.Name, entry["meioPagamento"])
	}
	return deps, nil
}

// numberedReference reads a reference that the payload writes as a bare Olist
// ID and returns the identity form that StoreReference reads.
func numberedReference(raw json.RawMessage) json.RawMessage {
	var id int64
	if json.Unmarshal(raw, &id) != nil || id <= 0 {
		return nil
	}
	return json.RawMessage(fmt.Sprintf(`{"id":%d}`, id))
}

// ReferenceID extracts the upstream identity from a referenced record.
func ReferenceID(body []byte) int64 {
	var f fields
	_ = json.Unmarshal(body, &f)
	return f.id("id")
}

// ReferenceLoaded reports whether an order dependency has a standalone detail.
func ReferenceLoaded(ctx context.Context, db OrderTx, account string, dep Dependency) (bool, error) {
	spec, ok := ResourceByName(dep.Resource)
	if !ok || !spec.Reference {
		return false, telemetry.NewCause("unknown order reference resource")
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
func StoreReference(ctx context.Context, tx OrderTx, account, resource string, revision int64, body []byte, detail bool) (*int64, error) {
	spec, ok := ResourceByName(resource)
	if !ok || !spec.Reference {
		return nil, telemetry.NewCause("unknown order reference resource")
	}
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		if detail {
			return nil, telemetry.NewCause("invalid order reference")
		}
		return nil, nil
	}
	if detail {
		if err := lockOrders(ctx, tx, account); err != nil {
			return nil, err
		}
	}
	var updated *time.Time
	columns, values, assignments := ",name", ",COALESCE(r->>'nome',r->>'descricao')", ",name=COALESCE(excluded.name,r0.name)"
	if len(spec.typedFields) != 0 {
		// A resource that declares typed fields writes exactly those, and name is
		// one of them: every observation of a reference row carries it.
		typed := projectFields(spec.typedFields, detail, "r0", "raw")
		columns, values, assignments = typed.columns, typed.values, typed.assignments
	}
	guard := ""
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
		columns += ",detail,detail_checked_at"
		values += ",CASE WHEN $5 THEN r END,CASE WHEN $5 THEN statement_timestamp() END"
		assignments += ",detail=excluded.detail,detail_checked_at=CASE WHEN $5 THEN excluded.detail_checked_at ELSE r0.detail_checked_at END,detail_pending=CASE WHEN $5 THEN false ELSE r0.detail_pending END"
	}
	if spec.ListOperation != "" {
		// A standalone list is stronger evidence than an order's embedded summary.
		guard = " AND ($5 OR r0.deleted_at IS NULL AND r0.list_revision IS NULL)"
		assignments += ",missed_scans=CASE WHEN $5 THEN 0 ELSE r0.missed_scans END"
	}
	table := spec.Table()
	var id int64
	var applied bool
	err := tx.QueryRow(ctx, fmt.Sprintf(`INSERT INTO %s AS r0 (account_id,olist_id,raw,revision,detail_loaded,olist_updated_at%s)
 SELECT $1,$2,$3,$4,$5,$6%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 detail_loaded=excluded.detail_loaded,synced_at=excluded.synced_at,deleted_at=NULL,
 olist_updated_at=COALESCE(excluded.olist_updated_at,r0.olist_updated_at)%s
 WHERE (NOT r0.detail_loaded OR excluded.detail_loaded)
 AND replica.observation_is_current(r0.revision, excluded.revision, r0.olist_updated_at, excluded.olist_updated_at)%s
 RETURNING id,revision=$4`, table, columns, values, assignments, guard), account, f.id("id"), body, revision, detail, updated).Scan(&id, &applied)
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
