package query

import (
	"context"
	"errors"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func read(ctx context.Context, pool *pgxpool.Pool, account, statement string, args ...any) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tx, err := replica.BeginRead(ctx, pool, []string{account})
	if err != nil {
		return nil, err
	}
	defer rollbackRead(ctx, tx)
	var body []byte
	err = tx.QueryRow(ctx, statement, args...).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return body, tx.Commit(ctx)
}

func rollbackRead(ctx context.Context, tx pgx.Tx) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = tx.Rollback(cleanup)
}

func listStatement(resource replica.Resource, filters string) string {
	return `WITH matching AS NOT MATERIALIZED (
  SELECT p.list_item,p.list_position FROM ` + resource.Table() + ` p
  JOIN ` + resource.ScanTable() + ` s ON s.account_id=p.account_id AND s.revision=p.scan_revision
  WHERE p.account_id=$1 AND s.ready AND p.deleted_at IS NULL` + filters + `
 )
 SELECT jsonb_build_object('itens',COALESCE((
  SELECT jsonb_agg(p.list_item ORDER BY p.list_position)
  FROM (SELECT list_item,list_position FROM matching ORDER BY list_position LIMIT $2::bigint OFFSET $3::bigint) p
 ),'[]'::jsonb),'paginacao',jsonb_build_object('limit',$2,'offset',$3,'total',(SELECT count(*) FROM matching)))
 FROM ` + resource.ScanTable() + ` WHERE account_id=$1 AND ready`
}
