package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// decodeReceiptCollection reads the receipts of one bill and reports whether the
// response proves that it holds the whole collection. Only an array proves it,
// empty or not: a null collection is no observation. A response that carries
// pagination and does not prove it (a non-zero offset, or no total, or a total
// that disagrees with the records) is a page of a collection that this reader
// cannot complete, so its rows are stored but never reconciled: two pages would
// otherwise tombstone valid receipts.
func decodeReceiptCollection(body []byte) (page ListPage, whole bool, err error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		// A null route body is no observation: it stores and reconciles nothing.
		return page, false, nil
	}
	if trimmed[0] == '[' {
		rows, err := collectionOf(trimmed, nil)
		if err != nil {
			return page, false, telemetry.NewCause("invalid receipt collection")
		}
		page.Items, page.Page.Total = rows.Rows(), int64(len(rows.Rows()))
		return page, true, validateListIDs(rows.Rows(), receiptID)
	}
	var shape map[string]json.RawMessage
	if json.Unmarshal(body, &shape) != nil || shape == nil {
		return page, false, telemetry.NewCause("invalid receipt collection")
	}
	rows, err := collectionOf(shape["itens"], shape["paginacao"])
	if err != nil {
		return page, false, telemetry.NewCause("invalid receipt collection items")
	}
	if !rows.Present() {
		// A null or absent collection is not an empty one: it proves nothing.
		return page, false, nil
	}
	page.Items, page.Page.Total = rows.Rows(), int64(len(rows.Rows()))
	return page, rows.Whole(), validateListIDs(rows.Rows(), receiptID)
}

func receiptID(body []byte) (int64, error) {
	_, id, err := receiptFields(body)
	return id, err
}

// receiptFields reads one receipt. It checks the identity, not the key set: raw
// keeps a key that the contract does not list (0109 rule 1).
func receiptFields(body []byte) (fields, int64, error) {
	return decodeIdentified(body, telemetry.NewCause("invalid receipt identity"))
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
	page, whole, err := decodeReceiptCollection(body)
	if err != nil {
		return err
	}
	return r.storeChildPage(ctx, tx, account, upstreamID, parentRevision, revision, page, whole, childCollection{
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
