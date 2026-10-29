// Package runtime composes the per-account Olist pieces: configuration, OAuth
// token management, rate-limited API clients, the relational replica and sync
// sync jobs, plus the owner-protected connection handlers. It mounts no
// listener and implements no MCP OAuth.
package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/admin"
	"github.com/su3h7am/olist-mcp/internal/config"
	"github.com/su3h7am/olist-mcp/internal/oauthstate"
	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/olistauth"
	"github.com/su3h7am/olist-mcp/internal/ratelimit"
	"github.com/su3h7am/olist-mcp/internal/replica"
	"github.com/su3h7am/olist-mcp/internal/replicasync"
	"github.com/su3h7am/olist-mcp/internal/syncstate"
	"github.com/su3h7am/olist-mcp/internal/tokenstore"
	"golang.org/x/oauth2"
)

const (
	// CallbackPath is the one redirect URI shared by every account (decision 3).
	CallbackPath = "/oauth/olist/callback"
	// defaultAuthURL and defaultTokenURL are the Keycloak endpoints recorded in
	// ARCHITECTURE.md. They are not verified against a live provider here.
	defaultAuthURL  = "https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/auth"
	defaultTokenURL = "https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/token"
	stateTTL        = 10 * time.Minute
	stateCapacity   = 1000
)

// Options are the injected dependencies. Only Config, OwnerAuth, TokenKey and
// DataDir-derived paths are required; the rest have defaults. Tests inject the
// provider endpoints and the secret reader.
type Options struct {
	Config *config.Config
	// OwnerAuth authenticates the owner for the admin handlers. Required.
	OwnerAuth admin.Owner
	// TokenKey encrypts stored Olist tokens. It must be 32 bytes and come from
	// outside the database.
	TokenKey []byte
	// OAuthAuthURL and OAuthTokenURL override the Keycloak endpoints. The auth
	// URL must be https. The token URL must be https or loopback http.
	OAuthAuthURL  string
	OAuthTokenURL string
	// APIBaseURL overrides the Olist API base. Default olist.BaseURL.
	APIBaseURL string
	// ReadSecret loads a client secret file. Default os.ReadFile.
	ReadSecret func(path string) ([]byte, error)
	// Events receives what sync and agent reads are doing. Nil gets a registry
	// that discards its log lines, which keeps tests quiet.
	Events *syncstate.Registry
}

type account struct {
	syncSlot chan struct{}
	id       string
	oauth    oauth2.Config
	tokens   *olistauth.Manager
	// limiter is the account's shared read budget: the background reader and
	// the on-demand reader spend the same window, which Olist reports in its
	// X-RateLimit headers.
	limiter *ratelimit.Limiter
	reader  *olist.LimitedReader
	// onDemand is the agent-facing reader. It shares the account's limiter with
	// reader, so it always has its reserved share of the budget.
	onDemand *olist.LimitedReader
}

// Runtime holds the composed services. Close releases all three databases.
type Runtime struct {
	replica  *sql.DB
	tokens   *tokenstore.Store
	states   *oauthstate.Registry
	admin    *admin.Handler
	accounts map[string]*account
	order    []string
	// authOrigin is the origin of the provider's authorization endpoint.
	authOrigin string
	events     *syncstate.Registry
}

// New opens the replica and token databases under the configured data directory
// and builds each configured account. It reads each client secret file once.
// It does not contact Olist or the provider.
func New(ctx context.Context, opts Options) (*Runtime, error) {
	if opts.Config == nil {
		return nil, errors.New("configuration required")
	}
	if err := errors.Join(opts.Config.ValidateMirror()...); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	if opts.OwnerAuth == nil {
		return nil, errors.New("owner authentication required")
	}
	dataDir := opts.Config.DataDir
	if !filepath.IsAbs(dataDir) {
		return nil, errors.New("data directory must be absolute")
	}
	authURL := opts.OAuthAuthURL
	if authURL == "" {
		authURL = defaultAuthURL
	}
	tokenURL := opts.OAuthTokenURL
	if tokenURL == "" {
		tokenURL = defaultTokenURL
	}
	if err := checkEndpoint(authURL, false); err != nil {
		return nil, fmt.Errorf("authorization endpoint: %w", err)
	}
	if err := checkEndpoint(tokenURL, true); err != nil {
		return nil, fmt.Errorf("token endpoint: %w", err)
	}
	apiBase := opts.APIBaseURL
	if apiBase == "" {
		apiBase = olist.BaseURL
	}
	readSecret := opts.ReadSecret
	if readSecret == nil {
		readSecret = os.ReadFile
	}

	tokens, err := tokenstore.Open(filepath.Join(dataDir, "control.db"), opts.TokenKey)
	if err != nil {
		return nil, fmt.Errorf("open token store: %w", err)
	}
	replicaDB, err := replica.Open(ctx, filepath.Join(dataDir, "replica.db"))
	if err != nil {
		tokens.Close()
		return nil, fmt.Errorf("open replica: %w", err)
	}
	events := opts.Events
	if events == nil {
		events = syncstate.New(nil, nil)
	}
	rt := &Runtime{replica: replicaDB, tokens: tokens, accounts: map[string]*account{}, authOrigin: originOf(authURL), events: events}
	if err := rt.build(ctx, opts, authURL, tokenURL, apiBase, readSecret); err != nil {
		rt.Close()
		return nil, err
	}
	states, err := oauthstate.New(stateTTL, stateCapacity)
	if err != nil {
		rt.Close()
		return nil, err
	}
	rt.states = states
	h, err := admin.New(opts.OwnerAuth, rt.oauthConfig, states, tokens)
	if err != nil {
		rt.Close()
		return nil, err
	}
	rt.admin = h
	return rt, nil
}

func (rt *Runtime) build(ctx context.Context, opts Options, authURL, tokenURL, apiBase string, readSecret func(string) ([]byte, error)) error {
	redirect := strings.TrimRight(opts.Config.PublicURL, "/") + CallbackPath
	for _, a := range opts.Config.Accounts {
		raw, err := readSecret(a.ClientSecretFile)
		if err != nil {
			// The path is configuration, not a secret. The file contents never appear here.
			return fmt.Errorf("account %s: cannot read client secret file", a.ID)
		}
		secret := strings.TrimSpace(string(raw))
		if secret == "" {
			return fmt.Errorf("account %s: client secret file is empty", a.ID)
		}
		oc := oauth2.Config{
			ClientID:     a.ClientID,
			ClientSecret: secret,
			RedirectURL:  redirect,
			Endpoint: oauth2.Endpoint{
				AuthURL:   authURL,
				TokenURL:  tokenURL,
				AuthStyle: oauth2.AuthStyleInParams,
			},
		}
		manager, err := olistauth.New(a.ID, oc, rt.tokens)
		if err != nil {
			return fmt.Errorf("account %s: %w", a.ID, err)
		}
		limiter, err := ratelimit.New(a.ReadsPerMinute, a.RateLimitPercentDay, a.RateLimitPercentNight, ratelimit.WithOnLimitLearned(limitLogger(a.ID)))
		if err != nil {
			return fmt.Errorf("account %s: %w", a.ID, err)
		}
		client, err := olist.NewClient(apiBase, manager.AccessToken)
		if err != nil {
			return fmt.Errorf("account %s: %w", a.ID, err)
		}
		// Every response, success or error, reports the account's quota for
		// the shared window, including use by other apps on the account.
		client.OnQuota(func(q olist.Quota) {
			limiter.Observe(q.Limit, q.Remaining, q.ResetSeconds, q.At)
		})
		reader, err := olist.NewLimitedReader(client, limiter, false)
		if err != nil {
			return fmt.Errorf("account %s: %w", a.ID, err)
		}
		onDemand, err := olist.NewLimitedReader(client, limiter, true)
		if err != nil {
			return fmt.Errorf("account %s: %w", a.ID, err)
		}
		reader.OnThrottle(func(wait time.Duration) { rt.ev().BackgroundThrottled(a.ID, wait) })
		// The replica carries its own accounts stand-in (see replica.Open)
		// so the composite foreign keys resolve during the backfill.
		if _, err := rt.replica.ExecContext(ctx, `INSERT INTO accounts(id) VALUES(?) ON CONFLICT(id) DO NOTHING`, a.ID); err != nil {
			return fmt.Errorf("account %s: %w", a.ID, err)
		}
		rt.accounts[a.ID] = &account{id: a.ID, oauth: oc, tokens: manager, limiter: limiter, reader: reader, onDemand: onDemand, syncSlot: make(chan struct{}, 1)}
		rt.order = append(rt.order, a.ID)
	}
	if len(rt.accounts) == 0 {
		return errors.New("at least one account is required")
	}
	return nil
}

// limitLogger reports the quota Olist advertises for one account: one line
// per learned limit, with only the numbers from X-RateLimit-Limit. It never
// logs tokens or header contents beyond those numbers.
func limitLogger(account string) func(int) {
	return func(limit int) {
		log.Printf("olist rate limit for account %s: %d requests per minute (from X-RateLimit-Limit)", account, limit)
	}
}

// oauthConfig selects the OAuth configuration for a configured account.
// Unknown accounts are refused, so the admin handlers cannot start a flow for them.
func (rt *Runtime) oauthConfig(id string) (oauth2.Config, bool) {
	a, ok := rt.accounts[id]
	if !ok {
		return oauth2.Config{}, false
	}
	return a.oauth, true
}

// checkEndpoint requires https, or loopback http when allowLoopbackHTTP is set.
func checkEndpoint(raw string, allowLoopbackHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must be an absolute URL without user information, query or fragment")
	}
	if u.Scheme == "https" {
		return nil
	}
	host := u.Hostname()
	if allowLoopbackHTTP && u.Scheme == "http" && (host == "127.0.0.1" || host == "localhost" || host == "::1") {
		return nil
	}
	return errors.New("must use https")
}

// Connected reports whether the account has stored credentials the sync can use.
// A missing token, an interrupted refresh and an unknown account all read as not
// connected, because each needs the owner to approve the account again.
func (rt *Runtime) Connected(ctx context.Context, accountID string) bool {
	if _, ok := rt.accounts[accountID]; !ok {
		return false
	}
	_, err := rt.tokens.Get(ctx, accountID)
	return err == nil
}

// AuthorizationOrigin returns scheme://host of the provider's authorization
// endpoint, which is where the Connect flow sends the owner's browser.
func (rt *Runtime) AuthorizationOrigin() string { return rt.authOrigin }

// originOf returns scheme://host[:port] of a validated absolute URL.
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// Accounts lists the configured account IDs in configuration order.
func (rt *Runtime) Accounts() []string {
	return append([]string(nil), rt.order...)
}

// Admin returns the owner-protected connection handlers. Mount them behind
// authentication only; this package does not mount them.
func (rt *Runtime) Admin() *admin.Handler {
	return rt.admin
}

// Replica returns the relational replica database, for read-only inspection
// by callers.
func (rt *Runtime) Replica() *sql.DB {
	return rt.replica
}

// SyncOnce runs one account's replica backfill in stage order and returns
// the joined errors. A failed endpoint does not stop the others. Unknown
// accounts are refused.
//
// Sync is background work. It takes the account's sync slot and the
// background share of the read budget only; it never takes the agent's share.
func (rt *Runtime) SyncOnce(ctx context.Context, accountID string) error {
	a, ok := rt.accounts[accountID]
	if !ok {
		return fmt.Errorf("unknown account %q", accountID)
	}
	select {
	case a.syncSlot <- struct{}{}:
		defer func() { <-a.syncSlot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	engine, err := replicasync.NewEngine(rt.replica, accountID, a.reader, time.Now)
	if err != nil {
		return err
	}
	// engine.Run sorts its input by stage, then top-level before children,
	// then name, so this concatenation is already in run order. Runtime
	// drives one endpoint at a time instead of a single engine.Run call so
	// every pass has PassStarted and PassFinished events with its endpoint
	// name; the engine cannot report per-endpoint progress on its own.
	var endpoints []replicasync.Endpoint
	endpoints = append(endpoints, replicasync.Stage0Endpoints()...)
	endpoints = append(endpoints, replicasync.Stage1Endpoints()...)
	endpoints = append(endpoints, replicasync.Stage2Endpoints()...)
	endpoints = append(endpoints, replicasync.ChildrenEndpoints()...)
	names := make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		names = append(names, endpoint.Name)
	}
	rt.ev().CycleStarted(accountID, names)
	var errs []error
	for _, endpoint := range endpoints {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		rt.ev().PassStarted(accountID, endpoint.Name, syncstate.KindFull, time.Time{})
		err := engine.RunEndpoint(ctx, endpoint)
		rt.ev().PassFinished(accountID, endpoint.Name, syncstate.Progress{}, err)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", endpoint.Name, err))
			// Without authorization every later request fails the same way, so the
			// cycle stops here instead of waiting out each endpoint in turn.
			if errors.Is(err, olistauth.ErrReauthorization) {
				break
			}
		}
	}
	rt.ev().CycleFinished(accountID)
	return errors.Join(errs...)
}

// Close releases all three databases.
func (rt *Runtime) Close() error {
	var errs []error
	if rt.tokens != nil {
		errs = append(errs, rt.tokens.Close())
	}
	if rt.replica != nil {
		errs = append(errs, rt.replica.Close())
	}
	return errors.Join(errs...)
}

// discardEvents serves runtimes built without a registry, such as in tests.
var discardEvents = syncstate.New(nil, nil)

// ev returns the sync and agent event registry, never nil.
func (rt *Runtime) ev() *syncstate.Registry {
	if rt.events == nil {
		return discardEvents
	}
	return rt.events
}

// Events returns the registry the dashboard and logs read.
func (rt *Runtime) Events() *syncstate.Registry { return rt.ev() }

// OnDemandReader returns the agent-facing Olist reader for one account. It
// never sleeps out a rate limit, so an agent gets an answer or a wait time.
func (rt *Runtime) OnDemandReader(accountID string) (*olist.LimitedReader, bool) {
	a, ok := rt.accounts[accountID]
	if !ok || a.onDemand == nil {
		return nil, false
	}
	return a.onDemand, true
}
