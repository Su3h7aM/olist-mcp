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
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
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
	model, err := buildReadModel()
	if err != nil {
		return nil, err
	}
	r := &TypedReader{pool: pool, model: model, now: now, resources: make(map[string]replica.ResourceSpec)}
	for _, entity := range model.entities {
		source, ok := vocabulary.Olist(vocabulary.Resource, "", entity.name)
		if !ok {
			return nil, fmt.Errorf("missing replica source for %s", entity.name)
		}
		table, ok := vocabulary.TableOf(source)
		spec, registered := replica.ResourceByName(table)
		if !ok || !registered || spec.ListOperation != entity.listOperation ||
			entity.demand.operation != "" && spec.Detail.Operation != entity.demand.operation {
			return nil, fmt.Errorf("missing or mismatched replica entry for %s", entity.name)
		}
		r.resources[entity.name] = spec
	}
	checks, err := model.relationRequirements(r.tableFor)
	if err != nil {
		return nil, err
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
	Rows   []ReadRow `json:"rows"`
	Cursor string    `json:"cursor,omitempty"`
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
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &db) && db.Code == "57014":
		return ReadError{Code: "query_limit", Message: "Use fewer fields or narrower filters."}
	default:
		return ReadError{Code: "query_unavailable", Message: "Try the query again shortly."}
	}
}

var invalidCursor = ReadError{Code: "invalid_cursor", Message: "Start again without a cursor."}
var missingRecord = ReadError{Code: "not_found", Message: "Check the ID and account."}
var oversizedRead = ReadError{Code: "response_too_large", Message: "Use fewer fields or a smaller limit."}

func notReady(delay time.Duration) ReadError {
	return ReadError{Code: "data_not_ready", Message: "Try again or select one account and a known ID.", RetryAfter: max(1, int(math.Ceil(delay.Seconds())))}
}

// ReadActions are the authorized effects of a demand. Demand gives the expected
// wait until the list is available. Load returns false for a missing record and
// must complete ingestion before it returns.
type ReadActions struct {
	Authorize func(string, []policy.Selection)
	Resolve   func(context.Context, string) (string, error)
	Load      func(context.Context, string, string, int64) (bool, error)
	Demand    func(context.Context, string, replica.Resource) (time.Duration, error)
	Plan      func(int)
}

type readGap struct {
	account, operation string
	resource           replica.Resource
	id                 int64
}

func (r *TypedReader) execute(ctx context.Context, request readRequest, grants []readGrant, slugs map[string]string, cursor pageCursor, scope [32]byte, actions ReadActions) (ReadPage, error) {
	statement, demands, plan, err := r.model.compileRead(r.tableFor, request, grants, runtimeReadLimits)
	if err != nil {
		return ReadPage{}, err
	}
	if actions.Plan != nil {
		actions.Plan(plan.EstRows)
	}
	loaded := make(map[readGap]bool)
	for {
		page, gap, err := r.snapshot(ctx, plan, demands[0], statement, slugs, cursor, scope)
		if err != nil || gap == nil {
			return page, err
		}
		if plan.ID == 0 || gap.operation == "" {
			delay, err := actions.Demand(ctx, gap.account, gap.resource)
			if err != nil {
				return ReadPage{}, err
			}
			return ReadPage{}, notReady(delay)
		}
		if loaded[*gap] || len(loaded) >= MaxReadLoads {
			return ReadPage{}, notReady(time.Second)
		}
		loaded[*gap] = true
		found, err := actions.Load(ctx, gap.account, gap.operation, gap.id)
		if err != nil {
			return ReadPage{}, err
		}
		if !found {
			return ReadPage{}, missingRecord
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
	if cursor.Key.OlistID != 0 && (gap != nil || !slices.Equal(cursor.Generations, generations)) {
		return ReadPage{}, nil, invalidCursor
	}
	if gap != nil {
		return ReadPage{}, gap, nil
	}
	if plan.ID == 0 {
		revisions := make([]int64, 0, len(generations))
		for _, g := range generations {
			revisions = append(revisions, g.Revision)
		}
		statement, err = statement.bindRevisions(revisions)
		if err != nil {
			return ReadPage{}, nil, err
		}
	}
	page, err := r.collect(ctx, tx, plan, statement, slugs, generations, scope)
	if err != nil {
		return ReadPage{}, nil, err
	}
	return page, nil, tx.Commit(ctx)
}

func (r *TypedReader) collect(ctx context.Context, tx pgx.Tx, plan readPlan, statement readStatement, slugs map[string]string, generations []readGeneration, scope [32]byte) (ReadPage, error) {
	rows, err := tx.Query(ctx, statement.SQL, statement.Args...)
	if err != nil {
		return ReadPage{}, err
	}
	defer rows.Close()
	page := ReadPage{Rows: make([]ReadRow, 0, plan.Root.Limit)}
	var last readKey
	var bytes int
	for rows.Next() {
		if len(page.Rows) == plan.Root.Limit {
			if last.OlistID == 0 {
				return ReadPage{}, limitedRead
			}
			page.Cursor = r.signCursor(pageCursor{Key: last, Generations: generations}, scope)
			break
		}
		var account string
		var id *int64
		var data json.RawMessage
		var issue *string
		if err := rows.Scan(&account, &id, &data, &issue); err != nil {
			return ReadPage{}, err
		}
		if issue != nil {
			switch *issue {
			case "query_limit":
				return ReadPage{}, limitedRead
			case "unknown_enum":
				return ReadPage{}, ReadError{Code: *issue, Message: "Report the unrecognized value or remove the field."}
			default:
				return ReadPage{}, errors.New("unknown read projection error")
			}
		}
		if id != nil {
			last = readKey{AccountID: account, OlistID: *id}
		}
		bytes += len(data)
		if bytes > MaxResultBytes {
			return ReadPage{}, oversizedRead
		}
		page.Rows = append(page.Rows, ReadRow{Account: slugs[account], Data: data})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ReadPage{}, err
	}
	if plan.ID > 0 && len(page.Rows) == 0 {
		return ReadPage{}, missingRecord
	}
	return page, nil
}
