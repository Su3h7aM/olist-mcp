package sync

import (
	"context"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// maxDetailRefreshBatch caps one rolling-refresh cohort. It is a sync
// constant, not a registry value, so one cohort stays bounded whatever a
// resource configures.
const maxDetailRefreshBatch = 100

func refreshBatchSize(policy replica.DetailRefresh) int {
	return min(policy.Batch, maxDetailRefreshBatch)
}

func (s *cycle) refreshDetails(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) error {
	policy := s.spec.Detail.Refresh
	if state.RefreshBefore.IsZero() {
		if now.Sub(state.LastRefresh) < policy.Interval {
			return s.drainDetails(ctx, work, state, now)
		}
		done, err := s.spec.Resource.LoadDone(ctx, s.pool, work.AccountID)
		if err != nil {
			return err
		}
		if !done {
			// The first load already checked every detail. Start its
			// clock now instead of rechecking.
			state.LastRefresh = now
			return s.drainDetails(ctx, work, state, now)
		}
		// The first load already checked every detail. Freeze a new cohort
		// at its start so refreshed and newly changed records leave it.
		state.RefreshBefore = now
		state.Refreshed = 0
	}
	if state.Refreshed >= refreshBatchSize(policy) {
		// Close the batch: the cohort served its run. Advance the refresh
		// clock to the cohort start and drop the cutoff and the count, so
		// the next run freezes a new cohort instead of draining nothing on
		// a past deadline forever.
		state.LastRefresh = state.RefreshBefore
		state.RefreshBefore = time.Time{}
		state.Refreshed = 0
		return s.drainDetails(ctx, work, state, now)
	}
	return s.loadDetail(ctx, work, state, now, true)
}
