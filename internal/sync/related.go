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
	defer func() {
		failure = observationFailure(failure, request.Operation, res, pending.ID, nil)
		if failure != nil && ctx.Err() == nil {
			failure = s.deferRow(work, state, now, pending.ID, failure, true)
		}
	}()
	var current bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM `+s.spec.Table()+`
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND deleted_at IS NULL)`, work.AccountID, pending.ID, pending.Revision).Scan(&current); err != nil {
		return err
	}
	if !current {
		state.Related = nil
		return s.save(work, state, now, false, nil)
	}
	resource := request.Resource
	if resource == "" {
		// A checkpoint that was saved before reads named their resource.
		resource = s.spec.Name
	}
	blocked, err := s.dependencyBlocked(ctx, work.AccountID, resource, request.Operation)
	if err != nil {
		return err
	}
	var revision int64
	var body []byte
	answer := dependencyMissing
	if !blocked {
		ids, err := relatedPathIDs(request)
		if err != nil {
			return err
		}
		revision, err = replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return err
		}
		var status int
		body, status, err = s.collection(ctx, work.AccountID, request.Operation, ids, false, nil)
		res = &olist.Response{Status: status, Body: body}
		if err != nil {
			return err
		}
		answer = classifyDependency(status)
		if answer == dependencyFailed {
			return errUpstreamStatus
		}
		if err := s.recordDependencyAccess(ctx, work.AccountID, resource, request.Operation, answer); err != nil {
			return err
		}
	}
	pending.Reads = pending.Reads[1:]
	state.Related = &pending
	if len(pending.Reads) == 0 {
		state.Related = nil
	}
	// A missing or refused record keeps what the parent embeds.
	loaded := answer == dependencyLoaded
	return s.save(work, state, now, loaded, func(ctx context.Context, tx jobs.Tx) error {
		if loaded {
			if err := s.spec.Detail.StoreRelated(ctx, tx, work.AccountID, pending.ID, pending.Revision, request, revision, body); err != nil {
				return err
			}
		}
		if state.Related == nil {
			return clearRowFailure(ctx, tx, work.AccountID, s.spec.Name, pending.ID)
		}
		return nil
	})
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
