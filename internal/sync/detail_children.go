package sync

import (
	"context"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func (s *cycle) loadChildren(ctx context.Context, account string, parentID, parentRevision int64, names []string) ([]observation, error) {
	children := make([]observation, 0, len(names))
	for _, name := range names {
		spec, ok := replica.ResourceByName(name)
		if !ok || spec.Parent != s.spec.Resource || spec.Detail.Operation == "" || spec.Detail.StoreChild == nil {
			return nil, telemetry.NewCause("invalid child collection")
		}
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return nil, err
		}
		res, err := s.read(ctx, account, spec.Detail.Operation, []int64{parentID}, nil)
		if err != nil {
			return nil, observationFailure(err, spec.Detail.Operation, res, parentID, nil)
		}
		if res.Status == http.StatusNoContent && spec.Detail.EmptyOnNoContent {
			res.Body = []byte("[]")
		} else if res.Status != http.StatusOK {
			return nil, observationFailure(errUpstreamStatus, spec.Detail.Operation, res, parentID, nil)
		}
		children = append(children, observation{
			resource: name, operation: spec.Detail.Operation, id: parentID, revision: revision, body: res.Body,
			parentRevision: parentRevision, status: res.Status,
		})
	}
	return children, nil
}
