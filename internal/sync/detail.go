package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// runDetail loads one pending detail per lease so another account can make
// progress. Rows come from the database, never from a shared cursor: a list
// run that stores new rows does not disturb this job, and this job never
// holds the next list start. One lease does one unit of work — one pending
// row with its dependencies, children and related setup, or one related
// read — and requeues at once while work may remain, so a due list waits at
// most one unit even with one worker.
func (s cycle) runDetail(ctx context.Context, work *jobs.Work) (err error) {
	var state Checkpoint
	defer func() {
		if err != nil {
			err = &jobCallError{error: err, calls: s.calls}
		} else if s.logger != nil {
			attrs := []slog.Attr{slog.String("kind", work.Kind), slog.String("resource", s.spec.Name),
				slog.String("account_id", work.AccountID), slog.String("stage", StageDetail), slog.Int("attempt", work.Attempts+1)}
			s.logger.LogAttrs(ctx, slog.LevelInfo, "replica sync job completed", append(attrs, s.calls.fields()...)...)
		}
	}()
	if work.Checkpoint != nil {
		if err := json.Unmarshal(work.Checkpoint, &state); err != nil {
			return stageFailure(stageCheckpoint, telemetry.WrapCause("read sync checkpoint", err))
		}
	}
	now := s.now().UTC()
	err = s.detail(ctx, work, state, now)
	if err != nil {
		err = stageFailure(StageDetail, err)
	}
	if errors.Is(err, replica.ErrSweepChanged) {
		// A list published a newer generation under this run. The rows it
		// stored are still pending, so picking the next one retries cleanly.
		if restartErr := work.SaveCheckpoint(now.Add(time.Minute), func(context.Context, jobs.Tx) (json.RawMessage, error) {
			return encodeCheckpoint(state)
		}); restartErr != nil {
			return stageFailure(stageCheckpoint, telemetry.WrapCause("record sync detail retry", restartErr))
		}
		return nil
	}
	// A deferred row already committed its coverage and released the lease. The
	// error goes on to the runner only to be reported.
	if _, deferred := errors.AsType[*deferredRow](err); !deferred && err != nil && ctx.Err() == nil {
		message := s.coverageMessage(err)
		if saveErr := work.SaveCheckpoint(time.Time{}, func(ctx context.Context, tx jobs.Tx) (json.RawMessage, error) {
			return nil, recordCoverageError(ctx, tx, work.AccountID, s.spec.Resource.Name, message)
		}); saveErr != nil {
			err = errors.Join(stageFailure(stageCheckpoint, telemetry.WrapCause("record sync coverage failure", saveErr)), err)
		}
	}
	return err
}

func (s *cycle) detail(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) error {
	if state.Related != nil {
		return s.loadRelated(ctx, work, state, now)
	}
	if s.spec.Detail.Store == nil {
		return s.drainDetails(ctx, work, state, now)
	}
	return s.loadDetail(ctx, work, state, now, false)
}

// drainDetails closes a detail run with no more work: it recomputes the load
// state and sleeps until the next refresh is due or a list wakes it. The
// backstop keeps the job alive even when a wake is lost.
func (s *cycle) drainDetails(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) error {
	state.Related = nil
	next := now.Add(s.spec.Resource.Interval)
	var retryDelay *time.Duration
	if err := s.pool.QueryRow(ctx, `SELECT min(retry_at)-statement_timestamp() FROM replica_row_failures
 WHERE account_id=$1 AND resource=$2 AND retry_at>statement_timestamp()`, work.AccountID, s.spec.Name).Scan(&retryDelay); err != nil {
		return err
	}
	if retryDelay != nil && now.Add(*retryDelay).Before(next) {
		next = now.Add(*retryDelay)
	}
	if s.spec.Detail.Refresh.Batch > 0 && state.LastRefresh.IsZero() {
		state.LastRefresh = now
	}
	if s.spec.Detail.Refresh.Batch > 0 {
		if due := state.LastRefresh.Add(s.spec.Detail.Refresh.Interval); due.Before(next) {
			next = due
		}
	}
	err := s.save(work, state, next, false, func(ctx context.Context, tx jobs.Tx) error {
		return s.spec.Resource.RefreshLoadState(ctx, tx, work.AccountID)
	})
	if err == nil && s.logger != nil {
		state.Calls.add(s.calls)
		attrs := []slog.Attr{slog.String("resource", s.spec.Name), slog.String("account_id", work.AccountID)}
		s.logger.LogAttrs(ctx, slog.LevelInfo, "replica sync details drained", append(attrs, state.Calls.fields()...)...)
	}
	return err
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
		return s.drainDetails(ctx, work, state, now)
	}
	if err != nil {
		return err
	}
	var res *olist.Response
	defer func() {
		failure = observationFailure(failure, policy.Operation, res, id, nil)
		if failure != nil && ctx.Err() == nil && !errors.Is(failure, replica.ErrSweepChanged) {
			failure = s.deferRow(work, state, now, id, failure, false)
		}
	}()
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
		// Only complete sweeps count a missing record toward a tombstone. A
		// negative detail observation keeps both revision guards but never
		// advances the row revision: a newer detail miss must not suppress
		// the older list miss that the sweep still has to count.
		return s.save(work, state, now, false, func(ctx context.Context, tx jobs.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE `+table+` SET detail=NULL,detail_pending=false,detail_checked_at=statement_timestamp()`+policy.MissingFields+`
    WHERE account_id=$1 AND olist_id=$2 AND list_revision IS NOT DISTINCT FROM $3 AND revision < $4`+policy.MissingGuard, work.AccountID, id, listRevision, revision)
			if err != nil {
				return err
			}
			return clearRowFailure(ctx, tx, work.AccountID, s.spec.Name, id)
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
			if dep.refused() {
				continue
			}
			if _, err := replica.StoreRecord(ctx, tx, work.AccountID, dep.resource, dep.revision, dep.body, true); err != nil {
				return dep.failure(err)
			}
		}
		if err := policy.Store(ctx, tx, work.AccountID, id, revision, res.Body); err != nil {
			return err
		}
		for _, child := range children {
			// A refused collection keeps the rows that are stored.
			if child.refused() {
				continue
			}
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
		// After the stores, which take the account lock before any coverage row.
		for _, read := range slices.Concat(deps, children) {
			if err := recordDependencyAccess(ctx, tx, work.AccountID, read.resource, read.refused()); err != nil {
				return err
			}
		}
		if state.Related == nil {
			if err := clearRowFailure(ctx, tx, work.AccountID, s.spec.Name, id); err != nil {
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

// PendingDetailQuery builds the selector shared by the worker and its schema tests.
func PendingDetailQuery(spec replica.ResourceSpec, account string, rolling bool, refreshBefore time.Time) (string, []any) {
	condition := spec.Detail.PendingPredicate
	args := []any{account}
	if rolling {
		condition = "NOT detail_pending AND list_item IS NOT NULL AND (detail_checked_at IS NULL OR detail_checked_at < $2)"
		args = append(args, refreshBefore)
	}
	args = append(args, spec.Name)
	query := `SELECT olist_id,list_revision FROM ` + spec.Resource.Table() + ` AS detail_row
 WHERE account_id=$1 AND ` + condition + ` AND missed_scans=0 AND deleted_at IS NULL
 AND NOT EXISTS (SELECT FROM replica_row_failures f WHERE f.account_id=detail_row.account_id
 AND f.resource=$` + fmt.Sprint(len(args)) + ` AND f.olist_id=detail_row.olist_id AND f.retry_at>statement_timestamp())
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
