package jobs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// ErrStopTimeout means the handler was canceled at the end of the drain period.
var ErrStopTimeout = errors.New("job stop timeout")

var errStartCanceled = errors.New("job canceled before handler start")

// Handler processes a job. It must stop when its context is canceled. It may
// resume from a saved checkpoint and must make external side effects idempotent.
type Handler func(context.Context, *Work) error

// Config sets the lease, polling, retry and shutdown limits for a runner.
type Config struct {
	LeaseDuration time.Duration
	PollInterval  time.Duration
	RetryBase     time.Duration
	RetryMax      time.Duration
	// MaxAttempts counts handler failures. Pauses and interrupted runs do not count.
	MaxAttempts int
	StopTimeout time.Duration
	// OnFailure receives every handler failure, before the runner records it.
	// Report it with telemetry.Describe: the text of an error can hold data.
	OnFailure func(Job, error)
}

func DefaultConfig() Config {
	return Config{
		LeaseDuration: 30 * time.Second,
		PollInterval:  time.Second,
		RetryBase:     time.Second,
		RetryMax:      time.Minute,
		MaxAttempts:   5,
		StopTimeout:   10 * time.Second,
	}
}

func (c Config) backoff(failures int) time.Duration {
	delay := c.RetryBase
	for ; failures > 0 && delay < c.RetryMax; failures-- {
		if delay > c.RetryMax/2 {
			return c.RetryMax
		}
		delay *= 2
	}
	return delay
}

// Runner runs one worker per call to Run. Workers lease only registered kinds.
type Runner struct {
	queue    *Queue
	config   Config
	handlers map[string]Handler
	kinds    []string
}

func NewRunner(queue *Queue, config Config, handlers map[string]Handler) (*Runner, error) {
	if config.LeaseDuration < 3*time.Microsecond || config.PollInterval <= 0 || config.StopTimeout <= 0 ||
		config.RetryBase < time.Microsecond || config.RetryMax < config.RetryBase || config.MaxAttempts <= 0 || config.MaxAttempts > 1<<31-1 {
		return nil, errors.New("invalid job runner limits")
	}
	if len(handlers) == 0 || queue == nil {
		return nil, errors.New("job runner requires a queue and handlers")
	}
	for kind, handler := range handlers {
		if kind == "" || handler == nil {
			return nil, errors.New("invalid job handler")
		}
	}
	return &Runner{queue: queue, config: config, handlers: maps.Clone(handlers), kinds: slices.Sorted(maps.Keys(handlers))}, nil
}

// Run polls until ctx is canceled or an error prevents safe processing. On
// cancellation it stops leasing jobs and lets the current handler finish.
func (r *Runner) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		lease, err := r.queue.claim(ctx, r.kinds, r.config.LeaseDuration)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("claim job: %w", err)
		}
		if lease != nil {
			if err := r.runLease(ctx, lease); err != nil {
				return err
			}
			continue
		}
		timer := time.NewTimer(r.config.PollInterval)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	return nil
}

func (r *Runner) runLease(parent context.Context, lease *lease) error {
	if parent.Err() != nil {
		defer lease.close()
		ctx, cancel := context.WithTimeout(context.Background(), r.config.StopTimeout)
		defer cancel()
		return lease.release(ctx, r.queue.pool)
	}
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(parent))
	defer cancel(nil)
	stopBeats := make(chan struct{})
	beatsDone := make(chan struct{})
	go func() {
		defer close(beatsDone)
		period := lease.duration / 3
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		for {
			select {
			case <-stopBeats:
				return
			case <-ticker.C:
				beatCtx, stop := context.WithTimeout(context.Background(), min(period, time.Second))
				err := lease.heartbeat(beatCtx)
				stop()
				if err != nil {
					cancel(fmt.Errorf("renew job lease: %w", err))
					return
				}
			}
		}
	}()
	var result error
	handlerDone := make(chan struct{})
	go func() {
		defer close(handlerDone)
		if parent.Err() != nil {
			result = errStartCanceled
			return
		}
		result = r.handlers[lease.job.Kind](ctx, &Work{Job: lease.job, ctx: ctx, lease: lease})
	}()

	var stopDeadline time.Time
	select {
	case <-handlerDone:
	case <-ctx.Done():
	case <-parent.Done():
		stopDeadline = time.Now().Add(r.config.StopTimeout)
		// Leave time to return the lease after canceling a slow handler.
		reserve := min(r.config.StopTimeout/4, 100*time.Millisecond)
		timer := time.NewTimer(time.Until(stopDeadline.Add(-reserve)))
		defer timer.Stop()
		select {
		case <-handlerDone:
		case <-ctx.Done():
		case <-timer.C:
			cancel(ErrStopTimeout)
		}
	}
	cause := context.Cause(ctx)
	close(stopBeats)
	cancel(nil)
	cleanup := func() {
		<-handlerDone
		<-beatsDone
		lease.close()
	}
	if cause != nil {
		go cleanup()
	} else if !stopDeadline.IsZero() {
		defer func() { go cleanup() }()
	} else {
		defer cleanup()
	}
	if stopDeadline.IsZero() {
		stopDeadline = time.Now().Add(cleanupTimeout)
	}
	finishCtx, stop := context.WithDeadline(context.Background(), stopDeadline)
	defer stop()
	if errors.Is(cause, ErrStopTimeout) {
		if err := lease.release(finishCtx, r.queue.pool); err != nil {
			return errors.Join(cause, err)
		}
		return cause
	}
	if cause != nil {
		return cause
	}
	if result == errStartCanceled {
		return lease.release(finishCtx, r.queue.pool)
	}
	if result != nil && r.config.OnFailure != nil {
		// One line for each attempt that failed, before the job is rescheduled.
		r.config.OnFailure(lease.job, result)
	}
	return lease.finish(finishCtx, result, r.config)
}
