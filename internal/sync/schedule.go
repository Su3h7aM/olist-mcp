package sync

import "time"

// Allow for the runner's one-second poll and small changes in list duration.
const listStartMargin = 5 * time.Second

// Start the next list early enough to finish before the publication expires.
// A slow run still leaves half an interval for detail jobs.
func nextListStart(completed time.Time, interval, duration time.Duration) time.Time {
	return completed.Add(max(interval/2, interval-listStartMargin-duration))
}
