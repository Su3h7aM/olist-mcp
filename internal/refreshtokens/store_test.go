package refreshtokens

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/timestamp"
	_ "modernc.org/sqlite"
)

const testTTL = 24 * time.Hour

// clock lets expiry tests move time without sleeping.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func newTestStore(t *testing.T) (*Store, *clock, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "control.db")
	clk := &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}
	db := openDB(t, path)
	s, err := newStore(context.Background(), db, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	return s, clk, db
}

func goodSession() Session {
	return Session{
		ClientID: "client-one",
		Owner:    "owner",
		Accounts: []string{"acc-a", "acc-b"},
		Scopes:   []string{"olist:read", "olist:write"},
		Audience: "https://olist.example.com/mcp",
	}
}

func mustIssue(t *testing.T, s *Store, session Session, ttl time.Duration) (string, string) {
	t.Helper()
	token, family, err := s.Issue(context.Background(), session, ttl)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	return token, family
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func familyRevoked(t *testing.T, db *sql.DB, family string) bool {
	t.Helper()
	var revoked sql.NullString
	err := db.QueryRow(`SELECT revoked_at FROM oauth_refresh_family WHERE family_hash=?`, hash(family)).Scan(&revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return revoked.Valid
}

func TestIssueRotateKeepsSessionAndChangesToken(t *testing.T) {
	ctx := context.Background()
	s, clk, _ := newTestStore(t)
	want := goodSession()
	token, family := mustIssue(t, s, want, testTTL)
	if len(token) != 43 || len(family) != 43 {
		t.Fatalf("token/family lengths = %d/%d, want 43/43", len(token), len(family))
	}
	if token == family {
		t.Fatal("token and family must differ")
	}

	clk.advance(time.Hour)
	got, fresh, err := s.Rotate(ctx, token)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if fresh == token || fresh == token[1:] || len(fresh) != 43 {
		t.Fatal("rotation did not return a fresh 43 character token")
	}
	if got.ClientID != want.ClientID || got.Owner != want.Owner || got.Audience != want.Audience {
		t.Fatalf("session = %+v", got)
	}
	if len(got.Accounts) != 2 || got.Accounts[0] != "acc-a" || got.Accounts[1] != "acc-b" {
		t.Fatalf("accounts = %v", got.Accounts)
	}
	if len(got.Scopes) != 2 || got.Scopes[0] != "olist:read" || got.Scopes[1] != "olist:write" {
		t.Fatalf("scopes = %v", got.Scopes)
	}
	// Each rotation keeps the family's original lifetime.
	wantExpiry := clk.now().Add(testTTL)
	if !got.Expires.Equal(wantExpiry) {
		t.Fatalf("expires = %v, want %v", got.Expires, wantExpiry)
	}
}

func TestTokensAreStoredOnlyAsHashes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control.db")
	db := openDB(t, path)
	s, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	token, family := mustIssue(t, s, goodSession(), testTTL)
	_, fresh, err := s.Rotate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}

	var stored []byte
	if err := db.QueryRow(`SELECT token_hash FROM oauth_refresh_token WHERE family_hash=?`, hash(family)).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(stored, []byte(token)) || bytes.Equal(stored, []byte(fresh)) {
		t.Fatal("raw token stored as the primary key")
	}
	want := sha256.Sum256([]byte(token))
	if !bytes.Equal(stored, want[:]) {
		t.Fatal("stored key is not SHA-256 of the token")
	}
	var familyHash []byte
	if err := db.QueryRow(`SELECT family_hash FROM oauth_refresh_family`).Scan(&familyHash); err != nil {
		t.Fatal(err)
	}
	wantFamily := sha256.Sum256([]byte(family))
	if !bytes.Equal(familyHash, wantFamily[:]) {
		t.Fatal("stored family key is not SHA-256 of the family ID")
	}

	for _, name := range []string{path, path + "-wal"} {
		raw, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		for _, secret := range []string{token, fresh, family} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("raw secret found in %s", filepath.Base(name))
			}
		}
	}
}

func TestReuseRevokesWholeFamily(t *testing.T) {
	ctx := context.Background()
	s, _, db := newTestStore(t)
	token, family := mustIssue(t, s, goodSession(), testTTL)
	_, second, err := s.Rotate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.Rotate(ctx, token); !errors.Is(err, ErrReuse) {
		t.Fatalf("replayed token: %v, want ErrReuse", err)
	}
	if !familyRevoked(t, db, family) {
		t.Fatal("family not revoked after reuse")
	}
	// The token issued by the successful rotation is dead too.
	if _, _, err := s.Rotate(ctx, second); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second token after reuse: %v, want ErrInvalid", err)
	}
	// Replaying again stays ErrInvalid; the family is already revoked.
	if _, _, err := s.Rotate(ctx, token); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second replay: %v, want ErrInvalid", err)
	}
}

func TestExpiredTokenRejected(t *testing.T) {
	ctx := context.Background()
	s, clk, db := newTestStore(t)
	token, family := mustIssue(t, s, goodSession(), testTTL)

	clk.advance(testTTL)
	if _, _, err := s.Rotate(ctx, token); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expired token: %v, want ErrInvalid", err)
	}
	if familyRevoked(t, db, family) {
		t.Fatal("an expired token must not revoke the family")
	}
	if n := countRows(t, db, `SELECT count(*) FROM oauth_refresh_token WHERE rotated_at IS NOT NULL`); n != 0 {
		t.Fatalf("%d tokens rotated by an expired attempt", n)
	}
}

func TestMalformedTokenRejectedBeforeDatabase(t *testing.T) {
	ctx := context.Background()
	s, _, db := newTestStore(t)
	token, family := mustIssue(t, s, goodSession(), testTTL)
	before := countRows(t, db, `SELECT count(*) FROM oauth_refresh_token`)

	bad := map[string]string{
		"empty":              "",
		"short":              "abc",
		"standard base64":    token[:42] + "+",
		"illegal characters": strings.Repeat("!", 43),
		"url safe slash":     token[:42] + "/",
		"one byte short":     base64.RawURLEncoding.EncodeToString(make([]byte, 31)),
		"one byte long":      base64.RawURLEncoding.EncodeToString(make([]byte, 33)),
		"padded":             token[:42] + "=",
	}
	for name, value := range bad {
		if _, _, err := s.Rotate(ctx, value); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v, want ErrInvalid", name, err)
		}
		// Revocation must not probe tokens either: no error, no side effect.
		if err := s.Revoke(ctx, value); err != nil {
			t.Fatalf("%s: revoke of malformed token: %v", name, err)
		}
	}
	if after := countRows(t, db, `SELECT count(*) FROM oauth_refresh_token`); after != before {
		t.Fatalf("token rows changed from %d to %d after malformed input", before, after)
	}
	if familyRevoked(t, db, family) {
		t.Fatal("malformed input revoked the family")
	}
	// A well formed but unknown token is refused as well.
	unknown := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	if _, _, err := s.Rotate(ctx, unknown); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown token: %v, want ErrInvalid", err)
	}
	// The real token still works, so nothing above mutated its row.
	if _, _, err := s.Rotate(ctx, token); err != nil {
		t.Fatalf("valid rotation after malformed attempts: %v", err)
	}
}

func TestRevokeBlocksLaterRotation(t *testing.T) {
	ctx := context.Background()
	s, _, db := newTestStore(t)
	token, family := mustIssue(t, s, goodSession(), testTTL)
	if err := s.Revoke(ctx, token); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if !familyRevoked(t, db, family) {
		t.Fatal("family not revoked")
	}
	if _, _, err := s.Rotate(ctx, token); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rotate after revoke: %v, want ErrInvalid", err)
	}
	// Revoking twice is harmless.
	if err := s.Revoke(ctx, token); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
}

func TestRevokeUnknownTokenIsNoError(t *testing.T) {
	ctx := context.Background()
	s, _, db := newTestStore(t)
	token, family := mustIssue(t, s, goodSession(), testTTL)
	unknown := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	if err := s.Revoke(ctx, unknown); err != nil {
		t.Fatalf("revoke of unknown token: %v", err)
	}
	if familyRevoked(t, db, family) {
		t.Fatal("revoking an unknown token revoked another family")
	}
	if _, _, err := s.Rotate(ctx, token); err != nil {
		t.Fatalf("unrelated token broke: %v", err)
	}
}

// Exactly one of many concurrent rotations may win.
func TestConcurrentRotationHasOneWinner(t *testing.T) {
	ctx := context.Background()
	s, _, db := newTestStore(t)
	token, family := mustIssue(t, s, goodSession(), testTTL)

	var wins, reuse, other atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := s.Rotate(ctx, token)
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, ErrReuse):
				reuse.Add(1)
			case errors.Is(err, ErrInvalid):
				// The family was already revoked by an earlier loser.
			default:
				other.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d rotations won; want exactly 1 (reuse=%d other=%d)", wins.Load(), reuse.Load(), other.Load())
	}
	if reuse.Load() < 1 {
		t.Fatalf("no reuse detected among %d losers", 30-wins.Load())
	}
	if other.Load() != 0 {
		t.Fatalf("%d rotations failed for another reason", other.Load())
	}
	if !familyRevoked(t, db, family) {
		t.Fatal("family not revoked after concurrent replay")
	}
	if n := countRows(t, db, `SELECT count(*) FROM oauth_refresh_token`); n != 2 {
		t.Fatalf("%d token rows; want 2 (the consumed token and the winner)", n)
	}
}

func TestIssueValidatesInput(t *testing.T) {
	ctx := context.Background()
	s, _, db := newTestStore(t)
	manyAccounts := make([]string, 51)
	for i := range manyAccounts {
		manyAccounts[i] = "acc-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
	}
	manyScopes := make([]string, 11)
	for i := range manyScopes {
		manyScopes[i] = "scope-" + string(rune('a'+i))
	}
	base := goodSession()

	bad := map[string]struct {
		session Session
		ttl     time.Duration
	}{
		"empty client":      {withSession(base, func(s *Session) { s.ClientID = "" }), testTTL},
		"blank owner":       {withSession(base, func(s *Session) { s.Owner = " " }), testTTL},
		"empty audience":    {withSession(base, func(s *Session) { s.Audience = "" }), testTTL},
		"no accounts":       {withSession(base, func(s *Session) { s.Accounts = nil }), testTTL},
		"empty account":     {withSession(base, func(s *Session) { s.Accounts = []string{"acc-a", ""} }), testTTL},
		"duplicate account": {withSession(base, func(s *Session) { s.Accounts = []string{"acc-a", "acc-a"} }), testTTL},
		"too many accounts": {withSession(base, func(s *Session) { s.Accounts = manyAccounts }), testTTL},
		"no scopes":         {withSession(base, func(s *Session) { s.Scopes = nil }), testTTL},
		"empty scope":       {withSession(base, func(s *Session) { s.Scopes = []string{""} }), testTTL},
		"duplicate scope":   {withSession(base, func(s *Session) { s.Scopes = []string{"a", "a"} }), testTTL},
		"too many scopes":   {withSession(base, func(s *Session) { s.Scopes = manyScopes }), testTTL},
		"zero ttl":          {base, 0},
		"negative ttl":      {base, -time.Second},
		"ttl over 400 days": {base, 400*24*time.Hour + time.Second},
	}
	for name, tc := range bad {
		t.Run(name, func(t *testing.T) {
			token, family, err := s.Issue(ctx, tc.session, tc.ttl)
			if err == nil {
				t.Fatal("invalid session accepted")
			}
			if token != "" || family != "" {
				t.Fatal("rejected issue returned a token or family")
			}
		})
	}
	if n := countRows(t, db, `SELECT count(*) FROM oauth_refresh_family`); n != 0 {
		t.Fatalf("%d families stored by rejected issues", n)
	}
	// The 400 day boundary is allowed.
	if _, _, err := s.Issue(ctx, base, 400*24*time.Hour); err != nil {
		t.Fatalf("ttl of 400 days: %v", err)
	}
	if _, _, err := s.Issue(ctx, base, time.Second); err != nil {
		t.Fatalf("ttl of one second: %v", err)
	}
}

func withSession(base Session, mutate func(*Session)) Session {
	out := base
	out.Accounts = append([]string(nil), base.Accounts...)
	out.Scopes = append([]string(nil), base.Scopes...)
	mutate(&out)
	return out
}

func TestOpenEnforcesForeignKeys(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, filepath.Join(t.TempDir(), "control.db"))
	if _, err := Open(ctx, db); err != nil {
		t.Fatal(err)
	}
	var on int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&on); err != nil {
		t.Fatal(err)
	}
	if on != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d, want 1", on)
	}
	bogus := bytes.Repeat([]byte{3}, 32)
	_, err := db.Exec(`INSERT INTO oauth_refresh_token (token_hash, family_hash, expires_at) VALUES (?,?,?)`,
		bytes.Repeat([]byte{4}, 32), bogus, timestamp.Format(time.Now()))
	if err == nil {
		t.Fatal("insert with a bogus family was accepted")
	}
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrReuse) {
		t.Fatalf("foreign key violation reported as a token error: %v", err)
	}
	// No row leaked in.
	if n := countRows(t, db, `SELECT count(*) FROM oauth_refresh_token`); n != 0 {
		t.Fatalf("%d token rows after a refused insert", n)
	}
}
