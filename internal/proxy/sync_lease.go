package proxy

import (
	"context"
	"sync/atomic"
	"time"
)

// A sync job lease defers a read (jobs.ErrDeferred) only while a deferral loses
// nothing, that is, before the lease has a response from Olist. After that, a
// read waits until it can go, and a deferral needs a wait above a hard cap.
//
// Progress argument: a lease whose first read went through has a share of the
// account budget, and each later read waits for its turn instead of deferring.
// Pacing never needs more than the refill time of the tokens of one request,
// and a limit block never lasts more than the MaxBlock of the budget. Both
// together stay below leaseWaitLimit, so in normal conditions (client bursts,
// recurring short 429 responses) a started lease completes. A lease that has
// not read yet holds no progress, so it gives its worker back at once when its
// first read would wait long: an account at a low share does not hold a worker
// while it waits.
const (
	// syncWaitLimit bounds the wait of the first read of a lease, and each retry
	// pause after a failure that is not a limit response.
	syncWaitLimit = 30 * time.Second
	// leaseWaitLimit bounds each wait of a lease after its first read. The value
	// is above the longest normal wait: the lowest share (1%) of the lowest
	// Olist plan (30 reads a minute) gives 0.3 reads a minute, so the refill of
	// the two tokens of a sync request (one is the client reserve) takes 400 s.
	// The default MaxBlock of the budget (2 min) comes on top: 520 s. A wait
	// above the cap is not normal, and the lease defers.
	leaseWaitLimit = 10 * time.Minute
)

// syncLease is the read state of one job lease.
type syncLease struct{ read atomic.Bool }

type syncLeaseKey struct{}

// WithSyncLease gives ctx the read state of a new job lease. Use it once for
// each lease, around all FetchForSync calls of the lease. Without it, each read
// counts as the first read of a lease.
func WithSyncLease(ctx context.Context) context.Context {
	return context.WithValue(ctx, syncLeaseKey{}, &syncLease{})
}

// syncWait returns the longest wait of a sync read with ctx.
func syncWait(ctx context.Context) time.Duration {
	if lease, ok := ctx.Value(syncLeaseKey{}).(*syncLease); ok && lease.read.Load() {
		return leaseWaitLimit
	}
	return syncWaitLimit
}

// markSyncRead records that the lease of ctx has a response from Olist.
func markSyncRead(ctx context.Context) {
	if lease, ok := ctx.Value(syncLeaseKey{}).(*syncLease); ok {
		lease.read.Store(true)
	}
}
