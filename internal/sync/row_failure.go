package sync

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	rowRetryBase = time.Minute
	rowRetryMax  = 24 * time.Hour
)

type rowFailureClass int

const (
	retryJob rowFailureClass = iota
	retryRow
	unavailableResource
)

type dependencyAnswer int

const (
	dependencyFailed dependencyAnswer = iota
	dependencyLoaded
	dependencyMissing
	dependencyRefused
)

// classifyDependency classifies the status of a read of a separate endpoint
// that one parent needs: a reference, a child collection or a related read. A
// refusal skips only that read. The own list and detail of a job do not come
// here: observationFailure makes their 403 an unavailable resource.
func classifyDependency(status int) dependencyAnswer {
	switch status {
	case http.StatusOK:
		return dependencyLoaded
	case http.StatusNotFound:
		return dependencyMissing
	case http.StatusForbidden:
		return dependencyRefused
	default:
		return dependencyFailed
	}
}

// classifyRowFailure keeps infrastructure and authorization failures, and
// deferrals, at the job level.
func classifyRowFailure(err error) (rowFailureClass, string) {
	if errors.Is(err, context.Canceled) || errors.Is(err, jobs.ErrPauseAccount) || errors.Is(err, jobs.ErrLeaseLost) ||
		errors.Is(err, jobs.ErrDeferred) {
		return retryJob, ""
	}
	if hasStatus(err, func(status int) bool { return status == http.StatusForbidden }) {
		return unavailableResource, ""
	}
	if hasStatus(err, func(status int) bool { return status == http.StatusTooManyRequests }) {
		return retryJob, ""
	}
	var db *pgconn.PgError
	if errors.As(err, &db) {
		if len(db.Code) >= 2 && (db.Code[:2] == "22" || db.Code[:2] == "23") {
			return retryRow, "store rejection"
		}
		return retryJob, ""
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) {
		return retryRow, "request failed"
	}
	if hasStatus(err, func(status int) bool { return status >= http.StatusBadRequest }) {
		return retryRow, "upstream response"
	}
	return retryRow, "invalid detail"
}

// deferredRow is a failure of one row that deferRow already committed.
type deferredRow struct{ error }

func (e *deferredRow) Unwrap() error { return e.error }

// deferRow puts a failing row in backoff, so that the other rows continue. It
// records the failure on the coverage and releases the lease for the next row.
// During an outage the job also waits. The returned error lets the runner
// report the failure after the commit.
func (s *cycle) deferRow(work *jobs.Work, state Checkpoint, now time.Time, id int64, failure error, related bool) error {
	class, reason := classifyRowFailure(failure)
	if class != retryRow {
		return failure
	}
	state.Related = nil
	next := s.outageRetry(state, failure)
	if next.IsZero() {
		next = now
	}
	// Not through save: this commit must keep the failure on the coverage.
	err := work.Save(func(ctx context.Context, tx jobs.Tx) (jobs.Progress, error) {
		if related {
			if _, err := tx.Exec(ctx, `UPDATE `+s.spec.Table()+` SET detail_pending=true WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL`, work.AccountID, id); err != nil {
				return jobs.Progress{}, err
			}
		}
		if err := s.saveRowFailure(ctx, tx, work.AccountID, id, reason, failure); err != nil {
			return jobs.Progress{}, err
		}
		body, err := s.encodeProgress(state)
		return jobs.Progress{Checkpoint: body, NextRun: next}, err
	})
	if err != nil {
		return errors.Join(stageFailure(stageCheckpoint, telemetry.WrapCause("record sync row failure", err)), failure)
	}
	return &deferredRow{failure}
}

func (s *cycle) saveRowFailure(ctx context.Context, tx jobs.Tx, account string, id int64, reason string, failure error) error {
	_, err := tx.Exec(ctx, `INSERT INTO replica_row_failures (account_id,resource,olist_id,failure_count,retry_at,reason)
 VALUES ($1,$2,$3,1,statement_timestamp()+($4::bigint * interval '1 microsecond'),$6)
 ON CONFLICT (account_id,resource,olist_id) DO UPDATE SET
 failure_count=LEAST(replica_row_failures.failure_count+1,31),
 retry_at=statement_timestamp() + (LEAST($5::numeric,$4::numeric * power(2,LEAST(replica_row_failures.failure_count,30)))::bigint * interval '1 microsecond'), reason=$6`,
		account, s.spec.Name, id, rowRetryBase.Microseconds(), rowRetryMax.Microseconds(), reason)
	if err != nil {
		return err
	}
	return recordCoverageError(ctx, tx, account, s.spec.Name, s.coverageMessage(failure))
}

func clearRowFailure(ctx context.Context, tx jobs.Tx, account, resource string, id int64) error {
	_, err := tx.Exec(ctx, `DELETE FROM replica_row_failures WHERE account_id=$1 AND resource=$2 AND olist_id=$3`, account, resource, id)
	return err
}
