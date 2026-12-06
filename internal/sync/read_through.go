package sync

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// ReadThrough saves successful Olist responses on the caller path.
type ReadThrough struct{ pool *pgxpool.Pool }

func NewReadThrough(pool *pgxpool.Pool) *ReadThrough { return &ReadThrough{pool: pool} }

func (r *ReadThrough) Reserve(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return replica.ReserveRevision(ctx, r.pool)
}

func (r *ReadThrough) Record(ctx context.Context, account, operation string, id, revision int64, params url.Values, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var observed replica.Observed
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) (err error) {
		observed, err = replica.Observe(ctx, tx, account, operation, id, revision, params, body)
		return err
	})
	if err == nil {
		return nil
	}
	// The request log uses the route template to keep caller-supplied path IDs private.
	return stageFailure(observed.Stage, observationFailure(err, operation, &olist.Response{Status: http.StatusOK}, 0, observed.Offset))
}
