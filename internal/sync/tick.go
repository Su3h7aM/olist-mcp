package sync

import (
	"context"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
)

// TickSchedule ensures the account's list jobs exist and returns dead jobs to
// the queue. Detail rows are never created here: a detail row is born in the
// list-completion transaction together with its transferred progress, before
// it can run, so a scheduler tick can never lease a detail job without its
// state. A dead detail row still restarts.
func TickSchedule(ctx context.Context, queue *jobs.Queue, accountID string, kinds []string, next time.Time) error {
	for _, kind := range kinds {
		if strings.HasSuffix(kind, jobs.DetailKindSuffix) {
			if err := queue.RestartFailedKind(ctx, kind, accountID, next); err != nil {
				return err
			}
			continue
		}
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: accountID, IdempotencyKey: kind})
		if err != nil {
			return err
		}
		if err := queue.RestartFailed(ctx, id, next); err != nil {
			return err
		}
	}
	return nil
}
