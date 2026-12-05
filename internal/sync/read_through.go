package sync

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// ReadThrough saves successful Olist responses on the caller path.
type ReadThrough struct {
	pool  *pgxpool.Pool
	specs []replica.ResourceSpec
}

func NewReadThrough(pool *pgxpool.Pool) *ReadThrough {
	return &ReadThrough{pool: pool, specs: replica.Registry()}
}

func (r *ReadThrough) Reserve(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return replica.ReserveRevision(ctx, r.pool)
}

func (r *ReadThrough) Record(ctx context.Context, account, operation string, id, revision int64, params url.Values, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var stage string
	var offset *int64
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		for _, spec := range r.specs {
			switch {
			case spec.ListOperation != "" && (operation == spec.ListOperation || operation == spec.AlternateListOperation) && spec.StoreParentPage == nil:
				// A list that names its parent needs a sweep of every parent, and
				// no account-wide page or sweep table exists for it.
				stage = StageList
				value, _ := strconv.ParseInt(params.Get("offset"), 10, 64)
				offset = &value
				if operation == replica.ListProducts && params.Has("idListaPreco") {
					spec.StorePage = replica.StorePriceListReferences
				}
				if operation == replica.ListPayables && len(params) != pagingParameters(params) {
					return nil
				}
				return recordPage(ctx, tx, account, revision, params, body, spec, spec.ListRoute(operation))
			case spec.Detail.Operation != "" && (operation == spec.Detail.Operation || operation == spec.AlternateDetailOperation) &&
				(spec.Detail.Store != nil || spec.Reference) && len(params) == 0:
				stage = stageReference
				if spec.Detail.Store != nil {
					stage = StageDetail
				}
				return storeObservedDetail(ctx, tx, account, spec, id, revision, body)
			case operation == spec.MarkerOperation && spec.StoreMarkers != nil && len(params) == 0:
				stage = "markers"
				return spec.StoreMarkers(ctx, tx, account, id, revision, body)
			}
		}
		return nil
	})
	if err == nil {
		return nil
	}
	// The request log uses the route template to keep caller-supplied path IDs private.
	return stageFailure(stage, observationFailure(err, operation, &olist.Response{Status: http.StatusOK}, 0, offset))
}

func storeObservedDetail(ctx context.Context, tx replica.Tx, account string, spec replica.ResourceSpec, id, revision int64, body []byte) error {
	if spec.Detail.Store != nil {
		return spec.Detail.Store(ctx, tx, account, id, revision, body)
	}
	if replica.ReferenceID(body) != id {
		return telemetry.NewCause("replica reference ID does not match request")
	}
	_, err := replica.StoreRecord(ctx, tx, account, spec.Name, revision, body, true)
	return err
}
