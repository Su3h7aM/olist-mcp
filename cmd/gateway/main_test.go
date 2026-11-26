package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"log"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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
	for _, args := range [][]string{{"migrate"}, {"serve", "extra"}, {"account", "add", "--secret", "bad"}, {"account", "disable"}, {"other"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestServeMigratesForAccountCommands(t *testing.T) {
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
	secretFile := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretFile, []byte("fake-client-secret"), 0600); err != nil {
		t.Fatal(err)
	}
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
	t.Setenv("GATEWAY_SERVICE_TOKEN", "fake-service-token")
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
	const slug = "cli_test"
	runCommand := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := command(ctx, args, strings.NewReader(""), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	runCommand("account", "add", "--slug", slug, "--name", "Fictional", "--client-id", "fake", "--secret-file", secretFile)
	if err := os.Unsetenv("GATEWAY_ENCRYPTION_KEYS"); err != nil {
		t.Fatal(err)
	}
	if out := runCommand("account", "list"); !strings.Contains(out, slug) {
		t.Fatal("account missing")
	}
	runCommand("account", "disable", slug)
	if out := runCommand("account", "list"); !strings.Contains(out, "disabled") {
		t.Fatal("account not disabled")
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
