package server

import (
	"net/http"
	"net/netip"
	"strings"
)

// stripForwardingHeaders extracts CF-Connecting-IP for request logging and
// removes Forwarded, X-Forwarded-*, and CF-* headers before the request
// reaches the proxy (D0042).
func stripForwardingHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ip := parseClientIP(r.Header.Get("CF-Connecting-IP")); ip != "" {
			recordClientIP(r.Context(), ip)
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

func parseClientIP(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return ""
	}
	return addr.Unmap().String()
}
