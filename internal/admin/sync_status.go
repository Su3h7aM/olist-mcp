package admin

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// SyncStore reads and manages the recorded sync state.
type SyncStore interface {
	AccountSummaries(context.Context) ([]storage.AccountSummary, error)
	ReplicaCoverage(context.Context) ([]storage.Coverage, error)
	RetryUnavailableResource(context.Context, string, string, []string, storage.AuditEvent) error
	PausedAccounts(context.Context) ([]string, error)
	SyncJobs(context.Context) ([]storage.SyncJob, error)
	ReplicaCounts(context.Context) ([]storage.ReplicaCount, error)
	ReplicaLoadedSince(ctx context.Context, accountID string, resource replica.Resource, detailed bool, since time.Time) (int64, error)
}

// The rate of a load is what it saved in the last rateWindow, or since its
// cycle started. A shorter time than minRateWindow says too little.
const (
	rateWindow    = 10 * time.Minute
	minRateWindow = time.Minute
)

// Sync reports replica coverage and lets an operator retry refused resources.
type Sync struct{ store SyncStore }

// NewSync creates a sync status service backed by store.
func NewSync(store SyncStore) *Sync { return &Sync{store: store} }

// RetryUnavailableResource schedules an immediate retry for a refused resource.
func (s *Sync) RetryUnavailableResource(ctx context.Context, actor Actor, slug, resource string) error {
	if err := validateSlug(slug); err != nil {
		return err
	}
	spec, ok := replica.ResourceByName(resource)
	if !ok {
		return FormError{"resource", "Select a sync resource."}
	}
	kinds := []string{}
	if list := replicasync.JobKind(spec.Resource); list != "" {
		kinds = append(kinds, list, replicasync.DetailJobKind(spec.Resource))
	}
	return s.store.RetryUnavailableResource(ctx, slug, resource, kinds, actor.audit("account.sync_retry"))
}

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
	SyncUnavailable           SyncFailure = "unavailable"
	SyncAuthorizationRequired SyncFailure = "authorization"
)

// ResourceSync is the replica of one resource of one account.
type ResourceSync struct {
	Resource                      string
	State                         SyncState
	ListComplete, DetailsComplete bool
	// LastSync is when the last complete list observation ended. It is nil
	// before the first observation.
	LastSync *time.Time
	// Lag is the age of the last complete list observation.
	Lag time.Duration
	// DetailAge is the age of the oldest check for a listed record.
	DetailAge *time.Duration
	Failure   SyncFailure
	// DependencyUnavailable records a refused related read of a scheduled resource.
	DependencyUnavailable bool
	// Records is the number of records in the replica.
	Records int64
	// Backoff is the number of records that wait to retry after a failure.
	Backoff int64
	// PendingAge is how long the pending detail that waits longest has waited;
	// nil when none is pending.
	PendingAge *time.Duration
	// Jobs are the sync jobs of the resource that are dead or whose last
	// attempt failed.
	Jobs []JobFailure
	// OlistTotal is the number of records that Olist reported for the last full
	// list; nil when unknown.
	OlistTotal *int64
	// Load is how far the initial load is; nil when it is done or when no
	// stage of it is known.
	Load *Load
}

// LoadStage is a stage of the initial load: first the list, then the details.
type LoadStage string

const (
	LoadList    LoadStage = replicasync.StageList
	LoadDetails LoadStage = replicasync.StageDetail
)

// Load is the progress of one stage of an initial load.
type Load struct {
	Stage LoadStage
	// Done records of Of are loaded in this stage. Of is zero when the number
	// is not known yet.
	Done, Of int64
	// Left is a rough time to the end of the stage, from the recent rate; zero
	// when there is no estimate.
	Left time.Duration
}

// JobFailure is the failure state of one sync job of a resource.
type JobFailure struct {
	// Stage is the work of the job: the list or the details.
	Stage LoadStage
	Dead  bool
	// Error is the fixed words that the job runner saved, so it holds no
	// upstream data. It is empty when none is saved.
	Error string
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
	current, notStarted, available := 0, 0, 0
	for _, resource := range a.Resources {
		if resource.Failure == SyncUnavailable {
			continue
		}
		available++
		switch resource.State {
		case SyncCurrent:
			current++
		case SyncNotStarted:
			notStarted++
		}
	}
	switch {
	case notStarted == available:
		return HealthNotStarted
	case current == available:
		return HealthCurrent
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
func (r ResourceSync) Failing() bool {
	return r.Failure != SyncUnavailable && (r.Failure == SyncFailed || r.State == SyncBehind)
}

// DataAge is the age of the oldest behind resource; ok is false when none is behind.
func (a AccountSync) DataAge() (age time.Duration, ok bool) {
	for _, resource := range a.Resources {
		if resource.Failure != SyncUnavailable && resource.State == SyncBehind && resource.LastSync != nil {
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
	checkpoints, failures, err := s.jobs(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.store.ReplicaCounts(ctx)
	if err != nil {
		return nil, err
	}
	rows := make(map[syncKey]storage.Coverage, len(coverage))
	dependents := make(map[string][]ResourceSync)
	for _, row := range coverage {
		rows[syncKey{row.AccountID, row.Resource}] = row
		if spec, ok := replica.ResourceByName(row.Resource); ok && spec.ListOperation == "" &&
			(row.DependencyUnavailable || row.LastError == jobs.ResourceUnavailableReason) {
			dependents[row.AccountID] = append(dependents[row.AccountID], ResourceSync{Resource: row.Resource, Failure: SyncUnavailable})
		}
	}
	records := make(map[syncKey]storage.ReplicaCount, len(counts))
	for _, count := range counts {
		records[syncKey{count.AccountID, count.Resource}] = count
	}
	result := make([]AccountSync, len(list))
	for i, account := range list {
		result[i] = AccountSync{Account: account, Paused: slices.Contains(paused, account.ID)}
		running := account.Status == accounts.StatusActive && !result[i].Paused
		for _, resource := range replica.SyncedResources() {
			at := syncKey{account.ID, resource.Name}
			row, started := rows[at]
			status := ResourceSync{Resource: resource.Name, State: SyncNotStarted}
			count := records[at]
			if started {
				status = resourceSync(resource, row, count, now)
			}
			status.Records = count.Records
			status.Backoff = count.Backoff
			if count.OldestPending != nil {
				age := max(now.Sub(*count.OldestPending), 0)
				status.PendingAge = &age
			}
			for _, failure := range failures[at] {
				if failure.Error != jobs.ResourceUnavailableReason {
					status.Jobs = append(status.Jobs, failure)
				} else if status.Failure == SyncNoFailure {
					status.Failure = SyncUnavailable
				}
			}
			if status.Failure == SyncUnavailable {
				result[i].Resources = append(result[i].Resources, status)
				continue
			}
			if checkpoint, ok := checkpoints[at]; ok {
				if total, known := checkpoint.ReportedTotal(); known {
					status.OlistTotal = &total
				}
				if status.State == SyncIncomplete {
					status.Load = loadProgress(checkpoint, count)
					if status.Load == nil && count.Listed > 0 {
						// The list finished and the detail job drains its
						// rows. Progress comes from the counts, not from a
						// checkpoint: the detail job keeps no list cursor.
						status.Load = &Load{Stage: LoadDetails, Done: count.Listed - count.Pending, Of: count.Listed}
					}
				}
			}
			if running && status.Load != nil {
				if err := s.estimate(ctx, status.Load, account.ID, resource, checkpoints[at].Started, now); err != nil {
					return nil, err
				}
			}
			result[i].Resources = append(result[i].Resources, status)
		}
		result[i].Resources = append(result[i].Resources, dependents[account.ID]...)
	}
	return result, nil
}

type syncKey struct{ account, resource string }

// jobs reads the scheduled sync jobs: the saved checkpoint of the list job of
// each account and resource, and the jobs that failed, the list job first. A
// checkpoint that cannot be read gives no progress.
func (s *Sync) jobs(ctx context.Context) (map[syncKey]replicasync.Checkpoint, map[syncKey][]JobFailure, error) {
	saved, err := s.store.SyncJobs(ctx)
	if err != nil {
		return nil, nil, err
	}
	type jobRole struct {
		resource string
		stage    LoadStage
	}
	roles := map[string]jobRole{}
	for _, resource := range replica.SyncedResources() {
		roles[replicasync.JobKind(resource)] = jobRole{resource.Name, LoadList}
		roles[replicasync.DetailJobKind(resource)] = jobRole{resource.Name, LoadDetails}
	}
	// A list job kind is a prefix of its detail job kind, so it sorts first.
	slices.SortFunc(saved, func(a, b storage.SyncJob) int { return strings.Compare(a.Kind, b.Kind) })
	checkpoints := map[syncKey]replicasync.Checkpoint{}
	failures := map[syncKey][]JobFailure{}
	for _, job := range saved {
		role, ok := roles[job.Kind]
		if !ok {
			continue
		}
		at := syncKey{job.AccountID, role.resource}
		var checkpoint replicasync.Checkpoint
		if role.stage == LoadList && json.Unmarshal(job.Checkpoint, &checkpoint) == nil {
			checkpoints[at] = checkpoint
		}
		if job.Dead || job.LastError != "" {
			failures[at] = append(failures[at], JobFailure{Stage: role.stage, Dead: job.Dead, Error: job.LastError})
		}
	}
	return checkpoints, failures, nil
}

func loadProgress(checkpoint replicasync.Checkpoint, count storage.ReplicaCount) *Load {
	switch LoadStage(checkpoint.Stage) {
	case LoadList:
		load := &Load{Stage: LoadList, Done: checkpoint.Offset}
		if checkpoint.Offset > 0 {
			load.Of = max(checkpoint.Total, checkpoint.Offset)
		}
		return load
	case LoadDetails:
		return &Load{Stage: LoadDetails, Done: count.Listed - count.Pending, Of: count.Listed}
	}
	return nil
}

// estimate sets the time left of a load from the records that it saved
// recently. It sets none when the load saved nothing in that time.
func (s *Sync) estimate(ctx context.Context, load *Load, accountID string, resource replica.Resource, started, now time.Time) error {
	window := min(rateWindow, now.Sub(started))
	if load.Of <= load.Done || window < minRateWindow {
		return nil
	}
	saved, err := s.store.ReplicaLoadedSince(ctx, accountID, resource, load.Stage == LoadDetails, now.Add(-window))
	if err != nil || saved <= 0 {
		return err
	}
	load.Left = time.Duration(float64(window) * float64(load.Of-load.Done) / float64(saved))
	return nil
}

func resourceSync(resource replica.Resource, row storage.Coverage, count storage.ReplicaCount, now time.Time) ResourceSync {
	status := ResourceSync{Resource: resource.Name, State: SyncIncomplete, LastSync: row.ListObservedAt, Failure: syncFailure(row.LastError)}
	status.DependencyUnavailable = row.DependencyUnavailable
	status.ListComplete = row.ListReady && row.ListObservedAt != nil
	status.DetailsComplete = status.ListComplete && count.Pending == 0
	if count.OldestDetailCheck != nil {
		age := max(now.Sub(*count.OldestDetailCheck), 0)
		status.DetailAge = &age
	}
	age, current := resource.Freshness(now, row.ListObservedAt)
	status.Lag = age
	switch {
	case !status.DetailsComplete:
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
	case jobs.ResourceUnavailableReason:
		return SyncUnavailable
	case replica.CoverageAuthorizationRequired:
		return SyncAuthorizationRequired
	}
	return SyncFailed
}
