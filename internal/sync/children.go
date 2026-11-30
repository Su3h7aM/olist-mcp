package sync

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// children lists the children of one parent per step, for a list route whose
// path names the parent. The sweep walks the parents the replica holds, in
// Olist ID order, so a large account makes progress one page at a time. Every
// page of one collection shares an observation revision, and the last page
// completes it: a complete collection tombstones the children it did not
// return.
func (s *cycle) children(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) (failure error) {
	if state.Parent == 0 {
		parent, err := nextParent(ctx, s.pool, work.AccountID, s.spec.Parent, state.ParentCursor)
		if err != nil {
			return err
		}
		if parent == 0 {
			// The sweep read every parent. The detail stage follows it, as after a list.
			state.Stage = StageDetail
			return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
				return s.spec.Resource.ReadySweep(ctx, tx, work.AccountID, state.Sweep)
			})
		}
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return err
		}
		state.Parent, state.ParentRevision, state.ParentOffset, state.ParentTotal = parent, revision, 0, 0
		return save(work, state, now, nil)
	}
	parent, revision, offset := state.Parent, state.ParentRevision, state.ParentOffset
	var res *olist.Response
	defer func() { failure = observationFailure(failure, s.spec.ListOperation, res, parent, &offset) }()
	params := make(url.Values)
	params.Set("limit", strconv.Itoa(PageSize))
	params.Set("offset", strconv.FormatInt(state.ParentOffset, 10))
	var err error
	res, err = s.read(ctx, work.AccountID, s.spec.ListOperation, []int64{state.Parent}, params)
	if err != nil {
		return err
	}
	if res.Status != http.StatusOK {
		return errUpstreamStatus
	}
	page, err := s.spec.DecodePage(res.Body, PageSize, state.ParentOffset)
	if err != nil {
		return err
	}
	if state.ParentOffset != 0 && (page.TotalUnknown || page.Page.Total != state.ParentTotal) {
		return replica.ErrSweepChanged
	}
	state.ParentTotal = page.Page.Total
	state.ParentOffset += int64(len(page.Items))
	state.Total += int64(len(page.Items))
	complete := !page.TotalUnknown && state.ParentOffset >= state.ParentTotal
	if complete {
		state.ParentCursor, state.Parent, state.ParentRevision, state.ParentOffset, state.ParentTotal = parent, 0, 0, 0, 0
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		if err := s.spec.StoreParentPage(ctx, tx, work.AccountID, parent, revision, page, complete); err != nil {
			return err
		}
		if !complete {
			return nil
		}
		duration := max(0, s.now().Sub(state.Started))
		return s.spec.Resource.ObserveList(ctx, tx, work.AccountID, state.Started, &duration)
	})
}

// nextParent returns the next parent after the cursor that the replica holds,
// or zero when the sweep reached the last one.
func nextParent(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string, parent replica.Resource, cursor int64) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, `SELECT olist_id FROM `+parent.Table()+`
 WHERE account_id=$1 AND olist_id>$2 AND deleted_at IS NULL ORDER BY olist_id LIMIT 1`, account, cursor).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}
