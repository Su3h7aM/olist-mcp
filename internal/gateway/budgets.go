package gateway

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type budgetAccountStore struct {
	*storage.Store
	budgets *ratelimit.Registry
	mu      sync.Mutex
}

func loadBudgetSchedules(store *storage.Store, budgets *ratelimit.Registry) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := store.AccountSummaries(ctx)
	if err != nil {
		return fmt.Errorf("load account budget schedules: %w", err)
	}
	for _, account := range list {
		if err := budgets.For(account.ID).SetSchedule(account.Budget); err != nil {
			return fmt.Errorf("load account budget schedules: %w", err)
		}
	}
	return nil
}

func (s *budgetAccountStore) UpdateBudgetSchedule(ctx context.Context, slug string, schedule *accounts.Schedule, event storage.AuditEvent) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.Store.UpdateBudgetSchedule(ctx, slug, schedule, event)
	if err != nil {
		return "", err
	}
	return id, s.budgets.For(id).SetSchedule(schedule)
}
