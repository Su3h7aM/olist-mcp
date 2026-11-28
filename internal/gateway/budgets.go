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

func loadBudgetShares(store *storage.Store, budgets *ratelimit.Registry) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := store.AccountSummaries(ctx)
	if err != nil {
		return fmt.Errorf("load account budget shares: %w", err)
	}
	for _, account := range list {
		if err := budgets.For(account.ID).SetShare(account.BudgetShare); err != nil {
			return fmt.Errorf("load account budget shares: %w", err)
		}
	}
	return nil
}

func (s *budgetAccountStore) UpdateBudgetShare(ctx context.Context, slug string, share accounts.BudgetShare, event storage.AuditEvent) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.Store.UpdateBudgetShare(ctx, slug, share, event)
	if err != nil {
		return "", err
	}
	return id, s.budgets.For(id).SetShare(share)
}
