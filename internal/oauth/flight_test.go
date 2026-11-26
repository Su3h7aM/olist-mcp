package oauth

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestFlightGroup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var group flightGroup
		ref := storage.TokenRef{
			AccountID: "fictional",
			Version:   1,
		}
		errWork := errors.New("work failed")
		release := make(chan struct{})
		runs := 0
		var shared context.Context
		work := func(ctx context.Context) error {
			runs++
			shared = ctx
			select {
			case <-release:
				return errWork
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		call := func(ctx context.Context) <-chan error {
			result := make(chan error, 1)
			go func() { result <- group.do(ctx, ref, work) }()
			synctest.Wait()
			return result
		}

		leaving, leave := context.WithCancel(context.Background())
		first, second := call(leaving), call(context.Background())
		leave()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Errorf("canceled caller: %v", err)
		}
		synctest.Wait()
		if runs != 1 || shared.Err() != nil {
			t.Fatalf("runs = %d, shared context: %v", runs, shared.Err())
		}
		release <- struct{}{}
		if err := <-second; !errors.Is(err, errWork) {
			t.Errorf("waiting caller: %v", err)
		}

		// The work stops when its last caller leaves, and a later caller starts
		// new work.
		alone, stop := context.WithCancel(context.Background())
		third := call(alone)
		abandoned := shared
		stop()
		<-third
		synctest.Wait()
		if abandoned.Err() == nil {
			t.Error("the abandoned work was not canceled")
		}
		fourth := call(context.Background())
		close(release)
		if err := <-fourth; !errors.Is(err, errWork) || runs != 3 {
			t.Errorf("new work: %v, runs = %d", err, runs)
		}
	})
}
