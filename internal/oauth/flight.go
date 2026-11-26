package oauth

import (
	"context"
	"sync"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// flight is one refresh that several callers wait for.
type flight struct {
	// done is closed after err is set.
	done chan struct{}
	// cancel ends the context of the work.
	cancel context.CancelFunc
	// waiters counts the callers that still wait. The group lock guards it.
	waiters int
	// err is the result of the work.
	err error
}

// flightGroup runs at most one refresh at a time for each token version in this
// process. The zero value is ready to use.
type flightGroup struct {
	// mu guards flights and the waiter counts.
	mu sync.Mutex
	// flights holds the running work that new callers can join.
	flights map[storage.TokenRef]*flight
}

// do starts work for ref, or joins the work that runs for it, and returns its
// result. A caller whose ctx ends stops waiting and gets the context error. The
// context of the work belongs to no single caller: it ends only when all
// callers have stopped waiting.
func (g *flightGroup) do(ctx context.Context, ref storage.TokenRef, work func(ctx context.Context) error) error {
	f := g.join(ctx, ref, work)
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		g.leave(ref, f)
		return ctx.Err()
	}
}

func (g *flightGroup) join(ctx context.Context, ref storage.TokenRef, work func(ctx context.Context) error) *flight {
	g.mu.Lock()
	defer g.mu.Unlock()
	if f := g.flights[ref]; f != nil {
		f.waiters++
		return f
	}
	shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
	f := &flight{
		done:    make(chan struct{}),
		cancel:  cancel,
		waiters: 1,
	}
	if g.flights == nil {
		g.flights = make(map[storage.TokenRef]*flight)
	}
	g.flights[ref] = f
	go func() {
		defer cancel()
		f.err = work(shared)
		g.mu.Lock()
		g.forget(ref, f)
		g.mu.Unlock()
		close(f.done)
	}()
	return f
}

func (g *flightGroup) leave(ref storage.TokenRef, f *flight) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f.waiters--
	if f.waiters == 0 {
		// A later caller must not join work that is about to stop.
		g.forget(ref, f)
		f.cancel()
	}
}

// forget removes f from the group. The caller holds the group lock.
func (g *flightGroup) forget(ref storage.TokenRef, f *flight) {
	if g.flights[ref] == f {
		delete(g.flights, ref)
	}
}
