// Package demo runs a real Gateway against the fake Olist and a throwaway
// database, for the local stacks. Its keys and secrets are fictional.
package demo

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/gateway"
	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	encryptionKey  = "demo:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	startupTimeout = 30 * time.Second
)

// Options name the addresses of one stack.
type Options struct {
	// DatabaseAddr is the address of a PostgreSQL that trusts the user
	// postgres, and DatabaseName an empty database of it.
	DatabaseAddr, DatabaseName string
	// WebAddr and APIAddr are the listen addresses of the Gateway.
	WebAddr, APIAddr string
}

// Env is a migrated database and a fake Olist that a Gateway can use. Close it
// when done.
type Env struct {
	Olist     *olistfake.Server
	Store     *storage.Store
	PublicURL string

	upstream *httptest.Server

	settings config.Config
	pool     *pgxpool.Pool
}

// Open sets the Gateway settings in the environment of the process, starts the
// fake Olist from the pinned contract in OLIST_SPEC and migrates the database.
func Open(ctx context.Context, o Options) (_ *Env, err error) {
	e := &Env{PublicURL: "http://" + o.WebAddr}
	contract, err := olistfake.LoadContract(os.Getenv("OLIST_SPEC"))
	if err != nil {
		return nil, err
	}
	if e.Olist, err = olistfake.NewServer(contract); err != nil {
		return nil, err
	}
	e.Olist.AllowCallback(e.PublicURL + "/oauth/callback")
	e.upstream = httptest.NewServer(e.Olist)
	defer func() {
		if err != nil {
			e.Close()
		}
	}()
	for name, value := range map[string]string{
		"GATEWAY_DATABASE_URL": "postgres://postgres@" + o.DatabaseAddr + "/" + o.DatabaseName + "?sslmode=disable",
		"GATEWAY_PUBLIC_URL":   e.PublicURL, "GATEWAY_CALLBACK_LISTEN_ADDR": o.WebAddr,
		"GATEWAY_LISTEN_ADDR": o.APIAddr, "GATEWAY_AUTHORIZATION_URL": strings.Replace(e.upstream.URL, "127.0.0.1", "localhost", 1) + olistfake.AuthorizePath,
		"GATEWAY_API_URL": e.upstream.URL + olistfake.APIPath, "GATEWAY_TOKEN_URL": e.upstream.URL + olistfake.TokenPath,
		"GATEWAY_ENCRYPTION_KEYS": encryptionKey,
	} {
		if err := os.Setenv(name, value); err != nil {
			return nil, err
		}
	}
	if e.settings, err = config.Load(); err != nil {
		return nil, err
	}
	startup, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	if e.pool, err = pgxpool.New(startup, e.settings.DatabaseURL); err != nil {
		return nil, fmt.Errorf("the demo database URL is invalid")
	}
	if err := storage.Migrate(startup, e.pool); err != nil {
		return nil, err
	}
	e.Store = storage.New(e.pool, e.settings.EncryptionKeys)
	return e, nil
}

// Pool is the database of the stack, to seed state that only background work
// writes.
func (e *Env) Pool() *pgxpool.Pool { return e.pool }

// Close stops the fake Olist and closes the database connections.
func (e *Env) Close() {
	if e.pool != nil {
		e.pool.Close()
	}
	if e.upstream != nil {
		e.upstream.Close()
	}
}

// Gateway opens the listeners of a Gateway that logs to standard error.
func (e *Env) Gateway() (*gateway.Gateway, error) {
	return gateway.New(e.settings, gateway.Dependencies{Pool: e.pool, Store: e.Store, Logger: telemetry.NewLogger(os.Stderr, slog.LevelInfo)})
}

// AddAccount registers an account with the client credentials that the fake
// Olist accepts. The account is not authorized yet.
func (e *Env) AddAccount(ctx context.Context, slug, name, clientID string) (accounts.Account, error) {
	e.Olist.Add(olistfake.DemoSeed(clientID))
	return e.Store.Add(ctx, slug, name, clientID, []byte(olistfake.DemoSecret))
}

// Authorize stores the tokens that the fake Olist issues to the client, as a
// successful consent does.
func (e *Env) Authorize(ctx context.Context, accountID, clientID string, accessExpiry, refreshExpiry time.Time) error {
	seed := olistfake.DemoSeed(clientID)
	return e.Store.SaveTokens(ctx, accountID, []byte(seed.Records["/info"]["cpfCnpj"].(string)), storage.Tokens{
		Access: seed.Access, Refresh: seed.Refresh,
		AccessExpiry: accessExpiry, RefreshExpiry: &refreshExpiry, ObtainedAt: time.Now(),
	})
}

// Loopback returns the loopback address of the port in the environment
// variable.
func Loopback(variable string) (string, error) {
	port, err := strconv.ParseUint(os.Getenv(variable), 10, 16)
	if err != nil || port == 0 {
		return "", fmt.Errorf("%s must be a port number", variable)
	}
	return net.JoinHostPort("127.0.0.1", strconv.FormatUint(port, 10)), nil
}

// Main runs a stack until it fails or a signal stops it.
func Main(name string, run func(context.Context) error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		os.Exit(1)
	}
}
