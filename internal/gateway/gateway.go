// Package gateway assembles the serving process: it connects the proxy to the
// storage and the OAuth manager and puts them behind the two listeners of
// internal/server. It holds no behavior of its own, so that the command and the
// integration tests run the same gateway.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/server"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	// writeMargin is the time to write an answer after the proxy used all the
	// time of a request.
	writeMargin = 10 * time.Second
)

// Dependencies are the open resources of the gateway.
type Dependencies struct {
	// Pool is the database of the Store. The readiness check uses it.
	Pool   *pgxpool.Pool
	Store  *storage.Store
	Logger *slog.Logger
}

// Gateway is a gateway with open sockets, ready to serve.
type Gateway struct {
	api, callback *server.Listener
	logger        *slog.Logger
	manager       *oauth.Manager
}

// New builds the gateway and opens its listeners. Serve it, or close it.
func New(c config.Config, d Dependencies) (*Gateway, error) {
	if d.Pool == nil || d.Store == nil || d.Logger == nil {
		return nil, errors.New("gateway: Pool, Store and Logger are required")
	}
	if c.ServiceTokenFile == "" {
		return nil, errors.New("GATEWAY_SERVICE_TOKEN_FILE is required")
	}
	service, err := bearer("GATEWAY_SERVICE_TOKEN_FILE", c.ServiceTokenFile)
	if err != nil {
		return nil, err
	}
	var scrape *server.Bearer
	if c.MetricsTokenFile != "" {
		if scrape, err = bearer("GATEWAY_METRICS_TOKEN_FILE", c.MetricsTokenFile); err != nil {
			return nil, err
		}
	}
	callbackURL, err := url.Parse(c.RedirectURL)
	if err != nil {
		return nil, errors.New("GATEWAY_REDIRECT_URL is not a URL")
	}

	client, err := olist.New(olist.Config{BaseURL: c.APIURL, Timeout: c.Proxy.UpstreamTimeout, MaxResponseBytes: c.Proxy.MaxResponseBytes})
	if err != nil {
		return nil, err
	}
	budgets, err := ratelimit.NewRegistry(c.Proxy.Budget)
	if err != nil {
		return nil, err
	}
	metrics := telemetry.NewRegistry()
	refreshes := metrics.NewCounter("gateway_token_refresh_total", "Token refresh outcomes.", "account", "result")
	manager := NewManager(d.Store, c, d.Logger, func(account string, result oauth.RefreshResult) {
		refreshes.Add(1, account, string(result))
	})
	reads, err := proxy.New(proxy.Options{
		Accounts: accountLookup{d.Store},
		Tokens:   tokenSource{manager},
		Client:   client,
		Budgets:  budgets,
		Retry:    c.Proxy.Retry,
		Timeout:  c.Proxy.RequestTimeout,
		Report:   server.Report,
	})
	if err != nil {
		return nil, err
	}

	observer := server.NewObserver(d.Logger, metrics)
	metrics.Register(server.AccountMetrics(d.Logger, d.Store.List,
		func(accountID string) ratelimit.Stats { return budgets.For(accountID).Stats() }))
	api, err := server.NewAPI(observer, server.API{
		Proxy:   reads,
		Service: service,
		Scrape:  scrape,
		Metrics: metrics,
		Ready:   d.Pool.Ping,
	})
	if err != nil {
		return nil, err
	}
	callback := server.NewCallback(observer, callbackURL.Path, http.HandlerFunc(manager.Callback))

	g := &Gateway{logger: d.Logger, manager: manager}
	if g.api, err = server.Listen(d.Logger, "api", c.ListenAddr, api, c.Proxy.RequestTimeout+writeMargin); err != nil {
		return nil, err
	}
	if g.callback, err = server.Listen(d.Logger, "callback", c.CallbackListenAddr, callback, oauth.ClientTimeout*time.Duration(c.Refresh.Retry.Attempts+2)+c.Refresh.Retry.MaxDelay*time.Duration(c.Refresh.Retry.Attempts-1)+writeMargin); err != nil {
		return nil, errors.Join(err, g.api.Close())
	}
	return g, nil
}

// bearer reads the credential of callers from the file of a variable.
func bearer(variable, path string) (*server.Bearer, error) {
	token, err := config.ReadSecretFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", variable, err)
	}
	b, err := server.NewBearer(token)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", variable, err)
	}
	return b, nil
}

// APIAddr returns the address of the internal listener.
func (g *Gateway) APIAddr() net.Addr { return g.api.Addr() }

// CallbackAddr returns the address of the callback listener.
func (g *Gateway) CallbackAddr() net.Addr { return g.callback.Addr() }

// Serve serves both listeners until ctx ends or one of them fails, and then
// stops them gracefully (see server.Serve).
func (g *Gateway) Serve(ctx context.Context) error {
	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); g.manager.RunRefreshLoop(loopCtx) }()
	err := server.Serve(ctx, g.logger, g.api, g.callback)
	cancel()
	<-done
	return err
}

// Close closes the sockets of a gateway that was never served.
func (g *Gateway) Close() error { return errors.Join(g.api.Close(), g.callback.Close()) }

// Manager returns the gateway's authorization manager.
func (g *Gateway) Manager() *oauth.Manager { return g.manager }

// NewManager creates an authorization manager from gateway settings.
func NewManager(store *storage.Store, c config.Config, logger *slog.Logger, hook func(string, oauth.RefreshResult)) *oauth.Manager {
	return oauth.New(store, oauth.Config{
		AuthorizationURL: c.AuthorizationURL,
		TokenURL:         c.TokenURL,
		APIURL:           c.APIURL,
		RedirectURL:      c.RedirectURL,
		StateTTL:         c.StateTTL,
		PKCE:             c.PKCE,
		Refresh:          c.Refresh,
		Logger:           logger,
		OnRefresh:        hook,
	})
}
