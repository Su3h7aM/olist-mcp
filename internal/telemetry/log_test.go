package telemetry

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestLoggerHidesTheTextOfErrors(t *testing.T) {
	const secret = "fake-secret-value"
	var out bytes.Buffer
	logger := NewLogger(&out, slog.LevelInfo)
	logger.Debug("hidden level")
	logger.With("first", errors.New(secret)).WithGroup("group").Error("failed", "error", errors.New(secret), "reason", "fixed words", "count", 2)

	line := out.String()
	if strings.Contains(line, secret) || strings.Contains(line, "hidden level") {
		t.Errorf("log = %s", line)
	}
	for _, want := range []string{`"first":"type *errors.errorString"`, `"error":"type *errors.errorString"`, `"reason":"fixed words"`, `"count":2`} {
		if !strings.Contains(line, want) {
			t.Errorf("the log misses %s: %s", want, line)
		}
	}
}
