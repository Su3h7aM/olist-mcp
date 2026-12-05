package sync

import (
	"context"
	"errors"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type sweepDetail struct {
	id, revision int64
	body         []byte
}

func (s *cycle) confirmSweepMisses(ctx context.Context, account string, sweep int64, page replica.ListPage) ([]int64, []sweepDetail, error) {
	candidates, err := s.spec.SweepMisses(ctx, s.pool, account, sweep, page.IDs())
	if err != nil {
		return nil, nil, err
	}
	var missing []int64
	var positive []sweepDetail
	for _, id := range candidates {
		path := []int64{id}
		if column, ok := s.spec.ParentColumn(); ok {
			parent, err := s.parentID(ctx, s.spec.Table(), column, account, id)
			if err != nil {
				return nil, nil, err
			}
			path = []int64{parent, id}
		}
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return nil, nil, err
		}
		response, err := s.read(ctx, account, s.spec.Detail.Operation, path, nil)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, jobs.ErrPauseAccount) {
				return nil, nil, err
			}
			continue
		}
		switch classifyDependency(response.Status) {
		case dependencyLoaded:
			positive = append(positive, sweepDetail{id, revision, response.Body})
		case dependencyMissing:
			missing = append(missing, id)
		}
	}
	return missing, positive, nil
}

func (s *cycle) storeSweepDetails(ctx context.Context, tx jobs.Tx, account string, details []sweepDetail) ([]int64, error) {
	var retained []int64
	for _, detail := range details {
		// A malformed detail can fail after writing dependent rows. Roll back
		// its writes without discarding the complete list observation.
		if _, err := tx.Exec(ctx, `SAVEPOINT sweep_detail`); err != nil {
			return nil, err
		}
		if err := storeObservedDetail(ctx, tx, account, s.spec, detail.id, detail.revision, detail.body); err != nil {
			class, _ := classifyRowFailure(err)
			if class != retryRow {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT sweep_detail`); err != nil {
				return nil, err
			}
		} else {
			retained = append(retained, detail.id)
		}
		if _, err := tx.Exec(ctx, `RELEASE SAVEPOINT sweep_detail`); err != nil {
			return nil, err
		}
	}
	return retained, nil
}
