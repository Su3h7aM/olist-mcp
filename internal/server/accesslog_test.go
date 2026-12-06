package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type fakeAccessLogStore struct {
	mu        sync.Mutex
	batches   [][]policy.AccessLogEntry
	insertErr error
}

func (f *fakeAccessLogStore) InsertAccessLogs(_ context.Context, entries []policy.AccessLogEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.insertErr != nil {
		return f.insertErr
	}
	copied := make([]policy.AccessLogEntry, len(entries))
	copy(copied, entries)
	f.batches = append(f.batches, copied)
	return nil
}

func (f *fakeAccessLogStore) PurgeAccessLogs(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func TestAccessLoggerDropsWhenFullOrWriteFails(t *testing.T) {
	store := &fakeAccessLogStore{insertErr: errors.New("db down")}
	metrics := telemetry.NewRegistry()
	al := NewAccessLogger(store, metrics, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), AccessLogConfig{
		BufferSize:    1,
		BatchSize:     1,
		FlushInterval: 10 * time.Millisecond,
	})

	// Before Run starts, buffer holds 1 item; the 2nd drops without blocking.
	al.Record(policy.AccessLogEntry{RequestID: "r1"})
	al.Record(policy.AccessLogEntry{RequestID: "r2"})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); al.Run(ctx) }()
	cancel()
	<-done

	var buf bytes.Buffer
	if err := metrics.Write(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	for _, want := range []string{
		`gateway_access_log_dropped_total{reason="buffer_full"} 1`,
		`gateway_access_log_dropped_total{reason="write_error"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("metrics missing %q:\n%s", want, text)
		}
	}
}
