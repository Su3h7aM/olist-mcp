package sync

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type detailSource struct {
	operation, priority, missingFields, missingGuard string
	load                                             func(context.Context, string, []byte) ([]observation, error)
	store                                            func(context.Context, replica.Tx, string, int64, int64, []byte) error
	done                                             runStage
	rolling                                          bool
}

func (s *cycle) loadDetail(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time, source detailSource) error {
	var id int64
	var listRevision *int64
	table := s.resource.Table()
	condition := "detail_pending"
	args := []any{work.AccountID}
	if source.rolling {
		condition = "NOT detail_pending AND detail_checked_at < $2 AND scan_revision=$3"
		args = append(args, state.RefreshBefore, state.Sweep)
	}
	err := s.pool.QueryRow(ctx, `SELECT olist_id,list_revision FROM `+table+`
 WHERE account_id=$1 AND `+condition+` AND deleted_at IS NULL
 ORDER BY `+source.priority+` LIMIT 1`, args...).Scan(&id, &listRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return source.done(ctx, work, state, now)
	}
	if err != nil {
		return err
	}
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	res, err := s.read(ctx, work.AccountID, source.operation, id, nil)
	if err != nil {
		return err
	}
	if source.rolling {
		state.Refreshed++
	}
	if res.Status == http.StatusNotFound {
		// Only complete sweeps count a missing record toward a tombstone.
		return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE `+table+` SET detail=NULL,detail_pending=false,revision=$4`+source.missingFields+`
    WHERE account_id=$1 AND olist_id=$2 AND list_revision IS NOT DISTINCT FROM $3 AND revision < $4`+source.missingGuard, work.AccountID, id, listRevision, revision)
			return err
		})
	}
	if res.Status != http.StatusOK {
		return fmt.Errorf("%s detail status %d", s.resource.Name, res.Status)
	}
	var deps []observation
	if source.load != nil {
		deps, err = source.load(ctx, work.AccountID, res.Body)
		if err != nil {
			return err
		}
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		for _, dep := range deps {
			if _, err := replica.StoreReference(ctx, tx, work.AccountID, dep.resource, dep.revision, dep.body, true); err != nil {
				return err
			}
		}
		return source.store(ctx, tx, work.AccountID, id, revision, res.Body)
	})
}
