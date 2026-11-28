package ratelimit

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"
)

// Response headers of the Olist limit (docs/olist-api.md "Request limits").
const (
	headerLimit      = "X-RateLimit-Limit"
	headerRemaining  = "X-RateLimit-Remaining"
	headerReset      = "X-RateLimit-Reset" // seconds until the reset
	headerRetryAfter = "Retry-After"
)

// window is the period of the Olist limit. A limit response that gives no
// usable time blocks the account for one window.
const window = time.Minute

// LimitHeaders returns the names of the response headers of the Olist limit.
// They hold counters only, so a caller can forward them.
func LimitHeaders() []string { return []string{headerLimit, headerRemaining, headerReset} }

// RetryAfter reads the Retry-After header in its two forms, seconds and HTTP
// date, and returns the time to wait from now. The wait is never negative. It
// reports false when the header is missing or malformed.
func RetryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	if seconds, ok := headerCount(h, headerRetryAfter); ok {
		return secondsUpTo(seconds, math.MaxInt64), true
	}
	at, err := http.ParseTime(h.Get(headerRetryAfter))
	if err != nil {
		return 0, false
	}
	return max(at.Sub(now), 0), true
}

// Observe adapts the budget to one Olist response. Use the lane from Acquire.
// It takes the lane's per-minute limit from X-RateLimit-Limit on 2xx responses only
// (D0040). It ignores headers that are missing or malformed.
//
// It reports true for a limit response: status 429, or an error status with
// X-RateLimit-Remaining 0. Such a response blocks the account for Retry-After,
// or until the reset time, and leaves the rate unchanged. Any other response
// with Remaining at or below the reserve blocks the read or write quota until the reset
// time. A new response never makes an active block shorter.
func (b *Budget) Observe(lane Lane, status int, h http.Header) (limited bool) {
	limit, hasLimit := headerCount(h, headerLimit)
	remaining, hasRemaining := headerCount(h, headerRemaining)
	limited = status == http.StatusTooManyRequests ||
		status >= http.StatusBadRequest && hasRemaining && remaining == 0

	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.cfg.Clock.Now()
	quota := &b.quotas[lane.quota()]
	if status >= http.StatusOK && status < http.StatusMultipleChoices && hasLimit && limit > 0 {
		ceiling := b.cfg.PerMinute
		if lane == LaneWrite {
			ceiling = b.cfg.WritePerMinute
		}
		learned := perMinute(b.cfg.rateFor(limit, ceiling))
		quota.limiter.SetLimitAt(now, learned)
		if lane.quota() == readQuota {
			b.sync.SetLimitAt(now, b.cfg.syncRate(learned))
		}
	}

	reset, hasReset := b.cfg.reset(h)
	var block time.Duration
	switch {
	case limited:
		b.stats.LimitHits++
		if after, ok := RetryAfter(h, now); ok {
			block = min(after, b.cfg.MaxBlock)
		} else if hasReset {
			block = reset
		} else {
			block = min(window, b.cfg.MaxBlock)
		}
	case hasRemaining && remaining <= uint64(b.cfg.Reserve) && hasReset:
		until := now.Add(reset)
		if until.After(quota.blockedUntil) {
			quota.blockedUntil = until
		}
	}
	if until := now.Add(block); block > 0 && until.After(b.blockedUntil) {
		b.blockedUntil = until
	}
	b.dispatch(now)
	return limited
}

// rateFor returns the requests per minute for an account with the given Olist
// limit: the limit minus the reserve, no higher than the configured ceiling. It is at least one,
// so that the account can still receive a new limit.
func (c Config) rateFor(limit uint64, ceiling int) int {
	reserve := uint64(c.Reserve)
	if limit <= reserve {
		return 1
	}
	return int(min(limit-reserve, uint64(ceiling)))
}

func (c Config) reset(h http.Header) (time.Duration, bool) {
	seconds, ok := headerCount(h, headerReset)
	return c.blockOf(seconds), ok
}

// blockOf converts seconds from a header to a duration, not above MaxBlock.
func (c Config) blockOf(seconds uint64) time.Duration {
	return secondsUpTo(seconds, c.MaxBlock)
}

// secondsUpTo converts a count of seconds to a duration, not above limit.
func secondsUpTo(seconds uint64, limit time.Duration) time.Duration {
	// Compare in seconds: the conversion of a huge value would overflow.
	if seconds > uint64(limit/time.Second) {
		return limit
	}
	return time.Duration(seconds) * time.Second
}

// headerCount reads a header that holds a non-negative integer. A value too
// large for uint64 is valid and reads as the largest uint64.
func headerCount(h http.Header, key string) (uint64, bool) {
	n, err := strconv.ParseUint(h.Get(key), 10, 64)
	return n, err == nil || errors.Is(err, strconv.ErrRange)
}
