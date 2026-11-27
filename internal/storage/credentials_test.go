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

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCredentialsAndAccessLogPostgres(t *testing.T) {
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

	slug := "cred_" + strings.ToLower(rand.Text()[:8])
	if _, err := pool.Exec(ctx, "INSERT INTO accounts(slug,name) VALUES($1,'Fictional')", slug); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM accounts WHERE slug=$1", slug) })

	s := New(pool, nil)
	hash := sha256.Sum256([]byte("olgw_" + rand.Text()))
	cred, err := s.CreateCredential(ctx, "partner-"+slug, "olgw_12345678", hash)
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
	if err := s.SetCredentialPermissions(ctx, cred.ID, []string{slug}, grants); err != nil {
		t.Fatal(err)
	}
	rate := 12
	if err := s.SetCredentialRate(ctx, cred.ID, &rate); err != nil {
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
	if err := s.SetCredentialPermissions(ctx, cred.ID, []string{slug + "_missing"}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing account err = %v, want ErrNotFound", err)
	}

	// Revoke credential.
	if err := s.RevokeCredential(ctx, cred.ID); err != nil {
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
