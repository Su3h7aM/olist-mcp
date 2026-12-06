package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

// credentialEnd is the end of a change of one credential: its page, with a
// notice that names it.
func (d dashboard) credentialEnd(done noticeKind, id string) changeEnd {
	return changeEnd{
		done: done, subject: id, page: d.credentialPath(id),
		gone: noticeStale, home: d.base + "/credentials",
		revoked: noticeAlreadyRevoked,
	}
}

func (d dashboard) credentialPath(id string) string { return d.base + "/credentials/" + id }

// credentialsHome lists the credentials. With no credential, it opens the form
// to add one.
func (d dashboard) credentialsHome(w http.ResponseWriter, r *http.Request, current session) error {
	list, err := d.credentials.List(r.Context())
	if err != nil {
		return err
	}
	if len(list) == 0 {
		http.Redirect(w, r, d.base+"/credentials/add", http.StatusSeeOther)
		return nil
	}
	note := d.takeNotice(w, r, credentialNames(list))
	return render(w, r, http.StatusOK, credentialsView(d.base, current.csrf, "Credentials", list, time.Now(), note, nil))
}

// credentialsLive is the poll of the credential list: its rows.
func (d dashboard) credentialsLive(r *http.Request, _ session) ([]templ.Component, error) {
	list, err := d.credentials.List(r.Context())
	return []templ.Component{credentialRows(d.base, list, time.Now())}, err
}

func (d dashboard) addCredentialPage(w http.ResponseWriter, r *http.Request, current session) error {
	return d.showAddCredential(w, r, current, http.StatusOK, formState{formSpec: credentialSpec})
}

func (d dashboard) showAddCredential(w http.ResponseWriter, r *http.Request, current session, status int, form formState) error {
	list, err := d.credentials.List(r.Context())
	if err != nil {
		return err
	}
	// With no credential, Cancel has no list to go back to.
	target := d.addCredentialTarget(r, len(list) == 0)
	body := addCredentialForm(current.csrf, form, target)
	if opensDetail(r) {
		openDetailDialog(w, r, rowDetail{title: "Add credential", url: d.base + "/credentials/add", back: target.back, width: components.WideDialog, body: body})
		return nil
	}
	return render(w, r, status, addCredentialPage(d.base, current.csrf, body))
}

func (d dashboard) addCredentialTarget(r *http.Request, first bool) addFormTarget {
	path := d.base + "/credentials"
	target := addFormTarget{action: path, back: path, dialog: opensDetail(r) || inDialog(r)}
	if first && !target.dialog {
		target.back = ""
	}
	return target
}

const copyToken = "const source = document.getElementById(el.dataset.copy); if (!source) return; " +
	"const copy = navigator.clipboard ? navigator.clipboard.writeText(source.textContent.trim()) : Promise.reject(); " +
	"copy.then(() => $_copyStatus = 'Copied.').catch(() => { window.getSelection().selectAllChildren(source); $_copyStatus = 'Press Ctrl+C or ⌘C to copy the selected token.' })"

// createCredential answers with the token. The answer is the only place that
// ever holds it, so it is not a redirect.
func (d dashboard) createCredential(w http.ResponseWriter, r *http.Request, current session) error {
	created, err := d.credentials.Create(r.Context(), current.operator(r), r.PostForm.Get("name"))
	if err != nil {
		return d.finishForm(w, r, err, d.credentialEnd("", ""), credentialSpec, func(form formState) error {
			return d.showAddCredential(w, r, current, http.StatusBadRequest, form)
		})
	}
	path := d.credentialPath(created.Credential.ID)
	if inDialog(r) {
		view := rowDetail{title: created.Credential.Name + " created", url: path, body: createdCredential(path, created, true)}
		stream := datastar.NewSSE(w, r)
		if replaceDetail(stream, view) == nil {
			if list, err := d.credentials.List(r.Context()); err == nil {
				_ = stream.PatchElementTempl(credentialRows(d.base, list, time.Now()))
			}
		}
		return nil
	}
	panel := createdCredential(path, created, false)
	return showAgain(w, r, panel, func() error {
		return render(w, r, http.StatusOK, addCredentialPage(d.base, current.csrf, panel))
	})
}

func (d dashboard) credentialPage(w http.ResponseWriter, r *http.Request, current session) error {
	return d.showCredential(w, r, current, http.StatusOK, formState{})
}

func (d dashboard) showCredential(w http.ResponseWriter, r *http.Request, current session, status int, rate formState) error {
	data, err := d.readCredential(r)
	if err != nil {
		return err
	}
	rate.formSpec = rateSpec
	if rate.values == nil {
		rate.values = map[string]string{"rate": rateText(data.credential)}
	}
	note := notice{}
	if status == http.StatusOK {
		note = d.takeNotice(w, r, credentialNames(data.list))
	}
	now := time.Now()
	return d.showDetail(w, r, d.credentialView(current, data, rate, now, note), func(dialog templ.Component) error {
		return render(w, r, status, credentialsView(d.base, current.csrf, data.credential.Name, data.list, now, notice{}, dialog))
	})
}

// credentialData is what the detail of one credential shows, with the list that
// holds its row.
type credentialData struct {
	credential storage.Credential
	list       []storage.Credential
	accounts   []storage.AccountSummary
	denials    denialsByAccount
}

// readCredential reads the credential of the path; the error is
// storage.ErrNotFound when there is none.
func (d dashboard) readCredential(r *http.Request) (data credentialData, err error) {
	if data.list, err = d.credentials.List(r.Context()); err != nil {
		return data, err
	}
	var found bool
	if data.credential, found = findCredential(data.list, r.PathValue("id")); !found {
		return data, storage.ErrNotFound
	}
	if data.accounts, err = d.accounts.List(r.Context()); err == nil {
		data.denials, err = d.olistDenials(r, data.credential.Accounts)
	}
	return data, err
}

func (d dashboard) credentialView(current session, data credentialData, rate formState, now time.Time, note notice) rowDetail {
	return rowDetail{
		title: data.credential.Name, url: d.credentialPath(data.credential.ID), back: d.base + "/credentials", width: components.WideDialog,
		body: credentialDetail(d.base, current.csrf, data.credential, data.accounts, data.denials, rate, now, note),
	}
}

// finishAccess ends a change of access. From the dialog of the credential, the
// dialog shows the credential as it is saved, with the notice, and the row in
// the list follows. Everything else ends like finishChange.
func (d dashboard) finishAccess(w http.ResponseWriter, r *http.Request, current session, err error, done noticeKind) error {
	id := r.PathValue("id")
	if err != nil || !inDialog(r) {
		return d.finishChange(w, r, err, d.credentialEnd(done, id))
	}
	data, err := d.readCredential(r)
	if err != nil {
		return err
	}
	rate := formState{formSpec: rateSpec, values: map[string]string{"rate": rateText(data.credential)}}
	now := time.Now()
	stream := datastar.NewSSE(w, r)
	if replaceDetail(stream, d.credentialView(current, data, rate, now, noticeFor(done, data.credential.Name))) != nil {
		return nil
	}
	shared := sharedNames(data.list, credentialName)
	_ = stream.PatchElementTempl(credentialRow(d.base, data.credential, shared[strings.ToLower(data.credential.Name)], now))
	return nil
}

func (d dashboard) setRate(w http.ResponseWriter, r *http.Request, current session) error {
	id := r.PathValue("id")
	rate, err := admin.ParseRate(r.PostForm.Get("rate"))
	if err == nil {
		err = d.credentials.SetRate(r.Context(), current.operator(r), id, rate)
	}
	return d.finishForm(w, r, err, d.credentialEnd(noticeRate, id), rateSpec, func(form formState) error {
		return d.showCredential(w, r, current, http.StatusBadRequest, form)
	})
}

func (d dashboard) revokeCredential(w http.ResponseWriter, r *http.Request, current session) error {
	id := r.PathValue("id")
	return d.finishChange(w, r, d.credentials.Revoke(r.Context(), current.operator(r), id), d.credentialEnd(noticeRevoked, id))
}

func (d dashboard) removeAccess(w http.ResponseWriter, r *http.Request, current session) error {
	err := d.credentials.RemoveAccount(r.Context(), current.operator(r), r.PathValue("id"), r.PathValue("slug"))
	return d.finishAccess(w, r, current, err, noticeAccessRemoved)
}

func findCredential(list []storage.Credential, id string) (storage.Credential, bool) {
	at := slices.IndexFunc(list, func(credential storage.Credential) bool { return credential.ID == id })
	if at < 0 {
		return storage.Credential{}, false
	}
	return list[at], true
}

// sortedCredentials is the order of the list: by name, then by ID.
func sortedCredentials(list []storage.Credential) []storage.Credential {
	sorted := slices.Clone(list)
	slices.SortStableFunc(sorted, func(a, b storage.Credential) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return sorted
}

func revoked(credential storage.Credential) bool {
	return credential.Status == storage.CredentialStatusRevoked
}

func credentialName(credential storage.Credential) string { return credential.Name }

// credentialNames names a credential by its ID, for a notice.
func credentialNames(list []storage.Credential) func(string) string {
	return func(id string) string {
		credential, _ := findCredential(list, id)
		return credential.Name
	}
}

// accessSummary says on how many accounts a credential can read.
func accessSummary(credential storage.Credential) string {
	switch len(credential.Accounts) {
	case 0:
		return "No access"
	case 1:
		return "1 account"
	}
	return strconv.Itoa(len(credential.Accounts)) + " accounts"
}

func rateText(credential storage.Credential) string {
	if credential.RatePerMinute == nil {
		return ""
	}
	return strconv.Itoa(*credential.RatePerMinute)
}

// accountAccess is what a credential can read on one account.
type accountAccess struct {
	slug, name string
	// shared is set when another account has the same name.
	shared bool
	status accounts.Status
	grants []storage.ModuleGrant
}

// credentialAccess lists the granted accounts of a credential, by name, with
// their grants.
func credentialAccess(credential storage.Credential, list []storage.AccountSummary) []accountAccess {
	var result []accountAccess
	shared := sharedNames(list, accountName)
	for _, account := range sortedAccounts(list) {
		if !slices.Contains(credential.Accounts, account.Slug) {
			continue
		}
		result = append(result, accountAccess{slug: account.Slug, name: account.Name, shared: shared[strings.ToLower(account.Name)], status: account.Status, grants: admin.GrantsOf(credential, account.Slug)})
	}
	return result
}
