// Package ratelimit keeps one request budget for each Olist account. Olist
// counts requests per account and per minute, and all applications of the
// account share that limit (D0032, docs/olist-api.md "Request limits").
package ratelimit

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"golang.org/x/time/rate"
)

// OlistShortLimit caps starts per second and the configured burst and concurrency (D0040).
const OlistShortLimit = 4

const clientReserve = 1

func ValidateCapacity(value int) error {
	if value <= clientReserve || value > OlistShortLimit {
		return fmt.Errorf("must be between %d and %d (client reserve and Olist short limit)", clientReserve+1, OlistShortLimit)
	}
	return nil
}

// Clock is the time source of the budgets. It must use the same time base as
// the context deadlines that callers give to Acquire.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
	AfterFunc(d time.Duration, fn func()) Timer
}

type Timer interface{ Stop() bool }

type systemClock struct{}

func (systemClock) Now() time.Time                         { return time.Now() }
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
func (systemClock) AfterFunc(d time.Duration, fn func()) Timer {
	return time.AfterFunc(d, fn)
}

// Lane selects the priority and minute budget for one upstream request.
type Lane uint8

const (
	LaneLive Lane = iota
	LaneWrite
	LaneReadThrough
	LaneSync
	laneCount
)

func (lane Lane) priority() Lane { return max(lane, LaneWrite) }

type quotaKind uint8

const (
	readQuota quotaKind = iota
	writeQuota
	quotaCount
)

func (lane Lane) quota() quotaKind {
	if lane == LaneWrite {
		return writeQuota
	}
	return readQuota
}

// Config sets the global limits for account budgets.
type Config struct {
	// PerMinute is the read ceiling per minute. Response headers can
	// lower the rate of an account, but never raise it above this value.
	PerMinute int
	// WritePerMinute is the separate write ceiling per minute.
	WritePerMinute int
	// Burst is the number of requests that can start with no pause between them.
	Burst int
	// MaxConcurrent is the number of requests that can be in flight.
	MaxConcurrent int
	// Reserve is the part of the Olist limit that stays free for the other
	// applications of the account.
	Reserve int
	// MaxBlock is the longest block that a response header can cause.
	MaxBlock time.Duration
	// Clock is the time source. Nil selects the system clock.
	Clock Clock
}

func (c Config) validate() error {
	switch {
	case c.PerMinute < 1:
		return errors.New("ratelimit: PerMinute must be at least 1")
	case c.WritePerMinute < 1:
		return errors.New("ratelimit: WritePerMinute must be at least 1")
	case c.Reserve < 0:
		return errors.New("ratelimit: Reserve must not be negative")
	case c.MaxBlock <= 0:
		return errors.New("ratelimit: MaxBlock must be positive")
	}
	if err := ValidateCapacity(c.Burst); err != nil {
		return fmt.Errorf("ratelimit: Burst %w", err)
	}
	if err := ValidateCapacity(c.MaxConcurrent); err != nil {
		return fmt.Errorf("ratelimit: MaxConcurrent %w", err)
	}
	return nil
}

// Registry holds the budgets of the accounts. It is safe for concurrent use.
type Registry struct {
	cfg Config

	mu      sync.Mutex
	budgets map[string]*Budget
}

// NewRegistry returns an empty registry, or an error if cfg is not valid.
func NewRegistry(cfg Config) (*Registry, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.Clock == nil {
		cfg.Clock = systemClock{}
	}
	return &Registry{cfg: cfg, budgets: make(map[string]*Budget)}, nil
}

// For returns the budget of one account and creates it on first use. A budget
// stays in the registry for the life of the registry, so call For only with the
// ID of a registered account.
func (r *Registry) For(accountID string) *Budget {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.budgets[accountID]
	if !ok {
		b = &Budget{cfg: r.cfg}
		for kind, ceiling := range [quotaCount]int{r.cfg.PerMinute, r.cfg.WritePerMinute} {
			quota := &b.quotas[kind]
			quota.ceiling, quota.percent = ceiling, accounts.DefaultBudgetPercent
			quota.limiter = rate.NewLimiter(perMinute(quota.effectiveRate(r.cfg.Reserve)), r.cfg.Burst)
		}
		r.budgets[accountID] = b
	}
	return b
}

func (r *Registry) RecentStarts(accountID string) LaneUsage {
	r.mu.Lock()
	budget := r.budgets[accountID]
	r.mu.Unlock()
	if budget == nil {
		return LaneUsage{}
	}
	return budget.RecentStarts()
}

func perMinute(n int) rate.Limit {
	return rate.Limit(float64(n) / time.Minute.Seconds())
}
