package sync

import (
	"context"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// detailRead is the answer of the detail routes of a resource about one record.
type detailRead struct {
	// operation is the route that gave the response.
	operation string
	response  *olist.Response
	// absent reports that every detail route did not find the record. Only that
	// proves a deletion.
	absent bool
}

// readDetail reads one record on its detail route. A resource with an alternate
// detail route tries it when the first route does not find or refuses the
// record. The answer is a refusal only when both routes refuse, and a 404 when a
// route did not find the record and none returned it.
func (s *cycle) readDetail(ctx context.Context, account string, spec replica.ResourceSpec, path []int64) (detailRead, error) {
	read := func(operation string) (detailRead, error) {
		res, err := s.read(ctx, account, operation, path, nil)
		return detailRead{operation, res, err == nil && res.Status == http.StatusNotFound}, err
	}
	first, err := read(spec.Detail.Operation)
	if err != nil || spec.AlternateDetailOperation == "" ||
		first.response.Status != http.StatusNotFound && first.response.Status != http.StatusForbidden {
		return first, err
	}
	second, err := read(spec.AlternateDetailOperation)
	if err != nil {
		return second, err
	}
	switch second.response.Status {
	case http.StatusNotFound:
		second.absent = first.absent
		return second, nil
	case http.StatusForbidden:
		if first.absent {
			first.absent = false
			return first, nil
		}
	}
	return second, nil
}
