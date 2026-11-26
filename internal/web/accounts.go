package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/server"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

const pagePolicy = "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

// accountForm is the state of an account form (add, rename or credentials)
// after the server rejected it: the entered values and the field at fault.
// It never holds the client secret: the operator types it again, and again
// is the line under the secret field when a typed secret was cleared.
type accountForm struct {
	id             string
	values         map[string]string
	field, problem string
	again          string
}

// Forms of the account page. The prefix is the ID of the form element
// ("<prefix>-account") and of its fields ("<prefix>-<name>").
const (
	formAdd         = "add"
	formRename      = "rename"
	formCredentials = "credentials"
)

func (f accountForm) rejected() bool { return f.field != "" }

func (f accountForm) fieldID(name string) string { return f.id + "-" + name }

// note is the line under a field: its error, a request to type a cleared
// secret again, or the hint. problem tells the error style.
func (f accountForm) note(name, hint string) (text string, problem bool) {
	switch {
	case f.field == name:
		return f.problem, true
	case name == "client_secret" && f.again != "":
		return f.again, true
	}
	return hint, false
}

func (f accountForm) input(name, hint string, args components.InputArgs) components.InputArgs {
	args.ID, args.Name, args.Value = f.fieldID(name), name, f.values[name]
	if text, _ := f.note(name, hint); text != "" {
		args.DescribedBy = f.fieldID(name) + "-note"
	}
	if f.field == name {
		args.Invalid, args.Focus = true, true
	}
	return args
}

// formSpec names a form and the fields it shows again after a rejection.
// again is set for a form with a client secret field, which is never shown
// again: it asks the operator to type a cleared secret once more.
type formSpec struct {
	id    string
	keep  []string
	again string
}

var (
	addSpec         = formSpec{id: formAdd, keep: []string{"slug", "name", "client_id"}, again: "Enter the client secret again."}
	renameSpec      = formSpec{id: formRename, keep: []string{"name"}}
	credentialsSpec = formSpec{id: formCredentials, keep: []string{"client_id"}, again: "Type the new client secret again, or leave it empty to keep the stored one."}
)

// rejected returns the form state after a FormError, and false when the
// error is not about a field of this form (for example a bad slug in the
// URL of a rename).
func (spec formSpec) rejected(r *http.Request, invalid admin.FormError) (accountForm, bool) {
	if !slices.Contains(spec.keep, invalid.Field) && !(spec.again != "" && invalid.Field == "client_secret") {
		return accountForm{}, false
	}
	form := accountForm{id: spec.id, values: map[string]string{}, field: invalid.Field, problem: invalid.Message}
	if spec.again != "" && r.PostForm.Get("client_secret") != "" {
		form.again = spec.again
	}
	for _, name := range spec.keep {
		form.values[name] = r.PostForm.Get(name)
	}
	return form, true
}

// accountForms holds the state of the forms on the account page.
type accountForms struct {
	rename, credentials accountForm
}

// home opens the account that needs action first, or the first account. With
// no account, it opens the form to add one.
func (d dashboard) home(w http.ResponseWriter, r *http.Request, _ session) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	target := d.base + "/add"
	if len(list) > 0 {
		target = d.base + "/accounts/" + defaultAccount(list).Slug
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (d dashboard) accountPage(w http.ResponseWriter, r *http.Request, current session) {
	d.showAccount(w, r, current, http.StatusOK, accountForms{})
}

func (d dashboard) showAccount(w http.ResponseWriter, r *http.Request, current session, status int, forms accountForms) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	account, ok := findAccount(list, r.PathValue("slug"))
	if !ok {
		d.notFound(w, r)
		return
	}
	forms.rename.id, forms.credentials.id = formRename, formCredentials
	if forms.rename.values == nil {
		forms.rename.values = map[string]string{"name": account.Name}
	}
	if forms.credentials.values == nil {
		forms.credentials.values = map[string]string{"client_id": account.ClientID}
	}
	note := notice{}
	if status == http.StatusOK {
		note = d.takeNotice(w, r, list)
	}
	d.datastarPolicy(w)
	render(w, r, status, accountPage(d.base, current.csrf, list, account, forms, time.Now(), note))
}

func findAccount(list []storage.AccountSummary, slug string) (storage.AccountSummary, bool) {
	for _, account := range list {
		if account.Slug == slug {
			return account, true
		}
	}
	return storage.AccountSummary{}, false
}

// addPage serves the Add account form. from names the account to go back to
// on Cancel.
func (d dashboard) addPage(w http.ResponseWriter, r *http.Request, current session) {
	d.showAddPage(w, r, current, http.StatusOK, accountForm{id: formAdd})
}

func (d dashboard) showAddPage(w http.ResponseWriter, r *http.Request, current session, status int, form accountForm) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	d.datastarPolicy(w)
	render(w, r, status, addAccountPage(d.base, current.csrf, list, backAccount(r, list), form))
}

// backAccount is the account that Cancel on Add account goes back to: the
// one the operator came from (the from query or form field), else the
// default account; empty when there is no account.
func backAccount(r *http.Request, list []storage.AccountSummary) string {
	if from, ok := findAccount(list, r.FormValue("from")); ok {
		return from.Slug
	}
	if len(list) > 0 {
		return defaultAccount(list).Slug
	}
	return ""
}

// datastarPolicy lets a page run Datastar, which evaluates expressions, and
// send forms to the consent origin.
func (d dashboard) datastarPolicy(w http.ResponseWriter) {
	policy := pagePolicy
	if d.consentOrigin != "" {
		policy += " " + d.consentOrigin
	}
	w.Header().Set("Content-Security-Policy", policy+"; script-src 'self' 'unsafe-eval'")
}

func (d dashboard) addAccount(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PostForm.Get("slug")
	secret := []byte(r.PostForm.Get("client_secret"))
	defer clear(secret)
	err := d.accounts.Add(r.Context(), current.operator(r), slug, r.PostForm.Get("name"), r.PostForm.Get("client_id"), secret)
	d.finishForm(w, r, err, noticeAdded, slug, addSpec, func(form accountForm) (templ.Component, func()) {
		back := ""
		if list, err := d.accounts.List(r.Context()); err == nil {
			back = backAccount(r, list)
		}
		return addAccountForm(d.base, current.csrf, form, back), func() { d.showAddPage(w, r, current, http.StatusBadRequest, form) }
	})
}

func (d dashboard) renameAccount(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	err := d.accounts.Rename(r.Context(), current.operator(r), slug, r.PostForm.Get("name"))
	d.finishForm(w, r, err, noticeRenamed, slug, renameSpec, func(form accountForm) (templ.Component, func()) {
		return d.renameFragment(r, current, slug, form), func() { d.showAccount(w, r, current, http.StatusBadRequest, accountForms{rename: form}) }
	})
}

func (d dashboard) editCredentials(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	secret := []byte(r.PostForm.Get("client_secret"))
	defer clear(secret)
	err := d.accounts.EditCredentials(r.Context(), current.operator(r), slug, r.PostForm.Get("client_id"), secret)
	d.finishForm(w, r, err, noticeCredentials, slug, credentialsSpec, func(form accountForm) (templ.Component, func()) {
		return credentialsForm(d.base+"/accounts/"+slug, current.csrf, form), func() { d.showAccount(w, r, current, http.StatusBadRequest, accountForms{credentials: form}) }
	})
}

// renameFragment is the rename form with an error, for a Datastar patch.
func (d dashboard) renameFragment(r *http.Request, current session, slug string, form accountForm) templ.Component {
	name := ""
	if list, err := d.accounts.List(r.Context()); err == nil {
		if account, ok := findAccount(list, slug); ok {
			name = account.Name
		}
	}
	return renameForm(d.base+"/accounts/"+slug, current.csrf, name, form)
}

// finishForm ends a POST of an account form. On success the browser goes to
// the account with a notice. A FormError for a field of the form shows the
// form again with the error under the field: Datastar replaces the form
// element (replace, not morph: a morph keeps the typed client secret), a
// plain POST gets the whole page with status 400. rejected builds both from
// the form state.
func (d dashboard) finishForm(w http.ResponseWriter, r *http.Request, err error, done noticeKind, slug string, spec formSpec, rejected func(accountForm) (templ.Component, func())) {
	var invalid admin.FormError
	form, ok := accountForm{}, false
	if errors.As(err, &invalid) {
		form, ok = spec.rejected(r, invalid)
	}
	if !ok {
		if err == nil && datastarRequest(r) {
			// A redirect from an event stream needs an inline script, which
			// the CSP blocks; the page follows the goto signal instead.
			d.setNotice(w, done, slug)
			_ = datastar.NewSSE(w, r).PatchSignals([]byte(`{"goto":` + jsString(d.base+"/accounts/"+slug) + `}`))
			return
		}
		d.accountChange(w, r, err, done, slug)
		return
	}
	fragment, page := rejected(form)
	if datastarRequest(r) {
		_ = datastar.NewSSE(w, r).PatchElementTempl(fragment, datastar.WithMode(datastar.ElementPatchModeReplace))
		return
	}
	page()
}

func (d dashboard) deleteAccount(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	err := d.accounts.Delete(r.Context(), current.operator(r), slug)
	if errors.Is(err, admin.ErrAccountAuthorized) {
		d.redirectHome(w, r, noticeAuthorizedOnce, slug)
		return
	}
	if err == nil {
		d.setNotice(w, noticeDeleted, slug)
		http.Redirect(w, r, d.base+"/", http.StatusSeeOther)
		return
	}
	d.accountChange(w, r, err, "", slug)
}

func (d dashboard) disableAccount(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	d.accountChange(w, r, d.accounts.Disable(r.Context(), current.operator(r), slug), noticeDisabled, slug)
}

func (d dashboard) enableAccount(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	d.accountChange(w, r, d.accounts.Enable(r.Context(), current.operator(r), slug), noticeEnabled, slug)
}

func (d dashboard) authorizeAccount(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	target, nonce, err := d.accounts.Authorize(r.Context(), current.operator(r), current.token, slug)
	if err != nil {
		d.accountChange(w, r, err, "", slug)
		return
	}
	d.writeOAuthCookie(w, nonce, d.stateTTL)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// accountChange ends a change of one account: back to the accounts page with
// a notice that names the account.
func (d dashboard) accountChange(w http.ResponseWriter, r *http.Request, err error, done noticeKind, slug string) {
	var invalid admin.FormError
	switch {
	case err == nil:
		d.redirectHome(w, r, done, slug)
	case errors.As(err, &invalid), errors.Is(err, storage.ErrNotFound):
		d.redirectHome(w, r, noticeUnavailable, slug)
	default:
		serverError(w)
	}
}

// redirectHome shows the account after a change, with a notice.
func (d dashboard) redirectHome(w http.ResponseWriter, r *http.Request, kind noticeKind, slug string) {
	d.setNotice(w, kind, slug)
	target := d.base + "/accounts/" + slug
	if kind == noticeUnavailable {
		target = d.base + "/"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// callback finishes an OAuth consent. When the account is known, the
// operator goes back to the accounts page with a notice. The way back is a
// page that refreshes itself: a redirect from the provider's navigation would
// not carry the SameSite=Strict session cookie.
func (d dashboard) callback(w http.ResponseWriter, r *http.Request) {
	nonce := d.readOAuthCookie(r)
	if nonce != "" {
		d.writeOAuthCookie(w, "", -1)
	}
	result, err := d.accounts.Complete(r.Context(), r.URL.Query(), nonce, server.WebClientIP(r))
	if err != nil {
		serverError(w)
		return
	}
	slug := ""
	if result.AccountID != "" {
		list, err := d.accounts.List(r.Context())
		if err != nil {
			serverError(w)
			return
		}
		for _, account := range list {
			if account.ID == result.AccountID {
				slug = account.Slug
			}
		}
	}
	if slug == "" {
		render(w, r, result.Status, authorizationProblem(d.base, result.Message))
		return
	}
	// A failed attempt shows only in the account card, from the recorded
	// failure, so a toast would say it twice.
	if result.Status == http.StatusOK {
		d.setNotice(w, noticeAuthorized, slug)
	}
	render(w, r, result.Status, callbackRedirect(d.base, d.base+"/accounts/"+slug))
}

func (current session) operator(r *http.Request) admin.Actor {
	return admin.Actor{ID: current.actor, ClientIP: server.WebClientIP(r)}
}

// sortedAccounts is the order of the switcher: by name, then by ID, so the
// order stays the same whatever the status.
func sortedAccounts(list []storage.AccountSummary) []storage.AccountSummary {
	sorted := slices.Clone(list)
	slices.SortStableFunc(sorted, func(a, b storage.AccountSummary) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Slug, b.Slug)
	})
	return sorted
}

// sharedNames are the names that more than one account uses; the switcher
// shows the ID next to them.
func sharedNames(list []storage.AccountSummary) map[string]bool {
	count := map[string]int{}
	for _, account := range list {
		count[strings.ToLower(account.Name)]++
	}
	shared := map[string]bool{}
	for name, n := range count {
		if n > 1 {
			shared[name] = true
		}
	}
	return shared
}

// defaultAccount is the account home opens: the first one, by name, that
// needs action, else the first active one, else the first one.
func defaultAccount(list []storage.AccountSummary) storage.AccountSummary {
	sorted := sortedAccounts(list)
	rank := func(account storage.AccountSummary) int {
		switch account.Status {
		case accounts.StatusActive:
			return 1
		case accounts.StatusDisabled:
			return 2
		}
		return 0
	}
	best := sorted[0]
	for _, account := range sorted[1:] {
		if rank(account) < rank(best) {
			best = account
		}
	}
	return best
}

// statusLabel names a status, in the badge and in the switcher. A failed
// authorization is an event, not a status: it shows only in the card.
func statusLabel(status accounts.Status) string {
	switch status {
	case accounts.StatusActive:
		return "Active"
	case accounts.StatusDisabled:
		return "Disabled"
	case accounts.StatusReauthorizationRequired:
		return "Reauthorization required"
	}
	return "Pending authorization"
}

func statusTone(status accounts.Status) string {
	switch status {
	case accounts.StatusActive:
		return "success"
	case accounts.StatusDisabled:
		return "muted"
	case accounts.StatusReauthorizationRequired:
		return "destructive"
	}
	return "warning"
}

// credentialsRejected tells that Olist refused the client ID or secret, so
// editing them is the next step instead of trying again.
func credentialsRejected(account storage.AccountSummary) bool {
	return account.Status != accounts.StatusDisabled && account.Failure == accounts.FailureClient
}

// unverified tells that an active account has new credentials that no
// authorization has used yet.
func unverified(account storage.AccountSummary) bool {
	return account.Status == accounts.StatusActive && account.CredentialsUnverified && account.Failure == ""
}

// failureHelp says what to do after a failed authorization.
func failureHelp(failure accounts.Failure) string {
	switch failure {
	case accounts.FailureClient:
		return "Olist did not accept the client ID or secret. Check them in the Olist developer area, edit the credentials, then authorize again."
	case accounts.FailureDenied:
		return "Access was refused on the Olist consent page. Authorize again and allow the access."
	case accounts.FailureIdentity:
		return "The Olist login belongs to another company. Sign in to Olist with a login of this company and authorize again."
	}
	return "Olist did not complete the authorization. Try again. If it fails again, check the client ID and secret."
}

func statusHelp(account storage.AccountSummary) string {
	switch account.Status {
	case accounts.StatusActive:
		return "The gateway calls the Olist API for this account."
	case accounts.StatusDisabled:
		if account.HasTokens {
			return "API calls for this account are stopped. The tokens are kept."
		}
		return "API calls for this account are stopped."
	case accounts.StatusReauthorizationRequired:
		return "Olist no longer accepts the tokens. Sign in to Olist again to resume API calls."
	}
	return "Sign in to Olist to let the gateway call the API for this account."
}

func datastarRequest(r *http.Request) bool {
	return r.Header.Get("Datastar-Request") == "true"
}

// jsString is a JavaScript string literal of value that is safe in an HTML
// attribute.
func jsString(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func problemID(problem, id string) string {
	if problem == "" {
		return ""
	}
	return id
}

// relativeExpiry says when a token expires, for example "expires in 6 h" or
// "expired 2 h ago".
func relativeExpiry(expiry, now time.Time) string {
	left := expiry.Sub(now)
	if left > 0 {
		return "expires in " + span(left)
	}
	if -left < time.Minute {
		return "expired just now"
	}
	return "expired " + span(-left) + " ago"
}

// relativePast says how long ago something happened, for example "2 h ago".
func relativePast(at, now time.Time) string {
	if now.Sub(at) < time.Minute {
		return "just now"
	}
	return span(now.Sub(at)) + " ago"
}

func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under 1 min"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " h"
	default:
		return strconv.Itoa(int(d/(24*time.Hour))) + " d"
	}
}
