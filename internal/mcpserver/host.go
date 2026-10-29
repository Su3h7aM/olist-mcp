package mcpserver

import (
	"net"
	"strings"
)

// isLoopbackHost reports whether a host names this machine only.
func isLoopbackHost(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
