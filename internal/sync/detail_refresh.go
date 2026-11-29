package sync

import (
	"context"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func (s *cycle) refreshDetails(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) error {
	policy := s.spec.Detail.Refresh
	if state.RefreshBefore.IsZero() {
		if now.Sub(state.LastRefresh) < policy.Interval {
			return s.finish(ctx, work, state, now)
		}
		// The first load already checked every detail. Freeze later cohorts at the
		// list start so refreshed and newly changed records leave the cohort.
		if state.LastFull.IsZero() {
			state.LastRefresh = state.Started
			return s.finish(ctx, work, state, now)
		}
		state.RefreshBefore = state.Started
	}
	if state.Refreshed >= policy.Batch {
		return s.finish(ctx, work, state, now)
	}
	return s.loadDetail(ctx, work, state, now, true)
}

func oldestDetail(ctx context.Context, tx jobs.Tx, resource replica.Resource, account string, sweep int64) (*time.Time, error) {
	var oldest *time.Time
	err := tx.QueryRow(ctx, `SELECT min(detail_checked_at) FROM `+resource.Table()+`
 WHERE account_id=$1 AND scan_revision=$2 AND deleted_at IS NULL`, account, sweep).Scan(&oldest)
	return oldest, err
}
