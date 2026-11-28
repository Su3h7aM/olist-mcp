// Package demo runs a real Gateway against the fake Olist and a throwaway
// database, for the local stacks. Its keys and secrets are fictional.
package demo

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/gateway"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
	"github.com/Su3h7aM/olist-mcp/tests/mockolist"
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
	Olist     *mockolist.Server
	Store     *storage.Store
	PublicURL string

	settings config.Config
	pool     *pgxpool.Pool
}

// Open sets the Gateway settings in the environment of the process, starts the
// fake Olist and migrates the database.
func Open(ctx context.Context, o Options) (_ *Env, err error) {
	e := &Env{PublicURL: "http://" + o.WebAddr}
	e.Olist = mockolist.New(e.PublicURL + "/oauth/callback")
	defer func() {
		if err != nil {
			e.Close()
		}
	}()
	for name, value := range map[string]string{
		"GATEWAY_DATABASE_URL": "postgres://postgres@" + o.DatabaseAddr + "/" + o.DatabaseName + "?sslmode=disable",
		"GATEWAY_PUBLIC_URL":   e.PublicURL, "GATEWAY_CALLBACK_LISTEN_ADDR": o.WebAddr,
		"GATEWAY_LISTEN_ADDR": o.APIAddr, "GATEWAY_AUTHORIZATION_URL": e.Olist.ConsentURL(),
		"GATEWAY_API_URL": e.Olist.URL, "GATEWAY_TOKEN_URL": e.Olist.TokenURL(),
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
	e.Olist.Close()
}

// Gateway opens the listeners of a Gateway that logs to standard error.
func (e *Env) Gateway() (*gateway.Gateway, error) {
	return gateway.New(e.settings, gateway.Dependencies{Pool: e.pool, Store: e.Store, Logger: telemetry.NewLogger(os.Stderr, slog.LevelInfo)})
}

// AddAccount registers an account with the client credentials that the fake
// Olist accepts. The account is not authorized yet.
func (e *Env) AddAccount(ctx context.Context, slug, name, clientID string) (accounts.Account, error) {
	return e.Store.Add(ctx, slug, name, clientID, []byte(mockolist.ClientSecret))
}

// Authorize stores the tokens that the fake Olist issues to the client, as a
// successful consent does.
func (e *Env) Authorize(ctx context.Context, accountID, clientID string, accessExpiry, refreshExpiry time.Time) error {
	return e.Store.SaveTokens(ctx, accountID, []byte(mockolist.CompanyIdentity(clientID)), storage.Tokens{
		Access: mockolist.AccessToken(clientID), Refresh: mockolist.RefreshToken(clientID),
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
