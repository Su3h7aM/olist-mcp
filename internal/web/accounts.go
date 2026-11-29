package web

import (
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
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

const pagePolicy = "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

// accountForms holds the state of the forms on the account page.
type accountForms struct {
	rename, credentials, budget formState
}

// home lists the accounts. With no account, it opens the form to add one.
func (d dashboard) home(w http.ResponseWriter, r *http.Request, current session) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	if len(list) == 0 {
		http.Redirect(w, r, d.base+"/add", http.StatusSeeOther)
		return
	}
	note := d.takeNotice(w, r, accountNames(list))
	render(w, r, http.StatusOK, accountsView(d.base, current.csrf, "Accounts", list, time.Now(), note, nil))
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
	note := notice{}
	if status == http.StatusOK {
		note = d.takeNotice(w, r, accountNames(list))
	}
	now := time.Now()
	view := d.accountView(current, account, forms, now, note)
	d.showDetail(w, r, view, func(dialog templ.Component) {
		render(w, r, status, accountsView(d.base, current.csrf, account.Name, list, now, notice{}, dialog))
	})
}

func (d dashboard) accountView(current session, account storage.AccountSummary, forms accountForms, now time.Time, note notice) rowDetail {
	forms.rename.id, forms.credentials.id, forms.budget.id = formRename, formCredentials, formBudget
	if forms.rename.values == nil {
		forms.rename.values = map[string]string{"name": account.Name}
	}
	if forms.credentials.values == nil {
		forms.credentials.values = map[string]string{"client_id": account.ClientID}
	}
	if forms.budget.values == nil {
		forms.budget.values = map[string]string{
			admin.BudgetReadField: strconv.Itoa(account.BudgetShare.ReadPercent), admin.BudgetWriteField: strconv.Itoa(account.BudgetShare.WritePercent),
		}
	}
	return rowDetail{
		title: account.Name, url: d.accountPath(account.Slug), back: d.base + "/",
		body: accountDetail(d.base, current.csrf, account, forms, now, note),
	}
}

func (d dashboard) accountPath(slug string) string { return d.base + "/accounts/" + slug }

func findAccount(list []storage.AccountSummary, slug string) (storage.AccountSummary, bool) {
	for _, account := range list {
		if account.Slug == slug {
			return account, true
		}
	}
	return storage.AccountSummary{}, false
}

// addPage serves the Add account form.
func (d dashboard) addPage(w http.ResponseWriter, r *http.Request, current session) {
	d.showAddPage(w, r, current, http.StatusOK, formState{id: formAdd})
}

func (d dashboard) showAddPage(w http.ResponseWriter, r *http.Request, current session, status int, form formState) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	first := len(list) == 0
	target := d.addAccountTarget(r, first)
	body := addAccountForm(current.csrf, form, target)
	if opensDetail(r) {
		view := rowDetail{title: "Add account", url: d.base + "/add", back: target.back, wide: true, body: body}
		openDetailDialog(w, r, view)
		return
	}
	render(w, r, status, addAccountPage(d.base, current.csrf, first, body))
}

const syncAddQuery = "?from=sync"

func (d dashboard) addAccountTarget(r *http.Request, first bool) addFormTarget {
	target := addFormTarget{action: d.base + "/accounts", back: d.base + "/", dialog: opensDetail(r) || inDialog(r)}
	if r.URL.Query().Get("from") == "sync" {
		target.action += syncAddQuery
		target.back = d.base + "/sync"
	} else if first && !target.dialog {
		target.back = ""
	}
	return target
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
	if err == nil && inDialog(r) {
		d.finishAddAccount(w, r, current, slug)
		return
	}
	d.finishForm(w, r, err, d.accountEnd(noticeAdded, slug), addSpec, func(form formState) (templ.Component, func()) {
		list, err := d.accounts.List(r.Context())
		first := err == nil && len(list) == 0
		return addAccountForm(current.csrf, form, d.addAccountTarget(r, first)), func() { d.showAddPage(w, r, current, http.StatusBadRequest, form) }
	})
}

func (d dashboard) finishAddAccount(w http.ResponseWriter, r *http.Request, current session, slug string) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	account, ok := findAccount(list, slug)
	if !ok {
		d.notFound(w, r)
		return
	}
	now := time.Now()
	var rows templ.Component = accountRows(d.base, list, now)
	if r.URL.Query().Get("from") == "sync" {
		sync, _, ok := d.loadSync(w, r)
		if !ok {
			return
		}
		rows = syncListUpdate(d.base, sync)
	}
	view := d.accountView(current, account, accountForms{}, now, noticeFor(noticeAdded, account.Name))
	stream := datastar.NewSSE(w, r)
	if replaceDetail(stream, view) == nil {
		_ = stream.PatchElementTempl(rows)
	}
}

func (d dashboard) renameAccount(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	err := d.accounts.Rename(r.Context(), current.operator(r), slug, r.PostForm.Get("name"))
	d.finishForm(w, r, err, d.accountEnd(noticeRenamed, slug), renameSpec, func(form formState) (templ.Component, func()) {
		return d.renameFragment(r, current, slug, form), func() { d.showAccount(w, r, current, http.StatusBadRequest, accountForms{rename: form}) }
	})
}

func (d dashboard) editBudget(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	err := d.accounts.EditBudget(r.Context(), current.operator(r), slug, r.PostForm.Get(admin.BudgetReadField), r.PostForm.Get(admin.BudgetWriteField))
	d.finishForm(w, r, err, d.accountEnd(noticeBudget, slug), budgetSpec, func(form formState) (templ.Component, func()) {
		var stored accounts.BudgetShare
		if list, err := d.accounts.List(r.Context()); err == nil {
			if account, ok := findAccount(list, slug); ok {
				stored = account.BudgetShare
			}
		}
		return budgetForm(d.accountPath(slug), current.csrf, stored, form), func() { d.showAccount(w, r, current, http.StatusBadRequest, accountForms{budget: form}) }
	})
}

func (d dashboard) editCredentials(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	secret := []byte(r.PostForm.Get("client_secret"))
	defer clear(secret)
	err := d.accounts.EditCredentials(r.Context(), current.operator(r), slug, r.PostForm.Get("client_id"), secret)
	d.finishForm(w, r, err, d.accountEnd(noticeCredentials, slug), credentialsSpec, func(form formState) (templ.Component, func()) {
		return credentialsForm(d.accountPath(slug), current.csrf, form), func() { d.showAccount(w, r, current, http.StatusBadRequest, accountForms{credentials: form}) }
	})
}

// renameFragment is the rename form with an error, for a Datastar patch.
func (d dashboard) renameFragment(r *http.Request, current session, slug string, form formState) templ.Component {
	name := ""
	if list, err := d.accounts.List(r.Context()); err == nil {
		if account, ok := findAccount(list, slug); ok {
			name = account.Name
		}
	}
	return renameForm(d.accountPath(slug), current.csrf, name, form)
}

func (d dashboard) deleteAccount(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	err := d.accounts.Delete(r.Context(), current.operator(r), slug)
	if errors.Is(err, admin.ErrAccountAuthorized) {
		d.accountChange(w, r, nil, noticeAuthorizedOnce, slug)
		return
	}
	if err == nil {
		d.setNotice(w, noticeDeleted, slug)
		goTo(w, r, d.base+"/")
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
	goTo(w, r, target)
}

// accountEnd is the end of a change of one account: its page, with a notice
// that names it.
func (d dashboard) accountEnd(done noticeKind, slug string) changeEnd {
	return changeEnd{done: done, subject: slug, page: d.accountPath(slug), gone: noticeUnavailable, home: d.base + "/"}
}

// accountChange ends a change of one account that has no form to show again.
func (d dashboard) accountChange(w http.ResponseWriter, r *http.Request, err error, done noticeKind, slug string) {
	d.finishChange(w, r, err, d.accountEnd(done, slug))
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

// compareAccounts is the order of account lists: by name, then by ID, so the
// order stays the same whatever the status.
func compareAccounts(a, b storage.AccountSummary) int {
	if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
		return c
	}
	return strings.Compare(a.Slug, b.Slug)
}

// sortedAccounts is a copy of the list in the order of compareAccounts.
func sortedAccounts(list []storage.AccountSummary) []storage.AccountSummary {
	sorted := slices.Clone(list)
	slices.SortStableFunc(sorted, compareAccounts)
	return sorted
}

// sharedNames are the names that more than one item of a list uses; the list
// shows the ID next to them.
func sharedNames[T any](list []T, name func(T) string) map[string]bool {
	count := map[string]int{}
	for _, item := range list {
		count[strings.ToLower(name(item))]++
	}
	shared := map[string]bool{}
	for name, n := range count {
		if n > 1 {
			shared[name] = true
		}
	}
	return shared
}

func accountName(account storage.AccountSummary) string { return account.Name }

// accountNames names an account by its slug, for a notice.
func accountNames(list []storage.AccountSummary) func(string) string {
	return func(slug string) string {
		if account, ok := findAccount(list, slug); ok {
			return account.Name
		}
		return slug
	}
}

// statusLabel names a status in its badge. A failed authorization is an event,
// not a status: it shows apart from the badge.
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

// exactTime is the exact UTC time, for the title of a relative one.
func exactTime(at time.Time) string { return at.UTC().Format("02 Jan 2006 15:04 UTC") }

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
