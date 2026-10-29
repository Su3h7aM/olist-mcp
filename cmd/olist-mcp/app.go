package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/su3h7am/olist-mcp/internal/adminpage"
	"github.com/su3h7am/olist-mcp/internal/authrequests"
	"github.com/su3h7am/olist-mcp/internal/clientregistration"
	"github.com/su3h7am/olist-mcp/internal/clientregistry"
	"github.com/su3h7am/olist-mcp/internal/config"
	"github.com/su3h7am/olist-mcp/internal/gateway"
	"github.com/su3h7am/olist-mcp/internal/grants"
	"github.com/su3h7am/olist-mcp/internal/mcpauth"
	"github.com/su3h7am/olist-mcp/internal/mcpserver"
	"github.com/su3h7am/olist-mcp/internal/owner"
	"github.com/su3h7am/olist-mcp/internal/refreshtokens"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
	"github.com/su3h7am/olist-mcp/internal/runtime"
	"github.com/su3h7am/olist-mcp/internal/syncstate"
)

// tokenKeyBytes is the AES/XChaCha key size the token store requires.
const tokenKeyBytes = 32

// app owns every long-lived dependency of the daemon and the HTTP routing.
type app struct {
	cfg      *config.Config
	runtime  *runtime.Runtime
	owner    *owner.Manager
	sessions *owner.Sessions
	control  *sql.DB
	mux      *http.ServeMux
	workers  sync.WaitGroup
	// kicks wakes an account's sync loop. A connection sends on it so the new
	// credentials are used at once instead of at the next timer tick.
	kicks map[string]chan struct{}
	// events is what sync and agent reads report to; the dashboard and the
	// periodic status line read it.
	events  *syncstate.Registry
	gateway *gateway.Gateway
	// local reads the relational replica for the owner pages and agent reads.
	local *replicaread.Reader
}

// newApp builds every dependency, then the routing. It performs no network I/O
// beyond opening databases, so a configuration error surfaces before listening.
func newApp(ctx context.Context, cfg *config.Config) (*app, error) {
	return newAppWith(ctx, cfg, nil)
}

// newAppWith is newApp with a hook to adjust the runtime options. The daemon
// passes nil; tests use it to point the Olist endpoints at a local fake, so the
// whole connect flow can be exercised without the real provider.
func newAppWith(ctx context.Context, cfg *config.Config, tune func(*runtime.Options)) (*app, error) {
	key, err := readTokenKey(cfg.TokenKeyFile)
	if err != nil {
		return nil, err
	}
	ownerManager, err := owner.New(owner.Config{
		PasswordHash: cfg.OwnerPasswordHash,
		PublicOrigin: cfg.PublicURL,
	})
	if err != nil {
		return nil, err
	}
	a := &app{cfg: cfg, owner: ownerManager, mux: http.NewServeMux()}

	// The control database holds OAuth clients, requests, grants, refresh tokens
	// and owner sessions. Olist credentials live in their own file, opened by the
	// runtime, so no SQL tool can reach either.
	control, err := sql.Open("sqlite", dataPath(cfg, "oauth.db"))
	if err != nil {
		return nil, fmt.Errorf("open control database: %w", err)
	}
	control.SetMaxOpenConns(1)
	for _, pragma := range []string{"PRAGMA foreign_keys=ON", "PRAGMA journal_mode=WAL"} {
		if _, err = control.ExecContext(ctx, pragma); err != nil {
			control.Close()
			return nil, fmt.Errorf("configure control database: %w", err)
		}
	}
	a.control = control

	fail := func(e error) (*app, error) {
		a.Close()
		return nil, e
	}

	a.sessions, err = owner.OpenSessions(ctx, control)
	if err != nil {
		return fail(fmt.Errorf("owner sessions: %w", err))
	}
	requests, err := authrequests.Open(ctx, control)
	if err != nil {
		return fail(fmt.Errorf("authorization requests: %w", err))
	}
	refreshes, err := refreshtokens.Open(ctx, control)
	if err != nil {
		return fail(fmt.Errorf("refresh tokens: %w", err))
	}
	registry, err := clientregistry.Open(ctx, dataPath(cfg, "clients.db"))
	if err != nil {
		return fail(fmt.Errorf("client registry: %w", err))
	}
	storedGrants, err := grants.Open(ctx, control, strings.TrimRight(cfg.PublicURL, "/")+"/mcp")
	if err != nil {
		return fail(fmt.Errorf("access grants: %w", err))
	}

	options := runtime.Options{
		Config:    cfg,
		OwnerAuth: ownerManager.Owner,
		TokenKey:  key,
		Events:    syncstate.New(slog.New(slog.NewTextHandler(log.Writer(), nil)), nil),
	}
	if tune != nil {
		tune(&options)
	}
	a.runtime, err = runtime.New(ctx, options)
	if err != nil {
		return fail(err)
	}
	a.events = a.runtime.Events()
	a.local, err = replicaread.New(a.runtime.Replica())
	if err != nil {
		return fail(err)
	}
	// Agent reads go through the gateway: mirror first, then Olist on the
	// on-demand budget, saved to the mirror after the answer is sent.
	readers := map[string]gateway.Reader{}
	for _, id := range a.runtime.Accounts() {
		reader, ok := a.runtime.OnDemandReader(id)
		if !ok {
			return fail(fmt.Errorf("account %s has no on-demand reader", id))
		}
		readers[id] = reader
	}
	a.gateway, err = gateway.New(gateway.Config{Local: a.local, Saver: replicaSaver{database: a.runtime.Replica()}, Readers: readers, Events: a.events})
	if err != nil {
		return fail(err)
	}

	// One wake-up channel per account. Buffered by one so a connection that lands
	// while a cycle is running is remembered, and a burst collapses into one.
	a.kicks = make(map[string]chan struct{}, len(a.runtime.Accounts()))
	for _, id := range a.runtime.Accounts() {
		a.kicks[id] = make(chan struct{}, 1)
	}
	a.runtime.Admin().OnConnected(a.kick)

	authServer, err := mcpauth.New(mcpauth.Config{
		PublicURL: cfg.PublicURL,
		Clients:   registry,
		Requests:  requests,
		Grants:    storedGrants,
		Refresh:   refreshes,
		Accounts:  a.runtime.Accounts,
	})
	if err != nil {
		return fail(err)
	}
	registration, err := clientregistration.New(clientregistration.Config{Registry: registry})
	if err != nil {
		return fail(err)
	}

	// The verifier is wrapped so a failing lookup can never surface as anything
	// but an invalid token, which keeps the response free of store details.
	verifier := func(ctx context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
		info, err := storedGrants.Verify(ctx, token, r)
		if err != nil {
			return nil, auth.ErrInvalidToken
		}
		return info, nil
	}
	mcpHandler, metadataHandler, err := mcpserver.ProtectedGateway(cfg.PublicURL, verifier, a.local, a.gateway)
	if err != nil {
		return fail(err)
	}

	accounts, err := adminpage.New(adminpage.Config{
		Owner:         ownerManager,
		Connect:       a.runtime.Admin(),
		ConnectOrigin: a.runtime.AuthorizationOrigin(),
		Accounts: func(ctx context.Context) ([]adminpage.Account, error) {
			return a.accountPages(ctx)
		},
	})
	if err != nil {
		return fail(err)
	}
	consent, err := adminpage.NewConsent(adminpage.ConsentConfig{
		Owner:    ownerManager,
		Approver: consentAdapter{store: requests, client: registry},
		Accounts: func(ctx context.Context) ([]adminpage.Account, error) {
			return a.accountPages(ctx)
		},
	})
	if err != nil {
		return fail(err)
	}

	mux := a.mux
	authServer.Register(mux, ownerManager.Owner)
	mux.Handle("/oauth/register", registration)
	mux.Handle("/mcp", mcpHandler)
	mux.Handle("/.well-known/oauth-protected-resource/mcp/", metadataHandler)
	// Olist redirects the owner's browser here after approving an account. The
	// handler authenticates the owner itself and consumes the single-use state,
	// so it must be reached on the same host name the owner signed in on.
	mux.HandleFunc(runtime.CallbackPath, a.runtime.Admin().Callback)
	mux.Handle("/admin/consent", consent)
	mux.Handle("/admin/", accounts)
	mux.Handle("/admin", accounts)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	return a, nil
}

// Handler returns the top-level handler with the access log and, when
// configured, forwarded-header trust applied.
func (a *app) Handler() http.Handler {
	var h http.Handler = a.mux
	// A same-machine deployment must be browsed on the host name public_url
	// spells: the session cookie, the origin check and the redirect URI Olist
	// returns to all belong to that one origin.
	h = canonicalLoopbackHost(h, a.cfg.PublicURL)
	if a.cfg.TrustProxyHeaders {
		h = trustForwarded(h, a.cfg.TrustedProxyCIDR)
	}
	return securityHeaders(h)
}

// StartSync runs one sync loop per account. Each loop is independent, so one
// account's failures or rate limits never delay another's.
func (a *app) StartSync(ctx context.Context) {
	interval := time.Duration(a.cfg.SyncIntervalMinutes) * time.Minute
	a.workers.Add(1)
	go a.statusLoop(ctx, statusEvery)
	for _, id := range a.runtime.Accounts() {
		a.workers.Add(1)
		go a.syncLoop(ctx, id, interval)
	}
}

// syncLoop syncs one account, then waits for the interval or a connection,
// whichever comes first. The interval starts after a cycle ends, so cycles never
// overlap, and SyncOnce serializes the account against any other caller.
func (a *app) syncLoop(ctx context.Context, account string, interval time.Duration) {
	defer a.workers.Done()
	kick := a.kicks[account]
	for {
		started := time.Now()
		err := a.runtime.SyncOnce(ctx, account)
		next := time.Now().Add(interval)
		a.events.SetNextRun(account, next)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			logf("sync %s failed after %s: %s", account, time.Since(started).Round(time.Second), oneLine(err))
		default:
			logf("sync %s complete after %s", account, time.Since(started).Round(time.Second))
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-kick:
			timer.Stop()
			logf("sync %s: starting now, the account was just connected", account)
		case <-timer.C:
		}
	}
}

// kick wakes an account's sync loop without blocking. A wake-up already pending
// is enough, so a second one is dropped.
func (a *app) kick(account string) {
	select {
	case a.kicks[account] <- struct{}{}:
	default:
	}
}

// oneLine flattens a joined error so a log entry stays on one line.
func oneLine(err error) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(err.Error(), "\n", "; ")), " ")
}

// Close stops the sync workers and releases every database.
func (a *app) Close() {
	a.workers.Wait()
	// Let queued agent writes reach the mirror before it closes, but never wait
	// longer than five seconds for a stuck database.
	if a.gateway != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := a.gateway.Close(ctx); err != nil {
			logf("saving queued records: %v", err)
		}
		cancel()
	}
	if a.runtime != nil {
		if err := a.runtime.Close(); err != nil {
			logf("closing runtime: %v", err)
		}
	}
	if a.control != nil {
		if err := a.control.Close(); err != nil {
			logf("closing control database: %v", err)
		}
	}
}

// accountPages reads the configured accounts and their coverage for the admin
// pages. Coverage is per account and resource, so a partly mirrored account is
// visible as partly mirrored.
func (a *app) accountPages(ctx context.Context) ([]adminpage.Account, error) {
	ids := a.runtime.Accounts()
	out := make([]adminpage.Account, 0, len(ids))
	for _, id := range ids {
		out = append(out, adminpage.Account{
			ID:          id,
			DisplayName: displayName(a.cfg, id),
			Coverage:    a.coverage(ctx, id),
			Connected:   a.runtime.Connected(ctx, id),
			Activity:    a.events.Snapshot(id),
		})
	}
	return out, nil
}

// replicaSaver writes records that agent reads fetched from Olist into the
// relational replica, so the next read of the same record is local.
type replicaSaver struct {
	database *sql.DB
}

// Save stores one record fetched on demand. It is the gateway's Saver.
func (saver replicaSaver) Save(ctx context.Context, account, resource, remoteID string, payload json.RawMessage, now time.Time) error {
	return replicaingest.SaveOnDemand(ctx, saver.database, account, resource, remoteID, payload, now)
}

// coverage reports the replica coverage of each public resource for one account.
func (a *app) coverage(ctx context.Context, account string) []adminpage.Coverage {
	var out []adminpage.Coverage
	for _, resource := range []string{"products", "customers", "orders"} {
		c, err := a.local.Coverage(ctx, account, resource)
		if err != nil {
			logf("coverage %s %s: %s", account, resource, oneLine(err))
			continue
		}
		out = append(out, adminpage.Coverage{Resource: resource, Coverage: c})
	}
	return out
}

func displayName(cfg *config.Config, id string) string {
	for _, acc := range cfg.Accounts {
		if acc.ID == id {
			return acc.DisplayName
		}
	}
	return id
}

// readTokenKey loads the 32-byte token encryption key from disk. Accepts either
// raw bytes or base64 text, so a key file can be produced by hand or by
// -generate-token-key.
func readTokenKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("cannot read token_key_file")
	}
	trimmed := strings.TrimSpace(string(raw))
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(decoded) == tokenKeyBytes {
		return decoded, nil
	}
	if len(trimmed) == tokenKeyBytes {
		return []byte(trimmed), nil
	}
	return nil, errors.New("token_key_file must hold 32 raw bytes or their base64 encoding")
}

// newTokenKey returns a random key and its base64 form.
func newTokenKey() ([]byte, string, error) {
	key := make([]byte, tokenKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, "", err
	}
	return key, base64.StdEncoding.EncodeToString(key), nil
}

// securityHeaders sets the headers every response carries. HSTS is included even
// though the daemon speaks plain HTTP behind a TLS-terminating proxy: browsers
// only honour it over TLS, so it is inert when it does not apply.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		next.ServeHTTP(w, r)
	})
}

// logf writes one line without ever including a request body, token or secret.
func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

// statusEvery is how often the terminal gets a one-line-per-account summary.
// Per-pass lines are logged as they happen; this shows the whole picture even
// when nothing changed, so a quiet daemon is visibly alive.
const statusEvery = 5 * time.Minute

// statusLoop writes the status summary on a fixed period until ctx ends.
func (a *app) statusLoop(ctx context.Context, every time.Duration) {
	defer a.workers.Done()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.logStatus()
		}
	}
}

// logStatus writes one summary line per account. It carries counts and states
// only: no record data and no credentials.
func (a *app) logStatus() {
	for _, id := range a.events.Accounts() {
		s := a.events.Snapshot(id)
		var parts []string
		for _, r := range s.Resources {
			part := r.Name + "=" + string(r.Phase)
			if r.Phase == syncstate.PhaseRunning {
				part += fmt.Sprintf("(%d records)", r.Progress.Records)
			}
			parts = append(parts, part)
		}
		logf("status %s: cycle=%d sync[%s] agents[mirror=%d live=%d search=%d errors=%d rate_limited=%d] cache[queued=%d saved=%d dropped=%d]",
			id, s.Cycle, strings.Join(parts, " "),
			s.Demand.MirrorHits, s.Demand.LiveFetches, s.Demand.LiveSearches, s.Demand.Errors, s.Demand.RateLimited,
			s.Cache.Queued, s.Cache.Written, s.Cache.Dropped)
	}
}
