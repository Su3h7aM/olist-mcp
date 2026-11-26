package main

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
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/gateway"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	demoUsername   = "operator"
	demoPassphrase = "local-demo-passphrase"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "Dashboard demo:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	address, err := loopback("GATEWAY_DEMO_PORT")
	if err != nil {
		return err
	}
	database, err := loopback("GATEWAY_DEMO_DB_PORT")
	if err != nil {
		return err
	}
	publicURL := "http://" + address
	provider := newProvider(publicURL + "/oauth/callback")
	defer provider.Close()
	for name, value := range map[string]string{
		"GATEWAY_DATABASE_URL": "postgres://postgres@" + database + "/olist_dashboard_demo?sslmode=disable",
		"GATEWAY_PUBLIC_URL":   publicURL, "GATEWAY_CALLBACK_LISTEN_ADDR": address,
		"GATEWAY_LISTEN_ADDR": "127.0.0.1:0", "GATEWAY_AUTHORIZATION_URL": provider.consentURL(),
		"GATEWAY_API_URL": provider.URL, "GATEWAY_TOKEN_URL": provider.URL + "/token",
		"GATEWAY_ENCRYPTION_KEYS": "demo:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	} {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	settings, err := config.Load()
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(startup, settings.DatabaseURL)
	if err != nil {
		return fmt.Errorf("the demo database URL is invalid")
	}
	defer pool.Close()
	store := storage.New(pool, settings.EncryptionKeys)
	if err := storage.Migrate(startup, pool); err != nil {
		return err
	}
	if err := seed(startup, store); err != nil {
		return err
	}
	instance, err := gateway.New(settings, gateway.Dependencies{Pool: pool, Store: store, Logger: telemetry.NewLogger(os.Stderr, slog.LevelInfo)})
	if err != nil {
		return err
	}
	fmt.Printf("Dashboard: %s\nTest username: %s\nTest password: %s\n", publicURL, demoUsername, demoPassphrase)
	return instance.Serve(ctx)
}

func loopback(name string) (string, error) {
	value, err := strconv.ParseUint(os.Getenv(name), 10, 16)
	if err != nil || value == 0 {
		return "", fmt.Errorf("%s must be a port number", name)
	}
	return net.JoinHostPort("127.0.0.1", strconv.FormatUint(value, 10)), nil
}

func seed(ctx context.Context, store *storage.Store) error {
	if err := admin.NewUsers(store).Create(ctx, demoUsername, []byte(demoPassphrase)); err != nil {
		return err
	}
	for _, example := range []struct {
		slug, name string
		status     accounts.Status
		failure    accounts.Failure
		// edited saves new credentials after the authorization, so the
		// account shows them as not verified yet.
		edited bool
	}{
		{"central", "Central Warehouse", accounts.StatusActive, "", false},
		{"east", "East Depot", accounts.StatusActive, "", true},
		{"north", "North Outlet", accounts.StatusPendingAuthorization, "", false},
		{"north_annex", "North Outlet", accounts.StatusPendingAuthorization, "", false},
		{"riverside", "Riverside Store", accounts.StatusReauthorizationRequired, "", false},
		{"south", "South Outlet", accounts.StatusDisabled, "", false},
		{"west", "West Kiosk", accounts.StatusPendingAuthorization, accounts.FailureClient, false},
	} {
		clientID := "review-" + example.slug
		account, err := store.Add(ctx, example.slug, example.name, clientID, []byte(demoClientSecret))
		if err != nil {
			return err
		}
		if example.failure != "" {
			if err := store.RecordAuthorizationFailure(ctx, account.ID, example.failure, storage.AuditEvent{}); err != nil {
				return err
			}
		}
		switch example.status {
		case accounts.StatusDisabled:
			if err := store.Disable(ctx, account.Slug); err != nil {
				return err
			}
		case accounts.StatusActive, accounts.StatusReauthorizationRequired:
			now := time.Now()
			accessExpiry, refreshExpiry := now.Add(4*time.Hour), now.Add(24*time.Hour)
			if example.status == accounts.StatusReauthorizationRequired {
				accessExpiry, refreshExpiry = now.Add(-time.Hour), now.Add(-time.Minute)
			}
			tokens := storage.Tokens{Access: accessToken(clientID), Refresh: refreshToken(clientID), AccessExpiry: accessExpiry, RefreshExpiry: &refreshExpiry, ObtainedAt: now}
			if err := store.SaveTokens(ctx, account.ID, []byte(companyIdentity(clientID)), tokens); err != nil {
				return err
			}
			if example.status == accounts.StatusReauthorizationRequired {
				state, err := store.TokenState(ctx, account.ID)
				if err != nil {
					return err
				}
				if _, err := store.RequireReauthorization(ctx, storage.TokenRef{AccountID: account.ID, Version: state.Version}); err != nil {
					return err
				}
			}
		}
		if example.edited {
			if err := store.UpdateClientCredentials(ctx, account.Slug, clientID, nil, storage.AuditEvent{}); err != nil {
				return err
			}
		}
	}
	return nil
}
