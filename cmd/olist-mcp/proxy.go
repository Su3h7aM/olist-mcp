package main

import (
	"net"
	"net/http"
	"strings"
)

// trustForwarded rewrites RemoteAddr from X-Forwarded-For, but only when the
// request actually arrived from the configured proxy network. The header is
// otherwise left untouched and ignored, so a client cannot choose its own
// address for throttling or audit purposes.
//
// The leftmost address is the origin only when the chain is entirely ours; with
// a single trusted proxy the rightmost entry is the client. This daemon is
// documented for one proxy hop (a tunnel or reverse proxy), so the rightmost
// entry is used and the chain is not walked further.
func trustForwarded(next http.Handler, cidr string) http.Handler {
	var network *net.IPNet
	if parsed, _, err := net.ParseCIDR(strings.TrimSpace(cidr)); err == nil {
		_, network, _ = net.ParseCIDR(strings.TrimSpace(cidr))
		_ = parsed
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if network == nil || !fromProxy(r.RemoteAddr, network) {
			next.ServeHTTP(w, r)
			return
		}
		forwarded := r.Header.Get("X-Forwarded-For")
		if forwarded == "" {
			next.ServeHTTP(w, r)
			return
		}
		parts := strings.Split(forwarded, ",")
		client := strings.TrimSpace(parts[len(parts)-1])
		if net.ParseIP(client) == nil {
			next.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.RemoteAddr = net.JoinHostPort(client, "0")
		next.ServeHTTP(w, r2)
	})
}

// fromProxy reports whether remoteAddr belongs to the trusted proxy network.
func fromProxy(remoteAddr string, network *net.IPNet) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && network.Contains(ip)
}
