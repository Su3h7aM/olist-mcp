package admin

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const (
	ordersRead  = "orders.read"
	createOrder = "orders.insert_edit"
	deleteQuote = "quotes.delete"
)

// filteringStore keeps the rules of the real store: a save refuses to change
// the levels of an account or a stored fixed filter that no reviewed revision
// names.
type filteringStore struct {
	fakeCredentialStore
	reviewed []string
	// before runs once, between the plan and the save.
	before func()
}

func (s *filteringStore) SetCredentialAccountPermissions(ctx context.Context, id string, slugs []string, grants []storage.ModuleGrant, reviewed []string, event storage.AuditEvent) error {
	if s.before != nil {
		s.before()
		s.before = nil
	}
	for _, slug := range slugs {
		before := storage.LevelsRevision(id, slug, s.list[0].Grants)
		if before != storage.LevelsRevision(id, slug, grants) && !slices.Contains(reviewed, before) {
			return storage.ErrUnreviewedAccess
		}
	}
	for _, old := range s.list[0].Grants {
		if !slices.Contains(slugs, old.AccountSlug) {
			continue
		}
		for operation, parameters := range old.FixedFilters {
			for name, values := range parameters {
				kept := slices.ContainsFunc(grants, func(grant storage.ModuleGrant) bool {
					return grant.AccountSlug == old.AccountSlug && grant.Module == old.Module && slices.Equal(grant.FixedFilters[operation][name], values)
				})
				if !kept && !slices.Contains(reviewed, storage.FixedFilterRevision(id, old.AccountSlug, operation, name, values)) {
					return storage.ErrUnreviewedAccess
				}
			}
		}
	}
	s.reviewed = reviewed
	return s.fakeCredentialStore.SetCredentialAccountPermissions(ctx, id, slugs, grants, reviewed, event)
}

func storedGrant(account, level string, situation ...string) storage.ModuleGrant {
	scope := catalog.ParseScope(level)
	grant := storage.ModuleGrant{AccountSlug: account, Module: scope.Module, Level: scope.Capability}
	if len(situation) > 0 {
		grant.FixedFilters = map[string]map[string][]string{receivables: {"situacao": situation}}
	}
	return grant
}

func planStore(grants ...storage.ModuleGrant) *filteringStore {
	return &filteringStore{fakeCredentialStore: fakeCredentialStore{list: []storage.Credential{{
		ID: "cred-1", Status: storage.CredentialStatusActive, Accounts: []string{"east", "north"}, Grants: grants,
	}}}}
}

// opened adds what the editor sends for the accounts whose access it loaded.
func opened(store *filteringStore, draft PermissionDraft) PermissionDraft {
	for _, slug := range draft.Loaded {
		draft.Reviewed = append(draft.Reviewed, storage.LevelsRevision("cred-1", slug, store.list[0].Grants))
	}
	return draft
}

func draftOf(accounts []string, situation string, levels ...string) PermissionDraft {
	draft := PermissionDraft{Accounts: accounts, Loaded: accounts, Levels: levels}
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
	stored := []storage.ModuleGrant{storedGrant("north", receivablesRead, "atrasadas"), storedGrant("north", createOrder)}
	revision := storage.FixedFilterRevision("cred-1", "north", receivables, "situacao", []string{"atrasadas"})
	for name, draft := range map[string]PermissionDraft{
		"added read":             draftOf([]string{"north"}, "atrasadas", receivablesRead, createOrder, "contacts.read"),
		"lowered level":          draftOf([]string{"north"}, "atrasadas", receivablesRead, ordersRead),
		"removed module":         draftOf([]string{"north"}, "atrasadas", receivablesRead),
		"added filter":           draftOf([]string{"east"}, "pago", receivablesRead),
		"new account of reads":   {Accounts: []string{"east"}, Levels: []string{ordersRead}},
		"removed filtered level": {Accounts: []string{"north"}, Loaded: []string{"north"}, Levels: []string{createOrder}, Reviewed: []string{revision}},
		"same access unshown":    {Accounts: []string{"north"}, Levels: []string{receivablesRead, createOrder}, Filters: map[string]map[string][]string{receivables: {"situacao": {"atrasadas"}}}},
	} {
		store := planStore(stored...)
		if err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", opened(store, draft)); err != nil || store.permID == "" {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestGrantConfirmsSensitiveChanges(t *testing.T) {
	stored := []storage.ModuleGrant{storedGrant("north", receivablesRead, "atrasadas"), storedGrant("north", ordersRead)}
	unshown := draftOf([]string{"north"}, "atrasadas", receivablesRead)
	unshown.Loaded = nil
	for name, tc := range map[string]struct {
		grants []storage.ModuleGrant
		draft  PermissionDraft
		check  func(AccountChange) bool
	}{
		"added write": {stored, draftOf([]string{"north"}, "atrasadas", receivablesRead, createOrder),
			func(c AccountChange) bool {
				return slices.Equal(c.Added(), []string{createOrder}) && c.Removed() == nil && !c.Replaced &&
					slices.Equal(c.Levels, []LevelChange{{"orders", catalog.Read, catalog.InsertEdit}})
			}},
		"added delete": {stored, draftOf([]string{"north"}, "atrasadas", receivablesRead, ordersRead, deleteQuote),
			func(c AccountChange) bool { return c.AddsChanges() }},
		"removed filter": {stored, draftOf([]string{"north"}, "", receivablesRead, ordersRead),
			func(c AccountChange) bool {
				return len(c.Filters) == 1 && c.Filters[0].Changes() && c.Filters[0].After == nil && len(c.Exposures) == 0
			}},
		"changed filter": {stored, draftOf([]string{"north"}, "pago", receivablesRead, ordersRead),
			func(c AccountChange) bool { return len(c.Filters) == 1 && c.Filters[0].Changes() }},
		"replaced account": {stored, unshown,
			func(c AccountChange) bool { return c.Replaced && slices.Equal(c.Removed(), []string{ordersRead}) }},
		"removed grant that no longer works": {append([]storage.ModuleGrant{storedGrant("north", "gone.read")}, stored...), draftOf([]string{"north"}, "atrasadas", receivablesRead, ordersRead),
			func(c AccountChange) bool {
				return slices.Equal(c.Invalid, []string{"gone.read"}) && c.Removed() == nil
			}},
	} {
		t.Run(name, func(t *testing.T) {
			store := planStore(tc.grants...)
			tc.draft = opened(store, tc.draft)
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
	store := planStore(storedGrant("north", ordersRead))
	plan := confirmation(t, store, opened(store, draftOf([]string{"north"}, "atrasadas", receivablesRead, createOrder)))
	exposures := plan.Accounts[0].Exposures
	if len(exposures) != 3 || exposures[0].List.ID != receivables {
		t.Fatalf("exposures = %+v", exposures)
	}
}

// A confirmation holds for the plan that the operator saw, and no other.
func TestGrantAsksAgainWhenThePlanChanges(t *testing.T) {
	store := planStore(storedGrant("north", receivablesRead, "atrasadas"))
	draft := opened(store, draftOf([]string{"north"}, "pago", receivablesRead))
	first := confirmation(t, store, draft)
	store.list[0].Grants = []storage.ModuleGrant{storedGrant("north", receivablesRead, "aberto")}
	draft.Confirmed = first.Token
	second := confirmation(t, store, draft)
	if second.Token == first.Token || !slices.Equal(second.Accounts[0].Filters[0].Before, []string{"aberto"}) {
		t.Fatalf("second plan = %+v", second)
	}
	if err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", PermissionDraft{Accounts: []string{"north"}, Levels: []string{createOrder}, Confirmed: first.Token}); err == nil {
		t.Fatal("the token of another draft confirmed a save")
	}
}

// The store refuses a filter that changed after the plan; the operator then
// sees the grants as they are now.
func TestGrantAsksWhenTheStoreFindsAnUnseenFilter(t *testing.T) {
	for name, confirmed := range map[string]bool{"unconfirmed": false, "confirmed": true} {
		store := planStore(storedGrant("north", receivablesRead, "atrasadas"), storedGrant("north", ordersRead))
		draft := opened(store, PermissionDraft{Accounts: []string{"north"}, Loaded: []string{"north"}, Levels: []string{ordersRead},
			Reviewed: []string{storage.FixedFilterRevision("cred-1", "north", receivables, "situacao", []string{"atrasadas"})}})
		if confirmed {
			draft.Levels = []string{createOrder}
			draft.Confirmed = confirmation(t, store, draft).Token
		}
		store.before = func() {
			store.list[0].Grants = []storage.ModuleGrant{storedGrant("north", receivablesRead, "pago"), storedGrant("north", ordersRead)}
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

// Another administrator lowers a level, without any fixed filter, while the
// editor holds the old one. The save is stale, whether the change came before
// the plan or after it.
func TestGrantAsksWhenAnotherAdministratorLoweredALevel(t *testing.T) {
	const deletes = "orders.delete"
	for name, afterPlan := range map[string]bool{"before the plan": false, "after the plan": true} {
		store := planStore(storedGrant("north", deletes))
		draft := opened(store, draftOf([]string{"north"}, "", deletes))
		lower := func() { store.list[0].Grants = []storage.ModuleGrant{storedGrant("north", ordersRead)} }
		if afterPlan {
			store.before = lower
		} else {
			lower()
		}
		plan := confirmation(t, store, draft)
		if change := plan.Accounts[0]; !change.Replaced || !slices.Equal(change.Levels, []LevelChange{{"orders", catalog.Read, catalog.Delete}}) {
			t.Fatalf("%s: plan = %+v", name, change)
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
	err := NewCredentials(store).Grant(context.Background(), testActor, "cred-1", draftOf([]string{"north"}, "", receivablesRead))
	if !errors.Is(err, ErrCredentialRevoked) || store.permID != "" {
		t.Fatalf("grant = %v", err)
	}
}
