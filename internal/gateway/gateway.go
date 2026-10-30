// Package gateway reads the replica first and synchronously persists live detail fetches.
package gateway

import (
	"context"
	"database/sql"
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
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
)

// Reader is the on-demand Olist reader of one account.
type Reader interface {
	Get(ctx context.Context, path string, query url.Values) (json.RawMessage, error)
}

// Local is the account-scoped replica the gateway reads first. It reports
// whether the account holds the record; a miss is the normal cue to ask
// Olist. It is satisfied by *replicaread.Reader. Resource is the public
// name (produtos, contatos, pedidos) and view is summary or full.
type Local interface {
	Record(ctx context.Context, account, resource, remoteID string, expand bool) (replicaread.Row, bool, error)
}

// Route describes a detail endpoint and its replica writer.
type Route struct {
	Public       string
	PathTemplate string
	IDField      string
	Write        func(context.Context, *sql.DB, string, json.RawMessage, time.Time) (replicaingest.Result, error)
}

const saveTimeout = 10 * time.Second

// Config wires a Gateway.
type Config struct {
	Reader *sql.DB
	Writer *sql.DB
	Routes []Route
	// Readers maps each configured account to its on-demand reader.
	Readers map[string]Reader
	// Timeout bounds one agent request against Olist; 0 means 30 seconds.
	Timeout time.Duration
	Now     func() time.Time
}

// Gateway implements mcpserver.Gateway.
type Gateway struct {
	writer  *sql.DB
	routes  map[string]Route
	local   Local
	readers map[string]Reader
	timeout time.Duration
	now     func() time.Time
}

var _ mcpserver.Gateway = (*Gateway)(nil)

// storedName validates the public endpoint path name.
func storedName(resource string) (string, bool) {
	_, endpoint, ok := mcpserver.DetailResource(resource)
	return strings.TrimPrefix(endpoint.Path, "/"), ok
}

func publicName(resource string) (string, bool) {
	name, _, ok := mcpserver.DetailResource(resource)
	return name, ok
}

// New constructs a gateway over separate replica read and write pools.
func New(cfg Config) (*Gateway, error) {
	if cfg.Reader == nil || cfg.Writer == nil || len(cfg.Readers) == 0 {
		return nil, errors.New("gateway needs a local replica, a saver and at least one account reader")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	local := replicaread.New(cfg.Reader, nil)
	routes := make(map[string]Route)
	for _, route := range cfg.Routes {
		routes[route.Public] = route
	}
	for name, endpoint := range mcpserver.DetailResources {
		if _, ok := routes[name]; !ok {
			routes[name] = Route{Public: name, PathTemplate: endpoint.Detail.PathTemplate, IDField: endpoint.Detail.IDField, Write: endpoint.Detail.Write}
		}
	}
	return &Gateway{
		writer: cfg.Writer, routes: routes,
		local: local, readers: cfg.Readers,
		timeout: cfg.Timeout, now: cfg.Now,
	}, nil
}

// Close releases gateway resources.
func (g *Gateway) Close(ctx context.Context) error { return nil }

// Record implements mcpserver.Gateway.
func (g *Gateway) Record(ctx context.Context, account, resource, id string) (mcpserver.RecordResult, error) {
	if _, ok := g.readers[account]; !ok {
		return mcpserver.RecordResult{}, mcpserver.ErrNotConnected
	}
	numeric, err := parseID(id)
	if err != nil {
		return mcpserver.RecordResult{}, mcpserver.ErrNotFound
	}
	public, ok := publicName(resource)
	if !ok {
		return mcpserver.RecordResult{}, errors.New("unsupported resource")
	}
	row, found, err := g.local.Record(ctx, account, public, numeric, false)
	if err == nil && found {
		return localResult(row, g.now().UTC()), nil
	}
	// A miss is the normal cue to ask Olist. A broken replica must not
	// stop an agent either, so any read error falls through to the live
	// path.
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	res, err := g.fetch(ctx, account, resource, numeric)
	if err != nil {
		return mcpserver.RecordResult{}, g.fail(account, resource, err)
	}
	return res, nil
}

// FetchRecord fetches and saves one missing referenced record.
func (g *Gateway) FetchRecord(ctx context.Context, account, resource, remoteID string) (bool, error) {
	id, err := parseID(remoteID)
	if err != nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	result, err := g.fetch(ctx, account, resource, id)
	if err != nil {
		err = g.fail(account, resource, err)
		if errors.Is(err, mcpserver.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if result.ReplicaSaved == nil || !*result.ReplicaSaved {
		return false, errors.New("replica write failed")
	}
	return true, nil
}

// localResult turns a replica row into the record agents see. The full view
// carries the stored columns.
func localResult(row replicaread.Row, now time.Time) mcpserver.RecordResult {
	raw, err := json.Marshal(row.Fields)
	if err != nil {
		raw = json.RawMessage(`{}`)
	}
	observed := now
	if parsed, err := time.Parse(time.RFC3339, row.ObservedAt); err == nil {
		observed = parsed
	}
	return mcpserver.RecordResult{ID: row.RemoteID, Payload: raw, ObservedAt: observed, Source: mcpserver.SourceReplica}
}

// fetch reads one record from Olist and saves it before returning.
func (g *Gateway) fetch(ctx context.Context, account, resource, id string) (mcpserver.RecordResult, error) {
	_, ok := storedName(resource)
	if !ok {
		return mcpserver.RecordResult{}, errors.New("unsupported resource: no detail endpoint")
	}
	public, ok := publicName(resource)
	if !ok {
		return mcpserver.RecordResult{}, errors.New("unsupported resource")
	}
	reader, ok := g.readers[account]
	if !ok {
		return mcpserver.RecordResult{}, fmt.Errorf("no Olist reader for account %q", account)
	}
	route, ok := g.routes[public]
	if !ok {
		return mcpserver.RecordResult{}, errors.New("unsupported resource: no detail endpoint")
	}
	raw, err := reader.Get(ctx, strings.ReplaceAll(route.PathTemplate, "{id}", id), nil)
	if err != nil {
		return mcpserver.RecordResult{}, err
	}
	got, err := idOf(raw)
	if err != nil || got != id {
		return mcpserver.RecordResult{}, errors.New("olist returned a record with a different ID than requested")
	}
	now := g.now().UTC()
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()
	var saveErr error
	if g.writer != nil && route.Write != nil {
		_, saveErr = route.Write(saveCtx, g.writer, account, raw, now)
	} else {
		saveErr = errors.New("writer unavailable")
	}
	saved := saveErr == nil
	result := mcpserver.RecordResult{ID: id, Payload: raw, ObservedAt: now, Source: mcpserver.SourceOlist, ReplicaSaved: &saved}
	if saveErr != nil {
		result.ReplicaSaveError = "write_failed"
		if errors.Is(saveErr, context.DeadlineExceeded) {
			result.ReplicaSaveError = "timeout"
		}
	}
	return result, nil
}

// fail turns an Olist or transport error into the error agents see, and counts
// it. Raw errors never leave this package.
func (g *Gateway) fail(account, resource string, err error) error {
	if wait, ok := olist.RetryAfter(err); ok {
		out := &mcpserver.RateLimitedError{RetryAfter: wait}
		return out
	}
	var he *olist.HTTPError
	switch {
	case errors.As(err, &he) && he.StatusCode == http.StatusNotFound:
		return mcpserver.ErrNotFound
	case errors.As(err, &he) && (he.StatusCode == http.StatusUnauthorized || he.StatusCode == http.StatusForbidden):
		return mcpserver.ErrNotConnected
	// The token manager reports a missing or unrefreshable token in words only.
	case strings.Contains(err.Error(), "requires reauthorization"):
		return mcpserver.ErrNotConnected
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("Olist did not answer in time; try again")
	case errors.Is(err, context.Canceled):
		return err
	}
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
