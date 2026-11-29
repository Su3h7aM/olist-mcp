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

func (s *cycle) detail(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) error {
	if state.Related != nil {
		return s.loadRelated(ctx, work, state, now)
	}
	if s.spec.Detail.Store == nil {
		return s.finish(ctx, work, state)
	}
	return s.loadDetail(ctx, work, state, now, false)
}

func (s *cycle) loadDetail(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time, rolling bool) error {
	policy := s.spec.Detail
	var id int64
	var listRevision *int64
	table := s.spec.Resource.Table()
	condition := policy.PendingPredicate
	args := []any{work.AccountID}
	if rolling {
		condition = "NOT detail_pending AND list_item IS NOT NULL AND (detail_checked_at IS NULL OR detail_checked_at < $2)"
		args = append(args, state.RefreshBefore)
	}
	orderBy := policy.OrderBy
	if policy.ActivePredicate != "" {
		orderBy = policy.ActivePredicate + " DESC NULLS LAST," + orderBy
	}
	err := s.pool.QueryRow(ctx, `SELECT olist_id,list_revision FROM `+table+`
 WHERE account_id=$1 AND `+condition+` AND missed_scans=0 AND deleted_at IS NULL
 ORDER BY `+orderBy+` LIMIT 1`, args...).Scan(&id, &listRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		if rolling {
			state.LastRefresh, state.RefreshBefore = state.RefreshBefore, time.Time{}
		} else if policy.Refresh.Batch > 0 {
			return s.refreshDetails(ctx, work, state, now)
		}
		return s.finish(ctx, work, state)
	}
	if err != nil {
		return err
	}
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	res, err := s.read(ctx, work.AccountID, policy.Operation, id, nil)
	if err != nil {
		return err
	}
	if rolling {
		state.Refreshed++
	}
	if res.Status == http.StatusNotFound {
		// Only complete sweeps count a missing record toward a tombstone.
		return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE `+table+` SET detail=NULL,detail_pending=false,revision=$4,detail_checked_at=statement_timestamp()`+policy.MissingFields+`
    WHERE account_id=$1 AND olist_id=$2 AND list_revision IS NOT DISTINCT FROM $3 AND revision < $4`+policy.MissingGuard, work.AccountID, id, listRevision, revision)
			return err
		})
	}
	if res.Status != http.StatusOK {
		return fmt.Errorf("%s detail status %d", s.spec.Resource.Name, res.Status)
	}
	var deps []observation
	if policy.Dependencies != nil {
		dependencies, err := policy.Dependencies(res.Body)
		if err != nil {
			return err
		}
		deps, err = s.loadDependencies(ctx, work.AccountID, dependencies)
		if err != nil {
			return err
		}
	}
	children, err := s.loadChildren(ctx, work.AccountID, id, revision, policy.Children)
	if err != nil {
		return err
	}
	if policy.Related != nil {
		reads, err := policy.Related(id, res.Body)
		if err != nil {
			return err
		}
		if len(reads) > 0 {
			state.Related = &relatedCheckpoint{ID: id, Revision: revision, Reads: reads}
		}
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		for _, dep := range deps {
			if _, err := replica.StoreReference(ctx, tx, work.AccountID, dep.resource, dep.revision, dep.body, true); err != nil {
				return err
			}
		}
		if err := policy.Store(ctx, tx, work.AccountID, id, revision, res.Body); err != nil {
			return err
		}
		for _, child := range children {
			spec, ok := replica.ResourceByName(child.resource)
			if !ok || spec.Detail.StoreChild == nil {
				return errors.New("unknown child observation")
			}
			if err := spec.Detail.StoreChild(ctx, tx, work.AccountID, child.id, child.parentRevision, child.revision, child.body); err != nil {
				return err
			}
		}
		if rolling && policy.Refresh.InvalidateMarkers {
			// Marker representations are fetched on demand. Preserve a newer read.
			_, err := tx.Exec(ctx, `UPDATE `+table+` SET markers=NULL
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND markers_revision<$3`, work.AccountID, id, revision)
			return err
		}
		return nil
	})
}
