package replicasync

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

// engineChildName is the sync_progress key for one parent of a child
// endpoint, for example "product_costs:405106912".
func engineChildName(childName string, parentID int64) string {
	return childName + ":" + strconv.FormatInt(parentID, 10)
}

// engineChildEventMessage tags child page events with their parent.
func engineChildEventMessage(parentID int64) string {
	return fmt.Sprintf(`{"parent_id":%d}`, parentID)
}

// engineIsNotFound reports a 404 through the Olist error type.
func engineIsNotFound(fetchErr error) bool {
	var httpErr *olist.HTTPError
	return errors.As(fetchErr, &httpErr) && httpErr.StatusCode == http.StatusNotFound
}

// RunChildPass refreshes children for parent IDs written by the current pass.
func (engine *Engine) RunChildPass(ctx context.Context, endpoint Endpoint, parentIDs []int64) error {
	if endpoint.Child == nil || endpoint.Mode != ModeChild {
		return fmt.Errorf("replicasync: endpoint %s is not a child", endpoint.Name)
	}
	for _, id := range parentIDs {
		if err := engine.runChildParentPass(ctx, endpoint, id); err != nil {
			return err
		}
	}
	return nil
}

func (engine *Engine) runChildParentPass(ctx context.Context, endpoint Endpoint, parentID int64) error {
	concrete := endpoint
	concrete.Name = engineChildName(endpoint.Name, parentID)
	concrete.Path = strings.ReplaceAll(endpoint.Child.PathTemplate, "{id}", strconv.FormatInt(parentID, 10))
	concrete.Write = childrenWriter(endpoint.Name, parentID)
	if err := progressMarkRunning(ctx, engine.engineDB, engine.engineAccount, concrete, timestamp.Format(engine.engineClock())); err != nil {
		return err
	}
	limit := enginePageLimit(endpoint)
	baseOffset := engineFilterBaseOffset(endpoint)
	var rowsDone int64
	var pageOffset int64
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		query := engineCloneFilter(endpoint.Filter)
		if endpoint.Paged {
			query.Set("limit", strconv.FormatInt(limit, 10))
			query.Set("offset", strconv.FormatInt(baseOffset+pageOffset, 10))
		}
		pageStart := engine.engineClock()
		body, fetchErr := engine.engineSource.Get(ctx, concrete.Path, query)
		if fetchErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if engineIsNotFound(fetchErr) {
				return progressMarkDone(engine.bookkeepingContext(ctx), engine.engineDB, engine.engineAccount, concrete, rowsDone, 0, timestamp.Format(engine.engineClock()))
			}
			return engine.failEndpoint(ctx, concrete, rowsDone, 1, pageStart, fetchErr)
		}
		items, _, parseErr := engineExtractItems(body, endpoint.Items)
		if parseErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return engine.failEndpoint(ctx, concrete, rowsDone, 1, pageStart, parseErr)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		writeResult, writeErr := concrete.Write(ctx, engine.engineDB, engine.engineAccount, body, engine.engineClock())
		if writeErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return engine.failEndpoint(ctx, concrete, rowsDone, 1, pageStart, writeErr)
		}
		fetched := int64(len(items))
		rowsDone += fetched
		bookkeeping := engine.bookkeepingContext(ctx)
		nowText := timestamp.Format(engine.engineClock())
		if err := progressCheckpoint(bookkeeping, engine.engineDB, engine.engineAccount, concrete, rowsDone, 0, nowText); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		durationMs := engine.engineClock().Sub(pageStart).Milliseconds()
		if err := progressWriteEvent(bookkeeping, engine.engineDB, engine.engineAccount, concrete.Name, progressPageKind, fetched, fetched, int64(len(writeResult.Skipped)), 0, 1, durationMs, engineChildEventMessage(parentID), nowText); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if !endpoint.Paged || fetched < limit {
			if err := progressMarkDone(bookkeeping, engine.engineDB, engine.engineAccount, concrete, rowsDone, 0, timestamp.Format(engine.engineClock())); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return err
			}
			return nil
		}
		pageOffset += fetched
	}
}
