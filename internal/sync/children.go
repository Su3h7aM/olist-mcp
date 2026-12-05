package sync

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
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
			// The sweep read every parent. The detail job takes the stored
			// rows from the database. A sweep with no eligible parent makes
			// no Olist request in this step, so it never clears an
			// authorization error; successful child pages already cleared it.
			return s.completeList(ctx, work, state, now, max(0, s.now().Sub(state.Started)), false,
				func(ctx context.Context, tx jobs.Tx, _ *Checkpoint) error {
					return s.spec.Resource.ReadySweep(ctx, tx, work.AccountID, state.Sweep)
				}, nil)
		}
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return err
		}
		state.Parent, state.ParentRevision, state.ParentOffset, state.ParentTotal = parent, revision, 0, 0
		return s.save(work, state, now, false, nil)
	}
	parent, revision, offset := state.Parent, state.ParentRevision, state.ParentOffset
	var parentLive bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM `+s.spec.Parent.Table()+` WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL)`, work.AccountID, parent).Scan(&parentLive); err != nil {
		return err
	}
	if !parentLive {
		return s.skipParent(work, state, now)
	}
	var res *olist.Response
	defer func() { failure = observationFailure(failure, s.spec.ListOperation, res, parent, &offset) }()
	res, page, err := s.readChildPage(ctx, work.AccountID, s.spec.ListOperation, []int64{parent}, offset, nil, s.spec.DecodePage)
	if err != nil {
		return err
	}
	if res.Status == http.StatusNotFound {
		return s.skipParent(work, state, now)
	}
	if res.Status != http.StatusOK {
		return errUpstreamStatus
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
	return s.save(work, state, now, true, func(ctx context.Context, tx jobs.Tx) error {
		if err := s.spec.StoreParentPage(ctx, tx, work.AccountID, parent, revision, page, complete); err != nil {
			return err
		}
		if !complete {
			return nil
		}
		// No observation here: the first list completes only when the walk
		// publishes it, so a finished parent never marks the initial load
		// done early.
		return s.spec.Resource.ReadySweep(ctx, tx, work.AccountID, state.Sweep)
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

// readChildPage reads one page of a child route. The path values are in path
// order. The parent-scoped stage reads one page per step, and the detail stage
// reads a whole collection through the same function.
func (s *cycle) readChildPage(ctx context.Context, account, operation string, ids []int64, offset int64,
	extra url.Values, decode func([]byte, int64, int64) (replica.ListPage, error)) (*olist.Response, replica.ListPage, error) {
	op, ok := catalog.ByID(operation)
	if !ok || op.Method != http.MethodGet || len(ids) != len(pathParameterNames(op.Path)) {
		return nil, replica.ListPage{}, telemetry.NewCause("invalid child operation")
	}
	params := make(url.Values)
	for name, values := range extra {
		params[name] = values
	}
	if paged(op) {
		params.Set("limit", strconv.Itoa(PageSize))
		params.Set("offset", strconv.FormatInt(offset, 10))
	} else if offset != 0 {
		return nil, replica.ListPage{}, telemetry.NewCause("unexpected child page offset")
	}
	res, err := s.read(ctx, account, operation, ids, params)
	if err != nil {
		return res, replica.ListPage{}, err
	}
	if res.Status != http.StatusOK {
		return res, replica.ListPage{}, nil
	}
	page, err := decode(res.Body, PageSize, offset)
	return res, page, err
}

// paged reports whether an operation takes both pagination parameters.
func paged(op catalog.Operation) bool {
	limit, offset := false, false
	for _, param := range op.Query {
		switch param.Name {
		case "limit":
			limit = true
		case "offset":
			offset = true
		}
	}
	return limit && offset
}

func (s *cycle) skipParent(work *jobs.Work, state Checkpoint, now time.Time) error {
	state.ParentCursor, state.Parent, state.ParentRevision, state.ParentOffset, state.ParentTotal = state.Parent, 0, 0, 0, 0
	return s.save(work, state, now, false, nil)
}
