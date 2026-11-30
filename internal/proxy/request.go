package proxy

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

const PathPrefix = "/v1/"

// forwardedRequestHeaders are the only caller headers that go to Olist.
var forwardedRequestHeaders = []string{"Accept"}

// refusedHeaders carry credentials that must not reach the proxy. Forwarding
// headers (Forwarded, X-Forwarded-*, CF-*) are removed by the server layer
// (D0042) and are never forwarded to Olist.
var refusedHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie"}

// target holds the matched route and parsed request data.
type target struct {
	malformedQuery bool
	op             catalog.Operation
	accounts       []string
	parameters     url.Values
	read           olist.Request
}

func (t target) authorizationRequest() policy.Request {
	return policy.Request{
		OperationID: t.op.ID, Accounts: t.accounts, Parameters: t.parameters,
		MalformedParameters: t.malformedQuery,
	}
}

// parseRequest checks a caller request. It uses no state of any account. The
// route of the result is set as soon as a route matched, also when a later
// check fails.
func parseRequest(r *http.Request) (t target, f *failure) {
	refuse := func(f failure) (target, *failure) {
		return t, &f
	}

	if r.URL.Scheme != "" || r.URL.Host != "" || r.URL.Opaque != "" {
		return refuse(errAbsoluteURL)
	}
	for name := range r.Header {
		if slices.Contains(refusedHeaders, http.CanonicalHeaderKey(name)) {
			return refuse(errCallerHeader)
		}
	}

	// The escaped path keeps encoded slashes and dots visible to the checks.
	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), PathPrefix)
	if !ok {
		return refuse(errRouteNotAllowed)
	}
	path := "/" + rest
	op, ok := catalog.Find(r.Method, path)
	if !ok && r.Method != http.MethodGet {
		return refuse(errMethodNotAllowed)
	}
	if !ok || r.Method == http.MethodGet && !op.MirrorRead() {
		return refuse(errRouteNotAllowed)
	}
	t.op = op
	values, err := url.ParseQuery(r.URL.RawQuery)
	t.malformedQuery = err != nil || strings.Contains(r.URL.RawQuery, "#") || len(values["contas"]) > 1
	if values.Has("contas") {
		t.accounts = strings.Split(values.Get("contas"), ",")
		values.Del("contas")
	}
	t.parameters = values

	header := make(http.Header)
	for _, name := range forwardedRequestHeaders {
		if values := r.Header.Values(name); len(values) > 0 {
			header[name] = values
		}
	}
	t.read = olist.Request{Path: path, Header: header}
	return t, nil
}
