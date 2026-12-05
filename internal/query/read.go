package query

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func read(ctx context.Context, pool *pgxpool.Pool, account string, listResource replica.Resource, statement string, args ...any) ([]byte, error) {
	return readRoute(ctx, pool, account, listResource, replica.PrimaryRoute, statement, args...)
}

// readRoute reads like read, with the freshness of one list route.
func readRoute(ctx context.Context, pool *pgxpool.Pool, account string, listResource replica.Resource, route replica.ListRoute, statement string, args ...any) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tx, err := replica.BeginSnapshotRead(ctx, pool, []string{account})
	if err != nil {
		return nil, err
	}
	defer rollbackRead(ctx, tx)
	if listResource.Name != "" {
		order, fresh, err := listFresh(ctx, tx, account, listResource, route)
		if err != nil || !fresh {
			return nil, err
		}
		args = append(args, order)
	}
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

func listFresh(ctx context.Context, tx pgx.Tx, account string, resource replica.Resource, route replica.ListRoute) (string, bool, error) {
	var observedAt *time.Time
	var now time.Time
	var order string
	coverage, args := "replica.read_list_coverage($1,$2)", []any{account, resource.Name}
	if resource.HasAlternateList() {
		coverage, args = "replica.read_list_route_coverage($1,$2,$3)", append(args, route.Name())
	}
	err := tx.QueryRow(ctx, `SELECT list_observed_at,statement_timestamp(),list_order FROM `+coverage,
		args...).Scan(&observedAt, &now, &order)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	_, fresh := resource.Freshness(now, observedAt)
	return order, fresh, err
}

func rollbackRead(ctx context.Context, tx pgx.Tx) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = tx.Rollback(cleanup)
}

func listStatement(resource replica.Resource, filters string, orderParameter int) string {
	return routeListStatement(resource, replica.PrimaryRoute, filters, orderParameter)
}

func routeListStatement(resource replica.Resource, route replica.ListRoute, filters string, orderParameter int) string {
	direction := "$" + strconv.Itoa(orderParameter)
	order := `CASE WHEN list_position IS NULL AND ` + direction + `='id_desc' THEN -1 ELSE list_position END,
  CASE WHEN list_position IS NULL AND ` + direction + `='id_desc' THEN olist_id END DESC, olist_id`
	return `WITH members AS NOT MATERIALIZED (
  SELECT list_item,list_position,olist_id FROM ` + replica.PublishedListTable + `
  WHERE account_id=$1 AND table_name='` + resource.Name + `' AND route='` + route.Name() + `'
 ), matching AS NOT MATERIALIZED (SELECT p.list_item,p.list_position,p.olist_id FROM members p WHERE true` + filters + `)
 SELECT jsonb_build_object('itens',COALESCE((
  SELECT jsonb_agg(p.list_item ORDER BY ` + order + `)
  FROM (SELECT list_item,list_position,olist_id FROM matching ORDER BY ` + order + ` LIMIT $2::bigint OFFSET $3::bigint) p
 ),'[]'::jsonb),'paginacao',jsonb_build_object('limit',$2,'offset',$3,'total',(SELECT count(*) FROM matching)))`
}

func pageArgs(account string, op catalog.Operation, params url.Values) ([]any, int, bool) {
	limit, offset := int64(100), int64(0)
	recognized := 0
	for name, dst := range map[string]*int64{"limit": &limit, "offset": &offset} {
		values, present := params[name]
		if !present {
			continue
		}
		param, ok := op.QueryParameter(name)
		if !ok || len(values) != 1 || !param.Valid(values[0]) {
			return nil, 0, false
		}
		value, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil {
			return nil, 0, false
		}
		*dst = value
		recognized++
	}
	return []any{account, limit, offset}, recognized, limit >= 1 && limit <= 100 && offset >= 0
}

const detailCurrent = "detail_checked_at >= statement_timestamp() - $%d::interval"

func readDetail(ctx context.Context, pool *pgxpool.Pool, resource replica.Resource, account string, id int64, params url.Values, column, freshness string) ([]byte, error) {
	if id <= 0 || len(params) != 0 {
		return nil, nil
	}
	args := []any{account, id}
	// A detail-only change is visible only to a new detail check, so the
	// detail window is one list period, shorter than the list freshness.
	if column == "detail" {
		freshness += " AND " + fmt.Sprintf(detailCurrent, 3)
		args = append(args, resource.Cadence.List)
	}
	return read(ctx, pool, account, replica.Resource{}, `SELECT `+column+` FROM `+resource.Table()+`
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL AND missed_scans=0 AND `+freshness, args...)
}

func readMarkers(ctx context.Context, pool *pgxpool.Pool, resource replica.Resource, account string, id int64, params url.Values, freshness string) ([]byte, error) {
	if id <= 0 || len(params) != 0 {
		return nil, nil
	}
	return read(ctx, pool, account, replica.Resource{}, `SELECT replica.read_markers($3,account_id,id,markers_revision)
 FROM `+resource.Table()+` WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL AND missed_scans=0
 AND markers_present AND `+freshness, account, id, resource.Name)
}
