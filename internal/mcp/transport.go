package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

const (
	maxRequestBytes = 16 << 10
	// Bound wire memory to twice the decoded limit, enough for typical escaping.
	// Escape-heavy bodies, such as repeated \u00XX, can still receive HTTP 413.
	maxEscapedBodyBytes = 2 * writes.MaxBodyBytes
)

func transport(service *sdk.Server, tools map[string]tool, publicOrigin string) (http.Handler, error) {
	var publicHost string
	if publicOrigin != "" {
		origin, err := url.Parse(publicOrigin)
		if err != nil || (origin.Scheme != "https" && origin.Scheme != "http") || origin.Hostname() == "" ||
			origin.User != nil || (origin.Path != "" && origin.Path != "/") || origin.ForceQuery || origin.RawQuery != "" || strings.Contains(publicOrigin, "#") {
			return nil, errors.New("GATEWAY_MCP_ORIGIN must be an HTTP origin")
		}
		publicHost = origin.Host
		publicOrigin = origin.Scheme + "://" + origin.Host
	}
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return service }, &sdk.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		DisableLocalhostProtection:   true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          maxRequestBytes + maxEscapedBodyBytes,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !allowedOrigin(r, publicHost, publicOrigin) {
			http.Error(w, "Host or Origin denied", http.StatusForbidden)
			return
		}
		if _, ok := proxy.CredentialFromContext(r.Context()); !ok {
			proxy.WriteUnauthorized(w)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" || len(r.Header.Values("Mcp-Session-Id")) != 0 {
			http.Error(w, "query strings and session IDs are unsupported", http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes+maxEscapedBodyBytes))
		if err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			} else {
				http.Error(w, "cannot read request", http.StatusBadRequest)
			}
			return
		}
		if !json.Valid(body) {
			http.Error(w, "expected one MCP request or notification", http.StatusBadRequest)
			return
		}
		message, err := jsonrpc.DecodeMessage(body)
		request, ok := message.(*jsonrpc.Request)
		if err != nil || !ok || request.Method == "subscriptions/listen" {
			http.Error(w, "expected one MCP request or notification", http.StatusBadRequest)
			return
		}
		if len(body) > maxRequestBytes && !fitsWriteRequest(request, tools, len(body)) {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler.ServeHTTP(noStoreWriter{w}, r)
	}), nil
}

func fitsWriteRequest(request *jsonrpc.Request, tools map[string]tool, size int) bool {
	if request.Method != "tools/call" {
		return false
	}
	var params struct {
		Name      string
		Arguments struct{ Body json.RawMessage }
	}
	if json.Unmarshal(request.Params, &params) != nil || !tools[params.Name].write {
		return false
	}
	bodySize := len(params.Arguments.Body)
	limit := writes.MaxBodyBytes
	if isJSONString(params.Arguments.Body) {
		limit = maxEscapedBodyBytes
	}
	return bodySize <= limit && size-bodySize <= maxRequestBytes
}

type noStoreWriter struct{ http.ResponseWriter }

func (w noStoreWriter) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "no-store")
	w.ResponseWriter.WriteHeader(status)
}

func (w noStoreWriter) Write(body []byte) (int, error) {
	w.Header().Set("Cache-Control", "no-store")
	return w.ResponseWriter.Write(body)
}

func (w noStoreWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func allowedOrigin(r *http.Request, publicHost, publicOrigin string) bool {
	local := loopbackHost(r.Host)
	if !local && (publicHost == "" || !strings.EqualFold(r.Host, publicHost)) {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	if !local {
		return strings.EqualFold(origins[0], publicOrigin)
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(origins[0], scheme+"://"+r.Host)
}

func loopbackHost(authority string) bool {
	host := authority
	if name, _, err := net.SplitHostPort(authority); err == nil {
		host = name
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	ip, err := netip.ParseAddr(host)
	return strings.EqualFold(host, "localhost") || err == nil && ip.Unmap().IsLoopback()
}
