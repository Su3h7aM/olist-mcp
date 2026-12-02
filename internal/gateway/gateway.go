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
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/mcp"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/server"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
	"github.com/Su3h7aM/olist-mcp/internal/web"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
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
	accessLog     *server.AccessLogger
	replicaSync   *replicaWorker
}

// New builds the gateway and opens its listeners. Serve it, or close it.
func New(c config.Config, d Dependencies) (*Gateway, error) {
	if d.Pool == nil || d.Store == nil || d.Logger == nil {
		return nil, errors.New("gateway: Pool, Store and Logger are required")
	}
	var scrape *server.Bearer
	var err error
	if c.MetricsToken != "" {
		if scrape, err = server.NewBearer(c.MetricsToken); err != nil {
			return nil, fmt.Errorf("GATEWAY_METRICS_TOKEN: %w", err)
		}
	}
	callbackURL, err := url.Parse(c.RedirectURL())
	if err != nil {
		return nil, errors.New("GATEWAY_PUBLIC_URL cannot form a callback URL")
	}

	client, err := olist.New(olist.Config{BaseURL: c.APIURL, Timeout: c.Proxy.UpstreamTimeout, MaxResponseBytes: c.Proxy.MaxResponseBytes})
	if err != nil {
		return nil, err
	}
	budgets, err := ratelimit.NewRegistry(c.Proxy.Budget)
	if err != nil {
		return nil, err
	}
	if err := loadBudgetSchedules(d.Store, budgets); err != nil {
		return nil, err
	}
	metrics := telemetry.NewRegistry()
	refreshes := metrics.NewCounter("gateway_token_refresh_total", "Token refresh outcomes.", "account", "result")
	manager := NewManager(d.Store, c, d.Logger, func(account string, result oauth.RefreshResult) {
		refreshes.Add(1, account, string(result))
	})
	observer := server.NewObserver(d.Logger, metrics)
	reads, err := proxy.New(proxy.Options{
		Accounts:          accountLookup{d.Store},
		Tokens:            tokenSource{manager},
		Client:            client,
		Budgets:           budgets,
		CredentialLimits:  ratelimit.NewCredentialLimiter(nil),
		ReplicaReader:     query.NewMirror(d.Pool),
		ReplicaRecorder:   replicasync.NewReadThrough(d.Pool),
		ReplicaReadFailed: observer.ReplicaReadFailed,
		WriteLog:          writes.NewLog(d.Pool),
		Retry:             c.Proxy.Retry,
		Timeout:           c.Proxy.RequestTimeout,
		Report:            server.Report,
	})
	if err != nil {
		return nil, err
	}

	accessLog := server.NewAccessLogger(accessLogStore{d.Store}, metrics, d.Logger, server.AccessLogConfig{
		Retention: c.AccessLogRetention,
	})
	metrics.Register(server.AccountMetrics(d.Logger, d.Store.List,
		func(accountID string) ratelimit.Stats { return budgets.For(accountID).Stats() }))
	startup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	typedReader, err := query.NewTypedReader(startup, d.Pool)
	if err != nil {
		return nil, fmt.Errorf("initialize MCP read model: %w", err)
	}
	demand := func(ctx context.Context, account string, resource replica.Resource) (time.Duration, error) {
		return replicasync.RequestList(ctx, d.Pool, account, resource, time.Now)
	}
	demandWindows := func(ctx context.Context, account string, resource replica.Resource, windows []replica.Window) (time.Duration, error) {
		return replicasync.RequestWindows(ctx, d.Pool, account, resource, windows, time.Now)
	}
	demandCollection := func(ctx context.Context, account string, child replica.Resource, parentID int64) (time.Duration, error) {
		return replicasync.RequestCollection(ctx, d.Pool, account, child, parentID, time.Now)
	}
	agent, err := mcp.New(mcp.TypedRead{Reader: typedReader, Loader: reads, Demand: demand, DemandWindows: demandWindows, DemandCollection: demandCollection}, accountLookup{d.Store}, reads, reads, c.MCPOrigin)
	if err != nil {
		return nil, err
	}
	api, err := server.NewAPI(observer, server.API{
		Proxy:       reads,
		MCP:         agent,
		Credentials: credentialAuth{d.Store},
		Scrape:      scrape,
		Metrics:     metrics,
		Ready:       d.Pool.Ping,
		AccessLog:   accessLog,
	})
	if err != nil {
		return nil, err
	}
	consentURL, err := url.Parse(c.AuthorizationURL)
	if err != nil {
		return nil, errors.New("GATEWAY_AUTHORIZATION_URL is invalid")
	}
	// Closed when the web listener stops, to end the live views.
	stopping := make(chan struct{})
	dashboard := web.New(web.Options{
		Base:          strings.TrimSuffix(callbackURL.Path, "/oauth/callback"),
		ConsentOrigin: consentURL.Scheme + "://" + consentURL.Host,
		Secure:        callbackURL.Scheme == "https",
		StateTTL:      c.StateTTL,
		Users:         admin.NewUsers(d.Store),
		Accounts:      admin.NewAccounts(&budgetAccountStore{Store: d.Store, budgets: budgets}, manager),
		Credentials:   admin.NewCredentials(d.Store),
		Activity:      admin.NewActivity(d.Store, budgets),
		Sync:          admin.NewSync(d.Store),
		Stopping:      stopping,
	})
	callback := server.NewWeb(observer, callbackURL.EscapedPath(), dashboard, dashboard)

	worker, err := newReplicaWorker(d.Pool, d.Store, d.Logger, reads.FetchForSync)
	if err != nil {
		return nil, err
	}
	g := &Gateway{logger: d.Logger, manager: manager, accessLog: accessLog, replicaSync: worker}
	if g.api, err = server.Listen(d.Logger, "api", c.ListenAddr, api, c.Proxy.RequestTimeout+writeMargin); err != nil {
		return nil, err
	}
	if g.callback, err = server.Listen(d.Logger, "callback", c.CallbackListenAddr, callback, oauth.ClientTimeout*time.Duration(c.Refresh.Retry.Attempts+2)+c.Refresh.Retry.MaxDelay*time.Duration(c.Refresh.Retry.Attempts-1)+writeMargin); err != nil {
		return nil, errors.Join(err, g.api.Close())
	}
	g.callback.OnStop(func() { close(stopping) })
	return g, nil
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
	replicaDone := make(chan struct{})
	go func() { defer close(replicaDone); g.replicaSync.run(loopCtx) }()
	accessCtx, stopAccess := context.WithCancel(context.Background())
	accessDone := make(chan struct{})
	go func() { defer close(accessDone); g.accessLog.Run(accessCtx) }()
	err := server.Serve(ctx, g.logger, g.api, g.callback)
	cancel()
	<-done
	<-replicaDone
	stopAccess()
	<-accessDone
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
		RedirectURL:      c.RedirectURL(),
		StateTTL:         c.StateTTL,
		PKCE:             c.PKCE,
		Refresh:          c.Refresh,
		Logger:           logger,
		OnRefresh:        hook,
	})
}
