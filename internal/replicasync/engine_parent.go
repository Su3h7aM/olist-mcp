package replicasync

import (
	"context"
	"encoding/json"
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
		if endpoint.Name == "shipment_labels" || endpoint.Name == "invoice_item_detail" || endpoint.Name == "crm_action_detail" {
			if err := engine.runNestedChildren(ctx, endpoint, id); err != nil {
				return err
			}
			continue
		}
		if err := engine.runChildParentPass(ctx, endpoint, id); err != nil {
			return err
		}
	}
	return nil
}

func (engine *Engine) runNestedChildren(ctx context.Context, endpoint Endpoint, groupID int64) error {
	query := `SELECT expedition_id FROM shipment_items WHERE account_id=? AND group_id=? ORDER BY expedition_id`
	if endpoint.Name == "invoice_item_detail" {
		query = `SELECT item_id FROM invoice_items WHERE account_id=? AND invoice_id=? ORDER BY item_id`
	}
	if endpoint.Name == "crm_action_detail" {
		query = `SELECT action_id FROM crm_actions WHERE account_id=? AND case_id=? ORDER BY action_id`
	}
	rows, err := engine.engineDB.QueryContext(ctx, query, engine.engineAccount, groupID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		concrete := endpoint
		concrete.Name = endpoint.Name + ":" + strconv.FormatInt(id, 10)
		child := *endpoint.Child
		child.PathTemplate = strings.ReplaceAll(child.PathTemplate, "{nested}", strconv.FormatInt(id, 10))
		concrete.Child = &child
		if err := engine.runChildParentPass(ctx, concrete, groupID); err != nil {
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
	seenPersons := make(map[int64]struct{})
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
		var items []json.RawMessage
		var parseErr error
		if endpoint.Single {
			if !json.Valid(body) {
				parseErr = fmt.Errorf("replicasync: invalid single child response")
			} else {
				items = []json.RawMessage{body}
			}
		} else {
			items, _, parseErr = engineExtractItems(body, endpoint.Items)
		}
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
		if endpoint.Name == "contact_persons" {
			for _, item := range items {
				var person struct {
					ID int64 `json:"id"`
				}
				if err := json.Unmarshal(item, &person); err != nil || person.ID <= 0 {
					return engine.failEndpoint(ctx, concrete, rowsDone, 1, pageStart, fmt.Errorf("replicasync: invalid contact person id"))
				}
				seenPersons[person.ID] = struct{}{}
			}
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
			if endpoint.Name == "contact_persons" {
				if err := engine.removeMissingPersons(ctx, parentID, seenPersons); err != nil {
					return engine.failEndpoint(ctx, concrete, rowsDone, 1, pageStart, err)
				}
			}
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

func (engine *Engine) removeMissingPersons(ctx context.Context, parentID int64, seen map[int64]struct{}) error {
	tx, err := engine.engineDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT person_id FROM contact_persons WHERE account_id=? AND contact_id=?`, engine.engineAccount, parentID)
	if err != nil {
		return err
	}
	var missing []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if _, ok := seen[id]; !ok {
			missing = append(missing, id)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range missing {
		if _, err := tx.ExecContext(ctx, `DELETE FROM contact_persons WHERE account_id=? AND contact_id=? AND person_id=?`, engine.engineAccount, parentID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
