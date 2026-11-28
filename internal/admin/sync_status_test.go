package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type syncStore struct {
	accounts []storage.AccountSummary
	coverage []storage.Coverage
	paused   []string
	err      error
}

func (s syncStore) AccountSummaries(context.Context) ([]storage.AccountSummary, error) {
	return s.accounts, nil
}

func (s syncStore) ReplicaCoverage(context.Context) ([]storage.Coverage, error) {
	return s.coverage, nil
}

func (s syncStore) PausedAccounts(context.Context) ([]string, error) { return s.paused, s.err }

func TestSyncStatusStates(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	took := func(d time.Duration) *time.Duration { return &d }
	limit := 2 * replica.Orders.Interval

	for name, test := range map[string]struct {
		row     *storage.Coverage
		state   SyncState
		lag     time.Duration
		failure SyncFailure
	}{
		"no row":         {state: SyncNotStarted},
		"first load":     {row: &storage.Coverage{}, state: SyncIncomplete},
		"failed load":    {row: &storage.Coverage{LastError: replica.CoverageSyncFailed}, state: SyncIncomplete, failure: SyncFailed},
		"current":        {row: &storage.Coverage{InitialLoadDone: true, LastSync: ago(time.Minute), Lag: took(time.Second)}, state: SyncCurrent, lag: time.Minute + time.Second},
		"at the limit":   {row: &storage.Coverage{InitialLoadDone: true, LastSync: ago(limit - time.Second), Lag: took(time.Second)}, state: SyncCurrent, lag: limit},
		"old sync":       {row: &storage.Coverage{InitialLoadDone: true, LastSync: ago(limit + time.Second)}, state: SyncBehind, lag: limit + time.Second},
		"slow cycle":     {row: &storage.Coverage{InitialLoadDone: true, LastSync: ago(time.Minute), Lag: took(limit)}, state: SyncBehind, lag: limit + time.Minute},
		"no sync time":   {row: &storage.Coverage{InitialLoadDone: true}, state: SyncBehind},
		"clock skew":     {row: &storage.Coverage{InitialLoadDone: true, LastSync: ago(-time.Minute)}, state: SyncCurrent},
		"authorization":  {row: &storage.Coverage{InitialLoadDone: true, LastSync: ago(0), LastError: replica.CoverageAuthorizationRequired}, state: SyncCurrent, failure: SyncAuthorizationRequired},
		"unknown stored": {row: &storage.Coverage{LastError: `{"access_token":"fake"}`}, state: SyncIncomplete, failure: SyncFailed},
	} {
		store := syncStore{accounts: []storage.AccountSummary{{Account: accounts.Account{ID: "one"}}}}
		if test.row != nil {
			row := *test.row
			row.AccountID, row.Resource = "one", replica.Orders.Name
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

func TestSyncStatusKeepsAccountsApart(t *testing.T) {
	now := time.Now()
	store := syncStore{
		accounts: []storage.AccountSummary{{Account: accounts.Account{ID: "one"}}, {Account: accounts.Account{ID: "two"}}},
		coverage: []storage.Coverage{{AccountID: "two", Resource: replica.Orders.Name, InitialLoadDone: true, LastSync: &now}},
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
