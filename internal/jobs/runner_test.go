package jobs

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestRetryBackoff(t *testing.T) {
	config := Config{RetryBase: time.Second, RetryMax: 5 * time.Second}
	for failures, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second} {
		if got := config.backoff(failures); got != want {
			t.Errorf("after %d failures, got %v, want %v", failures, got, want)
		}
	}
	config.RetryMax = 1<<63 - 1
	if got := config.backoff(100); got != config.RetryMax {
		t.Errorf("after 100 failures, got %v, want %v", got, config.RetryMax)
	}
}

func TestFailureReasonOmitsErrorText(t *testing.T) {
	if got := failureReason(errors.New("fictional private value")); got != "handler failed" {
		t.Fatalf("unexpected failure reason %q", got)
	}
	if got := failureReason(fmt.Errorf("fictional private value: %w", context.DeadlineExceeded)); got != "handler deadline exceeded" {
		t.Fatalf("unexpected deadline reason %q", got)
	}
}

func TestUnavailableBackoffStartsOnFirstFailure(t *testing.T) {
	config := DefaultConfig()
	for _, attempts := range []int{0, 1, config.MaxAttempts - 1} {
		if got := config.failureBackoff(attempts, true); got != 7*24*time.Hour {
			t.Errorf("at attempt %d, probe delay = %s, want seven days", attempts+1, got)
		}
	}
}
