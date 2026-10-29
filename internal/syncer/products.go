// Package syncer copies Olist data into the local mirror.
package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/su3h7am/olist-mcp/internal/store"
)

type Reader interface {
	Get(context.Context, string, url.Values) (json.RawMessage, error)
}
type Writer interface {
	Put(context.Context, store.Record) error
}
type Progress struct {
	Pages   int
	Records int
	// Skipped counts records a resumed backfill already held.
	Skipped int
	// Total is the number of matching records Olist reported for the list.
	Total int
}

// Products copies product detail records for one account. An interrupted run can
// safely be restarted; completion does not imply deletion reconciliation.
func Products(ctx context.Context, api Reader, db Writer, account string, opts ...Option) (Progress, error) {
	var progress Progress
	o := newOptions(opts)
	if account == "" || api == nil || db == nil {
		return progress, errors.New("account, API and store are required")
	}
	const limit = 100
	for offset := 0; ; offset += limit {
		raw, err := api.Get(ctx, "/produtos", withChangedSince(url.Values{"limit": {"100"}, "offset": {strconv.Itoa(offset)}}, "dataAlteracao", o.since))
		if err != nil {
			return progress, err
		}
		var page struct {
			Items      []json.RawMessage `json:"itens"`
			Pagination *struct {
				Limit  int `json:"limit"`
				Offset int `json:"offset"`
				Total  int `json:"total"`
			} `json:"paginacao"`
		}
		if err = json.Unmarshal(raw, &page); err != nil || page.Pagination == nil || page.Items == nil {
			return progress, errors.New("invalid product list response")
		}
		p := page.Pagination
		progress.Total = p.Total
		if p.Offset != offset || p.Limit != limit || p.Total < offset || len(page.Items) > limit || len(page.Items) > p.Total-offset || (len(page.Items) < limit && offset+len(page.Items) < p.Total) {
			return progress, errors.New("invalid product pagination")
		}
		for _, item := range page.Items {
			var v struct {
				ID json.Number `json:"id"`
			}
			if err = json.Unmarshal(item, &v); err != nil {
				return progress, errors.New("invalid product ID")
			}
			id, err := strconv.ParseInt(v.ID.String(), 10, 64)
			if err != nil || id <= 0 {
				return progress, errors.New("invalid product ID")
			}
			if o.stored(ctx, db, account, "produtos", id) {
				progress.Skipped++
				o.report(progress)
				continue
			}
			detail, err := api.Get(ctx, fmt.Sprintf("/produtos/%d", id), nil)
			if err != nil {
				return progress, err
			}
			var body struct {
				ID json.Number `json:"id"`
			}
			if err = json.Unmarshal(detail, &body); err != nil || body.ID.String() != strconv.FormatInt(id, 10) {
				return progress, errors.New("product detail ID mismatch or missing")
			}
			if err = db.Put(ctx, store.Record{AccountID: account, Resource: "produtos", RemoteID: strconv.FormatInt(id, 10), Payload: detail, ObservedAt: time.Now().UTC()}); err != nil {
				return progress, err
			}
			progress.Records++
			o.report(progress)
		}
		progress.Pages++
		progress.Total = p.Total
		o.report(progress)
		next := offset + len(page.Items)
		if next >= p.Total {
			return progress, nil
		}
		if len(page.Items) != limit {
			return progress, errors.New("incomplete product page")
		}
	}
}
