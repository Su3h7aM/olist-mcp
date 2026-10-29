package main

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// browserPaths are the pages a person opens in a browser. They depend on state
// that belongs to one origin: the owner's session cookie, the origin check and
// the redirect URI Olist sends the browser back to. The MCP endpoint and the
// token endpoints are called by programs, so they are left alone.
var browserPaths = []string{"/admin", "/oauth/authorize", "/oauth/olist/callback"}

// canonicalLoopbackHost keeps a same-machine deployment on one host name.
//
// localhost and 127.0.0.1 reach the same server but are different origins to a
// browser. Sign in on one and the session cookie is not sent to the other, a
// form-action policy that says 'self' blocks the redirect from one to the other,
// and Olist returns the browser to whichever name public_url spells. Rather than
// leave that to the person typing the address, send a browser GET that arrives
// on another loopback name to the one public_url uses.
//
// It does nothing for an https or non-loopback public_url, where the host is a
// real name and a request for another one is not this server's to rewrite.
func canonicalLoopbackHost(next http.Handler, publicURL string) http.Handler {
	canonical, err := url.Parse(publicURL)
	if err != nil || canonical.Scheme != "http" || !isLoopbackName(canonical.Hostname()) {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			isBrowserPath(r.URL.Path) &&
			!strings.EqualFold(r.Host, canonical.Host) &&
			isLoopbackName(hostOnly(r.Host)) {
			target := *canonical
			target.Path = r.URL.Path
			target.RawPath = r.URL.RawPath
			target.RawQuery = r.URL.RawQuery
			// A temporary redirect, so changing public_url later is not undone by
			// a browser that remembered the old one.
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, target.String(), http.StatusTemporaryRedirect)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isBrowserPath reports whether path is a page opened by a person.
func isBrowserPath(path string) bool {
	for _, prefix := range browserPaths {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// hostOnly strips the port from a Host header value.
func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.Trim(host, "[]")
}

// isLoopbackName reports whether a host names this machine only.
func isLoopbackName(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
