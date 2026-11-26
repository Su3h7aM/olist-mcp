package main

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
)

const (
	demoClientSecret = "local-demo-client"
	accessPrefix     = "local-demo-access-"
)

var consent = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en"><head><title>Demo Olist consent</title><meta name="viewport" content="width=device-width, initial-scale=1"></head>
<body><main><h1>Demo Olist consent</h1><p>Authorize {{.Client}}?</p><form method="get" action="{{.Callback}}">
<input type="hidden" name="state" value="{{.State}}"><button name="code" value="{{.Client}}">Accept</button>
<button name="error" value="access_denied">Deny</button></form></main></body></html>`))

type provider struct{ *httptest.Server }

func newProvider(callback string) provider {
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
			grant == "refresh_token" && r.PostForm.Get("refresh_token") == refreshToken(id)
		if id == "" || r.PostForm.Get("client_secret") != demoClientSecret || !validGrant {
			http.Error(w, "Invalid demo token request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": accessToken(id), "refresh_token": refreshToken(id),
			"token_type": "Bearer", "expires_in": 14400, "refresh_expires_in": 86400,
		})
	})
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		id, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "+accessPrefix)
		if !ok || id == "" {
			http.Error(w, "Invalid demo token", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"cpfCnpj": companyIdentity(id), "razaoSocial": "Demo Company"})
	})
	return provider{httptest.NewServer(mux)}
}

func (p provider) consentURL() string {
	return strings.Replace(p.URL, "127.0.0.1", "localhost", 1) + "/auth"
}

func accessToken(clientID string) string { return accessPrefix + clientID }

func refreshToken(clientID string) string { return "local-demo-refresh-" + clientID }

func companyIdentity(clientID string) string {
	return fmt.Sprintf("%011d", crc32.ChecksumIEEE([]byte(clientID)))
}
