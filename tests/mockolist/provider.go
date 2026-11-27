// Package mockolist is a fake of Olist for the local stacks: the identity
// provider and the read routes of the API that the stacks use. All data is
// fictional. It is not the Olist contract.
package mockolist

import (
	"fmt"
	"hash/crc32"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// ClientSecret is the client secret of every account.
const ClientSecret = "local-demo-client"

const accessPrefix = "local-demo-access-"

var consent = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en"><head><title>Demo Olist consent</title><meta name="viewport" content="width=device-width, initial-scale=1"></head>
<body><main><h1>Demo Olist consent</h1><p>Authorize {{.Client}}?</p><form method="get" action="{{.Callback}}">
<input type="hidden" name="state" value="{{.State}}"><button name="code" value="{{.Client}}">Accept</button>
<button name="error" value="access_denied">Deny</button></form></main></body></html>`))

// Server is a running fake. Close it when done.
type Server struct {
	*httptest.Server

	mu    sync.Mutex
	calls []Call
}

// New starts the fake on a free loopback port. The consent page redirects only
// to callback.
func New(callback string) *Server {
	s := &Server{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("redirect_uri") != callback || q.Get("state") == "" || q.Get("client_id") == "" {
			http.Error(w, "Invalid demo consent request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = consent.Execute(w, struct{ Client, State, Callback string }{q.Get("client_id"), q.Get("state"), callback})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid demo token request", http.StatusBadRequest)
			return
		}
		id := r.PostForm.Get("client_id")
		grant := r.PostForm.Get("grant_type")
		validGrant := grant == "authorization_code" && r.PostForm.Get("code") == id ||
			grant == "refresh_token" && r.PostForm.Get("refresh_token") == RefreshToken(id)
		if id == "" || r.PostForm.Get("client_secret") != ClientSecret || !validGrant {
			http.Error(w, "Invalid demo token request", http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{
			"access_token": AccessToken(id), "refresh_token": RefreshToken(id),
			"token_type": "Bearer", "expires_in": 14400, "refresh_expires_in": 86400,
		})
	})
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		id, ok := account(r)
		if !ok {
			http.Error(w, "Invalid demo token", http.StatusUnauthorized)
			return
		}
		writeJSON(w, map[string]string{"cpfCnpj": CompanyIdentity(id), "razaoSocial": "Demo Company"})
	})
	handleReads(mux)
	s.Server = httptest.NewServer(s.record(mux))
	return s
}

// ConsentURL is the authorization page. It uses another host name than the
// Gateway, so the browser sees two origins.
func (s *Server) ConsentURL() string {
	return strings.Replace(s.URL, "127.0.0.1", "localhost", 1) + "/auth"
}

// TokenURL is the token endpoint.
func (s *Server) TokenURL() string { return s.URL + "/token" }

// account returns the client ID of the account that owns the access token of r.
func account(r *http.Request) (string, bool) {
	id, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "+accessPrefix)
	return id, ok && id != ""
}

// AccessToken is the access token of the account with the client ID.
func AccessToken(clientID string) string { return accessPrefix + clientID }

// RefreshToken is the refresh token of the account with the client ID.
func RefreshToken(clientID string) string { return "local-demo-refresh-" + clientID }

// CompanyIdentity is the fictional tax number of the account.
func CompanyIdentity(clientID string) string {
	return fmt.Sprintf("%011d", crc32.ChecksumIEEE([]byte(clientID)))
}
