package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDashboardSessionIdleTimeoutPostgres(t *testing.T) {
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

	s := New(pool, nil)
	username := "idle_" + strings.ToLower(rand.Text()[:8])
	if err := s.CreateUser(ctx, username, "fake-hash", AuditEvent{Action: "user.create"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM dashboard_users WHERE username=$1", username)
	})

	user, err := s.UserByName(ctx, username)
	if err != nil {
		t.Fatal(err)
	}

	const (
		lifetime = 8 * time.Hour
		idle     = 30 * time.Minute
		touch    = time.Minute
	)
	base := time.Now().UTC().Truncate(time.Microsecond)
	h1 := sha256.Sum256([]byte("session-one-" + username))
	if err := s.StartSession(ctx, user, nil, h1[:], base, base.Add(lifetime), base.Add(idle), AuditEvent{ActorID: user.ID, Action: "user.login"}); err != nil {
		t.Fatal(err)
	}

	// Within the debounce interval, idle_expires_at is not updated.
	if _, err := s.SessionUser(ctx, h1[:], base.Add(30*time.Second), idle, touch); err != nil {
		t.Fatalf("session at 30s: %v", err)
	}
	var idleExp time.Time
	if err := pool.QueryRow(ctx, "SELECT idle_expires_at FROM dashboard_sessions WHERE session_hash=$1", h1[:]).Scan(&idleExp); err != nil {
		t.Fatal(err)
	}
	if !idleExp.Equal(base.Add(idle)) {
		t.Fatalf("idle_expires_at changed within debounce: got %v, want %v", idleExp, base.Add(idle))
	}

	// After 10m, idle_expires_at slides to 40m.
	if _, err := s.SessionUser(ctx, h1[:], base.Add(10*time.Minute), idle, touch); err != nil {
		t.Fatalf("session at 10m: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT idle_expires_at FROM dashboard_sessions WHERE session_hash=$1", h1[:]).Scan(&idleExp); err != nil {
		t.Fatal(err)
	}
	if !idleExp.Equal(base.Add(40 * time.Minute)) {
		t.Fatalf("idle_expires_at = %v, want %v", idleExp, base.Add(40*time.Minute))
	}

	// After 40m+1s without activity, session is expired.
	if _, err := s.SessionUser(ctx, h1[:], base.Add(40*time.Minute+time.Second), idle, touch); !errors.Is(err, ErrNotFound) {
		t.Fatalf("idle expired session = %v, want ErrNotFound", err)
	}

	// Sliding near the 8h cap never exceeds expires_at.
	h2 := sha256.Sum256([]byte("session-two-" + username))
	if err := s.StartSession(ctx, user, nil, h2[:], base, base.Add(lifetime), base.Add(idle), AuditEvent{ActorID: user.ID, Action: "user.login"}); err != nil {
		t.Fatal(err)
	}
	for elapsed := 20 * time.Minute; elapsed < lifetime; elapsed += 20 * time.Minute {
		if _, err := s.SessionUser(ctx, h2[:], base.Add(elapsed), idle, touch); err != nil {
			t.Fatalf("session at %v: %v", elapsed, err)
		}
	}
	if err := pool.QueryRow(ctx, "SELECT idle_expires_at FROM dashboard_sessions WHERE session_hash=$1", h2[:]).Scan(&idleExp); err != nil {
		t.Fatal(err)
	}
	if idleExp.After(base.Add(lifetime)) {
		t.Fatalf("idle_expires_at %v exceeded absolute cap %v", idleExp, base.Add(lifetime))
	}
	if _, err := s.SessionUser(ctx, h2[:], base.Add(lifetime+time.Second), idle, touch); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session past absolute cap = %v, want ErrNotFound", err)
	}
}
