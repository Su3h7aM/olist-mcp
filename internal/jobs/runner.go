package jobs

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// ErrStopTimeout means the handler was canceled at the end of the drain period.
var ErrStopTimeout = telemetry.NewCause("job stop timeout")

var errStartCanceled = telemetry.NewCause("job canceled before handler start")

// ReleaseTimeout bounds one lease release after a stop timeout. It never
// shares the handler drain budget, so the release still reaches the
// database when the pool is busy or the host is loaded.
const ReleaseTimeout = 5 * time.Second

func releaseContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), ReleaseTimeout)
}

// Handler processes a job. It must stop when its context is canceled. It may
// resume from a saved checkpoint and must make external side effects idempotent.
type Handler func(context.Context, *Work) error

// Config sets the lease, polling, retry and shutdown limits for a runner.
type Config struct {
	LeaseDuration time.Duration
	PollInterval  time.Duration
	RetryBase     time.Duration
	RetryMax      time.Duration
	// MaxAttempts counts handler failures. Pauses, deferrals and interrupted
	// runs do not count.
	MaxAttempts int
	StopTimeout time.Duration
	// OnFailure receives handler, lease, and shutdown failures. Handler failures are reported before they are recorded.
	// Report it with telemetry.Describe: the text of an error can hold data.
	OnFailure func(Job, error)
	// OnDeferred receives each job that the runner released after ErrDeferred.
	OnDeferred func(Job, *Deferral)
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

// Runner runs one worker per call to Run. Workers lease only registered kinds,
// and the queue runs at most one lease for each account at a time.
type Runner struct {
	queue    *Queue
	config   Config
	handlers map[string]Handler
	kinds    []string
}

func NewRunner(queue *Queue, config Config, handlers map[string]Handler) (*Runner, error) {
	if config.LeaseDuration < 3*time.Microsecond || config.PollInterval <= 0 || config.StopTimeout <= 0 ||
		config.RetryBase < time.Microsecond || config.RetryMax < config.RetryBase || config.MaxAttempts <= 0 || config.MaxAttempts > 1<<31-1 {
		return nil, telemetry.NewCause("invalid job runner limits")
	}
	if len(handlers) == 0 || queue == nil {
		return nil, telemetry.NewCause("job runner requires a queue and handlers")
	}
	for kind, handler := range handlers {
		if kind == "" || handler == nil {
			return nil, telemetry.NewCause("invalid job handler")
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
			return &telemetry.Failure{Stage: "claim", Cause: telemetry.WrapCause("claim job", err)}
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
	report := func(stage string, err error) error {
		if err != nil && r.config.OnFailure != nil {
			r.config.OnFailure(lease.job, &telemetry.Failure{Stage: stage, Cause: err})
		}
		return err
	}
	if parent.Err() != nil {
		defer func() { report("release", lease.close()) }()
		ctx, cancel := releaseContext()
		defer cancel()
		return report("release", lease.release(ctx, r.queue.pool))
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
					cancel(telemetry.WrapCause("renew job lease", err))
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
		// Cancel a slow handler when the drain budget ends. The release that
		// follows runs under its own deadline.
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
		report("release", lease.close())
	}
	if cause != nil {
		go cleanup()
	} else if !stopDeadline.IsZero() {
		defer func() { go cleanup() }()
	} else {
		defer cleanup()
	}
	if errors.Is(cause, ErrStopTimeout) {
		releaseCtx, releaseStop := releaseContext()
		defer releaseStop()
		report("stop", cause)
		if err := lease.release(releaseCtx, r.queue.pool); err != nil {
			return errors.Join(cause, report("release", err))
		}
		return cause
	}
	if stopDeadline.IsZero() {
		stopDeadline = time.Now().Add(cleanupTimeout)
	}
	finishCtx, stop := context.WithDeadline(context.Background(), stopDeadline)
	defer stop()
	if cause != nil {
		return report("heartbeat", cause)
	}
	if result == errStartCanceled {
		return report("release", lease.release(finishCtx, r.queue.pool))
	}
	if result != nil && !errors.Is(result, ErrDeferred) && r.config.OnFailure != nil {
		// One line for each attempt that failed, before the job is rescheduled.
		r.config.OnFailure(lease.job, result)
	}
	err := lease.finish(finishCtx, result, r.config)
	if err == nil && errors.Is(result, ErrDeferred) && r.config.OnDeferred != nil {
		r.config.OnDeferred(lease.job, deferralOf(result))
	}
	return report("finish", err)
}
