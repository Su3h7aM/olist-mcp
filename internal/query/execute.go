package query

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const (
	ReadTimeout      = 5 * time.Second
	statementTimeout = "2s"
	MaxResultBytes   = 128 << 10
	MaxReadLoads     = 4
)

var runtimeReadLimits = readLimits{Accounts: 10, Nodes: 80, SelectorRows: 25, SelectedRows: 100, Offset: 1000, InValues: 25}

// TypedReader executes a declared read model against the replica.
type TypedReader struct {
	pool      *pgxpool.Pool
	model     readModel
	resources map[string]replica.ResourceSpec
	cursor    cipher.AEAD
	now       func() time.Time
}

func NewTypedReader(ctx context.Context, pool *pgxpool.Pool) (*TypedReader, error) {
	return NewTypedReaderWithClock(ctx, pool, time.Now)
}

// NewTypedReaderWithClock sets the clock used to check list age and retry time.
func NewTypedReaderWithClock(ctx context.Context, pool *pgxpool.Pool, now func() time.Time) (*TypedReader, error) {
	specs := replica.Registry()
	columns, err := replica.ReadColumns(ctx, pool, specs)
	if err != nil {
		return nil, err
	}
	model, err := buildReadModel(specs, columns)
	if err != nil {
		return nil, err
	}
	r := &TypedReader{pool: pool, model: model, now: now, resources: make(map[string]replica.ResourceSpec)}
	for _, entity := range model.entities {
		spec, _ := replica.ResourceByName(entity.resource)
		r.resources[entity.name] = spec
	}
	checks, err := model.relationRequirements(r.tableFor)
	if err != nil {
		return nil, err
	}
	for _, check := range checks {
		if !slices.ContainsFunc(columns[check.SourceTable], func(c replica.ReadColumn) bool { return c.Name == check.SourceColumn }) {
			return nil, fmt.Errorf("replica reader cannot select %s.%s", check.SourceTable, check.SourceColumn)
		}
	}
	if err := replica.CheckRelations(ctx, pool, checks); err != nil {
		return nil, err
	}
	var key [32]byte
	rand.Read(key[:])
	r.cursor, err = newCursorCipher(key[:])
	return r, err
}

func (r *TypedReader) tableFor(entity string) (string, bool) {
	spec, ok := r.resources[entity]
	return spec.TableName(), ok
}

type ReadRow struct {
	Account string          `json:"account"`
	Data    json.RawMessage `json:"data"`
}

type ReadPage struct {
	Rows    []ReadRow `json:"rows"`
	Cursor  string    `json:"cursor,omitempty"`
	HasMore bool      `json:"has_more"`
	Total   *int64    `json:"total,omitempty"`
}

type ReadError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	RetryAfter int    `json:"retry_after,omitempty"`
}

func (e ReadError) Error() string { return e.Message }

func PublicReadError(err error) ReadError {
	var e ReadError
	var invalid readRefusal
	var db *pgconn.PgError
	switch {
	case errors.As(err, &e):
		return e
	case errors.As(err, &invalid):
		return ReadError{Code: invalid.Code, Message: invalid.Message}
	case errors.Is(err, context.DeadlineExceeded):
		return PublicReadError(queryLimit("The request time limit is %s. Add a filter.", ReadTimeout))
	case errors.As(err, &db) && db.Code == "57014":
		return PublicReadError(queryLimit("The query time limit is %s. Add a filter.", statementTimeout))
	default:
		return ReadError{Code: "query_unavailable", Message: "Try the query again shortly."}
	}
}

// ReadAttemptLimitError describes the limit on fetching data for a read.
func ReadAttemptLimitError() ReadError {
	return PublicReadError(queryLimit("This read allows at most %d requests to get data. Select fewer related records.", MaxReadLoads))
}

var invalidCursor = ReadError{Code: "invalid_cursor", Message: "Start again without a cursor."}
var oversizedRead = ReadError{Code: "response_too_large", Message: "Use fewer fields or a smaller limit."}

func (p readPlan) missingRecord() ReadError {
	message := "No record matches the ID in this account."
	if len(p.Root.Where) != 0 || slices.ContainsFunc(p.Root.Include, func(include includePlan) bool { return include.Match }) {
		message = "No record matches the ID and filters in this account."
	}
	return ReadError{Code: "not_found", Message: message}
}

func (gap readGap) notReady(delay time.Duration) ReadError {
	message := "Data for the " + gap.input + " is still loading. Try the same request again."
	if len(gap.windows) != 0 {
		message = "Data for the requested dates is still loading. Use a narrower date range or wait and try again."
	}
	return ReadError{
		Code: "data_not_ready", Message: message,
		RetryAfter: max(1, int(math.Ceil(delay.Seconds()))),
	}
}

func (p readPlan) rootInput() string {
	if len(p.Sum) != 0 {
		return "sum of " + p.Sum[0].name
	}
	if p.Count {
		return "count"
	}
	if len(p.Root.Fields) != 0 {
		return "field " + p.Root.Fields[0].name
	}
	return p.Root.Entity.name + " read"
}

// ReadActions are the authorized effects of a demand. Demand gives the expected
// wait until the list is available. Load returns false for a missing record and
// must complete ingestion before it returns.
type ReadActions struct {
	Authorize        func(string, []policy.Selection)
	Resolve          func(context.Context, string) (string, error)
	Load             func(context.Context, string, string, int64) (bool, error)
	Demand           func(context.Context, string, replica.Resource) (time.Duration, error)
	DemandWindows    func(context.Context, string, replica.Resource, []replica.Window) (time.Duration, error)
	DemandCollection func(context.Context, string, replica.Resource, int64) (time.Duration, error)
	Plan             func(int)
}

type readGap struct {
	account, operation, input string
	resource, collection      replica.Resource
	related                   bool
	id                        int64
	windows                   []replica.Window
}

func (r *TypedReader) execute(ctx context.Context, request readRequest, grants []readGrant, slugs map[string]string, cursor pageCursor, scope [32]byte, actions ReadActions) (ReadPage, error) {
	statement, demands, plan, err := r.model.compileRead(r.tableFor, request, grants, runtimeReadLimits)
	if err != nil {
		return ReadPage{}, err
	}
	if actions.Plan != nil {
		actions.Plan(plan.EstRows)
	}
	type loadKey struct {
		operation string
		id        int64
	}
	loaded := make(map[loadKey]bool)
	for {
		page, gap, err := r.snapshot(ctx, plan, demands[0], statement, slugs, cursor, scope)
		if err != nil || gap == nil {
			return page, err
		}
		if len(gap.windows) != 0 && actions.DemandWindows != nil {
			delay, err := actions.DemandWindows(ctx, gap.account, gap.resource, gap.windows)
			if err != nil {
				return ReadPage{}, err
			}
			return ReadPage{}, gap.notReady(delay)
		}
		if gap.collection.Name != "" && actions.DemandCollection != nil {
			delay, err := actions.DemandCollection(ctx, gap.account, gap.collection, gap.id)
			if err != nil {
				return ReadPage{}, err
			}
			return ReadPage{}, gap.notReady(delay)
		}
		if plan.ID == 0 || gap.operation == "" {
			delay, err := actions.Demand(ctx, gap.account, gap.resource)
			if err != nil {
				return ReadPage{}, err
			}
			return ReadPage{}, gap.notReady(delay)
		}
		key := loadKey{gap.operation, gap.id}
		if loaded[key] || len(loaded) >= MaxReadLoads {
			return ReadPage{}, gap.notReady(time.Second)
		}
		loaded[key] = true
		found, err := actions.Load(ctx, gap.account, gap.operation, gap.id)
		if err != nil {
			return ReadPage{}, err
		}
		if !found {
			if gap.related {
				return ReadPage{}, gap.notReady(time.Second)
			}
			return ReadPage{}, plan.missingRecord()
		}
	}
}

func (r *TypedReader) snapshot(ctx context.Context, plan readPlan, demand readDemand, statement readStatement, slugs map[string]string, cursor pageCursor, scope [32]byte) (ReadPage, *readGap, error) {
	tx, err := replica.BeginSnapshotRead(ctx, r.pool, plan.AccountIDs)
	if err != nil {
		return ReadPage{}, nil, err
	}
	defer rollbackRead(ctx, tx)
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '`+statementTimeout+`'`); err != nil {
		return ReadPage{}, nil, err
	}
	generations, gap, err := r.proveExtent(ctx, tx, plan, demand)
	if err != nil {
		return ReadPage{}, nil, err
	}
	proof := cursorProof(generations)
	if cursor.Version != 0 && (gap != nil || cursor.Proof != proof) {
		return ReadPage{}, nil, invalidCursor
	}
	if gap != nil {
		return ReadPage{}, gap, nil
	}
	if slices.ContainsFunc(generations, func(g readGeneration) bool { return g.Window != nil }) {
		statement = plan.statementForExtent(generations, r.resources[demand.Entity].Name)
	} else if plan.ID == 0 {
		revisions := make([]int64, 0, len(generations))
		for _, g := range generations {
			revisions = append(revisions, g.Revision)
		}
		statement, err = statement.bindRevisions(revisions)
		if err != nil {
			return ReadPage{}, nil, err
		}
	}
	page, err := r.collect(ctx, tx, plan, statement, slugs, proof, scope)
	if err != nil {
		return ReadPage{}, nil, err
	}
	return page, nil, tx.Commit(ctx)
}

func (r *TypedReader) collect(ctx context.Context, tx pgx.Tx, plan readPlan, statement readStatement, slugs map[string]string, proof [32]byte, scope [32]byte) (ReadPage, error) {
	rows, err := tx.Query(ctx, statement.SQL, statement.Args...)
	if err != nil {
		return ReadPage{}, err
	}
	defer rows.Close()
	page := ReadPage{Rows: make([]ReadRow, 0, plan.Root.Limit)}
	var last readBoundary
	var bytes int
	for rows.Next() {
		if len(page.Rows) == plan.Root.Limit {
			page.HasMore = true
			page.Cursor = r.signCursor(pageCursor{Key: last, Proof: proof}, scope)
			break
		}
		var account *string
		var id, ordinal *int64
		var data, boundary json.RawMessage
		var issue *string
		if err := rows.Scan(&account, &id, &ordinal, &data, &issue, &boundary, &page.Total); err != nil {
			return ReadPage{}, err
		}
		if account == nil {
			break
		}
		if issue != nil {
			switch *issue {
			case "unknown_enum":
				return ReadPage{}, ReadError{Code: *issue, Message: "Report the unrecognized value or remove the field."}
			default:
				return ReadPage{}, errors.New("unknown read projection error")
			}
		}
		if id != nil {
			last = readBoundary{Row: &readKey{AccountID: *account, OlistID: *id, Ordinal: ordinal, Date: boundary, NullDate: plan.Sort != nil && boundary == nil}}
		} else {
			last = readBoundary{Group: boundary}
		}
		bytes += len(data)
		if bytes > MaxResultBytes {
			return ReadPage{}, oversizedRead
		}
		page.Rows = append(page.Rows, ReadRow{Account: slugs[*account], Data: data})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ReadPage{}, err
	}
	if plan.grouped() && plan.After != nil && len(page.Rows) == 0 {
		return ReadPage{}, invalidCursor
	}
	if plan.ID > 0 && len(page.Rows) == 0 {
		return ReadPage{}, plan.missingRecord()
	}
	return page, nil
}
