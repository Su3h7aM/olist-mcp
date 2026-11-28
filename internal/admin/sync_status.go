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

// behindAfter is the lag, in sync intervals, from which a resource is behind:
// a healthy sync stays near one interval.
const behindAfter = 2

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

// NeedsAttention reports whether the operator has a reason to act or to look: a
// missing authorization, a failed sync or old data. A disabled account is
// stopped on purpose.
func (a AccountSync) NeedsAttention() bool {
	switch a.Account.Status {
	case accounts.StatusDisabled:
		return false
	case accounts.StatusPendingAuthorization, accounts.StatusReauthorizationRequired:
		return true
	}
	return slices.ContainsFunc(a.Resources, func(r ResourceSync) bool {
		return r.Failure == SyncFailed || r.State == SyncBehind
	})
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
	if row.LastSync != nil {
		// The data is as old as the start of the last complete cycle.
		status.Lag = max(now.Sub(*row.LastSync), 0)
		if row.Lag != nil {
			status.Lag += *row.Lag
		}
	}
	switch {
	case !row.InitialLoadDone:
	case row.LastSync == nil || status.Lag > behindAfter*resource.Interval:
		status.State = SyncBehind
	default:
		status.State = SyncCurrent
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
