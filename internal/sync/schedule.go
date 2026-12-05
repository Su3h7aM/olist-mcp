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
