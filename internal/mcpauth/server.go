// Package mcpauth serves the OAuth 2.1 authorization server that fronts the MCP
// endpoint. It is deliberately small: public clients only, authorization code
// with PKCE S256 mandatory, rotating refresh tokens, and opaque access tokens
// stored as hashes. It issues account-scoped grants that internal/grants verifies
// on every MCP request.
//
// The owner is the only resource owner. A client receives nothing until the owner
// signs in and explicitly approves a set of accounts, so dynamic client
// registration alone grants no access.
package mcpauth

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/authrequests"
	"github.com/su3h7am/olist-mcp/internal/clientregistry"
	"github.com/su3h7am/olist-mcp/internal/grants"
	"github.com/su3h7am/olist-mcp/internal/refreshtokens"
)

const (
	// ScopeRead and ScopeWrite are the only scopes this server issues.
	ScopeRead  = "olist:read"
	ScopeWrite = "olist:write"

	accessTokenTTL  = 30 * time.Minute
	refreshTokenTTL = 30 * 24 * time.Hour
	maxStateBytes   = 512
	maxBodyBytes    = 8 << 10
)

// Accounts lists the account IDs this server may grant.
type Accounts func() []string

// OwnerResolver authenticates the administrator. It must enforce the session,
// the origin check and CSRF for state-changing requests.
type OwnerResolver func(*http.Request) (string, error)

// Config holds the authorization server dependencies.
type Config struct {
	// PublicURL is the canonical https origin clients reach, for example
	// https://mcp.example.com. It is the issuer and the token audience.
	PublicURL string
	// Clients stores registered, owner-approved OAuth clients.
	Clients *clientregistry.Registry
	// Requests stores authorization requests, approvals and codes.
	Requests *authrequests.Store
	// Grants stores issued opaque access tokens.
	Grants *grants.Store
	// Refresh stores rotating refresh tokens. When nil, no refresh token is
	// issued and clients must re-authorize.
	Refresh *refreshtokens.Store
	// Accounts lists the account IDs an owner may approve.
	Accounts Accounts
	// Now supplies the clock. Default time.Now.
	Now func() time.Time
}

// Server serves the authorization endpoints and metadata.
type Server struct {
	origin   string
	resource string
	clients  *clientregistry.Registry
	requests *authrequests.Store
	grants   *grants.Store
	refresh  *refreshtokens.Store
	accounts Accounts
	now      func() time.Time
}

// New validates cfg and returns a Server.
func New(cfg Config) (*Server, error) {
	origin, err := canonicalOrigin(cfg.PublicURL)
	if err != nil {
		return nil, err
	}
	if cfg.Clients == nil || cfg.Requests == nil || cfg.Grants == nil || cfg.Accounts == nil {
		return nil, errors.New("client registry, request store, grants and account list are required")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Server{
		origin:   origin,
		resource: origin + "/mcp",
		clients:  cfg.Clients,
		requests: cfg.Requests,
		grants:   cfg.Grants,
		refresh:  cfg.Refresh,
		accounts: cfg.Accounts,
		now:      now,
	}, nil
}

// Resource returns the canonical protected-resource identifier, which is the
// audience every issued token carries.
func (s *Server) Resource() string { return s.resource }

// Issuer returns the canonical authorization server issuer.
func (s *Server) Issuer() string { return s.origin }

// GrantAccounts returns the account IDs an owner may approve, in configured order.
func (s *Server) GrantAccounts() []string {
	return append([]string(nil), s.accounts()...)
}

// Register mounts every endpoint on mux. The authorize endpoint requires the
// owner to be signed in; pass the resolver that enforces it. Mount the routes
// only under the canonical public origin: the issuer, the token audience and the
// consent redirect all derive from PublicURL.
func (s *Server) Register(mux *http.ServeMux, owner OwnerResolver) {
	mux.HandleFunc("/.well-known/oauth-authorization-server", s.metadata)
	mux.HandleFunc("/.well-known/openid-configuration", s.metadata)
	mux.HandleFunc("/.well-known/oauth-protected-resource", s.protectedResourceMetadata)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", s.protectedResourceMetadata)
	mux.HandleFunc("/oauth/authorize", s.authorize(owner))
	mux.HandleFunc("/oauth/token", s.token)
	mux.HandleFunc("/oauth/revoke", s.revoke)
}

func (s *Server) metadata(w http.ResponseWriter, r *http.Request) {
	if !allowRead(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                     s.origin,
		"authorization_endpoint":                     s.origin + "/oauth/authorize",
		"token_endpoint":                             s.origin + "/oauth/token",
		"revocation_endpoint":                        s.origin + "/oauth/revoke",
		"registration_endpoint":                      s.origin + "/oauth/register",
		"scopes_supported":                           []string{ScopeRead, ScopeWrite},
		"response_types_supported":                   []string{"code"},
		"response_modes_supported":                   []string{"query"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":           []string{"S256"},
		"token_endpoint_auth_methods_supported":      []string{"none"},
		"revocation_endpoint_auth_methods_supported": []string{"none"},
		"resource_indicators_supported":              true,
	})
}

func (s *Server) protectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if !allowRead(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.resource,
		"authorization_servers":    []string{s.origin},
		"scopes_supported":         []string{ScopeRead, ScopeWrite},
		"bearer_methods_supported": []string{"header"},
	})
}

// authorize starts the flow. A client that is unknown, unapproved, or that names
// a redirect URI it did not register is refused without a redirect.
func (s *Server) authorize(owner OwnerResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		q := r.URL.Query()
		clientID, redirect := q.Get("client_id"), q.Get("redirect_uri")
		state := q.Get("state")
		if clientID == "" || redirect == "" || q.Get("response_type") != "code" || len(state) > maxStateBytes {
			http.Error(w, "invalid authorization request", http.StatusBadRequest)
			return
		}
		client, err := s.clients.Get(r.Context(), clientID)
		if err != nil {
			http.Error(w, "invalid client", http.StatusBadRequest)
			return
		}
		// Only after the redirect URI is known to belong to this client may the
		// endpoint answer with a redirect.
		if !exactRedirect(client.RedirectURIs, redirect) {
			http.Error(w, "invalid redirect uri", http.StatusBadRequest)
			return
		}
		fail := func(code, description string) {
			redirectError(w, r, redirect, state, code, description)
		}
		challenge := q.Get("code_challenge")
		if q.Get("code_challenge_method") != "S256" || challenge == "" {
			fail("invalid_request", "PKCE with S256 is required")
			return
		}
		scope, err := parseScope(q.Get("scope"))
		if err != nil {
			fail("invalid_scope", "unsupported scope")
			return
		}
		if resource := q.Get("resource"); resource != "" && resource != s.resource {
			fail("invalid_target", "unknown resource")
			return
		}
		// The owner signs in before any request is recorded, so an anonymous
		// caller cannot fill the request store. A freshly registered client is
		// not approved yet: the owner's consent below is what approves it, so it
		// is the sign-in, not the registration, that gates access.
		if _, err := owner(r); err != nil {
			target := "/admin/login?" + url.Values{"next": {"/oauth/authorize?" + q.Encode()}}.Encode()
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		id, err := s.requests.Create(r.Context(), authrequests.Request{
			ClientID:      client.ID,
			RedirectURI:   redirect,
			CodeChallenge: challenge,
			Scope:         scope,
			Resource:      s.resource,
			State:         state,
		})
		if err != nil {
			fail("server_error", "cannot start authorization")
			return
		}
		http.Redirect(w, r, "/admin/consent?id="+url.QueryEscape(id), http.StatusSeeOther)
	}
}

// token serves the authorization_code and refresh_token grants. Public clients
// authenticate with client_id only, so PKCE is what binds a code to its client.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	if !isForm(r) {
		tokenError(w, http.StatusBadRequest, "invalid_request", "form encoding required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		tokenError(w, http.StatusBadRequest, "invalid_request", "malformed body")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		s.exchangeCode(w, r)
	case "refresh_token":
		s.exchangeRefresh(w, r)
	default:
		tokenError(w, http.StatusBadRequest, "unsupported_grant_type", "unsupported grant type")
	}
}

func (s *Server) exchangeCode(w http.ResponseWriter, r *http.Request) {
	code := r.PostForm.Get("code")
	clientID := r.PostForm.Get("client_id")
	redirect := r.PostForm.Get("redirect_uri")
	verifier := r.PostForm.Get("code_verifier")
	if code == "" || clientID == "" || redirect == "" || verifier == "" {
		tokenError(w, http.StatusBadRequest, "invalid_request", "missing parameter")
		return
	}
	client, err := s.clients.Get(r.Context(), clientID)
	if err != nil || !client.Approved {
		tokenError(w, http.StatusUnauthorized, "invalid_client", "unknown client")
		return
	}
	grant, err := s.requests.Consume(r.Context(), code, clientID, redirect, verifier)
	if err != nil || grant.Resource != s.resource {
		tokenError(w, http.StatusBadRequest, "invalid_grant", "invalid authorization code")
		return
	}
	scopes := splitScope(grant.Scope)
	if len(scopes) == 0 {
		tokenError(w, http.StatusBadRequest, "invalid_scope", "no scopes granted")
		return
	}
	s.issue(w, r, grant.Owner, client.ID, grant.Accounts, scopes)
}

func (s *Server) exchangeRefresh(w http.ResponseWriter, r *http.Request) {
	if s.refresh == nil {
		tokenError(w, http.StatusBadRequest, "unsupported_grant_type", "refresh not supported")
		return
	}
	raw, clientID := r.PostForm.Get("refresh_token"), r.PostForm.Get("client_id")
	if raw == "" || clientID == "" {
		tokenError(w, http.StatusBadRequest, "invalid_request", "missing parameter")
		return
	}
	client, err := s.clients.Get(r.Context(), clientID)
	if err != nil || !client.Approved {
		tokenError(w, http.StatusUnauthorized, "invalid_client", "unknown client")
		return
	}
	session, next, err := s.refresh.Rotate(r.Context(), raw)
	if err != nil {
		if errors.Is(err, refreshtokens.ErrReuse) {
			tokenError(w, http.StatusBadRequest, "invalid_grant", "refresh token reuse detected")
			return
		}
		tokenError(w, http.StatusBadRequest, "invalid_grant", "invalid refresh token")
		return
	}
	// A refresh token belongs to the client that received it, and to the audience
	// this server serves. Anything else revokes the family rather than retrying.
	if session.ClientID != client.ID || session.Audience != s.resource || !s.accountsValid(session.Accounts) {
		_ = s.refresh.Revoke(r.Context(), next)
		tokenError(w, http.StatusBadRequest, "invalid_grant", "invalid refresh token")
		return
	}
	scopes := filterScopes(session.Scopes)
	if len(scopes) == 0 {
		_ = s.refresh.Revoke(r.Context(), next)
		tokenError(w, http.StatusBadRequest, "invalid_scope", "no scopes granted")
		return
	}
	s.issueWith(w, r, session.Owner, client.ID, session.Accounts, scopes, next)
}

// accountsValid refuses a grant whose accounts left the configuration, so
// deleting an account also revokes access to it.
func (s *Server) accountsValid(granted []string) bool {
	if len(granted) == 0 {
		return false
	}
	current := make(map[string]bool, len(s.accounts()))
	for _, a := range s.accounts() {
		current[a] = true
	}
	for _, a := range granted {
		if !current[a] {
			return false
		}
	}
	return true
}

// issue mints an access token plus, when configured, a new refresh token.
func (s *Server) issue(w http.ResponseWriter, r *http.Request, owner, clientID string, accounts, scopes []string) {
	s.issueWith(w, r, owner, clientID, accounts, scopes, "")
}

// issueWith mints an access token and reuse carries a refresh token that was
// already rotated by the caller, so it is returned as is instead of a new one.
func (s *Server) issueWith(w http.ResponseWriter, r *http.Request, owner, clientID string, accounts, scopes []string, reuse string) {
	token, err := randomToken()
	if err != nil {
		tokenError(w, http.StatusInternalServerError, "server_error", "cannot issue token")
		return
	}
	if err = s.grants.Put(r.Context(), token, grants.Grant{
		Subject:  owner,
		Audience: s.resource,
		Accounts: accounts,
		Scopes:   scopes,
		Expires:  s.now().Add(accessTokenTTL),
	}); err != nil {
		tokenError(w, http.StatusInternalServerError, "server_error", "cannot issue token")
		return
	}
	refresh := reuse
	if refresh == "" && s.refresh != nil {
		refresh, _, err = s.refresh.Issue(r.Context(), refreshtokens.Session{
			ClientID: clientID,
			Owner:    owner,
			Accounts: accounts,
			Scopes:   scopes,
			Audience: s.resource,
			Expires:  s.now().Add(refreshTokenTTL),
		}, refreshTokenTTL)
		if err != nil {
			// Never leave a usable access token behind when the pair is incomplete.
			_ = s.grants.Revoke(r.Context(), token)
			tokenError(w, http.StatusInternalServerError, "server_error", "cannot issue token")
			return
		}
	}
	resp := map[string]any{
		"access_token": token,
		"token_type":   "Bearer",
		"expires_in":   int(accessTokenTTL.Seconds()),
		"scope":        strings.Join(scopes, " "),
	}
	if refresh != "" {
		resp["refresh_token"] = refresh
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, resp)
}

// revoke implements RFC 7009 for refresh tokens. Unknown tokens are ignored, so
// revocation cannot be used to probe the store.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	if !isForm(r) {
		tokenError(w, http.StatusBadRequest, "invalid_request", "form encoding required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		tokenError(w, http.StatusBadRequest, "invalid_request", "malformed body")
		return
	}
	if s.refresh != nil {
		if token := r.PostForm.Get("token"); token != "" {
			_ = s.refresh.Revoke(r.Context(), token)
		}
	}
	w.WriteHeader(http.StatusOK)
}

func allowRead(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	methodNotAllowed(w, http.MethodGet)
	return false
}

func methodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

func isForm(r *http.Request) bool {
	return strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/x-www-form-urlencoded")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// tokenError writes an RFC 6749 section 5.2 error. Descriptions are fixed
// strings, so no user input is echoed.
func tokenError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

// redirectError answers an invalid authorization request. It is reached only
// after the client and its redirect URI were validated, so the target is not
// attacker-supplied.
func redirectError(w http.ResponseWriter, r *http.Request, redirect, state, code, description string) {
	u, err := url.Parse(redirect)
	if err != nil {
		http.Error(w, "invalid redirect uri", http.StatusBadRequest)
		return
	}
	q := u.Query()
	q.Set("error", code)
	q.Set("error_description", description)
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func canonicalOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("public URL must be an origin with no path, query or fragment")
	}
	switch {
	case u.Scheme == "https":
		return "https://" + strings.ToLower(u.Host), nil
	case u.Scheme == "http" && loopbackHost(u.Hostname()):
		// A same-machine trial serves the whole flow on loopback, so the issuer
		// and audience are plain http there. Nothing leaves this machine.
		return "http://" + strings.ToLower(u.Host), nil
	}
	return "", errors.New("public URL must be https, or http on a loopback host")
}

// loopbackHost reports whether a host names this machine only.
func loopbackHost(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// parseScope validates the requested scope set. An absent scope means read only.
func parseScope(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return ScopeRead, nil
	}
	seen := make(map[string]bool, 2)
	var out []string
	for _, s := range strings.Fields(raw) {
		switch s {
		case ScopeRead, ScopeWrite:
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		default:
			return "", errors.New("unsupported scope")
		}
	}
	if len(out) == 0 {
		return "", errors.New("unsupported scope")
	}
	return strings.Join(out, " "), nil
}

// splitScope keeps only the scopes this server understands, so a stored value
// cannot widen a grant.
func splitScope(raw string) []string { return filterScopes(strings.Fields(raw)) }

func filterScopes(in []string) []string {
	out := make([]string, 0, 2)
	for _, s := range in {
		if s == ScopeRead || s == ScopeWrite {
			out = append(out, s)
		}
	}
	return out
}

func exactRedirect(registered []string, redirect string) bool {
	for _, uri := range registered {
		if uri == redirect {
			return true
		}
	}
	return false
}

func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
