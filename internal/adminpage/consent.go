// Consent page for approving or denying an OAuth authorization request.
//
// The authorization server redirects the owner's browser here after sign-in.
// Approving records the decision through the Approver and redirects the
// browser back to the client's redirect URI with the code and state attached.
// Denying discards the request and renders a fixed page.
//
// Rendering follows the same discipline as the other admin pages: templates
// execute into a buffer first, every response carries the strict header set,
// and no error text or request identifier ever reaches the page.
package adminpage

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/su3h7am/olist-mcp/internal/owner"
)

const (
	consentPath = "/admin/consent"

	// maxConsentBody bounds the form read on consent decisions.
	maxConsentBody = 4096

	// Fixed, non-identifying messages. Neither error text nor the request id
	// ever reaches a response.
	consentFailedMsg = "The request could not be processed."
	consentDeniedMsg = "Access denied."
	unauthorizedMsg  = "unauthorized"
)

// Approver records the owner's decision on one authorization request.
type Approver interface {
	// Approve grants the accounts to the request and returns the raw code.
	Approve(ctx context.Context, requestID, owner string, accounts []string) (code string, err error)
	// Deny discards an unapproved request.
	Deny(ctx context.Context, requestID string) error
	// Redirect describes where to send the browser after approval: the
	// client's registered redirect URI and the state it sent.
	Redirect(ctx context.Context, requestID string) (redirectURI, state string, err error)
}

// ConsentConfig holds the consent page dependencies. All fields are required.
type ConsentConfig struct {
	Owner    *owner.Manager
	Approver Approver
	// Accounts lists the account IDs an owner may approve.
	Accounts func(context.Context) ([]Account, error)
}

// ConsentHandler serves the approval page. Mount it at /admin/consent.
type ConsentHandler struct {
	owner    *owner.Manager
	approver Approver
	accounts func(context.Context) ([]Account, error)
	pages    *template.Template
}

// NewConsent validates cfg and returns the consent handler.
func NewConsent(cfg ConsentConfig) (*ConsentHandler, error) {
	if cfg.Owner == nil {
		return nil, errors.New("owner manager is required")
	}
	if cfg.Approver == nil {
		return nil, errors.New("approver is required")
	}
	if cfg.Accounts == nil {
		return nil, errors.New("accounts source is required")
	}
	pages, err := template.New("consent").Parse(consentTemplates)
	if err != nil {
		return nil, errors.New("cannot parse consent page templates")
	}
	return &ConsentHandler{owner: cfg.Owner, approver: cfg.Approver, accounts: cfg.Accounts, pages: pages}, nil
}

// ServeHTTP routes the consent page. Only GET and POST are accepted, and only
// the exact mount path is served.
func (h *ConsentHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if r.URL.Path != consentPath {
		http.Error(w, notFoundMsg, http.StatusNotFound)
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.consentPage(w, r)
	case http.MethodPost:
		h.consentSubmit(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, methodFailedMsg, http.StatusMethodNotAllowed)
	}
}

// consentPage renders the approval form for one request id.
func (h *ConsentHandler) consentPage(w http.ResponseWriter, r *http.Request) {
	if _, err := h.owner.Owner(r); err != nil {
		next := r.URL.Path
		if q := r.URL.RawQuery; q != "" {
			next += "?" + q
		}
		http.Redirect(w, r, loginPath+"?next="+url.QueryEscape(next), http.StatusSeeOther)
		return
	}
	id := r.URL.Query().Get("id")
	if !validRequestID(id) {
		http.Error(w, consentFailedMsg, http.StatusBadRequest)
		return
	}
	token, err := h.owner.CSRFToken(r)
	if err != nil {
		http.Redirect(w, r, loginPath, http.StatusSeeOther)
		return
	}
	// Approving redirects the browser to the client's registered callback. That
	// is a different origin, and a browser applies form-action to the redirect
	// that follows a POST, so name this one request's origin. If the request is
	// unknown the page keeps form-action 'self' and approval fails on its own.
	if redirectURI, _, err := h.approver.Redirect(r.Context(), id); err == nil {
		w.Header().Set("Content-Security-Policy", formActionPolicy(redirectURI))
	}
	data := consentData{ID: id, CSRF: token}
	accounts, err := h.accounts(r.Context())
	if err != nil {
		data.Error = consentFailedMsg
	} else {
		data.Accounts = consentAccounts(accounts)
	}
	h.render(w, "consent", data)
}

// consentSubmit records the owner's approve or deny decision.
func (h *ConsentHandler) consentSubmit(w http.ResponseWriter, r *http.Request) {
	ownerID, err := h.owner.Owner(r)
	if err != nil {
		http.Error(w, unauthorizedMsg, http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxConsentBody)
	if err := r.ParseForm(); err != nil {
		http.Error(w, consentFailedMsg, http.StatusBadRequest)
		return
	}
	id := r.PostForm.Get("id")
	action := r.PostForm.Get("action")
	if !validRequestID(id) || (action != "approve" && action != "deny") {
		http.Error(w, consentFailedMsg, http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if action == "deny" {
		if err := h.approver.Deny(ctx, id); err != nil {
			http.Error(w, consentFailedMsg, http.StatusBadRequest)
			return
		}
		h.render(w, "denied", nil)
		return
	}
	accounts := r.PostForm["account"]
	if len(accounts) == 0 {
		http.Error(w, consentFailedMsg, http.StatusBadRequest)
		return
	}
	allowed, err := h.accounts(ctx)
	if err != nil {
		http.Error(w, consentFailedMsg, http.StatusBadRequest)
		return
	}
	known := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		known[a.ID] = true
	}
	for _, a := range accounts {
		if !known[a] {
			http.Error(w, consentFailedMsg, http.StatusBadRequest)
			return
		}
	}
	code, err := h.approver.Approve(ctx, id, ownerID, accounts)
	if err != nil {
		http.Error(w, consentFailedMsg, http.StatusBadRequest)
		return
	}
	redirectURI, state, err := h.approver.Redirect(ctx, id)
	if err != nil {
		http.Error(w, consentFailedMsg, http.StatusBadRequest)
		return
	}
	target, err := appendCodeState(redirectURI, code, state)
	if err != nil {
		http.Error(w, consentFailedMsg, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// render executes the named template into a buffer and writes it only when the
// execution succeeded. On failure the response is a fixed 500 message.
func (h *ConsentHandler) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := h.pages.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, renderFailedMsg, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return
	}
}

// validRequestID accepts non-empty raw request ids of at most 128 characters
// from a safe alphabet. Anything else is rejected before use.
func validRequestID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// appendCodeState adds the code and state to the redirect URI, preserving any
// query already present.
func appendCodeState(redirectURI, code, state string) (string, error) {
	u, err := url.Parse(redirectURI)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("invalid redirect URI")
	}
	q := u.Query()
	q.Set("code", code)
	q.Set("state", state)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

type consentData struct {
	ID       string
	CSRF     string
	Error    string
	Accounts []consentAccount
}

type consentAccount struct {
	ID          string
	DisplayName string
}

func consentAccounts(accounts []Account) []consentAccount {
	out := make([]consentAccount, 0, len(accounts))
	for _, a := range accounts {
		name := strings.TrimSpace(a.DisplayName)
		if name == "" {
			name = a.ID
		}
		out = append(out, consentAccount{ID: a.ID, DisplayName: name})
	}
	return out
}

const consentTemplates = `
{{define "consent"}}<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Approve access</title>
<style>
body { font-family: system-ui, sans-serif; margin: 0; background: #1c1917; color: #e7e5e4; color-scheme: dark; }
main { max-width: 36rem; margin: 4rem auto; padding: 1.5rem; background: #292524; border: 1px solid #44403c; border-radius: .5rem; }
h1 { font-size: 1.25rem; margin: 0 0 1rem; }
fieldset { border: 1px solid #44403c; border-radius: .25rem; margin: 0 0 1rem; padding: .75rem; }
legend { font-size: .875rem; font-weight: 600; padding: 0 .25rem; }
label { display: block; font-size: .875rem; padding: .25rem 0; }
.actions { display: flex; gap: .5rem; }
button { padding: .5rem .75rem; border: 1px solid #57534e; border-radius: .25rem; background: #44403c; color: #f5f5f4; cursor: pointer; }
button.secondary { background: #1c1917; color: #e7e5e4; }
.error { padding: .5rem; margin: 0 0 1rem; background: #450a0a; border: 1px solid #991b1b; border-radius: .25rem; color: #fecaca; font-size: .875rem; }
.muted { color: #a8a29e; font-size: .875rem; }
</style>
</head>
<body>
<main>
<h1>Approve access</h1>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{else}}
<form method="post" action="/admin/consent">
<input type="hidden" name="id" value="{{.ID}}">
<input type="hidden" name="csrf_token" value="{{.CSRF}}">
<fieldset>
<legend>Accounts</legend>
{{if .Accounts}}{{range .Accounts}}<label><input type="checkbox" name="account" value="{{.ID}}">{{.DisplayName}}</label>
{{end}}{{else}}<p class="muted">No accounts available.</p>{{end}}
</fieldset>
<fieldset>
<legend>Scopes</legend>
<label><input type="checkbox" checked disabled>olist:read <span class="muted">(always granted)</span></label>
<label><input type="checkbox" name="scope" value="olist:write">olist:write</label>
</fieldset>
<div class="actions">
<button type="submit" name="action" value="approve">Approve</button>
<button type="submit" class="secondary" name="action" value="deny">Deny</button>
</div>
</form>
{{end}}
</main>
</body>
</html>{{end}}

{{define "denied"}}<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Access denied</title>
<style>
body { font-family: system-ui, sans-serif; margin: 0; background: #1c1917; color: #e7e5e4; color-scheme: dark; }
main { max-width: 36rem; margin: 4rem auto; padding: 1.5rem; background: #292524; border: 1px solid #44403c; border-radius: .5rem; }
h1 { font-size: 1.25rem; margin: 0; }
</style>
</head>
<body>
<main>
<h1>Access denied.</h1>
</main>
</body>
</html>{{end}}
`
