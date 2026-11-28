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

// credentialsHome opens the first active credential by name. With no
// credential, it opens the form to add one.
func (d dashboard) credentialsHome(w http.ResponseWriter, r *http.Request, _ session) {
	list, err := d.credentials.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	target := d.base + "/credentials/add"
	if len(list) > 0 {
		target = d.credentialPath(defaultCredential(list).ID)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (d dashboard) addCredentialPage(w http.ResponseWriter, r *http.Request, current session) {
	d.showAddCredential(w, r, current, http.StatusOK, formState{id: formCredential})
}

func (d dashboard) showAddCredential(w http.ResponseWriter, r *http.Request, current session, status int, form formState) {
	back, err := d.backCredential(r)
	if err != nil {
		serverError(w)
		return
	}
	d.datastarPolicy(w)
	render(w, r, status, addCredentialPage(d.base, current.csrf, addCredentialForm(d.base, current.csrf, form, back)))
}

// backCredential is the credential that Cancel on Add credential goes back to:
// the one the operator came from, else the default one; empty when there is
// none.
func (d dashboard) backCredential(r *http.Request) (string, error) {
	list, err := d.credentials.List(r.Context())
	if err != nil || len(list) == 0 {
		return "", err
	}
	if from, ok := findCredential(list, r.FormValue("from")); ok {
		return from.ID, nil
	}
	return defaultCredential(list).ID, nil
}

// createCredential answers with the token. The answer is the only place that
// ever holds it, so it is not a redirect.
func (d dashboard) createCredential(w http.ResponseWriter, r *http.Request, current session) {
	created, err := d.credentials.Create(r.Context(), current.operator(r), r.PostForm.Get("name"))
	if err != nil {
		d.finishForm(w, r, err, d.credentialEnd("", ""), credentialSpec, func(form formState) (templ.Component, func()) {
			back, _ := d.backCredential(r)
			return addCredentialForm(d.base, current.csrf, form, back), func() { d.showAddCredential(w, r, current, http.StatusBadRequest, form) }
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
	d.datastarPolicy(w)
	render(w, r, status, credentialView(d.base, current.csrf, list, credential, accountList, rate, time.Now(), note))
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

// sortedCredentials is the order of the switcher: by name, then by ID.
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

// defaultCredential is the first active credential by name, else the first.
func defaultCredential(list []storage.Credential) storage.Credential {
	sorted := sortedCredentials(list)
	for _, credential := range sorted {
		if !revoked(credential) {
			return credential
		}
	}
	return sorted[0]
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
