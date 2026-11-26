package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/keyring"
	gatewayoauth "github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type commandEnv struct {
	ctx    context.Context
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

type commandFunc func(commandEnv, []string) error

var commands = map[string]commandFunc{
	"migrate": migrateCommand,
	"serve":   serveCommand,
	"account": accountCommand,
}

var accountCommands = map[string]commandFunc{
	"add":       addCommand,
	"authorize": authorizeCommand,
	"list":      listCommand,
	"disable":   disableCommand,
}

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
	}, args, commands, "usage: gateway <migrate|account|serve>")
}

func accountCommand(env commandEnv, args []string) error {
	return dispatch(env, args, accountCommands, "usage: gateway account <add|list|disable|authorize>")
}

func flags(env commandEnv, name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.stderr)
	return fs
}

func withStore(env commandEnv, needsKeys bool, run func(*pgxpool.Pool, *storage.Store) error) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(env.ctx, cfg.DatabaseURL)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer pool.Close()
	var keys *keyring.Keyring
	if needsKeys {
		if cfg.KeyFile == "" {
			return errors.New("GATEWAY_KEY_FILE is required")
		}
		keys, err = keyring.Load(cfg.KeyFile)
		if err != nil {
			return err
		}
	}
	return run(pool, storage.New(pool, keys))
}

func migrateCommand(env commandEnv, args []string) error {
	fs := flags(env, "migrate")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("migrate takes no arguments")
	}
	return withStore(env, false, func(pool *pgxpool.Pool, _ *storage.Store) error { return storage.Migrate(env.ctx, pool) })
}

func addCommand(env commandEnv, args []string) error {
	fs := flags(env, "account add")
	slug := fs.String("slug", "", "account slug")
	name := fs.String("name", "", "account name")
	clientID := fs.String("client-id", "", "OAuth client ID")
	secretFile := fs.String("secret-file", "", "client secret file; use - for stdin")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *slug == "" || *name == "" || *clientID == "" || *secretFile == "" {
		return errors.New("account add requires --slug, --name, --client-id and --secret-file")
	}
	var reader io.Reader = env.stdin
	if *secretFile != "-" {
		f, err := os.Open(*secretFile)
		if err != nil {
			return fmt.Errorf("open secret file: %w", err)
		}
		defer f.Close()
		reader = f
	}
	secret, err := io.ReadAll(io.LimitReader(reader, 65537))
	if err != nil {
		return errors.New("cannot read client secret")
	}
	if len(secret) > 65536 {
		return errors.New("client secret is too large")
	}
	secret = []byte(strings.TrimRight(string(secret), "\r\n"))
	if len(secret) == 0 {
		return errors.New("client secret is empty")
	}
	return withStore(env, true, func(_ *pgxpool.Pool, store *storage.Store) error {
		a, err := store.Add(env.ctx, *slug, *name, *clientID, secret)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(env.stdout, "%s\t%s\t%s\n", a.ID, a.Slug, a.Status)
		return err
	})
}

func listCommand(env commandEnv, args []string) error {
	fs := flags(env, "account list")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("account list takes no arguments")
	}
	return withStore(env, false, func(_ *pgxpool.Pool, store *storage.Store) error {
		list, err := store.List(env.ctx)
		if err != nil {
			return err
		}
		for _, a := range list {
			if _, err := fmt.Fprintf(env.stdout, "%s\t%s\t%s\t%s\n", a.ID, a.Slug, a.Name, a.Status); err != nil {
				return err
			}
		}
		return nil
	})
}

func disableCommand(env commandEnv, args []string) error {
	fs := flags(env, "account disable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("account disable requires a slug")
	}
	return withStore(env, false, func(_ *pgxpool.Pool, store *storage.Store) error { return store.Disable(env.ctx, fs.Arg(0)) })
}

func oauthManager(store *storage.Store, c config.Config) *gatewayoauth.Manager {
	return gatewayoauth.New(store, gatewayoauth.Config{
		AuthorizationURL: c.AuthorizationURL,
		TokenURL:         c.TokenURL,
		APIURL:           c.APIURL,
		RedirectURL:      c.RedirectURL,
		StateTTL:         c.StateTTL,
		PKCE:             c.PKCE,
		Refresh:          c.Refresh,
	})
}

func authorizeCommand(env commandEnv, args []string) error {
	fs := flags(env, "account authorize")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("account authorize requires a slug")
	}
	c, err := config.Load()
	if err != nil {
		return err
	}
	return withStore(env, true, func(_ *pgxpool.Pool, store *storage.Store) error {
		u, err := oauthManager(store, c).Authorize(env.ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(env.stdout, u)
		return err
	})
}

func callbackMux(callbackURL string, handler http.HandlerFunc) *http.ServeMux {
	u, _ := url.Parse(callbackURL)
	mux := http.NewServeMux()
	mux.HandleFunc(u.Path, handler)
	return mux
}

func serveCommand(env commandEnv, args []string) error {
	fs := flags(env, "serve")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("serve takes no arguments")
	}
	c, err := config.Load()
	if err != nil {
		return err
	}
	return withStore(env, true, func(_ *pgxpool.Pool, store *storage.Store) error {
		manager := oauthManager(store, c)
		server := &http.Server{
			Addr:              c.ListenAddr,
			Handler:           callbackMux(c.RedirectURL, manager.Callback),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		ctx, stop := signal.NotifyContext(env.ctx, os.Interrupt, syscall.SIGTERM)
		var refreshLoop sync.WaitGroup
		defer refreshLoop.Wait()
		// Deferred calls run in reverse order: stop ends the loop before Wait.
		defer stop()
		refreshLoop.Go(func() { manager.RunRefreshLoop(ctx) })
		done := make(chan error, 1)
		go func() { done <- server.ListenAndServe() }()
		select {
		case err := <-done:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := server.Shutdown(shutdown); err != nil {
				return err
			}
			err := <-done
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		}
	})
}
