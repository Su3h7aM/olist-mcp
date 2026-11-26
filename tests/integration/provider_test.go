//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// fakeProvider is a fake of the Olist identity provider (Keycloak): the token
// endpoint of the authorization code and refresh grants. It rotates refresh
// tokens: a refresh token works once.
type fakeProvider struct {
	url string

	mu sync.Mutex
	// codes are the unused authorization codes, by code.
	codes map[string]string
	// access and refresh are the current tokens, by token. The value is the
	// company.
	access, refresh map[string]string
	issued          int
	refreshCalls    int
	refreshStatus   int
	refreshHang     bool
	// secrets are all values that a log must never hold.
	secrets []string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	p := &fakeProvider{codes: map[string]string{}, access: map[string]string{}, refresh: map[string]string{}}
	s := httptest.NewServer(http.HandlerFunc(p.token))
	t.Cleanup(s.Close)
	p.url = s.URL
	return p
}

func clientID(company string) string     { return "fake-client-" + company }
func clientSecret(company string) string { return "fake-client-secret-" + company }

// consent gives the authorization code that a login to the company returns.
func (p *fakeProvider) consent(company string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.issued++
	code := fmt.Sprintf("fake-code-%s-%d", company, p.issued)
	p.codes[code] = company
	p.secrets = append(p.secrets, code)
	return code
}

// companyOf returns the company of a valid access token.
func (p *fakeProvider) companyOf(accessToken string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	company, ok := p.access[accessToken]
	return company, ok
}

// revokeAccess makes the access tokens of a company invalid. The refresh token
// keeps its value.
func (p *fakeProvider) revokeAccess(company string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	remove(p.access, company)
}

func remove(tokens map[string]string, company string) {
	for token, owner := range tokens {
		if owner == company {
			delete(tokens, token)
		}
	}
}

func (p *fakeProvider) knownSecrets() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.secrets...)
}

func (p *fakeProvider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.Method != http.MethodPost {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	if r.PostForm.Get("grant_type") == "refresh_token" && p.refreshHang {
		p.refreshCalls++
		p.mu.Unlock()
		<-r.Context().Done()
		return
	}
	defer p.mu.Unlock()
	if verifier := r.PostForm.Get("code_verifier"); verifier != "" {
		p.secrets = append(p.secrets, verifier)
	}

	var company string
	var ok bool
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		code := r.PostForm.Get("code")
		company, ok = p.codes[code]
		delete(p.codes, code)
	case "refresh_token":
		p.refreshCalls++
		if p.refreshStatus != 0 {
			code := "server_error"
			if p.refreshStatus == http.StatusBadRequest {
				code = "invalid_grant"
			}
			writeJSON(w, p.refreshStatus, map[string]string{"error": code})
			return
		}
		company, ok = p.refresh[r.PostForm.Get("refresh_token")]
	}
	if !ok || r.PostForm.Get("client_id") != clientID(company) || r.PostForm.Get("client_secret") != clientSecret(company) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	// A new pair replaces the old one.
	remove(p.access, company)
	remove(p.refresh, company)
	p.issued++
	access := fmt.Sprintf("fake-access-%s-%d", company, p.issued)
	refresh := fmt.Sprintf("fake-refresh-%s-%d", company, p.issued)
	p.access[access], p.refresh[refresh] = company, company
	p.secrets = append(p.secrets, access, refresh)
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "refresh_token": refresh, "token_type": "Bearer",
		"expires_in": 14400, "refresh_expires_in": 86400,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (p *fakeProvider) refreshCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refreshCalls
}

func (p *fakeProvider) failRefresh(status int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refreshStatus = status
}

func (p *fakeProvider) hangRefresh() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refreshHang = true
}
