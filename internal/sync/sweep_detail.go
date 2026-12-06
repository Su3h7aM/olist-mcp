package sync

import (
	"context"
	"slices"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// sweepConfirmation is the detail check of the second misses of a full list
// whose pages are all stored.
type sweepConfirmation struct {
	// After is the last candidate checked. The check goes in ID order.
	After int64
	// Missing holds the candidates that the detail route did not find, and
	// Retained those that it returned, also when their detail could not be
	// stored. The other candidates stay unpublished, with no tombstone.
	Missing, Retained []int64 `json:",omitempty"`
}

// confirmBatchSize and confirmBatchTime bound the detail checks of one lease,
// whichever comes first: no check starts after the time limit. Each check
// commits with its result, so a deferral or a failure loses at most the check
// in progress, and the bounds only give the worker back to the queue at regular
// times. At the default share (15 reads a minute) one minute checks about 15
// candidates; at a high share, 50 checks stop the lease. The incremental list
// does not run between two batches: the checkpoint holds one list cursor, and
// the sweep keeps it until it publishes.
const (
	confirmBatchSize = 50
	confirmBatchTime = time.Minute
)

// confirmSweepMisses checks each second miss of the sweep one time, in ID
// order, and publishes when no candidate is left. A candidate without an answer
// gets no tombstone, and the next full sweep checks it again, so one record
// that always fails cannot hold the list.
func (s *cycle) confirmSweepMisses(ctx context.Context, work *jobs.Work, state *Checkpoint, now time.Time) error {
	started := s.now()
	for checked := 0; ; checked++ {
		id, found, err := s.spec.NextSweepMiss(ctx, s.pool, work.AccountID, state.Sweep, state.Confirm.After, nil)
		if err != nil {
			return err
		}
		if !found {
			readSucceeded := len(state.Confirm.Missing) > 0 || len(state.Confirm.Retained) > 0
			return s.publishList(ctx, work, *state, now, readSucceeded, nil)
		}
		if checked > 0 && s.now().Sub(started) >= confirmBatchTime {
			return work.Save(func(context.Context, jobs.Tx) (jobs.Progress, error) {
				return jobs.Progress{NextRun: now}, nil
			})
		}
		// Only a commit that returns the job to the queue clears its attempts.
		// After a failed run the batch is one check, so that failures between
		// committed checks do not add up to a dead job.
		last := work.Attempts > 0 || checked+1 >= confirmBatchSize
		released, err := s.confirmSweepMiss(ctx, work, state, id, last, now)
		if err != nil || released {
			return err
		}
	}
}

// confirmSweepMiss checks one candidate and commits the result. The commit
// returns the job to the queue after the last check of the batch, or during an
// outage. It reports whether it did.
func (s *cycle) confirmSweepMiss(ctx context.Context, work *jobs.Work, state *Checkpoint, id int64, last bool, now time.Time) (released bool, err error) {
	path := []int64{id}
	if column, ok := s.spec.ParentColumn(); ok {
		parent, err := s.parentID(ctx, s.spec.Table(), column, work.AccountID, id)
		if err != nil {
			return false, err
		}
		path = []int64{parent, id}
	}
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return false, err
	}
	answered, err := s.readDetail(ctx, work.AccountID, s.spec, path)
	response := answered.response
	answer := dependencyFailed
	if err == nil {
		answer = classifyDependency(response.Status)
	}
	if answer == dependencyMissing && !answered.absent {
		// One route did not find the record and the other refused to answer.
		answer = dependencyRefused
	}
	// A refusal is no answer about this record, and no fault of the row.
	var failure error
	var reason string
	if answer == dependencyFailed {
		if err == nil {
			err = errUpstreamStatus
		}
		failure = observationFailure(err, answered.operation, response, id, nil)
		var class rowFailureClass
		if class, reason = classifyRowFailure(failure); ctx.Err() != nil || class != retryRow {
			return false, failure
		}
	}
	// Keep the previous cursor if the commit fails.
	confirm := *state.Confirm
	confirm.After = id
	next := s.outageRetry(*state, failure)
	outage := !next.IsZero()
	if last && !outage {
		next = now
	}
	err = work.Save(func(ctx context.Context, tx jobs.Tx) (jobs.Progress, error) {
		if err := s.spec.Resource.CheckSweep(ctx, tx, work.AccountID, state.Sweep); err != nil {
			return jobs.Progress{}, err
		}
		switch {
		case failure != nil:
			if err := s.saveRowFailure(ctx, tx, work.AccountID, id, reason, failure); err != nil {
				return jobs.Progress{}, err
			}
		case answer == dependencyMissing:
			if err := clearRowFailure(ctx, tx, work.AccountID, s.spec.Name, id); err != nil {
				return jobs.Progress{}, err
			}
			confirm.Missing = append(slices.Clip(confirm.Missing), id)
		case answer == dependencyLoaded:
			if err := s.storeSweepDetail(ctx, tx, work.AccountID, id, revision, response.Body); err != nil {
				return jobs.Progress{}, err
			}
			// Olist returned the record, so it exists also without a stored detail.
			confirm.Retained = append(slices.Clip(confirm.Retained), id)
		}
		progress := *state
		progress.Confirm = &confirm
		body, err := s.encodeProgress(progress)
		return jobs.Progress{Checkpoint: body, NextRun: next}, err
	})
	if err != nil {
		return false, err
	}
	state.Confirm = &confirm
	if outage {
		return true, &deferredRow{failure}
	}
	return !next.IsZero(), nil
}

// storeSweepDetail stores the detail of a candidate, or records its row failure
// when the detail cannot be stored.
func (s *cycle) storeSweepDetail(ctx context.Context, tx jobs.Tx, account string, id, revision int64, body []byte) error {
	// A malformed detail can fail after writing dependent rows. Roll back its
	// writes so that the other candidates can proceed. The next sweep checks
	// this one again.
	if _, err := tx.Exec(ctx, `SAVEPOINT sweep_detail`); err != nil {
		return err
	}
	failure := storeObservedDetail(ctx, tx, account, s.spec, id, revision, body)
	if failure != nil {
		class, reason := classifyRowFailure(failure)
		if class != retryRow {
			return failure
		}
		if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT sweep_detail`); err != nil {
			return err
		}
		if err := s.saveRowFailure(ctx, tx, account, id, reason, failure); err != nil {
			return err
		}
	} else if err := clearRowFailure(ctx, tx, account, s.spec.Name, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `RELEASE SAVEPOINT sweep_detail`)
	return err
}
