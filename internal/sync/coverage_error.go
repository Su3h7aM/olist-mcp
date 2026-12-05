package sync

import (
	"context"
	"errors"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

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

// recordDependencyAccess keeps the answer of a dependency read on the coverage
// of the resource that the route reads. A refusal records its reason. A
// resource with a job of its own clears that reason with its own reads. For any
// other resource, the next accepted read clears it.
func recordDependencyAccess(ctx context.Context, tx jobs.Tx, account, resource string, refused bool) error {
	reason := telemetry.CauseText(jobs.ErrResourceUnavailable)
	if refused {
		return recordCoverageError(ctx, tx, account, resource, reason)
	}
	if replica.SyncedResource(resource).Name != "" {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE replica_coverage SET last_error=NULL
 WHERE account_id=$1 AND resource=$2 AND last_error=$3`, account, resource, reason)
	return err
}
