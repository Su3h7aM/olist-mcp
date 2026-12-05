package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type accountStore struct {
	AccountStore
	event    storage.AuditEvent
	name     string
	clientID string
	failure  accounts.Failure
	deleted  error
}

func (s *accountStore) UpdateClientCredentials(_ context.Context, _, clientID string, _ []byte, event storage.AuditEvent) error {
	s.clientID, s.event = clientID, event
	return nil
}

func (s *accountStore) DeleteAccount(_ context.Context, _ string, event storage.AuditEvent) error {
	s.event = event
	return s.deleted
}

func (s *accountStore) RecordAuthorizationFailure(_ context.Context, accountID string, failure accounts.Failure, event storage.AuditEvent) error {
	s.failure, s.event = failure, event
	s.event.Target = accountID
	return nil
}

func (s *accountStore) AddAccount(_ context.Context, _, name, _ string, _ []byte, event storage.AuditEvent) (accounts.Account, error) {
	s.name, s.event = name, event
	return accounts.Account{}, nil
}

func (s *accountStore) RenameAccount(_ context.Context, _, name string, event storage.AuditEvent) error {
	s.name, s.event = name, event
	return nil
}

func (s *accountStore) DisableAccount(_ context.Context, _ string, event storage.AuditEvent) error {
	s.event = event
	return nil
}

func (s *accountStore) EnableAccount(_ context.Context, _ string, event storage.AuditEvent) error {
	s.event = event
	return nil
}

func (s *accountStore) Audit(_ context.Context, event storage.AuditEvent) error {
	s.event = event
	return nil
}

type fakeAuthorization struct {
	actor     *storage.AuthorizationActor
	nonceHash []byte
	completed int
}

func (a *fakeAuthorization) AuthorizeFor(_ context.Context, _ string, actor *storage.AuthorizationActor) (string, error) {
	a.actor = actor
	return "https://provider.example/authorize", nil
}

func (a *fakeAuthorization) CompleteAuthorization(_ context.Context, _ url.Values, browserNonceHash []byte, _ netip.Addr) oauth.AuthorizationResult {
	a.completed++
	a.nonceHash = browserNonceHash
	return oauth.AuthorizationResult{Status: http.StatusConflict, AccountID: "account-id", ActorID: a.actor.Event.ActorID, Failure: accounts.FailureIdentity}
}

// The routes that refresh a list sit next to the routes of one account.
func TestAddRefusesTheReservedSlug(t *testing.T) {
	store := new(accountStore)
	err := NewAccounts(store, nil).Add(t.Context(), testActor, "live", "Live Store", "client", []byte("secret"))
	var field FormError
	if !errors.As(err, &field) || field.Field != "slug" || store.event.Action != "" {
		t.Fatalf("add = %v, audit %q", err, store.event.Action)
	}
}

func TestAccountUseCases(t *testing.T) {
	store := new(accountStore)
	provider := new(fakeAuthorization)
	useCases := NewAccounts(store, provider)
	ctx := t.Context()
	actor := Actor{ID: "user-id", ClientIP: netip.MustParseAddr("192.0.2.1")}
	secret := []byte("fake client secret")
	if err := useCases.Add(ctx, actor, "Bad Slug", "Example", "client", secret); err == nil || store.event.Action != "" {
		t.Fatal("an invalid slug reached the store")
	}
	if err := useCases.Add(ctx, actor, "example", " Example ", "client", secret); err != nil || store.name != "Example" || store.event != actor.audit("account.add") {
		t.Fatalf("account add: %v", err)
	}
	if err := useCases.Rename(ctx, actor, "example", " Example Two "); err != nil || store.name != "Example Two" || store.event != actor.audit("account.rename") {
		t.Fatalf("account rename: %v", err)
	}
	if err := useCases.Disable(ctx, actor, "example"); err != nil || store.event != actor.audit("account.disable") {
		t.Fatalf("account disable: %v", err)
	}
	if err := useCases.Enable(ctx, actor, "example"); err != nil || store.event != actor.audit("account.enable") {
		t.Fatalf("account enable: %v", err)
	}
	var invalid FormError
	if err := useCases.Enable(ctx, actor, "Bad Slug"); !errors.As(err, &invalid) || invalid.Field != "slug" {
		t.Fatalf("enable with an invalid slug: %v", err)
	}
	if err := useCases.Add(ctx, actor, "example", "Example", "", secret); !errors.As(err, &invalid) || invalid.Field != "client_id" {
		t.Fatalf("add without a client ID: %v", err)
	}
	if _, _, err := useCases.Authorize(ctx, actor, "", "example"); err != ErrSession {
		t.Fatal("authorization accepted an empty session")
	}
	_, nonce, err := useCases.Authorize(ctx, actor, "session", "example")
	if err != nil || nonce == "" || provider.actor.Event != actor.audit("account.authorize_start") || !bytes.Equal(provider.actor.SessionHash, sessionHash("session")) {
		t.Fatalf("authorization start: %v", err)
	}
	nonceHash := sha256.Sum256([]byte(nonce))
	if !bytes.Equal(provider.actor.BrowserNonceHash, nonceHash[:]) {
		t.Fatal("authorization start did not hash the browser nonce")
	}
	if res, err := useCases.Complete(ctx, nil, "", actor.ClientIP); err != nil || res.Status != http.StatusBadRequest || provider.completed != 0 {
		t.Fatalf("authorization completion without browser nonce: %+v, %v", res, err)
	}
	if _, err := useCases.Complete(ctx, nil, nonce, actor.ClientIP); err != nil || !bytes.Equal(provider.nonceHash, nonceHash[:]) || store.event.ActorID != actor.ID || store.event.Target != "account-id" || store.event.Action != "account.authorize_failed" || store.failure != accounts.FailureIdentity {
		t.Fatalf("authorization completion: %v", err)
	}
}

func TestAccountCredentialsAndDelete(t *testing.T) {
	store := new(accountStore)
	useCases := NewAccounts(store, new(fakeAuthorization))
	ctx := t.Context()
	actor := Actor{ID: "user-id", ClientIP: netip.MustParseAddr("192.0.2.1")}
	if err := useCases.EditCredentials(ctx, actor, "example", " new-client ", []byte("new secret")); err != nil || store.clientID != "new-client" || store.event != actor.audit("account.credentials") {
		t.Fatalf("edit credentials: %v", err)
	}
	var invalid FormError
	if err := useCases.EditCredentials(ctx, actor, "example", " kept-secret ", nil); err != nil || store.clientID != "kept-secret" {
		t.Fatalf("edit the client ID only: %v", err)
	}
	if err := useCases.EditCredentials(ctx, actor, "example", "client", []byte{0xff}); !errors.As(err, &invalid) || invalid.Field != "client_secret" {
		t.Fatalf("edit credentials with an invalid secret: %v", err)
	}
	if err := useCases.Delete(ctx, actor, "example"); err != nil || store.event != actor.audit("account.delete") {
		t.Fatalf("delete: %v", err)
	}
	store.deleted = storage.ErrAccountAuthorized
	if err := useCases.Delete(ctx, actor, "example"); !errors.Is(err, ErrAccountAuthorized) {
		t.Fatalf("delete of an authorized account: %v", err)
	}
}

func TestAccountNameLength(t *testing.T) {
	tests := []struct {
		name, problem string
	}{
		{"   ", "Enter an account name."},
		{strings.Repeat("é", MaxNameLength), ""},
		{strings.Repeat("é", MaxNameLength+1), "Use at most 256 characters."},
	}
	for _, test := range tests {
		_, err := accountName(test.name)
		var invalid FormError
		if test.problem == "" && err != nil || test.problem != "" && (!errors.As(err, &invalid) || invalid.Message != test.problem) {
			t.Errorf("accountName(%d runes) = %v, want %q", len([]rune(test.name)), err, test.problem)
		}
	}
}

func TestAccountUseCasesCollectFieldErrors(t *testing.T) {
	useCases := NewAccounts(nil, nil)
	ctx := t.Context()
	actor := Actor{}
	for _, test := range []struct {
		name string
		run  func() error
		want FormErrors
	}{
		{"add", func() error { return useCases.Add(ctx, actor, "Bad Slug", "", "", nil) }, FormErrors{
			{"name", MissingName}, {"slug", SlugRule}, {"client_id", MissingClientID}, {"client_secret", MissingSecret},
		}},
		{"rename", func() error { return useCases.Rename(ctx, actor, "Bad Slug", "") }, FormErrors{
			{"name", MissingName}, {"slug", SlugRule},
		}},
		{"budget", func() error {
			return useCases.EditBudget(ctx, actor, "Bad Slug", BudgetForm{Mode: BudgetModeSchedule, BaseShare: "45", Rows: []BudgetRow{{Start: "8:00", End: "18:00", Percent: "101"}}})
		}, FormErrors{
			{BudgetRowField(0, BudgetDaysPart), "Choose at least one day."},
			{BudgetRowField(0, BudgetStartPart), BudgetStartRule},
			{BudgetRowField(0, BudgetPercentPart), BudgetPercentRule}, {"slug", SlugRule},
		}},
		{"credentials", func() error { return useCases.EditCredentials(ctx, actor, "example", "", []byte{0xff}) }, FormErrors{
			{"client_id", MissingClientID}, {"client_secret", "This client secret is not valid."},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.run()
			var fields FormErrors
			if !errors.As(err, &fields) || !slices.Equal(fields, test.want) {
				t.Fatalf("field errors = %#v, want %#v", fields, test.want)
			}
			var first FormError
			if !errors.As(err, &first) || first != test.want[0] {
				t.Fatalf("first field error = %#v, want %#v", first, test.want[0])
			}
		})
	}
}
