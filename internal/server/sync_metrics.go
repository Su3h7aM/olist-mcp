package server

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// SyncMetrics returns the health of the replica sync at the time of a scrape.
// status is the one of the dashboard (admin.Sync.Status). The labels are
// accounts, resources and job stages, so no series names a record.
func SyncMetrics(logger *slog.Logger, status func(context.Context, time.Time) ([]admin.AccountSync, error)) telemetry.Collector {
	var mu sync.Mutex
	var cached []telemetry.Family
	var expires time.Time
	return func(ctx context.Context) []telemetry.Family {
		mu.Lock()
		defer mu.Unlock()
		if time.Now().Before(expires) {
			return cached
		}
		ctx, cancel := context.WithTimeout(ctx, listTimeout)
		defer cancel()
		resource := []string{"account", "resource"}
		success := telemetry.Family{Name: "gateway_sync_scrape_success", Kind: telemetry.KindGauge,
			Help: "1 when the scrape could read the sync status, 0 when it could not."}
		pending := telemetry.Family{Name: "gateway_sync_oldest_pending_detail_seconds", Kind: telemetry.KindGauge, Labels: resource,
			Help: "How long the pending detail that waits longest has waited. Absent when none is pending."}
		backoff := telemetry.Family{Name: "gateway_sync_backoff_records", Kind: telemetry.KindGauge, Labels: resource,
			Help: "Records that wait to retry after a failure."}
		dead := telemetry.Family{Name: "gateway_sync_job_dead", Kind: telemetry.KindGauge, Labels: []string{"account", "resource", "stage"},
			Help: "1 for a sync job that used all its attempts and waits for the scheduler."}
		failed := telemetry.Family{Name: "gateway_sync_job_last_error", Kind: telemetry.KindGauge, Labels: []string{"account", "resource", "stage"},
			Help: "1 when a sync job has a saved error."}

		list, err := status(ctx, time.Now())
		if err != nil {
			logger.Warn("sync metrics are not available", "cause", telemetry.Describe(err))
			success.Samples = []telemetry.Sample{{Value: 0}}
			return []telemetry.Family{success}
		}
		success.Samples = []telemetry.Sample{{Value: 1}}
		for _, account := range list {
			slug := account.Account.Slug
			for _, r := range account.Resources {
				labels := []string{slug, r.Resource}
				if r.PendingAge != nil {
					pending.Samples = append(pending.Samples, telemetry.Sample{Values: labels, Value: r.PendingAge.Seconds()})
				}
				if replica.SyncedResource(r.Resource).HasDetailStage() {
					backoff.Samples = append(backoff.Samples, telemetry.Sample{Values: labels, Value: float64(r.Backoff)})
				}
				for _, job := range r.Jobs {
					if job.Dead {
						dead.Samples = append(dead.Samples, telemetry.Sample{Values: []string{slug, r.Resource, string(job.Stage)}, Value: 1})
					}
					if job.Error != "" {
						failed.Samples = append(failed.Samples, telemetry.Sample{Values: []string{slug, r.Resource, string(job.Stage)}, Value: 1})
					}
				}
			}
		}
		cached = []telemetry.Family{success, pending, backoff, dead, failed}
		expires = time.Now().Add(30 * time.Second)
		return cached
	}
}
