package admin

import (
	"context"
	"slices"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// SyncStore reads the accounts and what the sync recorded about them.
type SyncStore interface {
	AccountSummaries(context.Context) ([]storage.AccountSummary, error)
	ReplicaCoverage(context.Context) ([]storage.Coverage, error)
	PausedAccounts(context.Context) ([]string, error)
}

// Sync tells how complete and current the replica is (ARCH.md, Replica:
// coverage). It changes nothing.
type Sync struct{ store SyncStore }

// NewSync creates a sync status service backed by store.
func NewSync(store SyncStore) *Sync { return &Sync{store: store} }

// SyncState is how complete and current one resource of one account is.
type SyncState string

const (
	// SyncNotStarted: no sync ran yet.
	SyncNotStarted SyncState = "not_started"
	// SyncIncomplete: the initial load did not finish.
	SyncIncomplete SyncState = "incomplete"
	// SyncCurrent: the replica is complete and recent.
	SyncCurrent SyncState = "current"
	// SyncBehind: the replica is complete, but the sync missed at least one
	// cycle.
	SyncBehind SyncState = "behind"
)

// SyncFailure is the category of the failure recorded since the last complete
// sync cycle. It is all the dashboard learns about a failure.
type SyncFailure string

const (
	SyncNoFailure             SyncFailure = ""
	SyncFailed                SyncFailure = "failed"
	SyncAuthorizationRequired SyncFailure = "authorization"
)

// ResourceSync is the replica of one resource of one account.
type ResourceSync struct {
	Resource string
	State    SyncState
	// LastSync is when the last complete sync cycle ended; nil before the
	// first one.
	LastSync *time.Time
	// Lag is the age of the newest complete data: a change in Olist after that
	// time can be missing. It is zero when LastSync is nil.
	Lag     time.Duration
	Failure SyncFailure
}

// AccountSync is the replica of one account.
type AccountSync struct {
	Account storage.AccountSummary
	// Paused is true while the jobs of the account wait for it to be
	// authorized again.
	Paused    bool
	Resources []ResourceSync
}

// SyncHealth is the one status of the replica of an account, from the state of
// the account and of its resources.
type SyncHealth string

const (
	// HealthBlocked: the account must be authorized before the sync can run.
	HealthBlocked SyncHealth = "blocked"
	// HealthDisabled: the operator stopped the account.
	HealthDisabled SyncHealth = "disabled"
	// HealthFailing: a resource is behind or its last attempt failed.
	HealthFailing SyncHealth = "failing"
	// HealthLoading: the initial load of a resource is not done.
	HealthLoading SyncHealth = "loading"
	// HealthNotStarted: no resource has a sync yet.
	HealthNotStarted SyncHealth = "not_started"
	// HealthCurrent: every resource is current.
	HealthCurrent SyncHealth = "current"
)

// Health is the worst thing that is true of the account.
func (a AccountSync) Health() SyncHealth {
	switch a.Account.Status {
	case accounts.StatusDisabled:
		return HealthDisabled
	case accounts.StatusPendingAuthorization, accounts.StatusReauthorizationRequired:
		return HealthBlocked
	}
	if slices.ContainsFunc(a.Resources, ResourceSync.Failing) {
		return HealthFailing
	}
	count := func(state SyncState) (n int) {
		for _, resource := range a.Resources {
			if resource.State == state {
				n++
			}
		}
		return n
	}
	switch {
	case count(SyncCurrent) == len(a.Resources):
		return HealthCurrent
	case count(SyncNotStarted) == len(a.Resources):
		return HealthNotStarted
	}
	return HealthLoading
}

// NeedsAttention reports whether the operator has a reason to act or to look: a
// missing authorization, a failed sync or old data. A disabled account is
// stopped on purpose.
func (a AccountSync) NeedsAttention() bool {
	health := a.Health()
	return health == HealthBlocked || health == HealthFailing
}

// Failing reports a failed sync or old data.
func (r ResourceSync) Failing() bool { return r.Failure == SyncFailed || r.State == SyncBehind }

// DataAge is the age of the oldest data among the resources that have data; ok
// is false when none has.
func (a AccountSync) DataAge() (age time.Duration, ok bool) {
	for _, resource := range a.Resources {
		if resource.LastSync != nil {
			age, ok = max(age, resource.Lag), true
		}
	}
	return age, ok
}

// Status returns every account with the state of each synced resource at now.
func (s *Sync) Status(ctx context.Context, now time.Time) ([]AccountSync, error) {
	list, err := s.store.AccountSummaries(ctx)
	if err != nil {
		return nil, err
	}
	coverage, err := s.store.ReplicaCoverage(ctx)
	if err != nil {
		return nil, err
	}
	paused, err := s.store.PausedAccounts(ctx)
	if err != nil {
		return nil, err
	}
	type key struct{ account, resource string }
	rows := make(map[key]storage.Coverage, len(coverage))
	for _, row := range coverage {
		rows[key{row.AccountID, row.Resource}] = row
	}
	result := make([]AccountSync, len(list))
	for i, account := range list {
		result[i] = AccountSync{Account: account, Paused: slices.Contains(paused, account.ID)}
		for _, resource := range replica.SyncedResources() {
			row, started := rows[key{account.ID, resource.Name}]
			status := ResourceSync{Resource: resource.Name, State: SyncNotStarted}
			if started {
				status = resourceSync(resource, row, now)
			}
			result[i].Resources = append(result[i].Resources, status)
		}
	}
	return result, nil
}

func resourceSync(resource replica.Resource, row storage.Coverage, now time.Time) ResourceSync {
	status := ResourceSync{Resource: resource.Name, State: SyncIncomplete, LastSync: row.LastSync, Failure: syncFailure(row.LastError)}
	age, current := resource.Freshness(now, row.InitialLoadDone, row.LastSync, row.Lag)
	status.Lag = age
	switch {
	case !row.InitialLoadDone:
	case current:
		status.State = SyncCurrent
	default:
		status.State = SyncBehind
	}
	return status
}

// syncFailure turns a recorded error into its category. Any text that is not
// known is a plain failure, so that it never reaches a page.
func syncFailure(recorded string) SyncFailure {
	switch recorded {
	case "":
		return SyncNoFailure
	case replica.CoverageAuthorizationRequired:
		return SyncAuthorizationRequired
	}
	return SyncFailed
}
