package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

// Protected returns MCP and metadata handlers using an externally supplied
// verifier. The verifier must validate issuer, audience, grant and revocation;
// it must not expose credentials in its errors. This does not create an OAuth server.
func Protected(publicURL string, verifier auth.TokenVerifier) (http.Handler, http.Handler, error) {
	return protectedHandler(publicURL, verifier, Handler())
}

// ProtectedReplica serves account-scoped replica reads behind the token verifier.
func ProtectedReplica(publicURL string, verifier auth.TokenVerifier, reader ReplicaReader) (http.Handler, http.Handler, error) {
	return ProtectedGateway(publicURL, verifier, reader, nil)
}

// ProtectedGateway serves account-scoped reads with an optional on-demand
// Gateway for live Olist reads behind the token verifier. A nil gateway
// keeps the replica-only tools.
func ProtectedGateway(publicURL string, verifier auth.TokenVerifier, reader ReplicaReader, gw Gateway) (http.Handler, http.Handler, error) {
	server, err := NewWithGateway(reader, gw)
	if err != nil {
		return nil, nil, err
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	return protectedHandler(publicURL, verifier, handler)
}

func protectedHandler(publicURL string, verifier auth.TokenVerifier, handler http.Handler) (http.Handler, http.Handler, error) {
	u, err := url.Parse(publicURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || verifier == nil {
		return nil, nil, errors.New("public origin and token verifier required")
	}
	// A public host must be https; a loopback origin may be http for a local trial.
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return nil, nil, errors.New("public origin must be https, or http on a loopback host")
	}
	origin := strings.TrimRight(u.String(), "/")
	resource := origin + "/mcp"
	metadataURL := origin + "/.well-known/oauth-protected-resource/mcp"
	// Prevent verifier errors from leaking credentials or provider responses.
	safe := func(ctx context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
		info, err := verifier(ctx, token, r)
		if err != nil {
			return nil, auth.ErrInvalidToken
		}
		return info, nil
	}
	middleware := auth.RequireBearerToken(safe, &auth.RequireBearerTokenOptions{ResourceMetadataURL: metadataURL, Scopes: []string{"olist:read"}})
	metadata := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{Resource: resource, AuthorizationServers: []string{origin}, ScopesSupported: []string{"olist:read", "olist:write"}, BearerMethodsSupported: []string{"header"}})
	return middleware(handler), metadata, nil
}
