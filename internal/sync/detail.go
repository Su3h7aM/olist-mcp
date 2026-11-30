package sync

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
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

func (s *cycle) loadDetail(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time, rolling bool) (failure error) {
	policy := s.spec.Detail
	var id int64
	var listRevision *int64
	table := s.spec.Resource.Table()
	query, args := PendingDetailQuery(s.spec, work.AccountID, rolling, state.RefreshBefore)
	err := s.pool.QueryRow(ctx, query, args...).Scan(&id, &listRevision)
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
	var res *olist.Response
	defer func() { failure = observationFailure(failure, policy.Operation, res, id, nil) }()
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	// A child detail route names its parent in its path.
	pathValues := []int64{id}
	if column, ok := s.spec.ParentColumn(); ok {
		parent, err := s.parentID(ctx, table, column, work.AccountID, id)
		if err != nil {
			return err
		}
		pathValues = []int64{parent, id}
	}
	res, err = s.read(ctx, work.AccountID, policy.Operation, pathValues, nil)
	if err != nil {
		return err
	}
	if rolling {
		state.Refreshed++
	}
	if res.Status == http.StatusNotFound {
		// Only complete sweeps count a missing record toward a tombstone.
		return s.save(work, state, now, false, func(ctx context.Context, tx jobs.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE `+table+` SET detail=NULL,detail_pending=false,revision=$4,detail_checked_at=statement_timestamp()`+policy.MissingFields+`
    WHERE account_id=$1 AND olist_id=$2 AND list_revision IS NOT DISTINCT FROM $3 AND revision < $4`+policy.MissingGuard, work.AccountID, id, listRevision, revision)
			return err
		})
	}
	if res.Status != http.StatusOK {
		return errUpstreamStatus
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
	return s.save(work, state, now, true, func(ctx context.Context, tx jobs.Tx) error {
		for _, dep := range deps {
			if _, err := replica.StoreRecord(ctx, tx, work.AccountID, dep.resource, dep.revision, dep.body, true); err != nil {
				return dep.failure(err)
			}
		}
		if err := policy.Store(ctx, tx, work.AccountID, id, revision, res.Body); err != nil {
			return err
		}
		for _, child := range children {
			spec, ok := replica.ResourceByName(child.resource)
			if !ok {
				return telemetry.NewCause("unknown child observation")
			}
			var err error
			switch window := spec.Detail.Window; {
			case window != nil && window.Store != nil:
				err = window.Store(ctx, tx, work.AccountID, child.id, child.parentRevision, child.revision,
					child.bounds, child.body)
			case spec.Detail.StoreChild != nil:
				err = spec.Detail.StoreChild(ctx, tx, work.AccountID, child.id, child.parentRevision, child.revision, child.body)
			default:
				return telemetry.NewCause("unknown child observation")
			}
			if err != nil {
				return child.failure(err)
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

// PendingDetailQuery builds the selector shared by the worker and its schema tests.
func PendingDetailQuery(spec replica.ResourceSpec, account string, rolling bool, refreshBefore time.Time) (string, []any) {
	condition := spec.Detail.PendingPredicate
	args := []any{account}
	if rolling {
		condition = "NOT detail_pending AND list_item IS NOT NULL AND (detail_checked_at IS NULL OR detail_checked_at < $2)"
		args = append(args, refreshBefore)
	}
	query := `SELECT olist_id,list_revision FROM ` + spec.Resource.Table() + `
 WHERE account_id=$1 AND ` + condition + ` AND missed_scans=0 AND deleted_at IS NULL
 ORDER BY ` + spec.Detail.DetailOrder(rolling) + ` LIMIT 1`
	return query, args
}

// parentID reads the Olist ID of the parent of one child row.
func (s *cycle) parentID(ctx context.Context, table, column, account string, id int64) (int64, error) {
	var parent int64
	err := s.pool.QueryRow(ctx, `SELECT parent.olist_id FROM `+s.spec.Parent.Table()+` parent
 JOIN `+table+` child ON child.`+column+`=parent.id
 WHERE child.account_id=$1 AND child.olist_id=$2`, account, id).Scan(&parent)
	return parent, err
}
