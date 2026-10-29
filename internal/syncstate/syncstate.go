// Package syncstate is the in-memory picture of what the daemon is doing: what
// each background sync is up to, what agents are asking for, and how the write
// behind cache is coping. The dashboard reads Snapshots; every state change is
// also written to the log, so a terminal shows the same story.
//
// Nothing here is stored. A restart begins with an empty picture, and the
// durable facts (coverage, last success) stay in the mirror database.
// Messages never carry record payloads or credentials: only account IDs,
// resource names, counts, durations and error text.
package syncstate

import (
	"log/slog"
	"sort"
	"sync"
	"time"
)

// Kind says how much a sync pass reads.
type Kind string

const (
	KindFull   Kind = "full"
	KindDelta  Kind = "delta"
	KindResume Kind = "resume"
)

// Phase is where one resource stands in the current sync cycle.
type Phase string

const (
	PhaseIdle    Phase = "idle"
	PhaseQueued  Phase = "queued"
	PhaseRunning Phase = "running"
	PhaseFailed  Phase = "failed"
)

// Progress counts one pass. Total is the list size Olist reported, 0 if unknown.
type Progress struct {
	Pages   int
	Records int
	Skipped int
	Total   int
}

// Resource is the live state of one resource's sync.
type Resource struct {
	Name         string
	Phase        Phase
	Kind         Kind
	Since        time.Time // delta passes only
	StartedAt    time.Time
	FinishedAt   time.Time
	LastDuration time.Duration
	Progress     Progress
	LastError    string
}

// Demand counts what agents asked for since the daemon started.
type Demand struct {
	MirrorHits   uint64
	LiveFetches  uint64
	LiveSearches uint64
	Errors       uint64
	RateLimited  uint64
	LastAt       time.Time
	LastError    string
}

// Cache describes the write-behind queue that saves live reads to the mirror.
type Cache struct {
	Queued  int
	Written uint64
	Dropped uint64
}

// Account is a copy of everything known about one account.
type Account struct {
	ID        string
	Resources []Resource // in the order they were first seen
	Demand    Demand
	Cache     Cache
	// Cycle is the number of finished sync cycles; NextRun is when the next one
	// starts (zero while one is running or none is planned).
	Cycle     int
	NextRun   time.Time
	Throttled time.Time // last time Olist answered 429 to a background read
	Waiting   time.Duration
}

// DemandKind names an agent-facing event.
type DemandKind string

const (
	DemandMirrorHit  DemandKind = "mirror_hit"
	DemandLiveFetch  DemandKind = "live_fetch"
	DemandLiveSearch DemandKind = "live_search"
	DemandRateLimit  DemandKind = "rate_limited"
	DemandError      DemandKind = "error"
)

// progressLogEvery bounds how often one resource logs progress.
const progressLogEvery = 15 * time.Second

// Registry is safe for concurrent use.
type Registry struct {
	log *slog.Logger
	now func() time.Time

	mu       sync.Mutex
	accounts map[string]*account
	order    []string
}

type account struct {
	Account
	index       map[string]int
	lastLogged  map[string]time.Time
	passStarted map[string]time.Time
}

// New returns an empty registry that logs to log (nil discards) using now.
func New(log *slog.Logger, now func() time.Time) *Registry {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if now == nil {
		now = time.Now
	}
	return &Registry{log: log, now: now, accounts: map[string]*account{}}
}

func (r *Registry) acct(id string) *account {
	a, ok := r.accounts[id]
	if !ok {
		a = &account{Account: Account{ID: id}, index: map[string]int{}, lastLogged: map[string]time.Time{}, passStarted: map[string]time.Time{}}
		r.accounts[id] = a
		r.order = append(r.order, id)
	}
	return a
}

func (a *account) res(name string) *Resource {
	i, ok := a.index[name]
	if !ok {
		a.Resources = append(a.Resources, Resource{Name: name, Phase: PhaseIdle})
		i = len(a.Resources) - 1
		a.index[name] = i
	}
	return &a.Resources[i]
}

// CycleStarted marks every named resource queued: the cycle has begun and they
// are waiting their turn. It clears NextRun.
func (r *Registry) CycleStarted(id string, resources []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.acct(id)
	a.NextRun = time.Time{}
	for _, name := range resources {
		a.res(name).Phase = PhaseQueued
	}
	r.log.Info("sync cycle started", "account", id, "resources", resources)
}

// CycleFinished records the end of a cycle. Any resource still queued is idle
// again, because the cycle is over.
func (r *Registry) CycleFinished(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.acct(id)
	a.Cycle++
	for i := range a.Resources {
		if a.Resources[i].Phase == PhaseQueued {
			a.Resources[i].Phase = PhaseIdle
		}
	}
	r.log.Info("sync cycle finished", "account", id, "cycle", a.Cycle)
}

// SetNextRun records when the next cycle starts. The daemon's loop calls it
// because only the loop knows the interval.
func (r *Registry) SetNextRun(id string, next time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.acct(id).NextRun = next
	r.log.Info("sync next cycle scheduled", "account", id, "next_run", next.UTC().Format(time.RFC3339))
}

// PassStarted marks a resource running. since is zero except for delta passes.
func (r *Registry) PassStarted(id, resource string, kind Kind, since time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.acct(id)
	res := a.res(resource)
	now := r.now()
	res.Phase, res.Kind, res.Since = PhaseRunning, kind, since
	res.StartedAt, res.FinishedAt = now, time.Time{}
	res.Progress, res.LastError = Progress{}, ""
	a.passStarted[resource] = now
	a.lastLogged[resource] = now
	attrs := []any{"account", id, "resource", resource, "kind", string(kind)}
	if !since.IsZero() {
		attrs = append(attrs, "changed_since", since.UTC().Format(time.RFC3339))
	}
	r.log.Info("sync pass started", attrs...)
}

// PassProgress updates the running pass. It logs at most every 15 seconds per
// resource, so a long backfill is visible without flooding the terminal.
func (r *Registry) PassProgress(id, resource string, p Progress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.acct(id)
	a.res(resource).Progress = p
	now := r.now()
	if now.Sub(a.lastLogged[resource]) < progressLogEvery {
		return
	}
	a.lastLogged[resource] = now
	r.log.Info("sync pass progress", "account", id, "resource", resource,
		"pages", p.Pages, "records", p.Records, "skipped", p.Skipped, "total", p.Total,
		"elapsed", now.Sub(a.passStarted[resource]).Round(time.Second).String())
}

// PassFinished ends a pass; err nil means it completed.
func (r *Registry) PassFinished(id, resource string, p Progress, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.acct(id)
	res := a.res(resource)
	now := r.now()
	res.FinishedAt = now
	res.LastDuration = now.Sub(a.passStarted[resource])
	res.Progress = p
	if err != nil {
		res.Phase, res.LastError = PhaseFailed, err.Error()
		r.log.Error("sync pass failed", "account", id, "resource", resource, "kind", string(res.Kind),
			"after", res.LastDuration.Round(time.Millisecond).String(), "records", p.Records, "error", err.Error())
		return
	}
	res.Phase, res.LastError = PhaseIdle, ""
	r.log.Info("sync pass complete", "account", id, "resource", resource, "kind", string(res.Kind),
		"took", res.LastDuration.Round(time.Millisecond).String(), "pages", p.Pages, "records", p.Records, "skipped", p.Skipped)
}

// BackgroundThrottled records that Olist answered a background read with 429
// and the reader is waiting wait before retrying.
func (r *Registry) BackgroundThrottled(id string, wait time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.acct(id)
	a.Throttled, a.Waiting = r.now(), wait
	r.log.Warn("olist rate limit hit during sync, waiting", "account", id, "wait", wait.String())
}

// Demand records one agent-facing event. detail is a short, payload-free note
// (an error text); took may be zero.
func (r *Registry) Demand(id string, kind DemandKind, resource, detail string, took time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.acct(id)
	d := &a.Demand
	d.LastAt = r.now()
	switch kind {
	case DemandMirrorHit:
		d.MirrorHits++
	case DemandLiveFetch:
		d.LiveFetches++
	case DemandLiveSearch:
		d.LiveSearches++
	case DemandRateLimit:
		d.RateLimited++
		d.LastError = detail
	case DemandError:
		d.Errors++
		d.LastError = detail
	}
	attrs := []any{"account", id, "resource", resource, "kind", string(kind), "took", took.Round(time.Millisecond).String()}
	if detail != "" {
		attrs = append(attrs, "detail", detail)
	}
	switch kind {
	case DemandError, DemandRateLimit:
		r.log.Warn("agent request", attrs...)
	case DemandMirrorHit:
		r.log.Debug("agent request", attrs...)
	default:
		r.log.Info("agent request", attrs...)
	}
}

// CacheState records the write-behind queue's depth and lifetime counters.
// It does not log: the queue reports every write, and a line each would drown
// the log. Drops are logged by CacheDropped.
func (r *Registry) CacheState(id string, queued int, written, dropped uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.acct(id).Cache = Cache{Queued: queued, Written: written, Dropped: dropped}
}

// CacheDropped logs a record that could not be queued or saved. The mirror
// loses nothing it did not have: the next sync reads the record anyway.
func (r *Registry) CacheDropped(id, resource, reason string) {
	r.log.Warn("cache write skipped", "account", id, "resource", resource, "reason", reason)
}

// Snapshot returns a copy of one account's state; unknown accounts yield an
// empty Account carrying only the ID.
func (r *Registry) Snapshot(id string) Account {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.accounts[id]
	if !ok {
		return Account{ID: id}
	}
	out := a.Account
	out.Resources = append([]Resource(nil), a.Resources...)
	return out
}

// Accounts lists the IDs seen so far, sorted.
func (r *Registry) Accounts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := append([]string(nil), r.order...)
	sort.Strings(ids)
	return ids
}
