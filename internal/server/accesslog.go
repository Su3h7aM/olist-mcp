package server

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	defaultAccessLogBuffer        = 4096
	defaultAccessLogBatch         = 100
	defaultAccessLogFlushInterval = 250 * time.Millisecond
	defaultAccessLogRetention     = 90 * 24 * time.Hour
	defaultAccessLogPurgeInterval = time.Hour
	accessLogWriteTimeout         = 5 * time.Second
)

// AccessLogEntry is one API request recorded for the access_log table (D0046).
type AccessLogEntry struct {
	OccurredAt     time.Time
	RequestID      string
	CredentialID   *string
	CredentialName string
	TokenPrefix    string
	ClientIP       string
	AccountSlug    string
	OperationID    string
	Method         string
	Path           string
	QueryString    string
	FixedFilters   map[string][]string
	Status         int
	ErrorCode      string
	Attempts       int
	ReadSource     string
	ReadThroughs   int
	DurationMs     float64
	ResponseBytes  int64
}

// AccessLogStore persists batched access-log rows and purges expired rows.
type AccessLogStore interface {
	InsertAccessLogs(ctx context.Context, entries []AccessLogEntry) error
	PurgeAccessLogs(ctx context.Context, before time.Time) (int64, error)
}

// AccessLogConfig configures the asynchronous batched access-log writer and
// retention purge job. Zero values select defaults.
type AccessLogConfig struct {
	BufferSize    int
	BatchSize     int
	FlushInterval time.Duration
	Retention     time.Duration
	PurgeInterval time.Duration
	Now           func() time.Time
}

// AccessLogger buffers API access-log entries, writes them asynchronously in
// batches, counts dropped rows in a Prometheus metric, and purges old rows
// according to Retention (D0046).
type AccessLogger struct {
	store         AccessLogStore
	logger        *slog.Logger
	dropped       *telemetry.Counter
	batchSize     int
	flushInterval time.Duration
	retention     time.Duration
	purgeInterval time.Duration
	now           func() time.Time

	mu     sync.RWMutex
	closed bool
	ch     chan AccessLogEntry
}

// NewAccessLogger creates an AccessLogger and registers its drop counter
// metric on metrics.
func NewAccessLogger(store AccessLogStore, metrics *telemetry.Registry, logger *slog.Logger, cfg AccessLogConfig) *AccessLogger {
	if cfg.BufferSize <= 0 {
		cfg.BufferSize = defaultAccessLogBuffer
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultAccessLogBatch
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = defaultAccessLogFlushInterval
	}
	if cfg.Retention <= 0 {
		cfg.Retention = defaultAccessLogRetention
	}
	if cfg.PurgeInterval <= 0 {
		cfg.PurgeInterval = defaultAccessLogPurgeInterval
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	var dropped *telemetry.Counter
	if metrics != nil {
		dropped = metrics.NewCounter("gateway_access_log_dropped_total",
			"Access log rows dropped because the buffer was full or a batch write failed.", "reason")
	}
	return &AccessLogger{
		store:         store,
		logger:        logger,
		dropped:       dropped,
		batchSize:     cfg.BatchSize,
		flushInterval: cfg.FlushInterval,
		retention:     cfg.Retention,
		purgeInterval: cfg.PurgeInterval,
		now:           cfg.Now,
		ch:            make(chan AccessLogEntry, cfg.BufferSize),
	}
}

// Record enqueues one access-log entry without blocking. If the buffer is full
// or the logger has stopped, the row is dropped and counted.
func (a *AccessLogger) Record(entry AccessLogEntry) {
	if a == nil {
		return
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.closed {
		a.countDropped(1, "buffer_full")
		return
	}
	select {
	case a.ch <- entry:
	default:
		a.countDropped(1, "buffer_full")
	}
}

// Run writes buffered access-log rows in batches and purges expired rows until
// ctx ends. Before returning, Run drains and flushes all buffered entries.
func (a *AccessLogger) Run(ctx context.Context) {
	if a == nil {
		return
	}
	flushTicker := time.NewTicker(a.flushInterval)
	defer flushTicker.Stop()
	purgeTicker := time.NewTicker(a.purgeInterval)
	defer purgeTicker.Stop()

	a.purge(ctx)

	batch := make([]AccessLogEntry, 0, a.batchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		writeCtx, cancel := context.WithTimeout(context.Background(), accessLogWriteTimeout)
		err := a.store.InsertAccessLogs(writeCtx, batch)
		cancel()
		if err != nil {
			a.countDropped(len(batch), "write_error")
			if a.logger != nil {
				a.logger.Warn("access_log_write_failed", "count", len(batch), "cause", telemetry.Describe(err))
			}
		}
		batch = batch[:0]
	}

	for {
		select {
		case entry := <-a.ch:
			batch = append(batch, entry)
			if len(batch) >= a.batchSize {
				flush()
			}
		case <-flushTicker.C:
			flush()
		case <-purgeTicker.C:
			a.purge(ctx)
		case <-ctx.Done():
			a.mu.Lock()
			a.closed = true
			close(a.ch)
			a.mu.Unlock()
			for entry := range a.ch {
				batch = append(batch, entry)
				if len(batch) >= a.batchSize {
					flush()
				}
			}
			flush()
			return
		}
	}
}

// PurgeOnce deletes rows older than Retention and returns the deleted count.
func (a *AccessLogger) PurgeOnce(ctx context.Context) (int64, error) {
	cutoff := a.now().Add(-a.retention)
	return a.store.PurgeAccessLogs(ctx, cutoff)
}

func (a *AccessLogger) purge(ctx context.Context) {
	purgeCtx, cancel := context.WithTimeout(ctx, accessLogWriteTimeout)
	defer cancel()
	if _, err := a.PurgeOnce(purgeCtx); err != nil && ctx.Err() == nil && a.logger != nil {
		a.logger.Warn("access_log_purge_failed", "cause", telemetry.Describe(err))
	}
}

func (a *AccessLogger) countDropped(n int, reason string) {
	if a.dropped != nil && n > 0 {
		a.dropped.Add(float64(n), reason)
	}
}
