package sync

import (
	"context"
	"net/http"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Related endpoints take one lease each so a long child list can make progress
// under the same rate limit and job deadlines as the parent.
func (s *cycle) loadRelated(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) (failure error) {
	pending := *state.Related
	if len(pending.Reads) == 0 || s.spec.Detail.StoreRelated == nil {
		return telemetry.NewCause("invalid related checkpoint")
	}
	request := pending.Reads[0]
	var res *olist.Response
	defer func() { failure = observationFailure(failure, request.Operation, res, pending.ID, nil) }()
	var current bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM `+s.spec.Table()+`
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND deleted_at IS NULL)`, work.AccountID, pending.ID, pending.Revision).Scan(&current); err != nil {
		return err
	}
	if !current {
		state.Related = nil
		return s.save(work, state, now, false, nil)
	}
	ids, err := relatedPathIDs(request)
	if err != nil {
		return err
	}
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	body, status, err := s.collection(ctx, work.AccountID, request.Operation, ids, false, nil)
	res = &olist.Response{Status: status, Body: body}
	if err != nil {
		return err
	}
	pending.Reads = pending.Reads[1:]
	state.Related = &pending
	if len(pending.Reads) == 0 {
		state.Related = nil
	}
	switch status {
	case http.StatusOK:
		return s.save(work, state, now, true, func(ctx context.Context, tx jobs.Tx) error {
			return s.spec.Detail.StoreRelated(ctx, tx, work.AccountID, pending.ID, pending.Revision, request, revision, body)
		})
	case http.StatusNotFound, http.StatusForbidden:
		// The parent can still supply the embedded record.
		return s.save(work, state, now, false, nil)
	default:
		return errUpstreamStatus
	}
}

// relatedPathIDs returns the path values of a related read in path order. The
// sync builds a route path in one place only.
func relatedPathIDs(read replica.RelatedRead) ([]int64, error) {
	op, ok := catalog.ByID(read.Operation)
	if !ok || op.Method != http.MethodGet {
		return nil, telemetry.NewCause("invalid related operation")
	}
	names := pathParameterNames(op.Path)
	if len(names) != len(read.PathIDs) {
		return nil, telemetry.NewCause("invalid related operation")
	}
	ids := make([]int64, len(names))
	for i, name := range names {
		if ids[i] = read.PathIDs[name]; ids[i] <= 0 {
			return nil, telemetry.NewCause("missing related path identity")
		}
	}
	return ids, nil
}
