package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

// AccountBySlug returns the account with the slug, in any status. It reads the
// accounts table only and opens no secret. The error is ErrNotFound when no
// account has the slug.
func (s *Store) AccountBySlug(ctx context.Context, slug string) (accounts.Account, error) {
	var a accounts.Account
	err := s.pool.QueryRow(ctx, "SELECT id::text,slug,name,status FROM accounts WHERE slug=$1", slug).Scan(&a.ID, &a.Slug, &a.Name, &a.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.Account{}, ErrNotFound
	}
	if err != nil {
		return accounts.Account{}, fmt.Errorf("read account: %w", err)
	}
	return a, nil
}
