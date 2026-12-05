package replica

import (
	"context"
	"encoding/json"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Products and services share one Olist ID space. Olist also returns a service
// on the /produtos routes, and its service detail route returns ordinary
// products. The replica keeps each record in one table. Only the services list
// and an item of type S establish that a record is a service.

const (
	ListServices = "ListarServicosAction"
	GetService   = "ObterServicoAction"

	// itemServiceType is the type of a service in an item object, where P is a
	// product. The type S of a product record means Simples and is never read
	// for this rule.
	itemServiceType = "S"
)

// HasNoServices is true for the account $1 when the replica can hold its whole
// product list: sweep publication counts and positions product rows, but a
// service has no product row. The service list item has a different shape.
const HasNoServices = "NOT EXISTS (SELECT FROM replica.services WHERE account_id=$1)"

// HoldsWholeList reports whether the stored rows can publish the list of r.
func (r Resource) HoldsWholeList(ctx context.Context, tx Tx, account string) (bool, error) {
	if r != Products {
		return true, nil
	}
	var whole bool
	err := tx.QueryRow(ctx, "SELECT "+HasNoServices, account).Scan(&whole)
	return whole, err
}

func isService(ctx context.Context, tx Tx, account string, id int64) (bool, error) {
	var found bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.services WHERE account_id=$1 AND olist_id=$2)`,
		account, id).Scan(&found)
	return found, err
}

// moveToService moves the product row of a stored service, with every link to
// it, to the service.
func moveToService(ctx context.Context, tx Tx, account string, id int64) error {
	_, err := tx.Exec(ctx, `SELECT replica.move_product_to_service($1,$2)`, account, id)
	return err
}

// storeServicePage saves a page of the services list, which establishes that
// its records are services.
func storeServicePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return Services.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID,
		func(ctx context.Context, tx Tx, account string, id, _ int64, _ []byte) error {
			return moveToService(ctx, tx, account, id)
		})
}

// storeServiceDetail updates a known service only. The detail route also
// answers an ordinary product, so a detail cannot add a service.
func storeServiceDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	known, err := isService(ctx, tx, account, id)
	if err != nil || !known {
		return err
	}
	return Services.StoreReferenceDetail(ctx, tx, account, id, revision, body)
}

// catalogueColumns are the link columns of a row that names a catalogue record.
var catalogueColumns = []string{"product_id", "service_id"}

// catalogueLink is the local key of the record that a row names. At most one
// key is set.
type catalogueLink struct{ product, service *int64 }

func (l catalogueLink) empty() bool { return l.product == nil && l.service == nil }

// keys returns the values in the order of catalogueColumns.
func (l catalogueLink) keys() []*int64 { return []*int64{l.product, l.service} }

// itemType reads the type of an item object or of the record that it embeds.
func itemType(body []byte) string {
	var item struct {
		Type string `json:"tipo"`
	}
	_ = json.Unmarshal(body, &item)
	return item.Type
}

// storeCatalogueReference keeps the product or the service that one row names,
// and creates its reference row when the record is not replicated yet. kind is
// the item type, or empty when the payload has none. A known service stays a
// service, whatever the type says.
func storeCatalogueReference(ctx context.Context, tx Tx, account string, revision int64, value decoded.Reference, kind string) (catalogueLink, error) {
	var link catalogueLink
	var err error
	if value.ID() <= 0 {
		link.product, err = StoreReference(ctx, tx, account, Products.Name, revision, value, false)
		return link, err
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return link, err
	}
	if kind != itemServiceType {
		if kind == "P" && itemType(value.Body()) == kind {
			var item fields
			if err := json.Unmarshal(value.Body(), &item); err != nil {
				return link, err
			}
			delete(item, "tipo")
			body, err := json.Marshal(item)
			if err != nil {
				return link, err
			}
			value, err = decoded.ReferenceOf(body)
			if err != nil {
				return link, err
			}
		}
		// The product store returns no row for a known service.
		link.product, err = StoreReference(ctx, tx, account, Products.Name, revision, value, false)
		if err != nil || link.product != nil {
			return link, err
		}
	}
	link.service, err = StoreReference(ctx, tx, account, Services.Name, revision, value, false)
	if err == nil && link.service == nil {
		err = telemetry.NewCause("unknown catalogue reference")
	}
	if err != nil {
		return link, err
	}
	return link, moveToService(ctx, tx, account, value.ID())
}

// catalogueAssignment keeps both keys when the observation omits its field, and
// replaces both together when it carries it.
func catalogueAssignment(alias, payload string, path ...string) string {
	return referenceAssignment(alias, catalogueColumns[0], payload, path...) + "," +
		referenceAssignment(alias, catalogueColumns[1], payload, path...)
}

// catalogueObserved is catalogueAssignment for a writer that passes the
// presence of the reference as a parameter.
func catalogueObserved(alias, present string) string {
	assignment := func(column string) string {
		return column + "=CASE WHEN " + present + " THEN excluded." + column + " ELSE " + alias + "." + column + " END"
	}
	return assignment(catalogueColumns[0]) + "," + assignment(catalogueColumns[1])
}

// catalogueDependency adds the product detail that an item needs. An item of
// type S names a service, whose detail the services sync loads.
func catalogueDependency(add func(string, json.RawMessage), product json.RawMessage) {
	if itemType(product) != itemServiceType {
		add(Products.Name, product)
	}
}
