package admin

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

type syncStore struct {
	accounts []storage.AccountSummary
	coverage []storage.Coverage
	paused   []string
	err      error

	jobs   []storage.SyncJob
	counts []storage.ReplicaCount
	// loaded is what each load saved recently; since records the start of each
	// window that was asked for.
	loaded int64
	since  *[]time.Time
}

func (s syncStore) AccountSummaries(context.Context) ([]storage.AccountSummary, error) {
	return s.accounts, nil
}

func (s syncStore) ReplicaCoverage(context.Context) ([]storage.Coverage, error) {
	return s.coverage, nil
}

func (s syncStore) RetryUnavailableResource(context.Context, string, string, []string, storage.AuditEvent) error {
	return s.err
}

func (s syncStore) PausedAccounts(context.Context) ([]string, error) { return s.paused, s.err }

func (s syncStore) SyncJobs(context.Context) ([]storage.SyncJob, error) {
	return s.jobs, nil
}

func (s syncStore) ReplicaCounts(context.Context) ([]storage.ReplicaCount, error) {
	return s.counts, nil
}

func (s syncStore) ReplicaLoadedSince(_ context.Context, _ string, _ replica.Resource, _ bool, since time.Time) (int64, error) {
	if s.since != nil {
		*s.since = append(*s.since, since)
	}
	return s.loaded, nil
}

func TestSyncStatusStates(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	took := func(d time.Duration) *time.Duration { return &d }
	limit := replica.Orders.Cadence.Fresh

	for name, test := range map[string]struct {
		row     *storage.Coverage
		state   SyncState
		lag     time.Duration
		failure SyncFailure
	}{
		"no row":         {state: SyncNotStarted},
		"first load":     {row: &storage.Coverage{}, state: SyncIncomplete},
		"failed load":    {row: &storage.Coverage{LastError: replica.CoverageSyncFailed}, state: SyncIncomplete, failure: SyncFailed},
		"unavailable":    {row: &storage.Coverage{LastError: jobs.ResourceUnavailableReason}, state: SyncIncomplete, failure: SyncUnavailable},
		"current":        {row: &storage.Coverage{InitialLoadDone: true, ListObservedAt: ago(time.Minute), Lag: took(time.Second)}, state: SyncCurrent, lag: time.Minute},
		"at the limit":   {row: &storage.Coverage{InitialLoadDone: true, ListObservedAt: ago(limit), Lag: took(time.Second)}, state: SyncCurrent, lag: limit},
		"old sync":       {row: &storage.Coverage{InitialLoadDone: true, ListObservedAt: ago(limit + time.Second)}, state: SyncBehind, lag: limit + time.Second},
		"slow cycle":     {row: &storage.Coverage{InitialLoadDone: true, ListObservedAt: ago(time.Minute), Lag: took(limit)}, state: SyncCurrent, lag: time.Minute},
		"no sync time":   {row: &storage.Coverage{InitialLoadDone: true}, state: SyncIncomplete},
		"clock skew":     {row: &storage.Coverage{InitialLoadDone: true, ListObservedAt: ago(-time.Minute)}, state: SyncCurrent},
		"authorization":  {row: &storage.Coverage{InitialLoadDone: true, ListObservedAt: ago(0), LastError: replica.CoverageAuthorizationRequired}, state: SyncCurrent, failure: SyncAuthorizationRequired},
		"unknown stored": {row: &storage.Coverage{LastError: `{"access_token":"fake"}`}, state: SyncIncomplete, failure: SyncFailed},
	} {
		store := syncStore{accounts: []storage.AccountSummary{{Account: accounts.Account{ID: "one"}}}}
		if test.row != nil {
			row := *test.row
			row.AccountID, row.Resource = "one", replica.Orders.Name
			row.ListReady = row.InitialLoadDone
			store.coverage = []storage.Coverage{row}
		}
		list, err := NewSync(store).Status(t.Context(), now)
		if err != nil || len(list) != 1 || len(list[0].Resources) != len(replica.SyncedResources()) {
			t.Fatalf("%s: status = %+v, %v", name, list, err)
		}
		got := list[0].Resources[0]
		if got.Resource != replica.Orders.Name || got.State != test.state || got.Lag != test.lag || got.Failure != test.failure {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestDataAgeOnlyIncludesBehindResources(t *testing.T) {
	now := time.Now()
	account := AccountSync{Resources: []ResourceSync{
		{State: SyncCurrent, LastSync: &now, Lag: 23 * time.Hour},
		{State: SyncCurrent, LastSync: &now, Lag: 10 * time.Minute},
	}}
	if age, ok := account.DataAge(); ok {
		t.Fatalf("current account age = %v", age)
	}
	account.Resources = append(account.Resources, ResourceSync{State: SyncBehind, LastSync: &now, Lag: 2 * time.Hour})
	if age, ok := account.DataAge(); !ok || age != 2*time.Hour {
		t.Fatalf("behind account age = %v, %v", age, ok)
	}
}

// One list age is behind for a class with a short fresh period and current for
// a class with a long one. The account age counts only the behind resource.
func TestSyncStatusUsesFreshPeriodOfClass(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	lag := 2 * time.Hour
	observed := now.Add(-lag)
	walk := replica.SyncedResource("crm_actions")
	if !(replica.Orders.Cadence.Fresh < lag && lag < walk.Cadence.Fresh) {
		t.Fatalf("fresh periods orders %v, walk %v do not bracket %v", replica.Orders.Cadence.Fresh, walk.Cadence.Fresh, lag)
	}
	store := syncStore{accounts: []storage.AccountSummary{{Account: accounts.Account{ID: "one"}}}}
	for _, resource := range []replica.Resource{replica.Orders, walk} {
		store.coverage = append(store.coverage, storage.Coverage{AccountID: "one", Resource: resource.Name, InitialLoadDone: true, ListReady: true, ListObservedAt: &observed})
	}
	list, err := NewSync(store).Status(t.Context(), now)
	if err != nil || len(list) != 1 {
		t.Fatalf("status = %+v, %v", list, err)
	}
	states := map[string]SyncState{}
	for _, resource := range list[0].Resources {
		states[resource.Resource] = resource.State
	}
	if states[replica.Orders.Name] != SyncBehind || states[walk.Name] != SyncCurrent {
		t.Fatalf("states = orders %s, walk %s", states[replica.Orders.Name], states[walk.Name])
	}
	if age, ok := list[0].DataAge(); !ok || age != lag {
		t.Fatalf("account age = %v, %v", age, ok)
	}
}

func TestSyncStatusKeepsAccountsApart(t *testing.T) {
	now := time.Now()
	store := syncStore{
		accounts: []storage.AccountSummary{{Account: accounts.Account{ID: "one"}}, {Account: accounts.Account{ID: "two"}}},
		coverage: []storage.Coverage{{AccountID: "two", Resource: replica.Orders.Name, InitialLoadDone: true, ListReady: true, ListObservedAt: &now}},
		paused:   []string{"one"},
	}
	list, err := NewSync(store).Status(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if !list[0].Paused || list[0].Resources[0].State != SyncNotStarted || list[1].Paused || list[1].Resources[0].State != SyncCurrent {
		t.Fatalf("status = %+v", list)
	}
	store.err = errors.New("database down")
	if _, err := NewSync(store).Status(t.Context(), now); !errors.Is(err, store.err) {
		t.Fatalf("error = %v", err)
	}
}

func TestSyncNeedsAttention(t *testing.T) {
	current := ResourceSync{State: SyncCurrent}
	for name, test := range map[string]struct {
		status   accounts.Status
		resource ResourceSync
		want     bool
	}{
		"healthy":                {accounts.StatusActive, current, false},
		"loading":                {accounts.StatusActive, ResourceSync{State: SyncIncomplete}, false},
		"not started":            {accounts.StatusActive, ResourceSync{State: SyncNotStarted}, false},
		"behind":                 {accounts.StatusActive, ResourceSync{State: SyncBehind}, true},
		"failed":                 {accounts.StatusActive, ResourceSync{State: SyncCurrent, Failure: SyncFailed}, true},
		"authorized again":       {accounts.StatusActive, ResourceSync{State: SyncCurrent, Failure: SyncAuthorizationRequired}, false},
		"never authorized":       {accounts.StatusPendingAuthorization, ResourceSync{State: SyncNotStarted}, true},
		"needs reauthorization":  {accounts.StatusReauthorizationRequired, current, true},
		"disabled with old data": {accounts.StatusDisabled, ResourceSync{State: SyncBehind, Failure: SyncFailed}, false},
	} {
		account := AccountSync{Account: storage.AccountSummary{Account: accounts.Account{Status: test.status}}, Resources: []ResourceSync{test.resource}}
		if got := account.NeedsAttention(); got != test.want {
			t.Errorf("%s: needs attention = %v", name, got)
		}
	}
}

func TestSyncStatusLoadProgress(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	listing := replicasync.Checkpoint{Stage: replicasync.StageList, Sweep: 1, Offset: 200, Total: 500, Started: now.Add(-time.Hour)}
	details := replicasync.Checkpoint{Stage: replicasync.StageDetail, Sweep: 1, Offset: 500, Total: 500, Started: now.Add(-time.Hour)}
	young := details
	young.Started = now.Add(-30 * time.Second)
	recent := listing
	recent.Started = now.Add(-2 * time.Minute)
	total := int64(500)
	counted := storage.ReplicaCount{Records: 520, Listed: 500, Pending: 300}

	for name, test := range map[string]struct {
		checkpoint replicasync.Checkpoint
		loaded     int64
		status     accounts.Status
		paused     bool
		done       bool
		load       *Load
		window     time.Duration
	}{
		// 300 left at 100 in 10 minutes.
		"listing": {checkpoint: listing, loaded: 100, load: &Load{Stage: LoadList, Done: 200, Of: 500, Left: 30 * time.Minute}, window: rateWindow},
		"details": {checkpoint: details, loaded: 50, load: &Load{Stage: LoadDetails, Done: 200, Of: 500, Left: time.Hour}, window: rateWindow},
		// A young cycle is measured from its start: 300 left at 100 in 2 minutes.
		"young cycle":     {checkpoint: recent, loaded: 100, load: &Load{Stage: LoadList, Done: 200, Of: 500, Left: 6 * time.Minute}, window: 2 * time.Minute},
		"too short":       {checkpoint: young, loaded: 100, load: &Load{Stage: LoadDetails, Done: 200, Of: 500}},
		"stalled":         {checkpoint: details, load: &Load{Stage: LoadDetails, Done: 200, Of: 500}, window: rateWindow},
		"paused":          {checkpoint: details, loaded: 50, paused: true, load: &Load{Stage: LoadDetails, Done: 200, Of: 500}},
		"disabled":        {checkpoint: details, loaded: 50, status: accounts.StatusDisabled, load: &Load{Stage: LoadDetails, Done: 200, Of: 500}},
		"before one page": {checkpoint: replicasync.Checkpoint{Stage: replicasync.StageList, Sweep: 1, Started: now.Add(-time.Hour)}, loaded: 50, load: &Load{Stage: LoadList}},
		"between stages":  {checkpoint: replicasync.Checkpoint{Sweep: 1}, loaded: 50, load: &Load{Stage: LoadDetails, Done: 200, Of: 500, Left: time.Hour}, window: rateWindow},
		"load done":       {checkpoint: details, loaded: 50, done: true},
	} {
		saved, err := json.Marshal(test.checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		status := test.status
		if status == "" {
			status = accounts.StatusActive
		}
		var since []time.Time
		row := storage.Coverage{AccountID: "one", Resource: replica.Orders.Name, InitialLoadDone: test.done}
		count := counted
		count.AccountID, count.Resource = "one", replica.Orders.Name
		if test.done {
			row.ListReady, row.ListObservedAt = true, &now
			count.Pending = 0
		}
		store := syncStore{
			accounts: []storage.AccountSummary{{ID: "one", Status: status}},
			coverage: []storage.Coverage{row},
			jobs:     []storage.SyncJob{{AccountID: "one", Kind: replicasync.JobKind(replica.Orders), Checkpoint: saved}},
			counts:   []storage.ReplicaCount{count},
			loaded:   test.loaded, since: &since,
		}
		if test.paused {
			store.paused = []string{"one"}
		}
		list, err := NewSync(store).Status(t.Context(), now)
		if err != nil {
			t.Fatal(err)
		}
		got := list[0].Resources[0]
		if !reflect.DeepEqual(got.Load, test.load) || got.Records != 520 {
			t.Errorf("%s: load %+v, records %d", name, got.Load, got.Records)
		}
		if known := test.checkpoint.Offset > 0 || test.checkpoint.Stage == replicasync.StageDetail; known != (got.OlistTotal != nil) || known && *got.OlistTotal != total {
			t.Errorf("%s: Olist total %v", name, got.OlistTotal)
		}
		if test.window == 0 && len(since) != 0 || test.window != 0 && (len(since) != 1 || !since[0].Equal(now.Add(-test.window))) {
			t.Errorf("%s: windows asked since %v", name, since)
		}
	}
}

func TestSyncStatusIgnoresACheckpointItCannotRead(t *testing.T) {
	store := syncStore{
		accounts: []storage.AccountSummary{{ID: "one", Status: accounts.StatusActive}},
		coverage: []storage.Coverage{{AccountID: "one", Resource: replica.Orders.Name}},
		jobs:     []storage.SyncJob{{AccountID: "one", Kind: replicasync.JobKind(replica.Orders), Checkpoint: []byte(`[1]`)}},
	}
	list, err := NewSync(store).Status(t.Context(), time.Now())
	if err != nil || list[0].Resources[0].Load != nil || list[0].Resources[0].OlistTotal != nil {
		t.Fatalf("status %+v, %v", list, err)
	}
}

func TestSyncStatusPendingBackoffAndJobFailures(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	waiting, ahead := now.Add(-3*time.Hour), now.Add(time.Minute)
	list, detail := replicasync.JobKind(replica.Orders), replicasync.DetailJobKind(replica.Orders)
	store := syncStore{
		accounts: []storage.AccountSummary{{ID: "one", Status: accounts.StatusActive}, {ID: "two", Status: accounts.StatusActive}},
		counts: []storage.ReplicaCount{
			{AccountID: "one", Resource: replica.Orders.Name, OldestPending: &waiting, Backoff: 4},
			{AccountID: "two", Resource: replica.Orders.Name, OldestPending: &ahead},
		},
		jobs: []storage.SyncJob{
			{AccountID: "one", Kind: detail, LastError: "handler failed"},
			{AccountID: "one", Kind: list, Dead: true, LastError: "handler deadline exceeded"},
			{AccountID: "one", Kind: "another-job", Dead: true},
			{AccountID: "two", Kind: list},
		},
	}
	status, err := NewSync(store).Status(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	first, second := status[0].Resources[0], status[1].Resources[0]
	if first.PendingAge == nil || *first.PendingAge != 3*time.Hour || first.Backoff != 4 {
		t.Errorf("first: pending age %v, backoff %d", first.PendingAge, first.Backoff)
	}
	if second.PendingAge == nil || *second.PendingAge != 0 || second.Jobs != nil {
		t.Errorf("second: pending age %v, jobs %+v", second.PendingAge, second.Jobs)
	}
	want := []JobFailure{
		{Stage: LoadList, Dead: true, Error: "handler deadline exceeded"},
		{Stage: LoadDetails, Error: "handler failed"},
	}
	if !reflect.DeepEqual(first.Jobs, want) {
		t.Errorf("jobs = %+v", first.Jobs)
	}
	if other := status[0].Resources[1]; other.PendingAge != nil || other.Jobs != nil {
		t.Errorf("another resource = %+v", other)
	}
}

func TestRefusedRelatedReadKeepsScheduledResourceCurrent(t *testing.T) {
	now := time.Now()
	status := resourceSync(replica.Orders, storage.Coverage{ListReady: true, ListObservedAt: &now, DependencyUnavailable: true}, storage.ReplicaCount{}, now)
	if status.State != SyncCurrent || status.Failure != SyncNoFailure || !status.DependencyUnavailable || status.Failing() {
		t.Fatalf("sync status = %+v", status)
	}
}
