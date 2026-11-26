package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"log"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestRunVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-version"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr = %q", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != version {
		t.Fatalf("stdout = %q, want %q", got, version)
	}
}

func TestRunWithoutCommandFails(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunUnknownFlagFails(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-nope"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestCommandRejectsInvalidInputs(t *testing.T) {
	for _, args := range [][]string{{"migrate"}, {"serve", "extra"}, {"account", "list"}, {"user", "reset-password", "operator", "--password=fixture"}, {"user", "create"}, {"other"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestServeMigratesForUserCommands(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	t.Cleanup(pool.Close)
	schema := "cli_" + strings.ToLower(rand.Text()[:12])
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	testURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	query := testURL.Query()
	query.Set("search_path", schema)
	testURL.RawQuery = query.Encode()
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "GATEWAY_") && name != "GATEWAY_TEST_DSN" {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GATEWAY_DATABASE_URL", testURL.String())
	t.Setenv("GATEWAY_ENCRYPTION_KEYS", "one:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("GATEWAY_LISTEN_ADDR", "127.0.0.1:0")
	t.Setenv("GATEWAY_CALLBACK_LISTEN_ADDR", "127.0.0.1:0")
	t.Setenv("GATEWAY_API_URL", "http://127.0.0.1:1")
	t.Setenv("GATEWAY_AUTHORIZATION_URL", "http://127.0.0.1:1/auth")
	t.Setenv("GATEWAY_TOKEN_URL", "http://127.0.0.1:1/token")
	logger, output, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(output)
		log.SetFlags(flags)
	})
	serveCtx, stop := context.WithCancel(ctx)
	defer stop()
	if err := command(serveCtx, []string{"serve"}, strings.NewReader(""), io.Discard, startupLog{stop: stop}); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil || serveCtx.Err() != context.Canceled {
		t.Fatal("gateway did not start before the deadline")
	}
	testPool, err := pgxpool.New(ctx, testURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(testPool.Close)
	users := admin.NewUsers(storage.New(testPool, nil))
	const first = "first fake passphrase"
	const next = "second fake passphrase"
	runCommand := func(action, input string) {
		t.Helper()
		var out bytes.Buffer
		if err := command(ctx, []string{"user", action, "operator"}, strings.NewReader(input+"\r\n"), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), input) {
			t.Fatal("the command printed the password")
		}
	}
	if err := os.Unsetenv("GATEWAY_ENCRYPTION_KEYS"); err != nil {
		t.Fatal(err)
	}
	runCommand("create", first)
	var ip netip.Addr
	token, err := users.Login(ctx, "operator", []byte(first), "", ip)
	if err != nil {
		t.Fatal(err)
	}
	runCommand("reset-password", next)
	if _, err := users.Authenticate(ctx, token); err != admin.ErrSession {
		t.Fatalf("old session after reset: %v", err)
	}
	if _, err := users.Login(ctx, "operator", []byte(first), "", ip); err != admin.ErrLogin {
		t.Fatalf("old password after reset: %v", err)
	}
	if _, err := users.Login(ctx, "operator", []byte(next), "", ip); err != nil {
		t.Fatalf("new password after reset: %v", err)
	}
}

// startupLog stops the command after it opens the listeners.
type startupLog struct {
	stop context.CancelFunc
}

func (log startupLog) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte(`"msg":"listening"`)) {
		log.stop()
	}
	return len(data), nil
}
