package sync

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func (s *cycle) loadChildren(ctx context.Context, account string, parentID, parentRevision int64, names []string) ([]observation, error) {
	children := make([]observation, 0, len(names))
	for _, name := range names {
		spec, ok := replica.ResourceByName(name)
		if !ok || spec.Parent != s.spec.Resource || spec.Detail.Operation == "" || spec.Detail.StoreChild == nil {
			return nil, fmt.Errorf("invalid child collection %s", name)
		}
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return nil, err
		}
		res, err := s.read(ctx, account, spec.Detail.Operation, []int64{parentID}, nil)
		if err != nil {
			return nil, err
		}
		if res.Status != http.StatusOK {
			return nil, fmt.Errorf("%s child list status %d", name, res.Status)
		}
		children = append(children, observation{
			resource: name, id: parentID, revision: revision, body: res.Body,
			parentRevision: parentRevision,
		})
	}
	return children, nil
}
