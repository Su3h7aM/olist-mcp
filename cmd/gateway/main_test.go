package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	for _, args := range [][]string{{"migrate", "extra"}, {"account", "add", "--secret", "bad"}, {"account", "disable"}, {"other"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestAccountCommandsPostgres(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	dir := t.TempDir()
	dsnFile := filepath.Join(dir, "dsn")
	keysFile := filepath.Join(dir, "keys")
	secretFile := filepath.Join(dir, "secret")
	for path, data := range map[string]string{dsnFile: dsn, keysFile: "one:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", secretFile: "fictional secret"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GATEWAY_DATABASE_URL_FILE", dsnFile)
	t.Setenv("GATEWAY_ENCRYPTION_KEYS_FILE", keysFile)
	runCommand := func(args ...string) string {
		t.Helper()
		var out, errout bytes.Buffer
		if code := run(args, &out, &errout); code != 0 {
			t.Fatalf("%v: %s", args, errout.String())
		}
		return out.String()
	}
	runCommand("migrate")
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	slug := fmt.Sprintf("cli_%x", rand.Text()[:8])
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM client_credentials WHERE account_id IN (SELECT id FROM accounts WHERE slug=$1)", slug)
		_, _ = pool.Exec(context.Background(), "DELETE FROM accounts WHERE slug=$1", slug)
	})
	runCommand("account", "add", "--slug", slug, "--name", "Fictional", "--client-id", "fake", "--secret-file", secretFile)
	if err := os.Unsetenv("GATEWAY_ENCRYPTION_KEYS_FILE"); err != nil {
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
