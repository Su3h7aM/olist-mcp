package sync

import "time"

// Allow for the runner's one-second poll and small changes in list duration.
const listStartMargin = 5 * time.Second

// nextListStart schedules the next list after a completed run. The next run
// starts early by the last list duration, so a new list completes before the
// old one's freshness runs out (D0072). The lead comes from the measured run
// duration, not from the completion timestamp: the last lease of a run starts
// before its page returns, so completion minus start misses that page.
// After a slow run the half-interval gap after completion wins instead, so
// detail jobs drain between two lists. A stale sweep still requeues one
// immediate run; that path sets its own start.
func nextListStart(now, started time.Time, interval, run time.Duration) time.Time {
	run = max(0, run)
	early := started.Add(interval - (listStartMargin + run))
	late := now.Add(interval / 2)
	if late.After(early) {
		return late
	}
	return early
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
