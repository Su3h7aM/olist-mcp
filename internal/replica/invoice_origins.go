package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

type invoiceOrigin struct {
	ResourceRelation
	kind  string
	store func(context.Context, Tx, string, Resource, int64, decoded.Reference) (*int64, error)
}

const invoiceOriginScope = schemaProperties + "NotaFiscalOrigemModelResponse/properties/tipo"

func storeInvoiceReference(ctx context.Context, tx Tx, account string, resource Resource, revision int64, value decoded.Reference) (*int64, error) {
	return StoreReference(ctx, tx, account, resource.Name, revision, value, false)
}

var invoiceOrigins = []invoiceOrigin{
	{ResourceRelation{"origin_order_id", Orders}, "sale", storeDocumentReference},
	{ResourceRelation{"origin_purchase_order_id", PurchaseOrders}, "purchase_order", storeDocumentReference},
	{ResourceRelation{"origin_invoice_id", invoices}, "invoice", storeInvoiceReference},
	{ResourceRelation{"origin_service_order_id", ServiceOrders}, "service_order", storeDocumentReference},
}

// invoiceOriginValues replaces the complete origin when it is observed.
func invoiceOriginValues(raw json.RawMessage, kind, id *string) (*string, *string, error) {
	if raw == nil {
		return kind, id, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil, nil
	}
	kind, id = nil, nil
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, nil, telemetry.NewCause("invalid invoice origin")
	}
	for _, field := range []struct {
		key    string
		target **string
	}{{"tipo", &kind}, {"id", &id}} {
		value, present := object[field.key]
		if !present {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			*field.target = nil
			continue
		}
		var text string
		if json.Unmarshal(value, &text) != nil {
			var number json.Number
			if json.Unmarshal(value, &number) != nil {
				return nil, nil, telemetry.NewCause("invalid invoice origin field")
			}
			text = number.String()
		}
		*field.target = &text
	}
	return kind, id, nil
}

func storeInvoiceOrigin(ctx context.Context, tx Tx, account string, parent, invoiceID, revision int64, raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	kind, id, err := invoiceOriginValues(raw, nil, nil)
	if err != nil {
		return err
	}
	var slug *string
	if kind != nil {
		if value, ok := vocabulary.English(vocabulary.Enum, invoiceOriginScope, *kind); ok {
			slug = &value
		}
	}
	var targets [4]*int64
	if slug != nil && id != nil {
		parsed, parseErr := strconv.ParseInt(strings.TrimSpace(*id), 10, 64)
		if parseErr == nil && parsed > 0 {
			for i, origin := range invoiceOrigins {
				if *slug != origin.kind || origin.Target == invoices && parsed == invoiceID {
					continue
				}
				value, err := decoded.ReferenceOf([]byte(strconv.FormatInt(parsed, 10)))
				if err != nil {
					return err
				}
				targets[i], err = origin.store(ctx, tx, account, origin.Target, revision, value)
				if err != nil {
					return err
				}
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE replica.invoices SET origin_type_raw=$3,origin_id=$4,
 origin_type=$5,
 origin_order_id=$6,origin_purchase_order_id=$7,origin_invoice_id=$8,origin_service_order_id=$9
 WHERE account_id=$1 AND id=$2
 AND (origin_type_raw,origin_id,origin_type,origin_order_id,origin_purchase_order_id,origin_invoice_id,origin_service_order_id)
 IS DISTINCT FROM ($3::text,$4::text,$5::text,$6::bigint,$7::bigint,$8::bigint,$9::bigint)`, account, parent, kind, id, slug, targets[0], targets[1], targets[2], targets[3])
	return err
}
