// Package server is the HTTP surface of the gateway: the routes of its two
// listeners, the authentication of callers, the log and the metrics of each
// request, and the life of the servers (D0038, D0041, D0042, D0046).
//
// It holds no policy of Olist. The proxy and the OAuth callback come in as
// handlers.
package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

// Paths of the internal API, beside the proxy.
const (
	healthPath  = "/healthz"
	readyPath   = "/readyz"
	metricsPath = "/metrics"
	mcpPath     = "/mcp"
)

// Route labels of the requests that match no route of the allowlist.
const (
	unmatchedRoute = "unmatched"
	callbackRoute  = "oauth_callback"
	dashboardRoute = "dashboard"
)

// API holds the parts of the internal listener.
type API struct {
	// Proxy serves proxy.PathPrefix. Give Report to it as its report
	// function.
	Proxy http.Handler
	MCP   http.Handler
	// Credentials authenticates caller bearer tokens by SHA-256 hash (D0041).
	Credentials Authenticator
	// Scrape is the credential of the metrics. Nil means that the metrics are
	// not served.
	Scrape *Bearer
	// Metrics answers a scrape. It is required with Scrape.
	Metrics http.Handler
	// Ready reports whether the database answers.
	Ready Check
	// AccessLog receives one entry per API proxy request (D0046). Optional.
	AccessLog *AccessLogger
}

// NewAPI returns the handler of the internal listener: the proxy behind
// forwarding-header stripping and credential authentication, the health routes,
// and the metrics.
func NewAPI(observer *Observer, api API) (http.Handler, error) {
	if observer == nil || api.Proxy == nil || api.Credentials == nil || api.Ready == nil {
		return nil, errors.New("server: an observer, Proxy, Credentials and Ready are required")
	}
	if api.Scrape != nil && api.Metrics == nil {
		return nil, errors.New("server: Metrics is required with Scrape")
	}
	reads := observer.observe(proxyRoute, api.AccessLog, stripForwardingHeaders(requireCredential(api.Credentials, api.Proxy)))
	var mcp http.Handler
	if api.MCP != nil {
		mcp = observer.observe(route{name: mcpPath}, api.AccessLog, stripForwardingHeaders(requireCredential(api.Credentials, api.MCP)))
	}
	probes := map[string]http.Handler{
		healthPath: observer.observe(probeRoute(healthPath), nil, getOnly(http.HandlerFunc(healthy))),
		readyPath:  observer.observe(probeRoute(readyPath), nil, getOnly(ready(api.Ready))),
	}
	if api.Scrape != nil {
		probes[metricsPath] = observer.observe(probeRoute(metricsPath), nil, getOnly(requireBearer(api.Scrape, api.Metrics)))
	}
	// No http.ServeMux here: it redirects a path with dot segments to the
	// cleaned path, which can name another account. The proxy gets each path as
	// the caller sent it, refuses what is not an allowed route, and answers
	// other methods with its own typed error.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.EscapedPath(), proxy.PathPrefix) {
			reads.ServeHTTP(w, r)
		} else if r.URL.EscapedPath() == mcpPath && mcp != nil {
			mcp.ServeHTTP(w, r)
		} else if probe, ok := probes[r.URL.EscapedPath()]; ok {
			probe.ServeHTTP(w, r)
		} else {
			w.Header().Set("Cache-Control", "no-store")
			proxy.WriteRouteNotAllowed(w)
		}
	}), nil
}

// getOnly refuses the methods that change something.
func getOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// NewCallback returns the handler of the callback listener. It serves the
// callback path only.
func NewCallback(observer *Observer, path string, callback http.Handler) http.Handler {
	return NewWeb(observer, path, callback, nil)
}

func NewWeb(observer *Observer, path string, callback, dashboard http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(path, observer.observe(route{name: callbackRoute}, nil, callback))
	if dashboard != nil {
		mux.Handle("/", observer.observe(route{name: dashboardRoute}, nil, dashboard))
	}
	return mux
}
