package sync

import (
	"context"
	"encoding/json"
	"errors"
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

// runDetail takes one detail with its children or one related read per lease.
// The job requeues at once while work may remain so earlier ready jobs can run
// before its next turn.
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
		state.Outage = s.requests.after(state.Outage)
		if restartErr := work.SaveCheckpoint(now.Add(sweepRetry), func(context.Context, jobs.Tx) (json.RawMessage, error) {
			return encodeCheckpoint(state)
		}); restartErr != nil {
			return stageFailure(stageCheckpoint, telemetry.WrapCause("record sync detail retry", restartErr))
		}
		return nil
	}
	return s.saveFailure(ctx, work, state, err)
}

func (s *cycle) detail(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) error {
	if state.Related != nil {
		return s.loadRelated(ctx, work, state, now)
	}
	if s.spec.Detail.Store == nil {
		return s.drainDetails(ctx, work, state)
	}
	return s.loadDetail(ctx, work, state, now, false)
}

// drainDetails closes a detail run with no more work: it recomputes the load
// state and sleeps until the next row is due or a list wakes it. A list cannot
// wake a job that a lease runs, so the wake time also looks for pending rows
// that arrived after the selection. The backstop keeps the job alive.
func (s *cycle) drainDetails(ctx context.Context, work *jobs.Work, state Checkpoint) error {
	err := s.saveDynamic(work, &state, false, func(ctx context.Context, tx jobs.Tx) (time.Time, error) {
		if err := s.spec.Resource.RefreshLoadState(ctx, tx, work.AccountID); err != nil {
			return time.Time{}, err
		}
		var delay time.Duration
		query, args := detailWakeQuery(s.spec, work.AccountID)
		if err := tx.QueryRow(ctx, query, args...).Scan(&delay); err != nil {
			return time.Time{}, err
		}
		return s.now().UTC().Add(max(time.Minute, delay)), nil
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
	table := s.spec.Resource.Table()
	query, args := PendingDetailQuery(s.spec, work.AccountID, rolling)
	var id int64
	var listRevision *int64
	err := s.pool.QueryRow(ctx, query, args...).Scan(&id, &listRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		if !rolling && s.spec.RefreshesDetails() {
			return s.loadDetail(ctx, work, state, now, true)
		}
		return s.drainDetails(ctx, work, state)
	}
	if err != nil {
		return err
	}
	var res *olist.Response
	operation := policy.Operation
	defer func() {
		failure = observationFailure(failure, operation, res, id, nil)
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
	answered, err := s.readDetail(ctx, work.AccountID, s.spec, pathValues)
	res, operation = answered.response, answered.operation
	if err != nil {
		return err
	}
	if res.Status == http.StatusNotFound {
		// Only complete sweeps count a missing record toward a tombstone. A
		// negative detail observation keeps both revision guards but never
		// advances the row revision: a newer detail miss must not suppress
		// the older list miss that the sweep still has to count.
		return s.save(work, state, now, false, func(ctx context.Context, tx jobs.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE `+table+` SET detail=NULL,detail_pending=false,detail_checked_at=statement_timestamp()`+
				policy.MissingFields+observedRow(policy), work.AccountID, id, listRevision, revision)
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
		// A store leaves a newer record as it is. When no later list read or
		// write explains that, the row would stay first in line and take every
		// turn of the job, so it fails like any other detail of one row.
		var refused bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM `+table+observedRow(policy)+`
 AND missed_scans=0 AND deleted_at IS NULL AND (detail_checked_at IS NULL OR detail_checked_at<transaction_timestamp()))`,
			work.AccountID, id, listRevision, revision).Scan(&refused); err != nil {
			return err
		}
		if refused {
			return errDetailNotApplied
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
		if rolling && policy.RefreshClearsMarkers {
			// Marker representations are fetched on demand. Preserve a newer read.
			_, err := tx.Exec(ctx, `UPDATE `+table+` SET markers_present=false
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND markers_revision<$3`, work.AccountID, id, revision)
			return err
		}
		return nil
	})
}

var errDetailNotApplied = telemetry.NewCause("detail did not replace the stored record")

// observedRow matches the row of one detail observation while no newer list
// read, detail or write replaced what the selection saw. Its parameters are the
// account, the record, the selected list revision and the observation revision.
func observedRow(policy replica.DetailPolicy) string {
	return ` WHERE account_id=$1 AND olist_id=$2 AND list_revision IS NOT DISTINCT FROM $3 AND revision<$4` + policy.MissingGuard
}

// PendingDetailQuery builds the selector shared by the worker and its schema tests.
func PendingDetailQuery(spec replica.ResourceSpec, account string, rolling bool) (string, []any) {
	args := []any{account, spec.Name}
	if !rolling {
		return "SELECT olist_id,list_revision" + firstDetailRow(spec, false), args
	}
	// If the oldest eligible row is too recent, all later rows are too recent.
	// Apply the age check after LIMIT so the index can stop at that first row.
	return `SELECT olist_id,list_revision FROM (SELECT olist_id,list_revision,detail_checked_at` + firstDetailRow(spec, true) + `) AS oldest
 WHERE detail_checked_at IS NULL OR detail_checked_at < statement_timestamp()-$3::interval`, append(args, spec.Cadence.DetailRound)
}

func detailWakeQuery(spec replica.ResourceSpec, account string) (string, []any) {
	query := `SELECT LEAST($3::interval,(SELECT min(retry_at)-statement_timestamp() FROM replica_row_failures
 WHERE account_id=$1 AND resource=$2 AND retry_at>statement_timestamp())`
	args := []any{account, spec.Name, spec.Cadence.List}
	if spec.Detail.Store != nil {
		query += `,(SELECT interval '0'` + firstDetailRow(spec, false) + `)`
	}
	if spec.RefreshesDetails() {
		query += `,(SELECT COALESCE(detail_checked_at-statement_timestamp()+$4::interval,interval '0')` + firstDetailRow(spec, true) + `)`
		args = append(args, spec.Cadence.DetailRound)
	}
	return query + ")", args
}

func firstDetailRow(spec replica.ResourceSpec, rolling bool) string {
	condition := spec.Detail.PendingPredicate
	if rolling {
		condition = "NOT detail_pending AND list_item IS NOT NULL"
	}
	return ` FROM ` + spec.Resource.Table() + ` AS detail_row
 WHERE account_id=$1 AND ` + condition + ` AND missed_scans=0 AND deleted_at IS NULL
 AND NOT EXISTS (SELECT FROM replica_row_failures f WHERE f.account_id=detail_row.account_id
 AND f.resource=$2 AND f.olist_id=detail_row.olist_id AND f.retry_at>statement_timestamp())
 ORDER BY ` + spec.Detail.DetailOrder(rolling) + ` LIMIT 1`
}

// parentID reads the Olist ID of the parent of one child row.
func (s *cycle) parentID(ctx context.Context, table, column, account string, id int64) (int64, error) {
	var parent int64
	err := s.pool.QueryRow(ctx, `SELECT parent.olist_id FROM `+s.spec.Parent.Table()+` parent
 JOIN `+table+` child ON child.`+column+`=parent.id
 WHERE child.account_id=$1 AND child.olist_id=$2`, account, id).Scan(&parent)
	return parent, err
}
