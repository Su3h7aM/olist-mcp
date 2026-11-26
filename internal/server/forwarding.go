package server

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// stripForwardingHeaders extracts CF-Connecting-IP for request logging and
// removes Forwarded, X-Forwarded-*, and CF-* headers before the request
// reaches the proxy (D0042).
func stripForwardingHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ip := forwardedClientIP(r); ip.IsValid() {
			recordClientIP(r.Context(), ip.String())
		}
		r = r.Clone(r.Context())
		for name := range r.Header {
			lower := strings.ToLower(name)
			if lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "cf-") {
				delete(r.Header, name)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func forwardedClientIP(r *http.Request) netip.Addr {
	ip, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("CF-Connecting-IP")))
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}
	}
	return ip.Unmap()
}

// WebClientIP reads Cloudflare's client IP when the web request came from loopback.
func WebClientIP(r *http.Request) netip.Addr {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer, _ := netip.ParseAddr(host)
	peer = peer.Unmap()
	if peer.IsLoopback() {
		if address := forwardedClientIP(r); address.IsValid() {
			return address
		}
	}
	return peer.WithZone("")
}
