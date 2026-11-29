package sync

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/jackc/pgx/v5"
)

func recordPage(ctx context.Context, tx pgx.Tx, account string, revision int64, params url.Values, body []byte, resource replica.Resource,
	decode func([]byte, int64, int64) (replica.ListPage, error), store func(context.Context, replica.Tx, string, replica.ListPage, int64, int64, bool) error) error {
	limit, offset := int64(PageSize), int64(0)
	for name, dst := range map[string]*int64{"limit": &limit, "offset": &offset} {
		if raw := params[name]; len(raw) != 0 {
			value, err := strconv.ParseInt(raw[0], 10, 64)
			if len(raw) != 1 || err != nil {
				return nil
			}
			*dst = value
		}
	}
	if limit < 1 || limit > PageSize || offset < 0 {
		return nil
	}
	page, err := decode(body, limit, offset)
	if err != nil {
		return err
	}
	// Only an unfiltered, complete response can establish the default ordering.
	var scan int64
	if offset == 0 && page.Page.Total <= limit && len(params) == pagingParameters(params) {
		started, err := resource.StartSweep(ctx, tx, account, revision, false)
		if err != nil {
			return err
		}
		if started {
			scan = revision
		}
	}
	if err := store(ctx, tx, account, page, revision, scan, false); err != nil {
		return err
	}
	if scan != 0 {
		if err := resource.CompleteSweep(ctx, tx, account, scan, page.Page.Total, false); err != nil {
			return err
		}
		return resource.ObserveList(ctx, tx, account, time.Now().UTC())
	}
	return nil
}

func pagingParameters(params url.Values) int {
	count := 0
	for _, name := range []string{"limit", "offset"} {
		if params.Has(name) {
			count++
		}
	}
	return count
}
