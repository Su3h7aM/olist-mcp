package replica

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// ErrWindowUnstable means that an exact page or partition cannot prove coverage.
var ErrWindowUnstable = telemetry.NewCause("window pagination or dates changed")

// WindowKey gives the SQL parameters for an account-scoped window.
func (w Window) Key(account string, resource Resource) []any {
	return []any{account, resource.Name, w.DateField, w.Start, w.End}
}

// WindowKeySQL matches the five parameters returned by Window.Key.
const WindowKeySQL = "(account_id,resource,date_field,window_start,window_end)=($1,$2,$3,$4,$5)"

// EnsureWindow registers a window before it is requested or observed. Lock the
// account first so writes that race with this transaction can fence this scope.
func (spec ResourceSpec) EnsureWindow(ctx context.Context, tx Tx, account string, window Window) error {
	_, source, ok := spec.WindowMapping(window.DateField)
	if !ok || !window.Valid() {
		return telemetry.NewCause("invalid calendar window")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO replica_window_coverage
 (account_id,resource,date_field,window_start,window_end,list_key)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, append(window.Key(account, spec.Resource), source)...)
	return err
}

// ConfirmWindowWrite fences existing proofs until the changed record is read
// back. Zero id denotes a write whose affected identity is unknown.
func (r Resource) ConfirmWindowWrite(ctx context.Context, tx Tx, account string, id, revision int64) error {
	if err := LockAccount(ctx, tx, account); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SELECT replica.fence_window_write($1,$2,$3,$4)`, account, r.Name, id, revision)
	return err
}

// LockAccount serializes an external tombstone with normal replica ingestion.
func LockAccount(ctx context.Context, tx Tx, account string) error {
	return lockResource(ctx, tx, account)
}

// StoreWindowPage ingests a page and records its distinct membership together.
// Separate partitions can observe the same ID and share the same run revision.
func (spec ResourceSpec) StoreWindowPage(ctx context.Context, tx Tx, account string, window Window, page ListPage, run, revision int64, partition int) error {
	_, source, ok := spec.WindowMapping(window.DateField)
	if !ok || !window.Valid() {
		return telemetry.NewCause("invalid calendar window")
	}
	ids := make([]int64, 0, len(page.Items))
	dates := make([]string, 0, len(page.Items))
	for _, body := range page.Items {
		item, id, err := decodeIdentified(body, ErrWindowUnstable)
		if err != nil {
			return err
		}
		var value string
		if err := json.Unmarshal(item[source], &value); err != nil {
			return ErrWindowUnstable
		}
		date, err := time.Parse(time.DateOnly, value)
		if err != nil || date.Format(time.DateOnly) != value || date.Before(window.Start) || !date.Before(window.End) {
			return ErrWindowUnstable
		}
		ids, dates = append(ids, id), append(dates, value)
	}
	if err := spec.StorePage(ctx, tx, account, page, revision, 0, false); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO replica_window_seen (account_id,run_revision,partition_index,olist_id,list_date,position)
 SELECT $1,$2,$3,id,day::date,$6+ordinality-1 FROM unnest($4::bigint[],$5::text[]) WITH ORDINALITY AS s(id,day,ordinality)
 ON CONFLICT DO NOTHING`, account, run, partition, ids, dates, page.Page.Offset)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(ids)) {
		return ErrWindowUnstable
	}
	return nil
}

// CompleteWindow publishes the proof and its exact membership under the same
// account lock as normal ingestion. The caller commits its job last.
func (spec ResourceSpec) CompleteWindow(ctx context.Context, tx Tx, account string, window Window, run int64, started, completed time.Time) error {
	mapping, source, ok := spec.WindowMapping(window.DateField)
	if !ok || !window.Valid() {
		return telemetry.NewCause("invalid calendar window")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	key := window.Key(account, spec.Resource)
	var invalidated int64
	err := tx.QueryRow(ctx, `SELECT greatest(invalidated_revision,generation) FROM replica_window_coverage WHERE `+WindowKeySQL+` AND NOT split FOR UPDATE`, key...).Scan(&invalidated)
	if errors.Is(err, pgx.ErrNoRows) || invalidated >= run {
		return ErrSweepChanged
	}
	if err != nil {
		return err
	}
	column := "p." + pgx.Identifier{mapping.DateField}.Sanitize()
	args := []any{account, spec.Name, window.Start, window.End, run, source}
	var changed bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica_window_write_fences WHERE account_id=$1 AND resource=$2)
 OR EXISTS (SELECT FROM replica_window_seen s LEFT JOIN `+spec.Table()+` p
  ON p.account_id=s.account_id AND p.olist_id=s.olist_id
  WHERE s.run_revision=$5 AND (p.olist_id IS NULL OR p.deleted_at IS NOT NULL
   OR `+column+` IS DISTINCT FROM s.list_date OR replica.order_date(p.list_item->>$6) IS DISTINCT FROM s.list_date))
 OR EXISTS (SELECT FROM `+spec.Table()+` p WHERE p.account_id=$1 AND p.deleted_at IS NULL
  AND `+column+` >= $3 AND `+column+` < $4
  AND (replica.order_date(p.list_item->>$6) IS DISTINCT FROM `+column+`
   OR (GREATEST(p.revision,p.list_revision) >= $5 AND NOT EXISTS (
    SELECT FROM replica_window_seen s WHERE s.run_revision=$5 AND s.olist_id=p.olist_id))))`, args...).Scan(&changed)
	if err != nil {
		return err
	}
	if changed {
		return ErrSweepChanged
	}
	if _, err := tx.Exec(ctx, `INSERT INTO replica_window_members AS m
  (account_id,resource,date_field,window_start,window_end,olist_id,list_date,position,misses)
 SELECT $1,$2,$3,$4,$5,p.olist_id,`+column+`,s.position,CASE WHEN s.position IS NULL THEN 1 ELSE 0 END
 FROM `+spec.Table()+` p LEFT JOIN (
  SELECT olist_id,min(position) AS position FROM replica_window_seen WHERE run_revision=$6 GROUP BY olist_id
 ) s USING (olist_id)
 WHERE p.account_id=$1 AND p.deleted_at IS NULL AND `+column+` >= $4 AND `+column+` < $5
 ON CONFLICT (account_id,resource,date_field,window_start,window_end,olist_id) DO UPDATE
 SET list_date=excluded.list_date, position=excluded.position,
  misses=CASE WHEN excluded.position IS NULL THEN LEAST(2,m.misses+1) ELSE 0 END`, append(key, run)...); err != nil {
		return err
	}
	if mapping.Immutable {
		clear := spec.clearCollectionsSQL("true")
		if spec.HasDetailStage() {
			clear += ",detail_pending=false"
		}
		if _, err := tx.Exec(ctx, `UPDATE `+spec.Table()+` p SET deleted_at=statement_timestamp(),revision=$6`+clear+`
 WHERE p.account_id=$1 AND p.deleted_at IS NULL AND p.olist_id IN (
  SELECT olist_id FROM replica_window_members WHERE `+WindowKeySQL+` AND misses=2)`, append(key, run)...); err != nil {
			return err
		}
	}
	if err := ClearWindowRun(ctx, tx, run); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE replica_window_coverage SET generation=$6, observed_at=$7, completed_at=$8,
 duration=$9, requested_at=NULL, unstable_runs=0 WHERE `+WindowKeySQL,
		append(key, run, started, completed, max(0, completed.Sub(started)))...)
	return err
}

func ClearWindowRun(ctx context.Context, tx Tx, run int64) error {
	_, err := tx.Exec(ctx, `DELETE FROM replica_window_seen WHERE run_revision=$1`, run)
	return err
}
