package admin

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type sessionRecord struct {
	expires     time.Time
	idleExpires time.Time
}

type fakeUserStore struct {
	user     storage.DashboardUser
	sessions map[string]*sessionRecord
	touches  int
	audits   []storage.AuditEvent
}

func newFakeUserStore() *fakeUserStore {
	return &fakeUserStore{sessions: make(map[string]*sessionRecord)}
}

func (s *fakeUserStore) CreateUser(_ context.Context, _, hash string, event storage.AuditEvent) error {
	s.user = storage.DashboardUser{ID: "user-1", PasswordHash: hash}
	s.audits = append(s.audits, event)
	return nil
}

func (s *fakeUserStore) UserByName(_ context.Context, name string) (storage.DashboardUser, error) {
	if name != "operator" {
		return storage.DashboardUser{}, storage.ErrNotFound
	}
	return s.user, nil
}

func (s *fakeUserStore) ResetPassword(_ context.Context, _, hash string, event storage.AuditEvent) error {
	s.user.PasswordHash = hash
	s.sessions = make(map[string]*sessionRecord)
	s.audits = append(s.audits, event)
	return nil
}

func (s *fakeUserStore) StartSession(_ context.Context, _ storage.DashboardUser, previous, next []byte, _, expires, idleExpires time.Time, event storage.AuditEvent) error {
	delete(s.sessions, string(previous))
	if idleExpires.After(expires) {
		idleExpires = expires
	}
	s.sessions[string(next)] = &sessionRecord{expires: expires, idleExpires: idleExpires}
	s.audits = append(s.audits, event)
	return nil
}

func (s *fakeUserStore) SessionUser(_ context.Context, hash []byte, now time.Time, idleTimeout, touchInterval time.Duration) (string, error) {
	rec, ok := s.sessions[string(hash)]
	if !ok || !rec.expires.After(now) || !rec.idleExpires.After(now) {
		return "", storage.ErrNotFound
	}
	nextIdle := now.Add(idleTimeout)
	if nextIdle.After(rec.expires) {
		nextIdle = rec.expires
	}
	if nextIdle.Sub(rec.idleExpires) >= touchInterval || (nextIdle.Equal(rec.expires) && rec.idleExpires.Before(rec.expires)) {
		rec.idleExpires = nextIdle
		s.touches++
	}
	return s.user.ID, nil
}

func (s *fakeUserStore) EndSession(_ context.Context, hash []byte, event storage.AuditEvent) error {
	delete(s.sessions, string(hash))
	s.audits = append(s.audits, event)
	return nil
}

func (s *fakeUserStore) Audit(_ context.Context, event storage.AuditEvent) error {
	s.audits = append(s.audits, event)
	return nil
}

func TestLoginRateLimitPerIPAndBoundedMap(t *testing.T) {
	store := newFakeUserStore()
	users := NewUsers(store)
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	users.now = func() time.Time { return now }
	if err := users.Create(t.Context(), "operator", []byte("valid test passphrase")); err != nil {
		t.Fatal(err)
	}

	attacker := netip.MustParseAddr("198.51.100.10")
	operator := netip.MustParseAddr("203.0.113.20")
	for attempt := range loginPerIPBurst {
		if _, err := users.Login(t.Context(), "other", []byte("wrong test passphrase"), "", attacker); err != ErrLogin {
			t.Fatalf("attacker attempt %d = %v, want ErrLogin", attempt, err)
		}
	}
	if _, err := users.Login(t.Context(), "other", []byte("wrong test passphrase"), "", attacker); err != ErrLoginLimit {
		t.Fatalf("attacker after burst = %v, want ErrLoginLimit", err)
	}
	if token, err := users.Login(t.Context(), "operator", []byte("valid test passphrase"), "", operator); err != nil || token == "" {
		t.Fatalf("operator from another IP was blocked: %v", err)
	}

	users.maxIPs = 4
	for i := byte(1); i <= 20; i++ {
		ip := netip.AddrFrom4([4]byte{192, 0, 2, i})
		now = now.Add(time.Second)
		_, _ = users.Login(t.Context(), "other", []byte("wrong test passphrase"), "", ip)
		users.mu.Lock()
		size := len(users.byIP)
		users.mu.Unlock()
		if size > users.maxIPs {
			t.Fatalf("limiter map grew to %d, want <= %d", size, users.maxIPs)
		}
	}
}

func TestSessionIdleTimeoutAndAbsoluteCap(t *testing.T) {
	store := newFakeUserStore()
	users := NewUsers(store)
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	users.now = func() time.Time { return now }
	if err := users.Create(t.Context(), "operator", []byte("valid test passphrase")); err != nil {
		t.Fatal(err)
	}

	ip := netip.MustParseAddr("203.0.113.1")
	token, err := users.Login(t.Context(), "operator", []byte("valid test passphrase"), "", ip)
	if err != nil {
		t.Fatal(err)
	}

	// Activity within 30s does not write.
	now = now.Add(30 * time.Second)
	if _, err := users.Authenticate(t.Context(), token); err != nil {
		t.Fatalf("auth at 30s: %v", err)
	}
	if store.touches != 0 {
		t.Fatalf("touches = %d, want 0 within debounce window", store.touches)
	}

	// Activity at 20m slides idle expiry to 50m.
	now = now.Add(19*time.Minute + 30*time.Second)
	if _, err := users.Authenticate(t.Context(), token); err != nil {
		t.Fatalf("auth at 20m: %v", err)
	}
	if store.touches != 1 {
		t.Fatalf("touches = %d, want 1", store.touches)
	}

	// Idle for more than 30m after last slide expires the session.
	now = now.Add(SessionIdleTimeout + time.Second)
	if _, err := users.Authenticate(t.Context(), token); err != ErrSession {
		t.Fatalf("auth after idle expiry = %v, want ErrSession", err)
	}

	// Repeated activity slides up to the 8h absolute limit, never past it.
	start := now
	token, err = users.Login(t.Context(), "operator", []byte("valid test passphrase"), "", ip)
	if err != nil {
		t.Fatal(err)
	}
	for elapsed := 15 * time.Minute; elapsed < SessionLifetime; elapsed += 15 * time.Minute {
		now = start.Add(elapsed)
		if _, err := users.Authenticate(t.Context(), token); err != nil {
			t.Fatalf("auth at %v: %v", elapsed, err)
		}
	}
	now = start.Add(SessionLifetime + time.Second)
	if _, err := users.Authenticate(t.Context(), token); err != ErrSession {
		t.Fatalf("auth after 8h absolute limit = %v, want ErrSession", err)
	}
}
