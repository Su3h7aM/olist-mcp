package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

// Paging rules below come from /tmp/swagger.json: list parameters are
// limit and offset with a default limit of 100 and a default offset of 0
// (for example get_contatos_limit and get_contatos_offset). The swagger
// documents no maximum page size, no stable sort order and no
// inclusive-boundary semantics, so those are UNVERIFIED: the engine asks
// for engineDefaultPageLimit rows, stops when a page comes back short, and
// resumes from the checkpointed offset with idempotent upsert writes.

const (
	// engineDefaultPageLimit is the limit sent when the endpoint Filter
	// names none. Verified: the swagger default on list limit parameters.
	engineDefaultPageLimit = 100
	// engineIncrementalOverlap is the PrecisionInstant margin. One hour is a guess for clock skew.
	// Instant filtering itself is unverified until the first live pass.
	engineIncrementalOverlap = time.Hour
	// The accepted update-filter date format is unverified; check it on the first live pass.
	engineUpdateDateFormat = "2006-01-02 15:04:05"
	// engineUpdateDayFormat is Y-m-d for PrecisionDate filters.
	engineUpdateDayFormat = "2006-01-02"
	// engineErrorBackoff is the wait before retrying an endpoint whose
	// Source call failed without a server-named wait. Engine-local choice;
	// a 429 names its own wait through olist.RetryAfter instead.
	engineErrorBackoff = 5 * time.Minute
	// engineSingleEventMessage marks a single-record event row, which
	// carries no page offset.
	engineSingleEventMessage = `{"single":true}`
)

// Engine fetches Endpoint lists through a Source and writes each item into
// the replica, tracking per-endpoint progress for one account.
type Engine struct {
	engineDB      *sql.DB
	engineAccount string
	engineSource  Source
	engineClock   func() time.Time
}

// NewEngine builds an Engine for one account. A nil clock means time.Now.
func NewEngine(database *sql.DB, accountID string, source Source, clock func() time.Time) (*Engine, error) {
	if database == nil {
		return nil, fmt.Errorf("replicasync: database required")
	}
	if accountID == "" {
		return nil, fmt.Errorf("replicasync: account id required")
	}
	if source == nil {
		return nil, fmt.Errorf("replicasync: source required")
	}
	if clock == nil {
		clock = time.Now
	}
	return &Engine{engineDB: database, engineAccount: accountID, engineSource: source, engineClock: clock}, nil
}

// Run executes every endpoint in Stage order, then Name order, continuing
// past failures and reporting the first one.
func (engine *Engine) Run(ctx context.Context, endpoints []Endpoint) error {
	ordered := make([]Endpoint, len(endpoints))
	copy(ordered, endpoints)
	sort.SliceStable(ordered, func(left int, right int) bool {
		if ordered[left].Stage != ordered[right].Stage {
			return ordered[left].Stage < ordered[right].Stage
		}
		// Per-parent endpoints enumerate rows the parent endpoints stored,
		// so they run after the top-level endpoints of the same stage.
		leftChild := ordered[left].Child != nil
		rightChild := ordered[right].Child != nil
		if leftChild != rightChild {
			return !leftChild
		}
		return ordered[left].Name < ordered[right].Name
	})
	var firstErr error
	for _, endpoint := range ordered {
		if endpoint.Child != nil {
			continue
		}
		if err := engine.RunEndpoint(ctx, endpoint); err != nil && firstErr == nil {
			firstErr = err
		}
		if ctx.Err() != nil && firstErr == nil {
			firstErr = ctx.Err()
		}
	}
	return firstErr
}

// RunEndpoint fetches one endpoint to completion or to its first failure.
func (engine *Engine) RunEndpoint(ctx context.Context, endpoint Endpoint) error {
	if endpoint.Name == "" {
		return fmt.Errorf("replicasync: endpoint name required")
	}
	if endpoint.Path == "" {
		return fmt.Errorf("replicasync: endpoint %s path required", endpoint.Name)
	}
	if endpoint.Write == nil {
		return fmt.Errorf("replicasync: endpoint %s writer required", endpoint.Name)
	}
	if endpoint.Child != nil {
		if endpoint.Detail != nil {
			return fmt.Errorf("replicasync: endpoint %s cannot combine child and detail", endpoint.Name)
		}
		return fmt.Errorf("replicasync: child endpoint %s requires current-cycle parent IDs via RunChildPass", endpoint.Name)
	}
	completed, watermark, started, _, previousRejected, err := progressPass(ctx, engine.engineDB, engine.engineAccount, endpoint.Name)
	if err != nil {
		return err
	}
	// The owner believes endpoints without update filters immutable; this is not verified.
	// In particular, old /contas-pagar status changes may never be observed.
	if completed && !previousRejected && endpoint.UpdatedFilter == "" && started == "" && endpoint.Mode == "" {
		return nil
	}
	resume := started != ""
	if err := progressMarkRunning(ctx, engine.engineDB, engine.engineAccount, endpoint, timestamp.Format(engine.engineClock())); err != nil {
		return err
	}
	if !resume {
		started = timestamp.Format(engine.engineClock())
		if err := progressStartPass(ctx, engine.engineDB, engine.engineAccount, endpoint, started); err != nil {
			return err
		}
	}
	if endpoint.Single {
		if completed && endpoint.Mode == ModeWindow && endpoint.WindowFrom != "" && watermark != "" {
			endpoint.Filter = engineCloneFilter(endpoint.Filter)
			endpoint.Filter.Set(endpoint.WindowFrom, watermark)
			endpoint.Filter.Set(endpoint.WindowTo, engine.engineClock().In(timestamp.Zone).Format(engineUpdateDayFormat))
		}
		err = engine.runSingle(ctx, endpoint)
	} else if completed && endpoint.Mode == ModeWindow && endpoint.DueFrom != "" && watermark != "" {
		for _, phase := range []struct{ from, to string }{{endpoint.WindowFrom, endpoint.WindowTo}, {endpoint.DueFrom, endpoint.DueTo}} {
			part := endpoint
			part.Filter = engineCloneFilter(endpoint.Filter)
			part.Filter.Set(phase.from, watermark)
			part.Filter.Set(phase.to, engine.engineClock().In(timestamp.Zone).Format(engineUpdateDayFormat))
			part.WindowFrom, part.WindowTo = "", ""
			err = engine.runPages(ctx, part, false, "", false, previousRejected)
			if err != nil {
				break
			}
		}
	} else {
		err = engine.runPages(ctx, endpoint, completed, watermark, resume, previousRejected)
	}
	if err != nil {
		return err
	}
	if endpoint.UpdatedFilter != "" || endpoint.Mode == ModeWindow {
		startedTime, parseErr := time.Parse(time.RFC3339, started)
		if parseErr != nil {
			return parseErr
		}
		watermark = engineUpdateWatermark(endpoint, startedTime)
	} else {
		watermark = ""
	}
	return progressFinishPass(engine.bookkeepingContext(ctx), engine.engineDB, engine.engineAccount, endpoint, watermark)
}

// RunParentPass returns IDs of successfully written parent items, even if a later request fails.
func (engine *Engine) RunParentPass(ctx context.Context, endpoint Endpoint, idField string) ([]int64, error) {
	var ids []int64
	seen := make(map[int64]bool)
	write := endpoint.Write
	endpoint.Write = func(ctx context.Context, db *sql.DB, account string, item json.RawMessage, now time.Time) (replicaingest.Result, error) {
		result, err := write(ctx, db, account, item, now)
		if err == nil {
			if text, ok := engineDetailID(item, idField); ok {
				if id, err := strconv.ParseInt(text, 10, 64); err == nil && id > 0 && !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
		return result, err
	}
	err := engine.RunEndpoint(ctx, endpoint)
	return ids, err
}

// RunReconciliation performs an unfiltered window read using separate progress.
func (engine *Engine) RunReconciliation(ctx context.Context, endpoint Endpoint) error {
	if endpoint.Mode != ModeWindow || endpoint.Child != nil {
		return fmt.Errorf("replicasync: endpoint %s is not a window", endpoint.Name)
	}
	endpoint.Filter = engineCloneFilter(endpoint.Filter)
	for _, key := range []string{endpoint.WindowFrom, endpoint.WindowTo, endpoint.DueFrom, endpoint.DueTo} {
		if key != "" {
			endpoint.Filter.Del(key)
		}
	}
	endpoint.Name += ":reconcile"
	endpoint.WindowFrom, endpoint.WindowTo, endpoint.DueFrom, endpoint.DueTo = "", "", "", ""
	return engine.RunEndpoint(ctx, endpoint)
}

// engineUpdateWatermark is the lower bound stored after a clean pass and sent
// on the next incremental pass. The bound is taken from pass_started_at, so a
// resumed pass keeps the day or hour of the original start.
// PrecisionDate: the America/Sao_Paulo calendar date of that start, minus one
// full day, as Y-m-d. A pass that starts on the 28th stores the 27th.
// PrecisionInstant: that start minus one hour, in the instant layout.
// Missing precision with an update filter is PrecisionDate.
func engineUpdateWatermark(endpoint Endpoint, started time.Time) string {
	local := started.In(timestamp.Zone)
	if endpoint.UpdatePrecision == PrecisionInstant {
		return local.Add(-engineIncrementalOverlap).Format(engineUpdateDateFormat)
	}
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, timestamp.Zone)
	return day.AddDate(0, 0, -1).Format(engineUpdateDayFormat)
}

// runSingle writes a one-object body as a single item with no paging.
func (engine *Engine) runSingle(ctx context.Context, endpoint Endpoint) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	rowsDone, err := progressRowsDone(ctx, engine.engineDB, engine.engineAccount, endpoint.Name)
	if err != nil {
		return err
	}
	query := engineCloneFilter(endpoint.Filter)
	pageStart := engine.engineClock()
	body, fetchErr := engine.engineSource.Get(ctx, endpoint.Path, query)
	if fetchErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return engine.failEndpoint(ctx, endpoint, rowsDone, 1, pageStart, fetchErr)
	}
	var newCategoryItems []json.RawMessage
	if endpoint.Mode == ModeDimension && endpoint.Name == "categories" {
		var categoryErr error
		newCategoryItems, categoryErr = engine.newCategories(ctx, endpoint, body)
		if categoryErr != nil {
			return engine.failEndpoint(ctx, endpoint, rowsDone, 1, pageStart, categoryErr)
		}
	}
	var writtenDelta, stubbedDelta, rejectedDelta int64
	writeResult, writeErr := endpoint.Write(ctx, engine.engineDB, engine.engineAccount, body, engine.engineClock())
	if writeErr != nil {
		rejectedDelta = 1
	} else {
		writtenDelta = 1
		stubbedDelta = int64(len(writeResult.Skipped))
	}
	requests := int64(1)
	if writeErr == nil && endpoint.Detail != nil && endpoint.Mode != ModeDimension {
		detailWritten, detailStubbed, detailRejected, stopErr := engine.writeDetail(ctx, body, endpoint.Detail, &requests)
		if stopErr != nil {
			return engine.failEndpoint(ctx, endpoint, rowsDone+writtenDelta, requests, pageStart, stopErr)
		}
		writtenDelta += detailWritten
		stubbedDelta += detailStubbed
		rejectedDelta += detailRejected
	}
	if writeErr == nil && endpoint.Mode == ModeDimension && endpoint.Detail != nil {
		for _, item := range newCategoryItems {
			dw, ds, dr, stopErr := engine.writeDetail(ctx, item, endpoint.Detail, &requests)
			if stopErr != nil {
				return engine.failEndpoint(ctx, endpoint, rowsDone+writtenDelta, requests, pageStart, stopErr)
			}
			if dr > 0 {
				return engine.failEndpoint(ctx, endpoint, rowsDone, requests, pageStart, fmt.Errorf("replicasync: dimension detail rejected"))
			}
			writtenDelta += dw
			stubbedDelta += ds
			rejectedDelta += dr
		}
	}
	if rejectedDelta > 0 {
		if err := progressReject(ctx, engine.engineDB, engine.engineAccount, endpoint.Name); err != nil {
			return err
		}
	}
	nowText := timestamp.Format(engine.engineClock())
	durationMs := engine.engineClock().Sub(pageStart).Milliseconds()
	bookkeeping := engine.bookkeepingContext(ctx)
	rowsDone += writtenDelta
	if err := progressCheckpoint(bookkeeping, engine.engineDB, engine.engineAccount, endpoint, rowsDone, 1, nowText); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if err := progressWriteEvent(bookkeeping, engine.engineDB, engine.engineAccount, endpoint.Name, progressPageKind, 1, writtenDelta, stubbedDelta, rejectedDelta, requests, durationMs, engineSingleEventMessage, nowText); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if err := progressMarkDone(bookkeeping, engine.engineDB, engine.engineAccount, endpoint, rowsDone, 1, nowText); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return nil
}

// runPages walks a list endpoint page by page from the last checkpoint.
func (engine *Engine) runPages(ctx context.Context, endpoint Endpoint, completed bool, watermark string, resume bool, previousRejected bool) error {
	limit := enginePageLimit(endpoint)
	baseOffset := engineFilterBaseOffset(endpoint)
	offset, err := progressResumeOffset(ctx, engine.engineDB, engine.engineAccount, endpoint.Name)
	if err != nil {
		return err
	}
	if !resume {
		offset = 0
	}
	rowsDone, err := progressRowsDone(ctx, engine.engineDB, engine.engineAccount, endpoint.Name)
	if err != nil {
		return err
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		query := engineCloneFilter(endpoint.Filter)
		if completed && endpoint.UpdatedFilter != "" && watermark != "" {
			query.Set(endpoint.UpdatedFilter, watermark)
		}
		if completed && endpoint.Mode == ModeWindow && endpoint.WindowFrom != "" && watermark != "" {
			query.Set(endpoint.WindowFrom, watermark)
			query.Set(endpoint.WindowTo, engine.engineClock().In(timestamp.Zone).Format(engineUpdateDayFormat))
		}
		if endpoint.Paged {
			query.Set("limit", strconv.FormatInt(limit, 10))
			query.Set("offset", strconv.FormatInt(baseOffset+offset, 10))
		}
		pageStart := engine.engineClock()
		body, fetchErr := engine.engineSource.Get(ctx, endpoint.Path, query)
		if fetchErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return engine.failEndpoint(ctx, endpoint, rowsDone, 1, pageStart, fetchErr)
		}
		listItems, expectedTotal, parseErr := engineExtractItems(body, endpoint.Items)
		if parseErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return engine.failEndpoint(ctx, endpoint, rowsDone, 1, pageStart, parseErr)
		}
		fetchedCount := int64(len(listItems))
		var writtenCount, stubbedCount, rejectedCount int64
		requests := int64(1)
		for _, item := range listItems {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if completed && watermark != "" && !resume && !previousRejected && endpoint.UpdatedColumn != "" {
				unchanged, err := engine.unchanged(ctx, endpoint, item)
				if err != nil {
					return engine.failEndpoint(ctx, endpoint, rowsDone, requests, pageStart, err)
				}
				if unchanged {
					continue
				}
			}
			known := false
			if endpoint.Mode == ModeDimension && endpoint.Detail != nil {
				var knownErr error
				known, knownErr = engine.dimensionKnown(ctx, endpoint, item)
				if knownErr != nil {
					return engine.failEndpoint(ctx, endpoint, rowsDone, requests, pageStart, knownErr)
				}
			}
			writeResult, writeErr := endpoint.Write(ctx, engine.engineDB, engine.engineAccount, item, engine.engineClock())
			if writeErr != nil {
				rejectedCount++
				continue
			}
			writtenCount++
			stubbedCount += int64(len(writeResult.Skipped))
			if endpoint.Detail == nil || known {
				continue
			}
			detailWritten, detailStubbed, detailRejected, stopErr := engine.writeDetail(ctx, item, endpoint.Detail, &requests)
			if stopErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				rowsDone += writtenCount
				return engine.failEndpoint(ctx, endpoint, rowsDone, requests, pageStart, stopErr)
			}
			if endpoint.Mode == ModeDimension && detailRejected > 0 {
				return engine.failEndpoint(ctx, endpoint, rowsDone, requests, pageStart, fmt.Errorf("replicasync: dimension detail rejected"))
			}
			writtenCount += detailWritten
			stubbedCount += detailStubbed
			rejectedCount += detailRejected
		}
		if rejectedCount > 0 {
			if err := progressReject(ctx, engine.engineDB, engine.engineAccount, endpoint.Name); err != nil {
				return err
			}
		}
		rowsDone += writtenCount
		if err := engine.checkpointPage(engine.bookkeepingContext(ctx), endpoint, rowsDone, expectedTotal, offset+fetchedCount, fetchedCount, writtenCount, stubbedCount, rejectedCount, requests, pageStart); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if !endpoint.Paged || fetchedCount < limit {
			if err := progressMarkDone(engine.bookkeepingContext(ctx), engine.engineDB, engine.engineAccount, endpoint, rowsDone, expectedTotal, timestamp.Format(engine.engineClock())); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return err
			}
			return nil
		}
		offset += fetchedCount
	}
}

// checkpointPage stores the next offset and writes the page event row.
func (engine *Engine) checkpointPage(ctx context.Context, endpoint Endpoint, rowsDone int64, expectedTotal int64, nextOffset int64, fetchedCount int64, writtenCount int64, stubbedCount int64, rejectedCount int64, requests int64, pageStart time.Time) error {
	nowText := timestamp.Format(engine.engineClock())
	if err := progressCheckpoint(ctx, engine.engineDB, engine.engineAccount, endpoint, rowsDone, expectedTotal, nowText); err != nil {
		return err
	}
	durationMs := engine.engineClock().Sub(pageStart).Milliseconds()
	if err := progressWriteEvent(ctx, engine.engineDB, engine.engineAccount, endpoint.Name, progressPageKind, fetchedCount, writtenCount, stubbedCount, rejectedCount, requests, durationMs, progressCheckpointMessage(nextOffset), nowText); err != nil {
		return err
	}
	return nil
}

// writeDetail fetches one record detail and writes it. A writer failure or
// a missing id counts as rejected and continues; a Source failure stops
// the endpoint and is returned.
func (engine *Engine) writeDetail(ctx context.Context, item json.RawMessage, detail *Detail, requests *int64) (int64, int64, int64, error) {
	detailID, ok := engineDetailID(item, detail.IDField)
	if !ok {
		return 0, 0, 1, nil
	}
	detailPath := strings.ReplaceAll(detail.PathTemplate, "{id}", detailID)
	detailBody, err := engine.engineSource.Get(ctx, detailPath, nil)
	*requests++
	if err != nil {
		if ctx.Err() != nil {
			return 0, 0, 0, ctx.Err()
		}
		return 0, 0, 0, err
	}
	writeResult, writeErr := detail.Write(ctx, engine.engineDB, engine.engineAccount, detailBody, engine.engineClock())
	if writeErr != nil {
		return 0, 0, 1, nil
	}
	return 1, int64(len(writeResult.Skipped)), 0, nil
}

// failEndpoint parks the endpoint in error state with an event row. A 429
// names its own next attempt through olist.RetryAfter; other failures use
// the engine backoff. The message holds only the API error text.
func (engine *Engine) failEndpoint(ctx context.Context, endpoint Endpoint, rowsDone int64, requests int64, pageStart time.Time, fetchErr error) error {
	wait := engineErrorBackoff
	if retryAfter, ok := olist.RetryAfter(fetchErr); ok {
		wait = retryAfter
	}
	nowText := timestamp.Format(engine.engineClock())
	durationMs := engine.engineClock().Sub(pageStart).Milliseconds()
	bookkeeping := engine.bookkeepingContext(ctx)
	if err := progressMarkError(bookkeeping, engine.engineDB, engine.engineAccount, endpoint, rowsDone, fetchErr.Error(), timestamp.Format(engine.engineClock().Add(wait)), nowText); err != nil {
		return fetchErr
	}
	if err := progressWriteEvent(bookkeeping, engine.engineDB, engine.engineAccount, endpoint.Name, progressErrorKind, 0, 0, 0, 0, requests, durationMs, fetchErr.Error(), nowText); err != nil {
		return fetchErr
	}
	return fetchErr
}

// bookkeepingContext keeps checkpoint writes working after cancellation so
// a cancelled run still resumes after its last completed page. The writes
// are local and fast, so the run still returns promptly.
func (engine *Engine) bookkeepingContext(ctx context.Context) context.Context {
	if ctx.Err() != nil {
		return context.Background()
	}
	return ctx
}

// enginePageLimit reads the page size from the Filter, defaulting to the
// swagger default when absent or invalid.
func enginePageLimit(endpoint Endpoint) int64 {
	if endpoint.Filter != nil {
		if text := endpoint.Filter.Get("limit"); text != "" {
			if parsed, err := strconv.ParseInt(text, 10, 64); err == nil && parsed > 0 {
				return parsed
			}
		}
	}
	return engineDefaultPageLimit
}

// engineFilterBaseOffset reads a fixed Filter offset the engine adds its
// own page offset to.
func engineFilterBaseOffset(endpoint Endpoint) int64 {
	if endpoint.Filter != nil {
		if text := endpoint.Filter.Get("offset"); text != "" {
			if parsed, err := strconv.ParseInt(text, 10, 64); err == nil && parsed > 0 {
				return parsed
			}
		}
	}
	return 0
}

// engineCloneFilter copies fixed query parameters for one page request.
func engineCloneFilter(filter url.Values) url.Values {
	query := url.Values{}
	for key, values := range filter {
		query[key] = append([]string(nil), values...)
	}
	return query
}

// engineExtractItems pulls the item array from a list body. An empty Items
// key means the body itself is the array. It also reports the envelope
// total when paginacao carries one, else zero.
func engineExtractItems(body json.RawMessage, itemsKey string) ([]json.RawMessage, int64, error) {
	if itemsKey == "" {
		// A bare array is the documented shape (for example GET /depositos),
		// but the live API also serves the house itens envelope there, so the
		// bare decoder accepts both instead of failing the endpoint.
		var items []json.RawMessage
		if err := json.Unmarshal(body, &items); err == nil {
			if items == nil {
				return nil, 0, nil
			}
			return items, 0, nil
		}
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, 0, fmt.Errorf("replicasync: expected array body: %w", err)
		}
		raw, ok := envelope["itens"]
		if !ok {
			return nil, 0, fmt.Errorf("replicasync: expected array body")
		}
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, 0, fmt.Errorf("replicasync: items key %q is not an array: %w", "itens", err)
		}
		if items == nil {
			return nil, 0, nil
		}
		return items, engineExtractTotal(envelope), nil
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, 0, fmt.Errorf("replicasync: expected object body: %w", err)
	}
	raw, ok := envelope[itemsKey]
	if !ok {
		return nil, 0, fmt.Errorf("replicasync: body misses items key %q", itemsKey)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, 0, fmt.Errorf("replicasync: items key %q is not an array: %w", itemsKey, err)
	}
	return items, engineExtractTotal(envelope), nil
}

// engineExtractTotal reads paginacao.total on a best-effort basis.
func engineExtractTotal(envelope map[string]json.RawMessage) int64 {
	raw, ok := envelope["paginacao"]
	if !ok {
		return 0
	}
	var paging struct {
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(raw, &paging); err != nil {
		return 0
	}
	if paging.Total < 0 {
		return 0
	}
	return paging.Total
}

// engineDetailID reads the detail id from a list item as path text.
func engineDetailID(item json.RawMessage, field string) (string, bool) {
	var record map[string]json.RawMessage
	if err := json.Unmarshal(item, &record); err != nil {
		return "", false
	}
	raw, ok := record[field]
	if !ok {
		return "", false
	}
	var number int64
	if err := json.Unmarshal(raw, &number); err == nil {
		return strconv.FormatInt(number, 10), true
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil && text != "" {
		return text, true
	}
	var floatValue float64
	if err := json.Unmarshal(raw, &floatValue); err == nil && floatValue == float64(int64(floatValue)) {
		return strconv.FormatInt(int64(floatValue), 10), true
	}
	return "", false
}

// unchanged checks the account-scoped stored update time before list writes.
func (engine *Engine) unchanged(ctx context.Context, endpoint Endpoint, item json.RawMessage) (bool, error) {
	if endpoint.Detail == nil {
		return false, nil
	}
	// Only built-in identifiers are accepted: never interpolate arbitrary SQL identifiers.
	allowed := map[string]string{"products": "data_alteracao", "contacts": "data_atualizacao", "receivables": "data_atualizacao"}
	if allowed[endpoint.Name] != endpoint.UpdatedColumn || endpoint.UpdatedColumn == "" {
		return false, fmt.Errorf("replicasync: unsupported update column")
	}
	id, ok := engineDetailID(item, endpoint.Detail.IDField)
	if !ok {
		return false, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(item, &fields) != nil {
		return false, nil
	}
	var updated string
	if json.Unmarshal(fields[endpoint.UpdatedField], &updated) != nil || updated == "" {
		return false, nil
	}
	var stored sql.NullString
	err := engine.engineDB.QueryRowContext(ctx, "SELECT "+endpoint.UpdatedColumn+" FROM "+endpoint.Name+" WHERE account_id=? AND id=?", engine.engineAccount, id).Scan(&stored)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return stored.Valid && stored.String == updated, nil
}
