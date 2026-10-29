package gateway

import (
	"context"
	"sync"
	"time"

	"github.com/su3h7am/olist-mcp/internal/store"
	"github.com/su3h7am/olist-mcp/internal/syncstate"
)

// putTimeout bounds one cache write so a stuck database cannot wedge the queue.
const putTimeout = 10 * time.Second

// Sink is where live reads are saved.
type Sink interface {
	Put(context.Context, store.Record) error
}

// cache saves records after the agent already has its answer. The queue is
// bounded and a full queue drops the write: the cache is an optimisation, the
// sync will read the record anyway, and the one thing it must never do is make
// an agent wait.
type cache struct {
	sink   Sink
	events *syncstate.Registry
	ch     chan store.Record
	done   chan struct{}

	mu      sync.Mutex
	closed  bool
	queued  map[string]int
	written map[string]uint64
	dropped map[string]uint64
}

func newCache(sink Sink, events *syncstate.Registry, size int) *cache {
	c := &cache{
		sink: sink, events: events,
		ch:     make(chan store.Record, size),
		done:   make(chan struct{}),
		queued: map[string]int{}, written: map[string]uint64{}, dropped: map[string]uint64{},
	}
	go c.run()
	return c
}

// enqueue never blocks. It reports whether the record was accepted.
func (c *cache) enqueue(rec store.Record) bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	select {
	case c.ch <- rec:
		c.queued[rec.AccountID]++
		c.publish(rec.AccountID)
		c.mu.Unlock()
		return true
	default:
		c.dropped[rec.AccountID]++
		c.publish(rec.AccountID)
		c.mu.Unlock()
		c.events.CacheDropped(rec.AccountID, rec.Resource, "queue full")
		return false
	}
}

func (c *cache) run() {
	defer close(c.done)
	for rec := range c.ch {
		ctx, cancel := context.WithTimeout(context.Background(), putTimeout)
		err := c.sink.Put(ctx, rec)
		cancel()
		c.mu.Lock()
		c.queued[rec.AccountID]--
		if err != nil {
			c.dropped[rec.AccountID]++
		} else {
			c.written[rec.AccountID]++
		}
		c.publish(rec.AccountID)
		c.mu.Unlock()
		if err != nil {
			c.events.CacheDropped(rec.AccountID, rec.Resource, "database write failed: "+err.Error())
		}
	}
}

// publish pushes the counters to the registry. Caller holds c.mu.
func (c *cache) publish(account string) {
	c.events.CacheState(account, c.queued[account], c.written[account], c.dropped[account])
}

// close stops accepting writes and waits for the queue to drain, or for ctx.
func (c *cache) close(ctx context.Context) error {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.ch)
	}
	c.mu.Unlock()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
