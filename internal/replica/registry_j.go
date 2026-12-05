package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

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
	{column: "code", detailPath: "codigo"},
	{column: "price", detailPath: "preco", cast: "numeric", money: true},
	{column: "promotional_price", detailPath: "precoPromocional", cast: "numeric", money: true},
}

var orderInstallmentTypedFields = []typedField{
	{column: "days", detailPath: "dias", cast: "bigint"},
	{column: "date", detailPath: "data", cast: "date"},
	{column: "amount", detailPath: "valor", cast: "numeric", money: true},
	{column: "notes", detailPath: "observacoes"},
	{column: "external_id", detailPath: "transacao,idExterno"},
	{column: "external_payment_id", detailPath: "transacao,idPagamentoExterno"},
}

func parityGroupJ() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: priceLists, Reference: true, typedFields: priceListTypedFields,
			ListOperation: ListPriceLists, DecodePage: DecodePriceListPage, StorePage: priceLists.storeStandaloneReferencePage,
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
// fields, and raw keeps them.
func priceListFields(body []byte) (fields, int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid price list identity")
	}
	return item, item.id("id"), nil
}

// DecodePriceListPage reads the documented paged list of price lists.
func DecodePriceListPage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := priceListFields(item)
		return id, err
	})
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

// linkKey names one reference of an ordinal-keyed child row: the payload
// key that carries the referenced record. The column and the target resource
// come from the registry Relations of the child.
type linkKey struct {
	column, key string
}

// relationTarget returns the resource that the column of a registry relation
// points at.
func relationTarget(spec ResourceSpec, column string) (string, bool) {
	for _, relation := range spec.Relations {
		if relation.Column == column {
			return relation.Target.Name, true
		}
	}
	return "", false
}

// storeOrdinalLinkRow upserts one ordinal-keyed child row from the registry
// data of child: the typed fields become columns through projectFields and
// each reference through referenceAssignment, so an absent field keeps the
// stored value. refs resolves first so the foreign keys can point at them.
func storeOrdinalLinkRow(ctx context.Context, tx Tx, account string, child Resource, conflict string, parentID, ordinal, revision int64, body []byte, keys []linkKey) error {
	spec, ok := ResourceByName(child.Name)
	if !ok || spec.Parent.Name == "" {
		return telemetry.NewCause("child resource is not registered")
	}
	parentColumn, ok := spec.ParentColumn()
	if !ok {
		return telemetry.NewCause("child resource has no registered parent relation")
	}
	resolved := make([]string, len(keys))
	for i, key := range keys {
		var ok bool
		resolved[i], ok = relationTarget(spec, key.column)
		if !ok {
			return telemetry.NewCause("child reference is not a registered relation")
		}
	}
	var entry fields
	if json.Unmarshal(body, &entry) != nil || entry == nil {
		return telemetry.NewCause("invalid child collection entry")
	}
	typed := projectFields(spec.typedFields, true, "c", "raw")
	var columns, values, assignments strings.Builder
	next := 6
	for i, key := range keys {
		linked := []string{key.column}
		if resolved[i] == Products.Name {
			linked = catalogueColumns
		}
		for _, column := range linked {
			columns.WriteString("," + column)
			fmt.Fprintf(&values, ",$%d", next)
			assignments.WriteString("," + referenceAssignment("c", column, "raw", key.key))
			next++
		}
	}
	statement := `INSERT INTO ` + child.Table() + ` AS c
 (account_id,` + parentColumn + `,ordinal,raw,revision,synced_at,missed_scans` + typed.columns + columns.String() + `)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0` + typed.values + values.String() + ` FROM (SELECT $4::jsonb r) item
 ON CONFLICT ` + conflict + ` DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + typed.assignments + assignments.String() + `
 WHERE replica.observation_is_current(c.revision,excluded.revision,NULL,NULL)`
	args := []any{account, parentID, ordinal, body, revision}
	for i, key := range keys {
		value, err := olistReference(entry[key.key])
		if err != nil {
			return err
		}
		if resolved[i] == Products.Name {
			link, err := storeCatalogueReference(ctx, tx, account, revision, value, "")
			if err != nil {
				return err
			}
			args = append(args, link.product, link.service)
			continue
		}
		target, err := StoreReference(ctx, tx, account, resolved[i], revision, value, false)
		if err != nil {
			return err
		}
		args = append(args, target)
	}
	_, err := tx.Exec(ctx, statement, args...)
	return err
}

var priceListExceptionKeys = []linkKey{{"product_id", "idProduto"}}

var orderInstallmentKeys = []linkKey{
	{"payment_form_id", "formaRecebimento"},
	{"payment_channel_id", "meioPagamento"},
}

// storePriceListExceptionRow upserts one exception, keyed by its position in
// the price list.
func storePriceListExceptionRow(ctx context.Context, tx Tx, account string, priceListID, ordinal, revision int64, body []byte) (bool, error) {
	return true, storeOrdinalLinkRow(ctx, tx, account, priceListExceptions, "(account_id,price_list_id,ordinal)",
		priceListID, ordinal, revision, body, priceListExceptionKeys)
}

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

// storeOrderInstallmentRow upserts one installment, keyed by its position in
// the order.
func storeOrderInstallmentRow(ctx context.Context, tx Tx, account string, orderID, ordinal, revision int64, body []byte) (bool, error) {
	return true, storeOrdinalLinkRow(ctx, tx, account, orderInstallments, "(order_id,ordinal)",
		orderID, ordinal, revision, body, orderInstallmentKeys)
}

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
