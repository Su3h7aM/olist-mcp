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

// refusedHeaders carry credentials or change the target of a request. Headers
// that start with forwardedPrefix are also refused.
var refusedHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie", "Forwarded"}

const forwardedPrefix = "X-Forwarded-"

// target is a caller request that passed the checks.
type target struct {
	slug string
	// route is the matched template of the allowlist.
	route string
	// read is the upstream request without its token.
	read olist.Request
}

// parseRequest checks a caller request. It uses no state of any account. The
// route of the result is set as soon as a route matched, also when a later
// check fails.
func parseRequest(r *http.Request) (t target, f *failure) {
	refuse := func(f failure) (target, *failure) { return target{route: t.route}, &f }

	if r.Method != http.MethodGet {
		return refuse(errMethodNotAllowed)
	}
	if r.URL.Scheme != "" || r.URL.Host != "" || r.URL.Opaque != "" {
		return refuse(errAbsoluteURL)
	}
	for name := range r.Header {
		if slices.Contains(refusedHeaders, name) || strings.HasPrefix(name, forwardedPrefix) {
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
	if accounts.ValidateSlug(slug) != nil {
		return refuse(errNoAccount)
	}
	if !validQuery(r.URL.RawQuery) {
		return refuse(errQuery)
	}

	header := make(http.Header)
	for _, name := range forwardedRequestHeaders {
		if values := r.Header.Values(name); len(values) > 0 {
			header[name] = values
		}
	}
	t.slug = slug
	t.read = olist.Request{Path: path, RawQuery: r.URL.RawQuery, Header: header}
	return t, nil
}

// validQuery accepts a well-formed query string with no access token in it
// (RFC 6750 allows a token there). The string goes to Olist unchanged.
func validQuery(raw string) bool {
	values, err := url.ParseQuery(raw)
	return err == nil && !values.Has("access_token") && !strings.Contains(raw, "#")
}
