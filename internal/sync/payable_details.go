package sync

import (
	"context"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const (
	payableDetailBatch         = 20
	payableDetailSweepInterval = time.Hour
)

func (s *FinancialAccounts) refreshPayableDetails(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	if state.RefreshBefore.IsZero() {
		if now.Sub(state.LastRefresh) < payableDetailSweepInterval {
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
	if state.Refreshed >= payableDetailBatch {
		return s.finish(ctx, work, state, now)
	}
	source := s.detailSource()
	source.rolling = true
	source.done = func(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
		state.LastRefresh, state.RefreshBefore = state.RefreshBefore, time.Time{}
		return s.finish(ctx, work, state, now)
	}
	source.store = func(ctx context.Context, tx replica.Tx, account string, id, revision int64, body []byte) error {
		if err := s.account.StoreDetail(ctx, tx, account, id, revision, body); err != nil {
			return err
		}
		// Marker representations are fetched on demand. Preserve a newer read.
		_, err := tx.Exec(ctx, `UPDATE replica.conta_pagar SET markers=NULL
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND markers_revision<$3`, account, id, revision)
		return err
	}
	return s.loadDetail(ctx, work, state, now, source)
}

func oldestPayableDetail(ctx context.Context, tx jobs.Tx, account string, sweep int64) (*time.Time, error) {
	var oldest *time.Time
	err := tx.QueryRow(ctx, `SELECT min(detail_checked_at) FROM replica.conta_pagar
 WHERE account_id=$1 AND scan_revision=$2 AND deleted_at IS NULL`, account, sweep).Scan(&oldest)
	return oldest, err
}
