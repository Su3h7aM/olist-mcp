package oauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/keyring"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const (
	fakeClientSecret = "fake-secret"
	testTimeout      = 30 * time.Second
)

// testStore opens a store on the test database. Each call has its own pool,
// like a separate gateway instance.
func testStore(t *testing.T) (*pgxpool.Pool, *storage.Store) {
	t.Helper()
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := testContext(t)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "keys")
	if err := os.WriteFile(path, []byte(`{"active":"test","keys":{"test":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}}`), 0600); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return pool, storage.New(pool, keys)
}

// addAccount registers a fictional account and removes it after the test.
func addAccount(t *testing.T, pool *pgxpool.Pool, store *storage.Store) (account accounts.Account, clientID string) {
	t.Helper()
	slug := "oauth_" + strings.ToLower(rand.Text()[:16])
	clientID = "client-" + slug
	account, err := store.Add(testContext(t), slug, "Fictional", clientID, []byte(fakeClientSecret))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, query := range []string{
			"DELETE FROM oauth_authorization_states WHERE account_id=$1",
			"DELETE FROM oauth_tokens WHERE account_id=$1",
			"DELETE FROM client_credentials WHERE account_id=$1",
			"DELETE FROM accounts WHERE id=$1",
		} {
			if _, err := pool.Exec(context.Background(), query, account.ID); err != nil {
				t.Error(err)
			}
		}
	})
	return account, clientID
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	t.Cleanup(cancel)
	return ctx
}

// waitFor polls until condition is true.
func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out while waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// fakeClock is a clock that moves only when a test moves it.
type fakeClock struct {
	// mu guards now.
	mu sync.Mutex
	// now is the current time of the clock.
	now time.Time
}

func newFakeClock() *fakeClock {
	// PostgreSQL keeps microseconds.
	return &fakeClock{
		now: time.Now().Truncate(time.Second),
	}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// logBuffer collects log output from several goroutines.
type logBuffer struct {
	// mu guards buffer.
	mu sync.Mutex
	// buffer holds the output.
	buffer bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}
