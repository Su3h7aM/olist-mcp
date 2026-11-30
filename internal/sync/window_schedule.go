package sync

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	windowPollInterval = 30 * time.Second
	maxWindowDemand    = 8
)

// RequestWindows queues a bounded batch of missing or stale calendar windows.
// A split month wakes its days. A demand shares the normal post-run gap and
// never takes over an active window or resets a retry checkpoint.
func RequestWindows(ctx context.Context, pool *pgxpool.Pool, account string, resource replica.Resource, windows []replica.Window, now func() time.Time) (time.Duration, error) {
	spec, ok := replica.ResourceByName(resource.Name)
	if !ok || spec.Resource != resource {
		return 0, telemetry.NewCause("invalid window resource")
	}
	nowAt := now().UTC()
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, window := range windows[:min(len(windows), maxWindowDemand)] {
			if err := spec.EnsureWindow(ctx, tx, account, window); err != nil {
				return err
			}
			// Mark the canonical unit or each existing day of a split month. A fresh
			// proof needs no demand. Keep the first request time for fair service.
			_, err := tx.Exec(ctx, `WITH extent AS (
    SELECT split FROM replica_window_coverage WHERE `+replica.WindowKeySQL+`
   ) UPDATE replica_window_coverage c SET requested_at=COALESCE(requested_at,$6)
   FROM extent WHERE c.account_id=$1 AND c.resource=$2 AND c.date_field=$3 AND NOT c.split
    AND CASE WHEN extent.split THEN c.window_start >= $4 AND c.window_end <= $5
             ELSE c.window_start=$4 AND c.window_end=$5 END
    AND (generation IS NULL OR observed_at+$7::interval < $6)`, append(window.Key(account, resource), nowAt, resource.Interval)...)
			if err != nil {
				return err
			}
		}
		if len(windows) == 0 {
			return nil
		}
		kind := windowJobKind(spec)
		return jobs.RequestRunTx(ctx, tx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind})
	})
	if err != nil {
		return 0, err
	}
	return defaultListEstimate, nil
}

func (s *cycle) pickWindow(ctx context.Context, tx jobs.Tx, account string, now time.Time, lastClass int) (*replica.Window, int, error) {
	mappings := s.spec.WindowMappings()
	fields := make([]string, 0, len(mappings))
	current := replica.MonthWindow(mappings[0].DateField, now)
	for _, mapping := range mappings {
		fields = append(fields, mapping.DateField)
		current.DateField = mapping.DateField
		if err := s.spec.EnsureWindow(ctx, tx, account, current); err != nil {
			return nil, 0, err
		}
		if err := s.seedHistoricalWindow(ctx, tx, account, current); err != nil {
			return nil, 0, err
		}
	}
	// Serve new current windows first. Rotate among demand, current refresh,
	// and historical backfill, with newest month first inside routine work.
	var window replica.Window
	var class int
	err := tx.QueryRow(ctx, `WITH candidates AS (
  SELECT date_field,window_start,window_end,requested_at,CASE
   WHEN window_start >= $3 AND window_start < $4 AND completed_at IS NULL THEN 0
   WHEN requested_at IS NOT NULL THEN 1
   WHEN window_start >= $3 AND window_start < $4 THEN 2
   ELSE 3 END AS class
  FROM replica_window_coverage
  WHERE account_id=$1 AND resource=$2 AND NOT split AND next_run_at <= $5
   AND (requested_at IS NOT NULL OR window_start >= $3 AND window_start < $4
        OR window_start < $3 AND generation IS NULL)
 ) SELECT date_field,window_start,window_end,class FROM candidates
  ORDER BY CASE WHEN class=0 THEN 0 ELSE (class-$6+2)%3+1 END,
           requested_at NULLS LAST, date_trunc('month',window_start) DESC, window_start, array_position($7::text[],date_field)
  LIMIT 1`, account, s.spec.Name, current.Start, current.End, now, lastClass, fields).
		Scan(&window.DateField, &window.Start, &window.End, &class)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, nil
	}
	return &window, class, err
}

// The full sweep gives the lower bound for routine backfill. Empty months
// inside that bound are still observed and can publish an empty proof.
func (s *cycle) seedHistoricalWindow(ctx context.Context, tx jobs.Tx, account string, current replica.Window) error {
	_, source, _ := s.spec.WindowMapping(current.DateField)
	column := pgx.Identifier{current.DateField}.Sanitize()
	var start time.Time
	err := tx.QueryRow(ctx, `WITH oldest AS (
  SELECT `+column+` AS day FROM `+s.spec.Table()+` p
  WHERE account_id=$1 AND deleted_at IS NULL AND list_item IS NOT NULL AND `+column+` < $4
   AND EXISTS (SELECT FROM replica_coverage WHERE account_id=$1 AND resource=$2 AND list_revision=p.scan_revision)
   AND EXISTS (SELECT FROM replica_window_coverage WHERE account_id=$1 AND resource=$2 AND date_field=$3
    AND window_start=$4 AND (completed_at IS NOT NULL OR split))
  ORDER BY `+column+` LIMIT 1
 ) SELECT month::date FROM oldest, LATERAL generate_series(
  $4::date::timestamp-interval '1 month',date_trunc('month',day::timestamp),interval '-1 month') month
 WHERE NOT EXISTS (SELECT FROM replica_window_coverage
   WHERE account_id=$1 AND resource=$2 AND date_field=$3 AND window_start=month::date
    AND window_end=(month+interval '1 month')::date)
 ORDER BY month DESC LIMIT 1`, account, s.spec.Name, current.DateField, current.Start).Scan(&start)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// pickWindow already holds the account lock.
	_, err = tx.Exec(ctx, `INSERT INTO replica_window_coverage (account_id,resource,date_field,window_start,window_end,list_key)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, account, s.spec.Name, current.DateField, start, start.AddDate(0, 1, 0), source)
	return err
}

func (s *cycle) splitWindow(ctx context.Context, tx jobs.Tx, account string, month replica.Window) error {
	key := month.Key(account, s.spec.Resource)
	_, err := tx.Exec(ctx, `WITH old AS (
  SELECT list_key,requested_at FROM replica_window_coverage WHERE `+replica.WindowKeySQL+`
 ), split AS (
  UPDATE replica_window_coverage SET split=true,generation=NULL,requested_at=NULL WHERE `+replica.WindowKeySQL+`
 ) INSERT INTO replica_window_coverage (account_id,resource,date_field,window_start,window_end,list_key,requested_at)
  SELECT $1,$2,$3,day::date,day::date+1,list_key,requested_at FROM old,
   generate_series($4::date::timestamp,($5::date-1)::timestamp,interval '1 day') day
  ON CONFLICT (account_id,resource,date_field,window_start,window_end) DO UPDATE
  SET requested_at=COALESCE(replica_window_coverage.requested_at,excluded.requested_at)`, key...)
	return err
}
