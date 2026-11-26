package proxy

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
)

// PathPrefix is the path that the handler serves: PathPrefix{slug}/{route}.
const PathPrefix = "/v1/accounts/"

// forwardedRequestHeaders are the only caller headers that go to Olist.
var forwardedRequestHeaders = []string{"Accept"}

// refusedHeaders carry credentials that must not reach the proxy. Forwarding
// headers (Forwarded, X-Forwarded-*, CF-*) are removed by the server layer
// (D0042) and are never forwarded to Olist.
var refusedHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie"}

// target is a caller request that passed the checks.
type target struct {
	slug string
	// route is the matched template of the allowlist.
	route string
	// operationID is the catalog operation ID of the matched route.
	operationID string
	// method is the HTTP method of the matched catalog operation.
	method string
	// read is the upstream request without its token.
	read olist.Request
}

// parseRequest checks a caller request. It uses no state of any account. The
// route of the result is set as soon as a route matched, also when a later
// check fails.
func parseRequest(r *http.Request) (t target, f *failure) {
	refuse := func(f failure) (target, *failure) {
		return target{route: t.route, operationID: t.operationID, method: t.method, slug: t.slug}, &f
	}

	if r.Method != http.MethodGet {
		return refuse(errMethodNotAllowed)
	}
	if r.URL.Scheme != "" || r.URL.Host != "" || r.URL.Opaque != "" {
		return refuse(errAbsoluteURL)
	}
	for name := range r.Header {
		if slices.Contains(refusedHeaders, name) {
			return refuse(errCallerHeader)
		}
	}

	// The escaped path keeps encoded slashes and dots visible to the checks.
	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), PathPrefix)
	if !ok {
		return refuse(errRouteNotAllowed)
	}
	slug, path, _ := strings.Cut(rest, "/")
	path = "/" + path
	op, ok := catalog.Find(r.Method, path)
	if !ok || !op.JSON {
		return refuse(errRouteNotAllowed)
	}
	t.route = op.Path
	t.operationID = op.ID
	t.method = op.Method
	if accounts.ValidateSlug(slug) != nil {
		return refuse(errNoAccount)
	}
	t.slug = slug
	if !validQuery(op, r.URL.RawQuery) {
		return refuse(errQuery)
	}

	header := make(http.Header)
	for _, name := range forwardedRequestHeaders {
		if values := r.Header.Values(name); len(values) > 0 {
			header[name] = values
		}
	}
	t.read = olist.Request{Path: path, RawQuery: r.URL.RawQuery, Header: header}
	return t, nil
}

// validQuery accepts a well-formed query string whose parameters all belong to
// op, respect array vs scalar multiplicity, and pass Parameter.Valid. It also
// rejects fragments and access_token (RFC 6750).
func validQuery(op catalog.Operation, raw string) bool {
	if strings.Contains(raw, "#") {
		return false
	}
	values, err := url.ParseQuery(raw)
	if err != nil || values.Has("access_token") {
		return false
	}
	for name, vals := range values {
		param, ok := op.QueryParameter(name)
		if !ok {
			return false
		}
		if !param.Array && len(vals) > 1 {
			return false
		}
		for _, v := range vals {
			if !param.Valid(v) {
				return false
			}
		}
	}
	return true
}
