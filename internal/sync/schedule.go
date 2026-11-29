package sync

import "time"

// Allow for the runner's one-second poll and small changes in list duration.
const listStartMargin = 5 * time.Second

func nextListStart(now, started time.Time, interval time.Duration, duration *time.Duration) time.Time {
	next := started.Add(interval - listStartMargin)
	if duration != nil {
		next = next.Add(-max(0, *duration))
	}
	if next.Before(now) {
		return now
	}
	return next
}

const defaultListEstimate = 5 * time.Second

// listRetryDelay estimates when a scheduled job can next complete its list.
// With no measurement, use a short delay so first loads can make progress.
func listRetryDelay(now, next time.Time, state Checkpoint, attempts int, duration *time.Duration) time.Duration {
	const maxDelay = time.Minute
	expected := defaultListEstimate
	if duration != nil {
		expected = max(time.Second, *duration)
	}
	wait := min(maxDelay, max(0, next.Sub(now)))
	if state.Stage == StageList && attempts == 0 && !state.Started.IsZero() {
		expected -= max(0, now.Sub(state.Started))
	}
	remaining := min(maxDelay, max(time.Second, expected))
	return min(maxDelay, wait+remaining)
}
