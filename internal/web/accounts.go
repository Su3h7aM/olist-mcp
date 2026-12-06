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
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

const pagePolicy = "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

// accountForms holds the state of the forms on the account page.
type accountForms struct {
	rename, credentials formState
	budget              budgetState
}

// home lists the accounts. With no account, it opens the form to add one.
func (d dashboard) home(w http.ResponseWriter, r *http.Request, current session) error {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return err
	}
	if len(list) == 0 {
		http.Redirect(w, r, d.base+"/add", http.StatusSeeOther)
		return nil
	}
	note := d.takeNotice(w, r, accountNames(list))
	return d.show(w, r, current, http.StatusOK, d.accountsPage("Accounts", list, time.Now(), note))
}

func (d dashboard) accountsPage(title string, list []storage.AccountSummary, now time.Time, note notice) Page {
	return Page{Title: title, Section: sectionAccounts, Content: accountsList(d.base, list, now, note)}
}

// accountsLive is the poll of the account list: its rows.
func (d dashboard) accountsLive(r *http.Request, _ session) ([]templ.Component, error) {
	list, err := d.accounts.List(r.Context())
	return []templ.Component{accountRows(d.base, list, time.Now())}, err
}

func (d dashboard) accountPage(w http.ResponseWriter, r *http.Request, current session) error {
	return d.showAccount(w, r, current, http.StatusOK, accountForms{})
}

func (d dashboard) showAccount(w http.ResponseWriter, r *http.Request, current session, status int, forms accountForms) error {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return err
	}
	account, ok := findAccount(list, r.PathValue("slug"))
	if !ok {
		return errNoPage
	}
	note := notice{}
	if status == http.StatusOK {
		note = d.takeNotice(w, r, accountNames(list))
	}
	now := time.Now()
	return d.showDetail(w, r, current, status, d.accountView(current, account, forms, now, note), d.accountsPage(account.Name, list, now, notice{}))
}

func (d dashboard) accountView(current session, account storage.AccountSummary, forms accountForms, now time.Time, note notice) Detail {
	forms.rename.formSpec, forms.credentials.formSpec = renameSpec, credentialsSpec
	if forms.rename.values == nil {
		forms.rename.values = map[string]string{"name": account.Name}
	}
	if forms.credentials.values == nil {
		forms.credentials.values = map[string]string{"client_id": account.ClientID}
	}
	budget := d.accountBudget(account)
	if !forms.budget.submitted {
		forms.budget.input = budgetInputOf(account.Budget, budget.DefaultPercent)
		forms.budget.formSpec = budgetSpecFor(len(forms.budget.input.Rows))
	}
	return Detail{
		Title: account.Name, Address: d.accountPath(account.Slug), Back: d.base + "/",
		Body: accountDetail(d.base, current.csrf, budget, forms, now, note),
	}
}

func (d dashboard) accountPath(slug string) string { return d.base + "/accounts/" + slug }

func findAccount(list []storage.AccountSummary, slug string) (storage.AccountSummary, bool) {
	at := slices.IndexFunc(list, func(account storage.AccountSummary) bool { return account.Slug == slug })
	if at < 0 {
		return storage.AccountSummary{}, false
	}
	return list[at], true
}

// addPage serves the Add account form.
func (d dashboard) addPage(w http.ResponseWriter, r *http.Request, current session) error {
	return d.showAddPage(w, r, current, http.StatusOK, formState{formSpec: addSpec})
}

func (d dashboard) showAddPage(w http.ResponseWriter, r *http.Request, current session, status int, form formState) error {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return err
	}
	first := len(list) == 0
	target := newAddTarget(r, d.base+"/accounts", d.base+"/", first)
	if r.URL.Query().Get("from") == "sync" {
		target = newAddTarget(r, d.base+"/accounts"+syncAddQuery, d.base+"/sync", false)
	}
	body := addAccountForm(current.csrf, form, target)
	view := Detail{Title: "Add account", Address: d.base + "/add", Back: target.back, Width: components.WideDialog, Body: body}
	return d.showAdd(w, r, current, status, view, sectionAccounts, addAccountPage(first, body))
}

const syncAddQuery = "?from=sync"

// datastarPolicy lets a page run Datastar, which evaluates expressions, and
// send forms to the consent origin.
func (d dashboard) datastarPolicy(w http.ResponseWriter) {
	policy := pagePolicy
	if d.consentOrigin != "" {
		policy += " " + d.consentOrigin
	}
	w.Header().Set("Content-Security-Policy", policy+"; script-src 'self' 'unsafe-eval'")
}

func (d dashboard) addAccount(w http.ResponseWriter, r *http.Request, current session) error {
	slug := r.PostForm.Get("slug")
	secret := []byte(r.PostForm.Get("client_secret"))
	defer clear(secret)
	err := d.accounts.Add(r.Context(), current.operator(r), slug, r.PostForm.Get("name"), r.PostForm.Get("client_id"), secret)
	if err == nil && inDialog(r) {
		return d.finishAddAccount(w, r, current, slug)
	}
	return d.finishForm(w, r, err, d.accountEnd(noticeAdded, slug), addSpec, func(form formState) error {
		return d.showAddPage(w, r, current, http.StatusBadRequest, form)
	})
}

func (d dashboard) finishAddAccount(w http.ResponseWriter, r *http.Request, current session, slug string) error {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return err
	}
	account, ok := findAccount(list, slug)
	if !ok {
		// No route names this account: the write that made it is at fault.
		return storage.ErrNotFound
	}
	now := time.Now()
	var rows templ.Component = accountRows(d.base, list, now)
	if r.URL.Query().Get("from") == "sync" {
		sync, _, err := d.loadSync(r)
		if err != nil {
			return err
		}
		rows = syncListUpdate(d.base, sync)
	}
	view := d.accountView(current, account, accountForms{}, now, noticeFor(noticeAdded, account.Name))
	stream := datastar.NewSSE(w, r)
	if replaceDetail(stream, view) == nil {
		_ = stream.PatchElementTempl(rows)
	}
	return nil
}

func (d dashboard) renameAccount(w http.ResponseWriter, r *http.Request, current session) error {
	slug := r.PathValue("slug")
	err := d.accounts.Rename(r.Context(), current.operator(r), slug, r.PostForm.Get("name"))
	return d.finishForm(w, r, err, d.accountEnd(noticeRenamed, slug), renameSpec, func(form formState) error {
		return d.showAccount(w, r, current, http.StatusBadRequest, accountForms{rename: form})
	})
}

func (d dashboard) editCredentials(w http.ResponseWriter, r *http.Request, current session) error {
	slug := r.PathValue("slug")
	secret := []byte(r.PostForm.Get("client_secret"))
	defer clear(secret)
	err := d.accounts.EditCredentials(r.Context(), current.operator(r), slug, r.PostForm.Get("client_id"), secret)
	return d.finishForm(w, r, err, d.accountEnd(noticeCredentials, slug), credentialsSpec, func(form formState) error {
		return d.showAccount(w, r, current, http.StatusBadRequest, accountForms{credentials: form})
	})
}

func (d dashboard) deleteAccount(w http.ResponseWriter, r *http.Request, current session) error {
	slug := r.PathValue("slug")
	err := d.accounts.Delete(r.Context(), current.operator(r), slug)
	switch {
	case errors.Is(err, admin.ErrAccountAuthorized):
		return d.accountChange(w, r, nil, noticeAuthorizedOnce, slug)
	case err == nil:
		d.setNotice(w, noticeDeleted, slug)
		goTo(w, r, d.base+"/")
		return nil
	}
	return d.accountChange(w, r, err, "", slug)
}

func (d dashboard) disableAccount(w http.ResponseWriter, r *http.Request, current session) error {
	slug := r.PathValue("slug")
	return d.accountChange(w, r, d.accounts.Disable(r.Context(), current.operator(r), slug), noticeDisabled, slug)
}

func (d dashboard) enableAccount(w http.ResponseWriter, r *http.Request, current session) error {
	slug := r.PathValue("slug")
	return d.accountChange(w, r, d.accounts.Enable(r.Context(), current.operator(r), slug), noticeEnabled, slug)
}

func (d dashboard) authorizeAccount(w http.ResponseWriter, r *http.Request, current session) error {
	slug := r.PathValue("slug")
	target, nonce, err := d.accounts.Authorize(r.Context(), current.operator(r), current.token, slug)
	if err != nil {
		return d.accountChange(w, r, err, "", slug)
	}
	d.writeOAuthCookie(w, nonce, d.stateTTL)
	goTo(w, r, target)
	return nil
}

// accountEnd is the end of a change of one account: its page, with a notice
// that names it.
func (d dashboard) accountEnd(done noticeKind, slug string) changeEnd {
	return changeEnd{done: done, subject: slug, page: d.accountPath(slug), gone: noticeUnavailable, home: d.base + "/"}
}

// accountChange ends a change of one account that has no form to show again.
func (d dashboard) accountChange(w http.ResponseWriter, r *http.Request, err error, done noticeKind, slug string) error {
	return d.finishChange(w, r, err, d.accountEnd(done, slug))
}

// callback finishes an OAuth consent. When the account is known, the
// operator goes back to the accounts page with a notice. The way back is a
// page that refreshes itself: a redirect from the provider's navigation would
// not carry the SameSite=Strict session cookie.
func (d dashboard) callback(w http.ResponseWriter, r *http.Request) error {
	nonce := d.readOAuthCookie(r)
	if nonce != "" {
		d.writeOAuthCookie(w, "", -1)
	}
	result, err := d.accounts.Complete(r.Context(), r.URL.Query(), nonce, server.WebClientIP(r))
	if err != nil {
		return err
	}
	slug := ""
	if result.AccountID != "" {
		list, err := d.accounts.List(r.Context())
		if err != nil {
			return err
		}
		for _, account := range list {
			if account.ID == result.AccountID {
				slug = account.Slug
			}
		}
	}
	if slug == "" {
		return render(w, r, http.StatusBadRequest, layout(Page{Title: "Account authorization", base: d.base, Content: authorizationProblem(d.base, result.Message)}))
	}
	// A failed attempt shows only in the account card, from the recorded
	// failure, so a toast would say it twice.
	if result.Status == http.StatusOK {
		d.setNotice(w, noticeAuthorized, slug)
	}
	// The answer is 200 also after a failure: a reverse proxy can replace an
	// error answer with its own page, and then the way back is lost (D0087).
	target := d.accountPath(slug)
	return render(w, r, http.StatusOK, layout(Page{Title: "Account authorization", base: d.base, refresh: target, Content: callbackRedirect(target)}))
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

// badge is the text and the tone of a status badge.
type badge struct{ label, tone string }

// accountBadges name each status. A failed authorization is an event, not a
// status: it shows apart from the badge. An unknown status counts as pending.
var accountBadges = map[accounts.Status]badge{
	accounts.StatusActive:                  {"Active", "success"},
	accounts.StatusDisabled:                {"Disabled", "muted"},
	accounts.StatusReauthorizationRequired: {"Reauthorization required", "destructive"},
}

func statusBadge(status accounts.Status) templ.Component {
	return accountBadge(status).component()
}

func (b badge) component() templ.Component { return components.Badge(b.tone, b.label) }

func accountBadge(status accounts.Status) badge {
	if found, ok := accountBadges[status]; ok {
		return found
	}
	return badge{"Pending authorization", "warning"}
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

// disableText says what disabling an account does.
func disableText(account storage.AccountSummary) string {
	text := "API calls for " + account.Name + " stop until you enable the account again."
	if account.HasTokens {
		text += " The tokens are kept."
	}
	return text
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
