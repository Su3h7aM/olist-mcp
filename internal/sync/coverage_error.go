package sync

import (
	"context"
	"errors"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// recordsFailure reports whether a failed run goes on the coverage of the
// resource. A run that stops or waits for the account budget did not fail.
func recordsFailure(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() == nil && !errors.Is(err, jobs.ErrDeferred)
}

// saveFailure saves the last committed step and lets the runner retry the job.
// An outage sets its own wait. A deferred row already saved its failure.
func (s *cycle) saveFailure(ctx context.Context, work *jobs.Work, state Checkpoint, failure error) error {
	if _, deferred := errors.AsType[*deferredRow](failure); deferred || !recordsFailure(ctx, failure) {
		return failure
	}
	next := s.outageRetry(state, failure)
	saveErr := work.Save(func(ctx context.Context, tx jobs.Tx) (jobs.Progress, error) {
		if err := recordCoverageError(ctx, tx, work.AccountID, s.spec.Name, s.coverageMessage(failure)); err != nil {
			return jobs.Progress{}, err
		}
		if state.Outage == (outageState{}) && s.calls == (callTotals{}) && !s.requests.seen {
			return jobs.Progress{NextRun: next}, nil
		}
		body, err := s.encodeProgress(state)
		return jobs.Progress{Checkpoint: body, NextRun: next}, err
	})
	if saveErr != nil {
		return errors.Join(stageFailure(stageCheckpoint, telemetry.WrapCause("record sync coverage failure", saveErr)), failure)
	}
	return failure
}

// coverageMessage is the fixed text that the coverage of the resource records
// for a failed run.
func (s *cycle) coverageMessage(err error) string {
	if errors.Is(err, jobs.ErrPauseAccount) {
		return replica.CoverageAuthorizationRequired
	}
	if message := telemetry.CauseText(err); message != "" {
		return message
	}
	return s.spec.Resource.SyncFailure()
}

func recordCoverageError(ctx context.Context, tx jobs.Tx, account, resource, message string) error {
	_, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,last_error) VALUES ($1,$2,$3)
 ON CONFLICT (account_id,resource) DO UPDATE SET last_error=excluded.last_error`, account, resource, message)
	return err
}

// dependencyBlocked leaves stored children in place until this route can be probed.
func (s *cycle) dependencyBlocked(ctx context.Context, account, resource, operation string) (bool, error) {
	var blocked bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica_dependency_probes
 WHERE account_id=$1 AND resource=$2 AND operation=$3 AND retry_at>statement_timestamp())`, account, resource, operation).Scan(&blocked)
	return blocked, err
}

// recordDependencyAccess saves the refusal as soon as Olist answers. It must
// survive a later failure in another read or in the parent store.
func (s *cycle) recordDependencyAccess(ctx context.Context, account, resource, operation string, answer dependencyAnswer) error {
	switch answer {
	case dependencyRefused:
		_, err := s.pool.Exec(ctx, `INSERT INTO replica_dependency_probes (account_id,resource,operation,retry_at)
 VALUES ($1,$2,$3,statement_timestamp()+$4::interval)
 ON CONFLICT (account_id,resource,operation) DO UPDATE SET retry_at=excluded.retry_at`, account, resource, operation, jobs.ResourceProbeInterval)
		return err
	case dependencyLoaded, dependencyMissing:
		_, err := s.pool.Exec(ctx, `WITH cleared AS (
 DELETE FROM replica_dependency_probes WHERE account_id=$1 AND resource=$2 AND operation=$3
 ) UPDATE replica_coverage SET last_error=NULL WHERE account_id=$1 AND resource=$2 AND last_error=$4 AND $5`,
			account, resource, operation, jobs.ResourceUnavailableReason, replica.SyncedResource(resource).Name == "")
		return err
	default:
		return nil
	}
}
