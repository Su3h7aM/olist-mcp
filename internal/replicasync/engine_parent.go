package replicasync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

// Parent ids come from the replica tables the parent endpoints already
// populated, so enumerating parents costs no Olist requests: the only GETs
// are the documented child paths, one per parent plus documented pages.
func engineParentTable(parentName string) (string, bool) {
	switch parentName {
	case "products", "stock":
		// WriteStock stores a product stub for every stock row, so the
		// products table enumerates /estoque parents too.
		return "products", true
	case "payables":
		return "payables", true
	case "receivables":
		return "receivables", true
	case "quotes":
		return "quotes", true
	case "service_orders":
		return "service_orders", true
	case "crm_cases":
		return "crm_cases", true
	default:
		return "", false
	}
}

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

// engineParentIDs lists the stored parent ids for one account in id order.
func engineParentIDs(ctx context.Context, database *sql.DB, accountID string, parentName string) ([]int64, error) {
	table, known := engineParentTable(parentName)
	if !known {
		return nil, fmt.Errorf("replicasync: unknown child parent %q", parentName)
	}
	// The table comes from the closed switch above, never from endpoint input.
	rows, err := database.QueryContext(ctx, "SELECT id FROM "+table+" WHERE account_id = ? ORDER BY id", accountID)
	if err != nil {
		return nil, fmt.Errorf("replicasync: list %s parents: %w", parentName, err)
	}
	defer rows.Close()
	var parentIDs []int64
	for rows.Next() {
		var parentID int64
		if err := rows.Scan(&parentID); err != nil {
			return nil, fmt.Errorf("replicasync: list %s parents: %w", parentName, err)
		}
		parentIDs = append(parentIDs, parentID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("replicasync: list %s parents: %w", parentName, err)
	}
	return parentIDs, nil
}

// runChild runs a per-parent endpoint once per stored parent, continuing
// past per-parent failures and reporting the first one.
func (engine *Engine) runChild(ctx context.Context, endpoint Endpoint) error {
	child := endpoint.Child
	if child.Parent == "" || !strings.Contains(child.PathTemplate, "{id}") {
		return fmt.Errorf("replicasync: endpoint %s child reference invalid", endpoint.Name)
	}
	parentIDs, err := engineParentIDs(ctx, engine.engineDB, engine.engineAccount, child.Parent)
	if err != nil {
		return err
	}
	var firstErr error
	for _, parentID := range parentIDs {
		if ctx.Err() != nil {
			break
		}
		if err := engine.runChildParent(ctx, endpoint, parentID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if ctx.Err() != nil && firstErr == nil {
		firstErr = ctx.Err()
	}
	return firstErr
}

// runChildParent fetches every page of one parent's child path and writes
// each page through the bound Writer. A restart skips parents already done;
// each parent is atomic, so an interrupted parent replays idempotent writes.
// A 404 or an empty child list records no error and counts as done.
func (engine *Engine) runChildParent(ctx context.Context, endpoint Endpoint, parentID int64) error {
	concrete := endpoint
	concrete.Name = engineChildName(endpoint.Name, parentID)
	concrete.Path = strings.ReplaceAll(endpoint.Child.PathTemplate, "{id}", strconv.FormatInt(parentID, 10))
	concrete.Write = childrenWriter(endpoint.Name, parentID)
	completed, err := progressStateOf(ctx, engine.engineDB, engine.engineAccount, concrete.Name)
	if err != nil {
		return err
	}
	if completed == "done" {
		return nil
	}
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
