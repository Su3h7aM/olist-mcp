package sync

import (
	"context"
	"net/http"
	"strconv"
	"strings"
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
		return save(work, state, now, nil)
	}
	op, ok := catalog.ByID(request.Operation)
	if !ok || op.Method != http.MethodGet || len(op.PathParams) != len(request.PathIDs) {
		return telemetry.NewCause("invalid related operation")
	}
	path := op.Path
	for _, param := range op.PathParams {
		value := request.PathIDs[param.Name]
		if value <= 0 {
			return telemetry.NewCause("missing related path identity")
		}
		path = strings.Replace(path, "{"+param.Name+"}", strconv.FormatInt(value, 10), 1)
	}
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	res, err = s.fetch(ctx, work.AccountID, olist.Request{Path: path})
	if err != nil {
		return err
	}
	pending.Reads = pending.Reads[1:]
	state.Related = &pending
	if len(pending.Reads) == 0 {
		state.Related = nil
	}
	switch res.Status {
	case http.StatusOK:
		return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
			return s.spec.Detail.StoreRelated(ctx, tx, work.AccountID, pending.ID, pending.Revision, request, revision, res.Body)
		})
	case http.StatusNotFound, http.StatusForbidden:
		// The parent can still supply the embedded record.
		return save(work, state, now, nil)
	default:
		return errUpstreamStatus
	}
}
