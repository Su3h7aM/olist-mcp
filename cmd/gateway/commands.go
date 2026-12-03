package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/gateway"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type commandEnv struct {
	ctx    context.Context
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

type commandFunc func(commandEnv, []string) error

var commands = map[string]commandFunc{
	"serve":           serveCommand,
	"budget-config":   budgetConfigCommand,
	"grant-preflight": grantPreflightCommand,
	"user":            userCommand,
}

const commandUsage = "usage: gateway <serve|user|budget-config|grant-preflight>"

func dispatch(env commandEnv, args []string, table map[string]commandFunc, usage string) error {
	if len(args) > 0 {
		if run, ok := table[args[0]]; ok {
			return run(env, args[1:])
		}
	}
	fmt.Fprintln(env.stderr, usage)
	return errors.New("unknown or missing command")
}

func command(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return dispatch(commandEnv{
		ctx:    ctx,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
	}, args, commands, commandUsage)
}

func flags(env commandEnv, name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	return fs
}

func withStore(env commandEnv, needsKeys bool, run func(config.Config, *pgxpool.Pool, *storage.Store) error) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if needsKeys && cfg.EncryptionKeys == nil {
		return errors.New("GATEWAY_ENCRYPTION_KEYS or GATEWAY_ENCRYPTION_KEYS_FILE is required")
	}
	poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	poolConfig.MaxConns = cfg.PoolMaxConns
	pool, err := pgxpool.NewWithConfig(env.ctx, poolConfig)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer pool.Close()
	return run(cfg, pool, storage.New(pool, cfg.EncryptionKeys))
}

func budgetConfigCommand(env commandEnv, args []string) error {
	if len(args) != 0 {
		return errors.New("budget-config takes no arguments")
	}
	return config.ReportBudget(env.stdout)
}

func serveCommand(env commandEnv, args []string) error {
	fs := flags(env, "serve")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("serve takes no arguments")
	}
	ctx, stop := signal.NotifyContext(env.ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); stop() }()
	env.ctx = ctx
	logger := telemetry.NewLogger(env.stderr, slog.LevelInfo)
	slog.SetDefault(logger)
	return withStore(env, true, func(c config.Config, pool *pgxpool.Pool, store *storage.Store) error {
		// The cutover to module levels runs only with the approval of the
		// operator (D0086); every other migration ignores it.
		approval := strings.TrimSpace(os.Getenv(storage.GrantSnapshotVariable))
		if err := storage.Migrate(ctx, pool, storage.ApproveGrantCutover(approval)); err != nil {
			return err
		}
		g, err := gateway.New(c, gateway.Dependencies{Pool: pool, Store: store, Logger: logger})
		if err != nil {
			return err
		}
		return g.Serve(ctx)
	})
}
