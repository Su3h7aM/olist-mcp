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
	"github.com/a-h/templ"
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
func (d dashboard) credentialsHome(w http.ResponseWriter, r *http.Request, current session) {
	list, err := d.credentials.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	if len(list) == 0 {
		http.Redirect(w, r, d.base+"/credentials/add", http.StatusSeeOther)
		return
	}
	d.datastarPolicy(w)
	note := d.takeNotice(w, r, credentialNames(list))
	render(w, r, http.StatusOK, credentialsView(d.base, current.csrf, "Credentials", list, time.Now(), note, nil))
}

func (d dashboard) addCredentialPage(w http.ResponseWriter, r *http.Request, current session) {
	d.showAddCredential(w, r, current, http.StatusOK, formState{id: formCredential})
}

func (d dashboard) showAddCredential(w http.ResponseWriter, r *http.Request, current session, status int, form formState) {
	first, err := d.noCredential(r)
	if err != nil {
		serverError(w)
		return
	}
	d.datastarPolicy(w)
	render(w, r, status, addCredentialPage(d.base, current.csrf, addCredentialForm(d.base, current.csrf, form, first)))
}

// noCredential tells whether there is no list that Cancel could go back to.
func (d dashboard) noCredential(r *http.Request) (bool, error) {
	list, err := d.credentials.List(r.Context())
	return len(list) == 0, err
}

// createCredential answers with the token. The answer is the only place that
// ever holds it, so it is not a redirect.
func (d dashboard) createCredential(w http.ResponseWriter, r *http.Request, current session) {
	created, err := d.credentials.Create(r.Context(), current.operator(r), r.PostForm.Get("name"))
	if err != nil {
		d.finishForm(w, r, err, d.credentialEnd("", ""), credentialSpec, func(form formState) (templ.Component, func()) {
			first, err := d.noCredential(r)
			return addCredentialForm(d.base, current.csrf, form, err == nil && first), func() { d.showAddCredential(w, r, current, http.StatusBadRequest, form) }
		})
		return
	}
	panel := createdCredential(d.credentialPath(created.Credential.ID), created)
	showAgain(w, r, panel, func() {
		d.datastarPolicy(w)
		render(w, r, http.StatusOK, addCredentialPage(d.base, current.csrf, panel))
	})
}

func (d dashboard) credentialPage(w http.ResponseWriter, r *http.Request, current session) {
	d.showCredential(w, r, current, http.StatusOK, formState{})
}

func (d dashboard) showCredential(w http.ResponseWriter, r *http.Request, current session, status int, rate formState) {
	list, err := d.credentials.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	credential, ok := findCredential(list, r.PathValue("id"))
	if !ok {
		d.notFound(w, r)
		return
	}
	accountList, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	rate.id = formRate
	if rate.values == nil {
		rate.values = map[string]string{"rate": rateText(credential)}
	}
	note := notice{}
	if status == http.StatusOK {
		note = d.takeNotice(w, r, credentialNames(list))
	}
	now := time.Now()
	view := rowDetail{
		title: credential.Name, url: d.credentialPath(credential.ID), back: d.base + "/credentials",
		body: credentialDetail(d.base, current.csrf, credential, accountList, rate, now, note),
	}
	d.showDetail(w, r, view, func(dialog templ.Component) {
		render(w, r, status, credentialsView(d.base, current.csrf, credential.Name, list, now, notice{}, dialog))
	})
}

func (d dashboard) setRate(w http.ResponseWriter, r *http.Request, current session) {
	id := r.PathValue("id")
	rate, err := admin.ParseRate(r.PostForm.Get("rate"))
	if err == nil {
		err = d.credentials.SetRate(r.Context(), current.operator(r), id, rate)
	}
	d.finishForm(w, r, err, d.credentialEnd(noticeRate, id), rateSpec, func(form formState) (templ.Component, func()) {
		stored := ""
		if credential, err := d.credentials.Get(r.Context(), id); err == nil {
			stored = rateText(credential)
		}
		return rateForm(d.credentialPath(id), current.csrf, stored, form), func() { d.showCredential(w, r, current, http.StatusBadRequest, form) }
	})
}

func (d dashboard) revokeCredential(w http.ResponseWriter, r *http.Request, current session) {
	id := r.PathValue("id")
	d.finishChange(w, r, d.credentials.Revoke(r.Context(), current.operator(r), id), d.credentialEnd(noticeRevoked, id))
}

func (d dashboard) removeAccess(w http.ResponseWriter, r *http.Request, current session) {
	id := r.PathValue("id")
	err := d.credentials.RemoveAccount(r.Context(), current.operator(r), id, r.PathValue("slug"))
	d.finishChange(w, r, err, d.credentialEnd(noticeAccessRemoved, id))
}

func findCredential(list []storage.Credential, id string) (storage.Credential, bool) {
	for _, credential := range list {
		if credential.ID == id {
			return credential, true
		}
	}
	return storage.Credential{}, false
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
	status     accounts.Status
	grants     []storage.OperationGrant
}

// credentialAccess lists the granted accounts of a credential, by name, with
// their grants.
func credentialAccess(credential storage.Credential, list []storage.AccountSummary) []accountAccess {
	var result []accountAccess
	for _, account := range sortedAccounts(list) {
		if !slices.Contains(credential.Accounts, account.Slug) {
			continue
		}
		result = append(result, accountAccess{slug: account.Slug, name: account.Name, status: account.Status, grants: grantsOf(credential, account.Slug)})
	}
	return result
}

func grantsOf(credential storage.Credential, slug string) []storage.OperationGrant {
	var grants []storage.OperationGrant
	for _, grant := range credential.Operations {
		if grant.AccountSlug == slug {
			grants = append(grants, grant)
		}
	}
	return grants
}
