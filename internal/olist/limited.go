package olist

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// maxRateLimitRetries is how many times one call waits out a 429 before
	// giving up and reporting it.
	maxRateLimitRetries = 3
	// defaultRateLimitPause applies when a 429 names no wait; Olist's quota
	// is per minute.
	defaultRateLimitPause = 60 * time.Second
	// maxRateLimitPause caps a server-named wait so one odd header cannot
	// stall a sync for long.
	maxRateLimitPause = 2 * time.Minute
)

// ReadLimiter must be shared by every client serving the same Olist account.
type ReadLimiter interface {
	Wait(context.Context, bool) error
}

// LimitedReader makes every API call consume the account's read budget.
type LimitedReader struct {
	client   *Client
	limiter  ReadLimiter
	onDemand bool
	sleep    func(context.Context, time.Duration) error
	// onThrottle, when set, is told how long a background read is about to wait
	// out a 429.
	onThrottle func(time.Duration)
}

// throttleBackoff is implemented by limiter denials that carry an
// agent-facing wait without being HTTP 429s. It lets RetryAfter map a local
// budget denial the same way as a server one, without either package
// importing the other.
type throttleBackoff interface {
	ThrottleRetryAfter() time.Duration
}

// rateLimitReporter is implemented by limiters that track Olist 429s in
// their window budget. The reader notifies it on every 429 so a response
// without quota headers still spends the window.
type rateLimitReporter interface {
	NoteRateLimited(time.Duration)
}

// OnThrottle registers a callback for background reads that hit Olist's rate
// limit. It is not called for on-demand readers, which never wait one out.
func (r *LimitedReader) OnThrottle(fn func(time.Duration)) { r.onThrottle = fn }

// RetryAfter reports how long Olist asked callers to wait after a 429, using the
// same rules as the background retry. It is how an on-demand caller tells an
// agent when to try again. It also maps a local budget denial (which an
// on-demand reader returns instead of waiting) to the same wait.
func RetryAfter(err error) (time.Duration, bool) {
	var he *HTTPError
	if errors.As(err, &he) && he.StatusCode == http.StatusTooManyRequests {
		return rateLimitPause(he), true
	}
	var te throttleBackoff
	if errors.As(err, &te) {
		if d := te.ThrottleRetryAfter(); d > 0 {
			return d, true
		}
		return defaultRateLimitPause, true
	}
	return 0, false
}

func NewLimitedReader(client *Client, limiter ReadLimiter, onDemand bool) (*LimitedReader, error) {
	if client == nil || limiter == nil {
		return nil, errors.New("client and account limiter are required")
	}
	return &LimitedReader{client: client, limiter: limiter, onDemand: onDemand, sleep: sleepContext}, nil
}

// Get reads through the account budget. The local budget is a guess at Olist's
// quota, and the real one is shared with every other app on the account, so a
// 429 is expected now and then. It is waited out, for as long as Olist says,
// rather than failing a pass that may be minutes into a backfill.
func (r *LimitedReader) Get(ctx context.Context, path string, query url.Values) (json.RawMessage, error) {
	for attempt := 0; ; attempt++ {
		if err := r.limiter.Wait(ctx, r.onDemand); err != nil {
			return nil, err
		}
		raw, err := r.client.Get(ctx, path, query)
		var he *HTTPError
		// Every 429 spends the shared window, headers or not, so the limiter
		// blocks background reads until it resets. An on-demand read still
		// returns at once; the signal only shapes later waits.
		if errors.As(err, &he) && he.StatusCode == http.StatusTooManyRequests {
			if reporter, ok := r.limiter.(rateLimitReporter); ok {
				reporter.NoteRateLimited(rateLimitPause(he))
			}
		}
		// An agent is waiting on an on-demand read, so it is told to retry later
		// instead of being held for up to two minutes.
		if err == nil || r.onDemand || !errors.As(err, &he) || he.StatusCode != http.StatusTooManyRequests || attempt >= maxRateLimitRetries {
			return raw, err
		}
		pause := rateLimitPause(he)
		if r.onThrottle != nil {
			r.onThrottle(pause)
		}
		if err := r.sleep(ctx, pause); err != nil {
			return nil, err
		}
	}
}

// rateLimitPause reads the wait a 429 asks for: Retry-After, else
// X-RateLimit-Reset, both in seconds, else a full minute. A wait that is
// absent, unreadable or not positive falls back to the default, and a long one
// is capped.
func rateLimitPause(he *HTTPError) time.Duration {
	for _, v := range []string{he.RetryAfter, he.RateLimitReset} {
		seconds, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || seconds <= 0 {
			continue
		}
		return min(time.Duration(seconds)*time.Second, maxRateLimitPause)
	}
	return defaultRateLimitPause
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
