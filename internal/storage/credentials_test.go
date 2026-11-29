package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testStore opens the migrated test database, or skips the test without one.
func testStore(t *testing.T) (*pgxpool.Pool, *Store) {
	t.Helper()
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	return pool, New(pool, nil)
}

func TestCredentialsAndAccessLogPostgres(t *testing.T) {
	pool, s := testStore(t)
	ctx := context.Background()

	slug := "cred_" + strings.ToLower(rand.Text()[:8])
	if _, err := pool.Exec(ctx, "INSERT INTO accounts(slug,name) VALUES($1,'Fictional')", slug); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM accounts WHERE slug=$1", slug) })

	hash := sha256.Sum256([]byte("olgw_" + rand.Text()))
	cred, err := s.CreateCredential(ctx, "partner-"+slug, "olgw_12345678", hash, AuditEvent{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM credentials WHERE id=$1", cred.ID) })
	if cred.Status != CredentialStatusActive || cred.TokenPrefix != "olgw_12345678" {
		t.Fatalf("unexpected credential: %+v", cred)
	}

	grants := []OperationGrant{{
		AccountSlug:  slug,
		OperationID:  "ListarContasReceberAction",
		Method:       "GET",
		FixedFilters: map[string][]string{"situacao": {"atrasadas"}},
	}}
	if err := s.SetCredentialPermissions(ctx, cred.ID, []string{slug}, grants, AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	rate := 12
	if err := s.SetCredentialRate(ctx, cred.ID, &rate, AuditEvent{}); err != nil {
		t.Fatal(err)
	}

	auth, err := s.CredentialByTokenHash(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	if auth.TokenHash != hash {
		t.Fatal("stored hash mismatch")
	}
	if auth.RatePerMinute == nil || *auth.RatePerMinute != 12 {
		t.Fatalf("rate = %v, want 12", auth.RatePerMinute)
	}
	if !reflect.DeepEqual(auth.Accounts, []string{slug}) {
		t.Fatalf("accounts = %v, want [%s]", auth.Accounts, slug)
	}
	if !reflect.DeepEqual(auth.Operations, grants) {
		t.Fatalf("operations = %+v, want %+v", auth.Operations, grants)
	}

	// Unknown account slug in SetCredentialPermissions fails cleanly.
	if err := s.SetCredentialPermissions(ctx, cred.ID, []string{slug + "_missing"}, nil, AuditEvent{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing account err = %v, want ErrNotFound", err)
	}

	// Revoke credential.
	if err := s.RevokeCredential(ctx, cred.ID, AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCredential(ctx, cred.ID)
	if err != nil || got.Status != CredentialStatusRevoked || got.RevokedAt == nil {
		t.Fatalf("after revoke = %+v, %v", got, err)
	}

	// Access log batch insert, list, and purge.
	now := time.Now().UTC().Truncate(time.Microsecond)
	oldTime := now.Add(-48 * time.Hour)
	reqOld := "req-old-" + rand.Text()[:8]
	reqNew := "req-new-" + rand.Text()[:8]
	entries := []AccessLogEntry{
		{
			OccurredAt:     oldTime,
			RequestID:      reqOld,
			CredentialID:   &cred.ID,
			CredentialName: cred.Name,
			TokenPrefix:    cred.TokenPrefix,
			ClientIP:       "203.0.113.10",
			AccountSlug:    slug,
			OperationID:    "ListarContasReceberAction",
			Method:         "GET",
			Path:           "/v1/accounts/" + slug + "/contas-receber",
			QueryString:    "limit=10",
			FixedFilters:   map[string][]string{"situacao": {"atrasadas"}},
			Status:         200,
			Attempts:       1,
			DurationMs:     12.5,
			ResponseBytes:  256,
		},
		{
			OccurredAt:     now,
			RequestID:      reqNew,
			CredentialID:   &cred.ID,
			CredentialName: cred.Name,
			TokenPrefix:    cred.TokenPrefix,
			ClientIP:       "203.0.113.10",
			AccountSlug:    slug,
			OperationID:    "ListarContasReceberAction",
			Method:         "GET",
			Path:           "/v1/accounts/" + slug + "/contas-receber",
			Status:         403,
			ErrorCode:      "filter_not_allowed",
			DurationMs:     1.2,
			ResponseBytes:  80,
		},
	}
	if err := s.InsertAccessLogs(ctx, entries); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM access_log WHERE request_id IN ($1, $2)", reqOld, reqNew)
	})

	listed, err := s.ListAccessLogs(ctx, AccessLogFilter{CredentialID: cred.ID, Limit: 10})
	if err != nil || len(listed) != 2 {
		t.Fatalf("listed = %d, %v", len(listed), err)
	}
	if listed[0].RequestID != reqNew || listed[1].RequestID != reqOld {
		t.Fatalf("unexpected order: %q, %q", listed[0].RequestID, listed[1].RequestID)
	}

	purged, err := s.PurgeAccessLogs(ctx, now.Add(-24*time.Hour))
	if err != nil || purged < 1 {
		t.Fatalf("purged = %d, %v", purged, err)
	}
	listed, err = s.ListAccessLogs(ctx, AccessLogFilter{CredentialID: cred.ID, Limit: 10})
	if err != nil || len(listed) != 1 || listed[0].RequestID != reqNew {
		t.Fatalf("after purge = %+v, %v", listed, err)
	}
}

func TestCredentialAccountPermissionsPostgres(t *testing.T) {
	pool, s := testStore(t)
	ctx := t.Context()
	suffix := strings.ToLower(rand.Text()[:8])
	first, second := "scope_a_"+suffix, "scope_b_"+suffix
	for _, slug := range []string{first, second} {
		if _, err := pool.Exec(ctx, "INSERT INTO accounts(slug,name) VALUES($1,'Fictional')", slug); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM accounts WHERE slug=$1", slug) })
	}
	cred, err := s.CreateCredential(ctx, "scoped-"+suffix, "olgw_scope", sha256.Sum256([]byte(suffix)), AuditEvent{Action: "credential.create"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM credentials WHERE id=$1", cred.ID) })
	grant := func(account, operation string) OperationGrant {
		return OperationGrant{AccountSlug: account, OperationID: operation, Method: "GET"}
	}
	set := func(slug string, operations ...OperationGrant) {
		t.Helper()
		if err := s.SetCredentialAccountPermissions(ctx, cred.ID, []string{slug}, operations, nil, AuditEvent{Action: "credential.permissions"}); err != nil {
			t.Fatal(err)
		}
	}
	operations := func() []OperationGrant {
		t.Helper()
		got, err := s.GetCredential(ctx, cred.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Operations
	}
	// A scoped save can discard unassigned operations without filters.
	legacy := grant("", "ListarContasReceberAction")
	legacy.FixedFilters = map[string][]string{"situacao": {"atrasadas"}}
	if err := s.SetCredentialPermissions(ctx, cred.ID, nil, []OperationGrant{grant("", "ListarPedidosAction"), legacy}, AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	set(first, grant(first, "ListarPedidosAction"))
	set(second, grant(second, "ListarProdutosAction"))
	set(first, grant(first, "ListarContatosAction"))
	want := []OperationGrant{grant(first, "ListarContatosAction"), grant(second, "ListarProdutosAction"), legacy}
	if got := operations(); !reflect.DeepEqual(got, want) {
		t.Fatalf("operations = %+v, want %+v", got, want)
	}
	if err := s.RemoveCredentialAccount(ctx, cred.ID, first, AuditEvent{Action: "credential.account_remove"}); err != nil {
		t.Fatal(err)
	}
	if got := operations(); !reflect.DeepEqual(got, want[1:]) {
		t.Fatalf("operations after removal = %+v", got)
	}
	if err := s.RemoveCredentialAccount(ctx, cred.ID, first, AuditEvent{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second removal = %v", err)
	}
	if err := s.RevokeCredential(ctx, cred.ID, AuditEvent{Action: "credential.revoke"}); err != nil {
		t.Fatal(err)
	}
	rate := 5
	for name, change := range map[string]error{
		"rate":   s.SetCredentialRate(ctx, cred.ID, &rate, AuditEvent{Action: "credential.rate"}),
		"grant":  s.SetCredentialAccountPermissions(ctx, cred.ID, []string{first}, nil, nil, AuditEvent{Action: "credential.permissions"}),
		"remove": s.RemoveCredentialAccount(ctx, cred.ID, second, AuditEvent{Action: "credential.account_remove"}),
	} {
		if !errors.Is(change, ErrCredentialRevoked) {
			t.Errorf("%s of a revoked credential = %v", name, change)
		}
	}
	for _, unknown := range []string{"not-a-uuid", "00000000-0000-0000-0000-000000000000"} {
		if err := s.SetCredentialRate(ctx, unknown, &rate, AuditEvent{}); !errors.Is(err, ErrNotFound) {
			t.Errorf("rate of %q = %v", unknown, err)
		}
		if err := s.RevokeCredential(ctx, unknown, AuditEvent{}); !errors.Is(err, ErrNotFound) {
			t.Errorf("revoke of %q = %v", unknown, err)
		}
	}
	// Refused changes leave no audit row.
	var actions []string
	rows, err := pool.Query(ctx, "SELECT action FROM admin_audit WHERE target=$1 AND action<>'' ORDER BY id", cred.ID)
	if err != nil {
		t.Fatal(err)
	}
	if actions, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		t.Fatal(err)
	}
	wantActions := []string{"credential.create", "credential.permissions", "credential.permissions", "credential.permissions", "credential.account_remove", "credential.revoke"}
	if !reflect.DeepEqual(actions, wantActions) {
		t.Errorf("audit = %v, want %v", actions, wantActions)
	}
}
