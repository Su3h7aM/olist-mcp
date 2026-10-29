package timestamp

import (
	"testing"
	"time"
)

func TestFormatShowsSaoPauloOffset(t *testing.T) {
	instant := time.Date(2026, 10, 29, 20, 45, 30, 123456789, time.UTC)
	if got, want := Format(instant), "2026-10-29T17:45:30-03:00"; got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
}

func TestFormatUsesHistoricalOffset(t *testing.T) {
	// Brazil observed daylight saving until 2019, so this instant is UTC-2.
	instant := time.Date(2018, 12, 1, 12, 0, 0, 0, time.UTC)
	if got, want := Format(instant), "2018-12-01T10:00:00-02:00"; got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
}
