package replica

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

var receiptFieldNames = strings.Fields("id data idConta tipo valorPago valorTaxa valorJuro valorDesconto valorAcrescimo")

func decodeReceiptArray(body []byte) (ListPage, error) {
	return decodeResourceArray(body, 0, func(item []byte) (int64, error) {
		_, id, err := receiptFields(item)
		return id, err
	})
}

func receiptFields(body []byte) (fields, int64, error) {
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid receipt identity")
	}
	for name := range f {
		if !slices.Contains(receiptFieldNames, name) {
			return nil, 0, telemetry.NewCause("unknown receipt field")
		}
	}
	return f, f.id("id"), nil
}

func validateReceiptParent(f fields, parentID int64) error {
	raw, exists := f["idConta"]
	if !exists {
		return nil
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || value != strconv.FormatInt(parentID, 10) {
		return telemetry.NewCause("receipt parent does not match its route")
	}
	return nil
}

func (r Resource) storeReceiptDetail(ctx context.Context, tx Tx, account string, parentID, revision int64, body []byte) error {
	return r.storeReceiptCollection(ctx, tx, account, parentID, 0, revision, body)
}

func (r Resource) storeReceiptChild(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64, body []byte) error {
	return r.storeReceiptCollection(ctx, tx, account, parentID, parentRevision, revision, body)
}

func (r Resource) storeReceiptCollection(ctx context.Context, tx Tx, account string, upstreamID, parentRevision, revision int64, body []byte) error {
	page, err := decodeReceiptArray(body)
	if err != nil {
		return err
	}
	return r.storeChildPage(ctx, tx, account, upstreamID, parentRevision, revision, page, true, childCollection{
		detail:      true,
		parentCheck: "receipts",
		identify: func(item []byte) (fields, int64, error) {
			f, id, err := receiptFields(item)
			if err != nil {
				return nil, 0, err
			}
			return f, id, validateReceiptParent(f, upstreamID)
		},
	})
}
