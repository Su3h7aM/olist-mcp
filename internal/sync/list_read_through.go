package sync

import (
	"context"
	"net/url"
	"strconv"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/jackc/pgx/v5"
)

func recordPage(ctx context.Context, tx pgx.Tx, account string, revision int64, params url.Values, body []byte, spec replica.ResourceSpec, route replica.ListRoute) error {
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
	page, err := spec.DecodePage(body, limit, offset)
	if err != nil {
		return err
	}
	// A complete page publishes only the route that returned it.
	var scan int64
	complete := spec.PartitionFilter == "" && offset == 0 && (spec.Unpaginated || !page.TotalUnknown && page.Page.Total <= limit) && len(params) == pagingParameters(params)
	if complete {
		if complete, err = spec.HoldsWholeList(ctx, tx, account); err != nil {
			return err
		}
	}
	if complete {
		started, err := spec.StartReadSweep(ctx, tx, account, revision, route)
		if err != nil {
			return err
		}
		if started {
			scan = revision
		}
	}
	store := spec.StorePage
	if route == replica.AlternateRoute {
		store = spec.StoreAlternatePage
	}
	if err := store(ctx, tx, account, page, revision, scan, false); err != nil {
		return err
	}
	if scan != 0 {
		if err := spec.CompleteRouteSweep(ctx, tx, account, scan, page.Page.Total, route); err != nil {
			return err
		}
		if route == replica.AlternateRoute {
			return nil
		}
		return spec.ObserveList(ctx, tx, account, nil)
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
