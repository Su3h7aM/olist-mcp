package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type fakeAccessLogStore struct {
	mu          sync.Mutex
	batches     [][]AccessLogEntry
	insertErr   error
	purgeBefore []time.Time
	purged      int64
}

func (f *fakeAccessLogStore) InsertAccessLogs(_ context.Context, entries []AccessLogEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.insertErr != nil {
		return f.insertErr
	}
	copied := make([]AccessLogEntry, len(entries))
	copy(copied, entries)
	f.batches = append(f.batches, copied)
	return nil
}

func (f *fakeAccessLogStore) PurgeAccessLogs(_ context.Context, before time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purgeBefore = append(f.purgeBefore, before)
	return f.purged, nil
}

func (f *fakeAccessLogStore) allEntries() []AccessLogEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []AccessLogEntry
	for _, b := range f.batches {
		out = append(out, b...)
	}
	return out
}

func TestAccessLoggerBatchesFlushesAndPurges(t *testing.T) {
	store := &fakeAccessLogStore{purged: 3}
	metrics := telemetry.NewRegistry()
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	al := NewAccessLogger(store, metrics, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), AccessLogConfig{
		BufferSize:    16,
		BatchSize:     2,
		FlushInterval: 50 * time.Millisecond,
		Retention:     90 * 24 * time.Hour,
		PurgeInterval: time.Hour,
		Now:           func() time.Time { return now },
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); al.Run(ctx) }()

	al.Record(AccessLogEntry{RequestID: "r1", Method: "GET", Path: "/v1/accounts/empresa_01/pedidos", Status: 200})
	al.Record(AccessLogEntry{RequestID: "r2", Method: "GET", Path: "/v1/accounts/empresa_01/pedidos", Status: 200})
	al.Record(AccessLogEntry{RequestID: "r3", Method: "GET", Path: "/v1/accounts/empresa_01/pedidos", Status: 403})

	cancel()
	<-done

	entries := store.allEntries()
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.purgeBefore) == 0 || !store.purgeBefore[0].Equal(now.Add(-90*24*time.Hour)) {
		t.Fatalf("purgeBefore = %v, want %v", store.purgeBefore, now.Add(-90*24*time.Hour))
	}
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
	al.Record(AccessLogEntry{RequestID: "r1"})
	al.Record(AccessLogEntry{RequestID: "r2"})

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

func TestForwardingHeadersStrippedAndAccessLogRecorded(t *testing.T) {
	store := &fakeAccessLogStore{}
	f := newFixture(t)
	al := NewAccessLogger(store, f.metrics, f.logger, AccessLogConfig{BufferSize: 16, BatchSize: 1})
	f.api.AccessLog = al

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); al.Run(ctx) }()

	h := f.handler(t)

	// Authenticated request with Cloudflare & X-Forwarded headers.
	r := httptest.NewRequest(http.MethodGet, "/v1/accounts/empresa_01/pedidos/7?limit=10&access_token=secret-query-tok", nil)
	r.Header.Set("Authorization", "Bearer "+serviceToken)
	r.Header.Set("CF-Connecting-IP", "203.0.113.42")
	r.Header.Set("CF-Ray", "ray-123")
	r.Header.Set("Forwarded", "for=203.0.113.42;proto=https")
	r.Header.Set("X-Forwarded-For", "203.0.113.42")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if len(f.seen) != 1 {
		t.Fatalf("proxy saw %d requests, want 1", len(f.seen))
	}
	for _, stripped := range []string{"Authorization", "CF-Connecting-IP", "CF-Ray", "Forwarded", "X-Forwarded-For", "X-Forwarded-Host"} {
		if f.seen[0].Get(stripped) != "" {
			t.Errorf("header %s reached proxy", stripped)
		}
	}
	if f.seen[0].Get("Accept") != "application/json" {
		t.Errorf("Accept header was lost: %v", f.seen[0])
	}

	// Failed authentication with a gateway-format token records only prefix.
	badTok := "olgw_deadbeef1234567890abcdef1234567890"
	rBad := httptest.NewRequest(http.MethodGet, "/v1/accounts/empresa_01/pedidos", nil)
	rBad.Header.Set("Authorization", "Bearer "+badTok)
	rBad.Header.Set("CF-Connecting-IP", "198.51.100.9")
	wBad := httptest.NewRecorder()
	h.ServeHTTP(wBad, rBad)
	if wBad.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d, want 401", wBad.Code)
	}

	cancel()
	<-done

	entries := store.allEntries()
	if len(entries) != 2 {
		t.Fatalf("access log entries = %d, want 2", len(entries))
	}
	first := entries[0]
	if first.ClientIP != "203.0.113.42" || first.CredentialName != "partner" || first.AccountSlug != "empresa_01" {
		t.Fatalf("first entry = %+v", first)
	}
	if strings.Contains(first.QueryString, "secret-query-tok") || strings.Contains(first.QueryString, "access_token") {
		t.Fatalf("query string leaked access_token: %q", first.QueryString)
	}
	if first.QueryString != "limit=10" {
		t.Fatalf("query string = %q, want limit=10", first.QueryString)
	}

	second := entries[1]
	if second.CredentialID != nil || second.TokenPrefix != "olgw_deadbeef" || second.ClientIP != "198.51.100.9" || second.Status != http.StatusUnauthorized {
		t.Fatalf("second entry = %+v", second)
	}
	if strings.Contains(second.TokenPrefix, badTok) {
		t.Fatal("full token stored in TokenPrefix")
	}
}
