package replicasync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

func TestDatePrecisionWatermarkAndFilter(t *testing.T) {
	start := time.Date(2026, 10, 28, 15, 0, 0, 0, timestamp.Zone)
	var filters []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		filters = append(filters, r.URL.Query().Get("dataAtualizacao"))
		_, _ = w.Write([]byte(`{"itens":[]}`))
	}))
	defer server.Close()
	db := engineOpenTestDB(t)
	engine, err := NewEngine(db, engineTestAccount, engineTestReader(t, server.URL), func() time.Time { return start })
	if err != nil {
		t.Fatal(err)
	}
	endpoint := engineBrandEndpoint("orders-date", "100")
	endpoint.UpdatedFilter = "dataAtualizacao"
	endpoint.UpdatePrecision = PrecisionDate
	if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	var watermark string
	if err := db.QueryRow(`SELECT watermark FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, endpoint.Name).Scan(&watermark); err != nil {
		t.Fatal(err)
	}
	if watermark != "2026-10-27" {
		t.Fatalf("watermark %q", watermark)
	}
	if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	if len(filters) != 2 || filters[0] != "" || filters[1] != "2026-10-27" {
		t.Fatalf("filters %v", filters)
	}
}

func TestDatePrecisionMidnightUsesSaoPauloDay(t *testing.T) {
	// 00:20 on the 28th in São Paulo is 03:20 UTC the same calendar day.
	// The base is still the previous São Paulo day, not the start hour.
	justAfterMidnight := time.Date(2026, 10, 28, 0, 20, 0, 0, timestamp.Zone)
	if got := justAfterMidnight.In(timestamp.Zone).Format("2006-01-02"); got != "2026-10-28" {
		t.Fatalf("local date %s", got)
	}
	if got := justAfterMidnight.UTC().Format("2006-01-02"); got != "2026-10-28" {
		t.Fatalf("utc date %s", got)
	}
	// 01:30 UTC on the 28th is still 22:30 on the 27th in São Paulo.
	// A UTC calendar date would overlap from the 27th; the zone overlaps from the 26th.
	utcEveningBefore := time.Date(2026, 10, 28, 1, 30, 0, 0, time.UTC)
	if utcEveningBefore.In(timestamp.Zone).Format("2006-01-02") != "2026-10-27" {
		t.Fatal(utcEveningBefore.In(timestamp.Zone))
	}
	for _, tc := range []struct {
		name string
		at   time.Time
		want string
	}{
		{"just after midnight sao paulo", justAfterMidnight, "2026-10-27"},
		{"utc date is the next day", utcEveningBefore, "2026-10-26"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"itens":[]}`))
			}))
			defer server.Close()
			db := engineOpenTestDB(t)
			engine, err := NewEngine(db, engineTestAccount, engineTestReader(t, server.URL), func() time.Time { return tc.at })
			if err != nil {
				t.Fatal(err)
			}
			endpoint := engineBrandEndpoint("midnight-"+tc.name, "100")
			endpoint.UpdatedFilter = "dataAlteracao"
			if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
				t.Fatal(err)
			}
			var watermark string
			if err := db.QueryRow(`SELECT watermark FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, endpoint.Name).Scan(&watermark); err != nil {
				t.Fatal(err)
			}
			if watermark != tc.want {
				t.Fatalf("watermark %q want %q", watermark, tc.want)
			}
		})
	}
}

func TestInstantPrecisionWatermarkIsOneHour(t *testing.T) {
	start := time.Date(2026, 10, 28, 15, 45, 0, 0, timestamp.Zone)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"itens":[]}`))
	}))
	defer server.Close()
	db := engineOpenTestDB(t)
	engine, err := NewEngine(db, engineTestAccount, engineTestReader(t, server.URL), func() time.Time { return start })
	if err != nil {
		t.Fatal(err)
	}
	endpoint := engineBrandEndpoint("instant-only", "100")
	endpoint.UpdatedFilter = "dataAtualizacao"
	endpoint.UpdatePrecision = PrecisionInstant
	if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	var watermark string
	if err := db.QueryRow(`SELECT watermark FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, endpoint.Name).Scan(&watermark); err != nil {
		t.Fatal(err)
	}
	want := start.Add(-time.Hour).In(timestamp.Zone).Format(engineUpdateDateFormat)
	if watermark != want {
		t.Fatalf("watermark %q want %q", watermark, want)
	}
}

func TestDatePrecisionResumeKeepsOriginalStart(t *testing.T) {
	now := time.Date(2026, 10, 28, 11, 0, 0, 0, timestamp.Zone)
	fail := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			http.Error(w, "failure", 500)
			return
		}
		_, _ = w.Write([]byte(`{"itens":[]}`))
	}))
	defer server.Close()
	db := engineOpenTestDB(t)
	engine, err := NewEngine(db, engineTestAccount, engineTestReader(t, server.URL), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	endpoint := engineBrandEndpoint("resume-date", "100")
	endpoint.UpdatedFilter = "dataAtualizacao"
	endpoint.UpdatePrecision = PrecisionDate
	if err := engine.RunEndpoint(context.Background(), endpoint); err == nil {
		t.Fatal("expected failure")
	}
	now = time.Date(2026, 10, 30, 11, 0, 0, 0, timestamp.Zone)
	fail = false
	if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	var watermark string
	if err := db.QueryRow(`SELECT watermark FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, endpoint.Name).Scan(&watermark); err != nil {
		t.Fatal(err)
	}
	if watermark != "2026-10-27" {
		t.Fatalf("watermark %q", watermark)
	}
}
