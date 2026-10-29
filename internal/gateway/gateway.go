// Package gateway is the on-demand path from an agent to Olist.
//
// The local replica is read first, and when an agent asks for something the
// replica does not have, the gateway reads it from Olist, hands it back,
// and saves it afterwards. It has three rules.
//
//  1. Agents come first. Reads use the account's on-demand budget, which
//     background sync cannot touch, and a rate limit is reported to the
//     agent at once instead of being waited out.
//  2. Agents never wait for the database. Records are saved from a bounded
//     queue after the answer is ready; a full queue drops the write.
//  3. Nothing here lets an agent widen its access. The caller has already
//     checked the token's account grant, and every read is scoped to that
//     account's own Olist credentials.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/mcpserver"
	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
	"github.com/su3h7am/olist-mcp/internal/syncstate"
)

// Reader is the on-demand Olist reader of one account.
type Reader interface {
	Get(ctx context.Context, path string, query url.Values) (json.RawMessage, error)
}

// Local is the account-scoped replica the gateway reads first. It reports
// whether the account holds the record; a miss is the normal cue to ask
// Olist. It is satisfied by *replicaread.Reader. Resource is the public
// name (products, customers, orders) and view is summary or full.
type Local interface {
	Record(ctx context.Context, account, resource, remoteID, view string) (replicaread.Row, bool, error)
}

// Saver persists one live detail fetch after the agent already has its
// answer. The caller builds it around replicaingest.SaveOnDemand.
// Resource is the public name (products, customers, orders).
type Saver interface {
	Save(ctx context.Context, account, resource, remoteID string, payload json.RawMessage, now time.Time) error
}

// Config wires a Gateway.
type Config struct {
	Local Local
	Saver Saver
	// Readers maps each configured account to its on-demand reader.
	Readers map[string]Reader
	Events  *syncstate.Registry
	// QueueSize bounds the write-behind queue; 0 means 1024.
	QueueSize int
	// Timeout bounds one agent request against Olist; 0 means 30 seconds.
	Timeout time.Duration
	Now     func() time.Time
}

// Gateway implements mcpserver.Gateway.
type Gateway struct {
	local   Local
	saver   Saver
	readers map[string]Reader
	events  *syncstate.Registry
	cache   *cache
	timeout time.Duration
	now     func() time.Time
}

var _ mcpserver.Gateway = (*Gateway)(nil)

// storedFor maps a resource to the name Olist documents for it. The gateway
// accepts both the public name (products) agents use and the stored name
// (produtos) the mirror layers use, so either caller keeps working.
var storedFor = map[string]string{
	"products":  "produtos",
	"customers": "contatos",
	"orders":    "pedidos",
	"produtos":  "produtos",
	"contatos":  "contatos",
	"pedidos":   "pedidos",
}

// publicFor maps a resource to the name the replica layers use.
var publicFor = map[string]string{
	"products":  "products",
	"customers": "customers",
	"orders":    "orders",
	"produtos":  "products",
	"contatos":  "customers",
	"pedidos":   "orders",
}

// storedName returns the Olist endpoint name for resource, or false for an
// unknown resource.
func storedName(resource string) (string, bool) {
	stored, ok := storedFor[resource]
	return stored, ok
}

// publicName returns the replica resource name, or false for unknown.
func publicName(resource string) (string, bool) {
	public, ok := publicFor[resource]
	return public, ok
}

// New starts the write-behind worker. Close it on shutdown.
func New(cfg Config) (*Gateway, error) {
	if cfg.Local == nil || cfg.Saver == nil || len(cfg.Readers) == 0 {
		return nil, errors.New("gateway needs a local replica, a saver and at least one account reader")
	}
	if cfg.Events == nil {
		cfg.Events = syncstate.New(nil, nil)
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 1024
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Gateway{
		local: cfg.Local, saver: cfg.Saver, readers: cfg.Readers, events: cfg.Events,
		cache:   newCache(cfg.Saver, cfg.Events, cfg.QueueSize),
		timeout: cfg.Timeout, now: cfg.Now,
	}, nil
}

// Close drains the write-behind queue, waiting at most until ctx ends.
func (g *Gateway) Close(ctx context.Context) error { return g.cache.close(ctx) }

// Record implements mcpserver.Gateway.
func (g *Gateway) Record(ctx context.Context, account, resource, id string, refresh bool) (mcpserver.RecordResult, error) {
	started := g.now()
	numeric, err := parseID(id)
	if err != nil {
		return mcpserver.RecordResult{}, mcpserver.ErrNotFound
	}
	public, ok := publicName(resource)
	if !ok {
		return mcpserver.RecordResult{}, errors.New("unsupported resource")
	}
	if !refresh {
		row, found, err := g.local.Record(ctx, account, public, numeric, "full")
		if err == nil && found {
			g.events.Demand(account, syncstate.DemandMirrorHit, resource, "", g.now().Sub(started))
			return localResult(row, g.now().UTC()), nil
		}
		// A miss is the normal cue to ask Olist. A broken replica must not
		// stop an agent either, so any read error falls through to the live
		// path.
		if err != nil {
			g.events.Demand(account, syncstate.DemandError, resource, "replica read failed: "+err.Error(), 0)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	res, err := g.fetch(ctx, account, resource, numeric)
	if err != nil {
		return mcpserver.RecordResult{}, g.fail(account, resource, err)
	}
	g.events.Demand(account, syncstate.DemandLiveFetch, resource, "", g.now().Sub(started))
	return res, nil
}

// localResult turns a replica row into the record agents see. The full view
// carries the stored columns, which is also what a later refresh compares
// against.
func localResult(row replicaread.Row, now time.Time) mcpserver.RecordResult {
	raw, err := json.Marshal(row.Fields)
	if err != nil {
		raw = json.RawMessage(`{}`)
	}
	observed := now
	if parsed, err := time.Parse(time.RFC3339, row.ObservedAt); err == nil {
		observed = parsed
	}
	return mcpserver.RecordResult{ID: row.RemoteID, Payload: raw, ObservedAt: observed, Source: mcpserver.SourceMirror}
}

// fetch reads one record's detail from Olist and queues it for the replica.
func (g *Gateway) fetch(ctx context.Context, account, resource, id string) (mcpserver.RecordResult, error) {
	stored, ok := storedName(resource)
	if !ok {
		return mcpserver.RecordResult{}, errors.New("unsupported resource")
	}
	public, ok := publicName(resource)
	if !ok {
		return mcpserver.RecordResult{}, errors.New("unsupported resource")
	}
	reader, ok := g.readers[account]
	if !ok {
		return mcpserver.RecordResult{}, fmt.Errorf("no Olist reader for account %q", account)
	}
	raw, err := reader.Get(ctx, "/"+stored+"/"+id, nil)
	if err != nil {
		return mcpserver.RecordResult{}, err
	}
	got, err := idOf(raw)
	if err != nil || got != id {
		return mcpserver.RecordResult{}, errors.New("olist returned a record with a different ID than requested")
	}
	now := g.now().UTC()
	// Saved after the answer is ready: enqueue never blocks.
	g.cache.enqueue(savedRecord{Account: account, Resource: public, RemoteID: id, Payload: raw, ObservedAt: now})
	return mcpserver.RecordResult{ID: id, Payload: raw, ObservedAt: now, Source: mcpserver.SourceOlist}, nil
}

// fail turns an Olist or transport error into the error agents see, and counts
// it. Raw errors never leave this package.
func (g *Gateway) fail(account, resource string, err error) error {
	if wait, ok := olist.RetryAfter(err); ok {
		out := &mcpserver.RateLimitedError{RetryAfter: wait}
		g.events.Demand(account, syncstate.DemandRateLimit, resource, out.Error(), 0)
		return out
	}
	var he *olist.HTTPError
	switch {
	case errors.As(err, &he) && he.StatusCode == http.StatusNotFound:
		return mcpserver.ErrNotFound
	case errors.As(err, &he) && (he.StatusCode == http.StatusUnauthorized || he.StatusCode == http.StatusForbidden):
		g.events.Demand(account, syncstate.DemandError, resource, err.Error(), 0)
		return mcpserver.ErrNotConnected
	// The token manager reports a missing or unrefreshable token in words only.
	case strings.Contains(err.Error(), "requires reauthorization"):
		g.events.Demand(account, syncstate.DemandError, resource, "account requires reauthorization", 0)
		return mcpserver.ErrNotConnected
	case errors.Is(err, context.DeadlineExceeded):
		g.events.Demand(account, syncstate.DemandError, resource, "olist request timed out", 0)
		return errors.New("Olist did not answer in time; try again")
	case errors.Is(err, context.Canceled):
		return err
	}
	g.events.Demand(account, syncstate.DemandError, resource, err.Error(), 0)
	return errors.New("Olist could not be reached or answered with an error")
}

// parseID accepts only positive integers: the ID becomes part of a URL path.
func parseID(id string) (string, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
	if err != nil || n <= 0 {
		return "", errors.New("invalid id")
	}
	return strconv.FormatInt(n, 10), nil
}

// idOf extracts the integer "id" from an Olist JSON object.
func idOf(raw json.RawMessage) (string, error) {
	var v struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(raw, &v); err != nil || len(v.ID) == 0 || v.ID[0] == '"' {
		return "", errors.New("missing id")
	}
	return parseID(string(v.ID))
}
