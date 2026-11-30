package writes

import (
	"context"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
)

func (r *Result) replicaPending(err error) {
	if r.Warning == "" {
		r.Warning, r.Cause = "write_replica_pending", err
	}
}

// lookupUncertain records a read of a known target for operator review.
// Its existence or current state cannot establish whether this write ran.
func (s *Service) lookupUncertain(ctx context.Context, intent Intent, result *Result) {
	resource, id := olist.ResourceID(intent.Path)
	if id <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	path := "/" + resource + "/" + strconv.FormatInt(id, 10)
	observed := s.fetch(ctx, intent.AccountID, olist.Request{Path: path}, &result.Attempts)
	if observed != nil {
		_ = s.log.RecordLookup(ctx, intent.Key, observed.Status)
	}
}
