package admin

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const (
	getReceivable = "ObterContaReceberAction"
	createOrder   = "CriarPedidoAction"
	deleteQuote   = "ExcluirOrcamentoAction"
)

// filteringStore keeps the rule of the real store: a save refuses to change a
// stored fixed filter that no reviewed revision names.
type filteringStore struct {
	fakeCredentialStore
	reviewed []string
	// before runs once, between the plan and the save.
	before func()
}

func (s *filteringStore) SetCredentialAccountPermissions(ctx context.Context, id string, slugs []string, grants []storage.OperationGrant, reviewed []string, event storage.AuditEvent) error {
	if s.before != nil {
		s.before()
		s.before = nil
	}
	for _, old := range s.list[0].Operations {
		if !slices.Contains(slugs, old.AccountSlug) {
			continue
		}
		for name, values := range old.FixedFilters {
			kept := slices.ContainsFunc(grants, func(grant storage.OperationGrant) bool {
				return grant.AccountSlug == old.AccountSlug && grant.OperationID == old.OperationID && slices.Equal(grant.FixedFilters[name], values)
			})
			if !kept && !slices.Contains(reviewed, storage.FixedFilterRevision(id, old.AccountSlug, old.OperationID, name, values)) {
				return storage.ErrUnreviewedFixedFilter
			}
		}
	}
	s.reviewed = reviewed
	return s.fakeCredentialStore.SetCredentialAccountPermissions(ctx, id, slugs, grants, reviewed, event)
}

func storedGrant(account, operation string, situation ...string) storage.OperationGrant {
	grant := storage.OperationGrant{AccountSlug: account, OperationID: operation, Method: "GET"}
	if len(situation) > 0 {
		grant.FixedFilters = map[string][]string{"situacao": situation}
	}
	return grant
}

func planStore(grants ...storage.OperationGrant) *filteringStore {
	return &filteringStore{fakeCredentialStore: fakeCredentialStore{list: []storage.Credential{{
		ID: "cred-1", Status: storage.CredentialStatusActive, Accounts: []string{"east", "north"}, Operations: grants,
	}}}}
}

func draftOf(accounts []string, situation string, operations ...string) PermissionDraft {
	draft := PermissionDraft{Accounts: accounts, Loaded: accounts, Operations: operations}
	if situation != "" {
		draft.Filters = map[string]map[string][]string{receivables: {"situacao": {situation}}}
	}
	return draft
}

// confirmation grants the draft and returns the plan that waits for the
// operator, with nothing saved.
func confirmation(t *testing.T, store *filteringStore, draft PermissionDraft) SavePlan {
	t.Helper()
	err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", draft)
	var pending *ConfirmationError
	if !errors.As(err, &pending) {
		t.Fatalf("grant = %v, want a confirmation", err)
	}
	if store.permID != "" {
		t.Fatal("a save that waits for confirmation reached the store")
	}
	return pending.Plan
}

func TestGrantSavesChangesThatNeedNoConfirmation(t *testing.T) {
	stored := []storage.OperationGrant{storedGrant("north", receivables, "atrasadas"), storedGrant("north", getReceivable)}
	for name, draft := range map[string]PermissionDraft{
		"added read":           draftOf([]string{"north"}, "atrasadas", receivables, getReceivable, "ListarPedidosAction"),
		"removed read":         draftOf([]string{"north"}, "atrasadas", receivables),
		"added filter":         draftOf([]string{"east"}, "pago", receivables),
		"new account of reads": {Accounts: []string{"east"}, Operations: []string{getReceivable}},
		"removed filtered op":  {Accounts: []string{"north"}, Loaded: []string{"north"}, Operations: []string{getReceivable}, ReviewedFilters: []string{storage.FixedFilterRevision("cred-1", "north", receivables, "situacao", []string{"atrasadas"})}},
		"same access unshown":  {Accounts: []string{"north"}, Operations: []string{receivables, getReceivable}, Filters: map[string]map[string][]string{receivables: {"situacao": {"atrasadas"}}}},
	} {
		store := planStore(stored...)
		if err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", draft); err != nil || store.permID == "" {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestGrantConfirmsSensitiveChanges(t *testing.T) {
	stored := []storage.OperationGrant{storedGrant("north", receivables, "atrasadas"), storedGrant("north", getReceivable)}
	unshown := draftOf([]string{"north"}, "atrasadas", receivables)
	unshown.Loaded = nil
	for name, tc := range map[string]struct {
		grants []storage.OperationGrant
		draft  PermissionDraft
		check  func(AccountChange) bool
	}{
		"added write": {stored, draftOf([]string{"north"}, "atrasadas", receivables, getReceivable, createOrder),
			func(c AccountChange) bool { return slices.Equal(c.Added, []string{createOrder}) && !c.Replaced }},
		"added delete": {stored, draftOf([]string{"north"}, "atrasadas", receivables, getReceivable, deleteQuote),
			func(c AccountChange) bool { return c.AddsChanges() }},
		"removed filter": {stored, draftOf([]string{"north"}, "", receivables, getReceivable),
			func(c AccountChange) bool {
				return len(c.Filters) == 1 && c.Filters[0].Changes() && c.Filters[0].After == nil && len(c.Exposures) == 0
			}},
		"changed filter": {stored, draftOf([]string{"north"}, "pago", receivables, getReceivable),
			func(c AccountChange) bool { return len(c.Filters) == 1 && c.Filters[0].Changes() }},
		"replaced account": {stored, unshown,
			func(c AccountChange) bool { return c.Replaced && slices.Equal(c.Removed, []string{getReceivable}) }},
		"removed grant that no longer works": {append([]storage.OperationGrant{storedGrant("north", "GoneAction")}, stored...), draftOf([]string{"north"}, "atrasadas", receivables, getReceivable),
			func(c AccountChange) bool { return slices.Equal(c.Invalid, []string{"GoneAction"}) && c.Removed == nil }},
	} {
		t.Run(name, func(t *testing.T) {
			store := planStore(tc.grants...)
			plan := confirmation(t, store, tc.draft)
			if len(plan.Accounts) != 1 || plan.Accounts[0].Account != "north" || !tc.check(plan.Accounts[0]) {
				t.Fatalf("plan = %+v", plan.Accounts)
			}
			tc.draft.Confirmed = plan.Token
			if err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", tc.draft); err != nil || store.permID != "cred-1" {
				t.Fatalf("confirmed save = %v", err)
			}
		})
	}
}

func TestGrantShowsNewExposuresInThePlan(t *testing.T) {
	store := planStore(storedGrant("north", receivables, "atrasadas"))
	plan := confirmation(t, store, draftOf([]string{"north"}, "atrasadas", receivables, getReceivable, createOrder))
	exposures := plan.Accounts[0].Exposures
	if len(exposures) != 1 || exposures[0].Route.ID != getReceivable {
		t.Fatalf("exposures = %+v", exposures)
	}
}

// A confirmation holds for the plan that the operator saw, and no other.
func TestGrantAsksAgainWhenThePlanChanges(t *testing.T) {
	store := planStore(storedGrant("north", receivables, "atrasadas"))
	draft := draftOf([]string{"north"}, "pago", receivables)
	first := confirmation(t, store, draft)
	store.list[0].Operations = []storage.OperationGrant{storedGrant("north", receivables, "aberto")}
	draft.Confirmed = first.Token
	second := confirmation(t, store, draft)
	if second.Token == first.Token || !slices.Equal(second.Accounts[0].Filters[0].Before, []string{"aberto"}) {
		t.Fatalf("second plan = %+v", second)
	}
	if err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", PermissionDraft{Accounts: []string{"north"}, Operations: []string{createOrder}, Confirmed: first.Token}); err == nil {
		t.Fatal("the token of another draft confirmed a save")
	}
}

// The store refuses a filter that changed after the plan; the operator then
// sees the grants as they are now.
func TestGrantAsksWhenTheStoreFindsAnUnseenFilter(t *testing.T) {
	for name, confirmed := range map[string]bool{"unconfirmed": false, "confirmed": true} {
		store := planStore(storedGrant("north", receivables, "atrasadas"), storedGrant("north", getReceivable))
		draft := PermissionDraft{Accounts: []string{"north"}, Loaded: []string{"north"}, Operations: []string{getReceivable},
			ReviewedFilters: []string{storage.FixedFilterRevision("cred-1", "north", receivables, "situacao", []string{"atrasadas"})}}
		if confirmed {
			draft.Operations = []string{getReceivable, createOrder}
			draft.Confirmed = confirmation(t, store, draft).Token
		}
		store.before = func() {
			store.list[0].Operations = []storage.OperationGrant{storedGrant("north", receivables, "pago"), storedGrant("north", getReceivable)}
		}
		plan := confirmation(t, store, draft)
		if !slices.Equal(plan.Accounts[0].Filters[0].Before, []string{"pago"}) {
			t.Fatalf("%s: plan = %+v", name, plan.Accounts[0])
		}
		draft.Confirmed = plan.Token
		if err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", draft); err != nil || store.permID == "" {
			t.Fatalf("%s: confirmed save = %v", name, err)
		}
	}
}

func TestGrantRefusesARevokedCredential(t *testing.T) {
	store := planStore()
	store.list[0].Status = storage.CredentialStatusRevoked
	err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", draftOf([]string{"north"}, "", receivables))
	if !errors.Is(err, ErrCredentialRevoked) || store.permID != "" {
		t.Fatalf("grant = %v", err)
	}
}
