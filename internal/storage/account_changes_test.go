package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/keyring"
)

func TestAccountCredentialsFailureAndDeletePostgres(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("one:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if err != nil {
		t.Fatal(err)
	}
	s := New(pool, keys)
	add := func(prefix string) accounts.Account {
		t.Helper()
		slug := prefix + strings.ToLower(rand.Text()[:8])
		a, err := s.Add(ctx, slug, "Fictional", "wrong-client", []byte("wrong secret"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), "DELETE FROM client_credentials WHERE account_id=$1", a.ID)
			_, _ = pool.Exec(context.Background(), "DELETE FROM accounts WHERE id=$1", a.ID)
		})
		return a
	}
	summary := func(slug string) (AccountSummary, bool) {
		t.Helper()
		list, err := s.AccountSummaries(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range list {
			if item.Slug == slug {
				return item, true
			}
		}
		return AccountSummary{}, false
	}

	a := add("creds_")
	other := add("budget_")
	defaultShare := accounts.BudgetShare{}
	if got, _ := summary(a.Slug); got.BudgetShare != defaultShare {
		t.Fatalf("default budget share = %+v", got.BudgetShare)
	}
	share := accounts.BudgetShare{ReadPercent: 80, WritePercent: 25}
	budgetEvent := AuditEvent{Action: "account.budget"}
	if id, err := s.UpdateBudgetShare(ctx, a.Slug, share, budgetEvent); err != nil || id != a.ID {
		t.Fatalf("budget update = %q, %v", id, err)
	}
	badAudit := AuditEvent{Action: budgetEvent.Action, ActorID: "invalid-uuid"}
	if id, err := s.UpdateBudgetShare(ctx, a.Slug, defaultShare, badAudit); err == nil || id != "" {
		t.Fatalf("budget update with failed audit = %q, %v", id, err)
	}
	for _, invalid := range []accounts.BudgetShare{{ReadPercent: -1, WritePercent: 25}, {ReadPercent: 80, WritePercent: 101}} {
		if _, err := s.UpdateBudgetShare(ctx, a.Slug, invalid, budgetEvent); err == nil {
			t.Fatalf("invalid budget share saved: %+v", invalid)
		}
	}
	if got, _ := summary(a.Slug); got.BudgetShare != share {
		t.Fatalf("updated budget share = %+v", got.BudgetShare)
	}
	if got, _ := summary(other.Slug); got.BudgetShare != defaultShare {
		t.Fatalf("other account budget share = %+v", got.BudgetShare)
	}
	var budgetAudits int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM admin_audit WHERE target=$1 AND action=$2", a.ID, budgetEvent.Action).Scan(&budgetAudits); err != nil || budgetAudits != 1 {
		t.Fatalf("budget audit rows = %d, %v", budgetAudits, err)
	}
	inheritRead := accounts.BudgetShare{WritePercent: 25}
	if _, err := s.UpdateBudgetShare(ctx, a.Slug, inheritRead, budgetEvent); err != nil {
		t.Fatal(err)
	}
	if got, _ := summary(a.Slug); got.BudgetShare != inheritRead {
		t.Fatalf("budget share after reset = %+v", got.BudgetShare)
	}
	var readNull bool
	if err := pool.QueryRow(ctx, "SELECT budget_read_percent IS NULL FROM accounts WHERE id=$1", a.ID).Scan(&readNull); err != nil || !readNull {
		t.Fatalf("read override stored as NULL = %t: %v", readNull, err)
	}
	if err := s.RecordAuthorizationFailure(ctx, a.ID, accounts.FailureClient, AuditEvent{Action: "account.authorize_failed"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := summary(a.Slug); got.Failure != accounts.FailureClient || got.FailedAt == nil || got.Authorized || got.HasTokens {
		t.Fatalf("summary after failure: %+v", got)
	}
	if err := s.UpdateClientCredentials(ctx, a.Slug, "right-client", []byte("right secret"), AuditEvent{Action: "account.credentials"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := summary(a.Slug); got.Failure != "" || got.FailedAt != nil || got.ClientID != "right-client" {
		t.Fatalf("failure kept after a credentials change: %+v", got)
	}
	c, err := s.CredentialsByID(ctx, a.ID)
	if err != nil || c.ClientID != "right-client" || c.Secret != "right secret" {
		t.Fatalf("credentials = %q, %v", c.ClientID, err)
	}
	var audited int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM admin_audit WHERE target=$1 AND action='account.credentials'", a.ID).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("credentials change audit rows = %d, %v", audited, err)
	}
	if got, _ := summary(a.Slug); got.CredentialsUnverified {
		t.Fatalf("never-authorized account marked unverified: %+v", got)
	}
	if err := s.UpdateClientCredentials(ctx, a.Slug, "other-client", nil, AuditEvent{Action: "account.credentials"}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.CredentialsByID(ctx, a.ID); err != nil || c.ClientID != "other-client" || c.Secret != "right secret" {
		t.Fatalf("credentials after a client ID change = %q, %v", c.ClientID, err)
	}
	if err := s.UpdateClientCredentials(ctx, "none_"+a.Slug[:8], "c", []byte("s"), AuditEvent{Action: "account.credentials"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("credentials change of an unknown account: %v", err)
	}

	if err := s.DeleteAccount(ctx, a.Slug, AuditEvent{Action: "account.delete"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := summary(a.Slug); ok {
		t.Fatal("deleted account still listed")
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM admin_audit WHERE target=$1 AND action='account.delete'", a.ID).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("delete audit rows = %d, %v", audited, err)
	}
	if err := s.DeleteAccount(ctx, a.Slug, AuditEvent{Action: "account.delete"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}

	bound := add("bound_")
	if _, err := pool.Exec(ctx, "UPDATE accounts SET identity_key_id='one',identity_nonce='\\x00',identity_ciphertext='\\x00' WHERE id=$1", bound.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAccount(ctx, bound.Slug, AuditEvent{Action: "account.delete"}); !errors.Is(err, ErrAccountAuthorized) {
		t.Fatalf("delete of an authorized account: %v", err)
	}
	if got, ok := summary(bound.Slug); !ok || !got.Authorized {
		t.Fatalf("authorized account after a refused delete: %+v", got)
	}

	verified := add("verify_")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM oauth_tokens WHERE account_id=$1", verified.ID)
	})
	tokens := Tokens{Access: "access", Refresh: "refresh", AccessExpiry: time.Now().Add(time.Hour)}
	if err := s.SaveTokens(ctx, verified.ID, []byte("company"), tokens); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateClientCredentials(ctx, verified.Slug, "new-client", []byte("new secret"), AuditEvent{Action: "account.credentials"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := summary(verified.Slug); !got.CredentialsUnverified {
		t.Fatalf("authorized account not marked unverified after a credentials change: %+v", got)
	}
	if err := s.SaveTokens(ctx, verified.ID, []byte("company"), tokens); err != nil {
		t.Fatal(err)
	}
	if got, _ := summary(verified.Slug); got.CredentialsUnverified {
		t.Fatalf("unverified mark kept after an authorization: %+v", got)
	}
}
