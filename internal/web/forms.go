package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

// formState is the state of a short form (for example add or rename) after the
// server rejected it: the entered values and the field at fault.
// It never holds the client secret: the operator types it again, and again
// is the line under the secret field when a typed secret was cleared.
type formState struct {
	id             string
	values         map[string]string
	field, problem string
	again          string
}

// IDs of the short forms. The prefix is the ID of the form element
// ("<prefix>-form") and of its fields ("<prefix>-<name>").
const (
	formAdd         = "add"
	formRename      = "rename"
	formCredentials = "credentials"
	formCredential  = "credential"
	formRate        = "rate"
	formBudget      = "budget"
)

func (f formState) rejected() bool { return f.field != "" }

func (f formState) fieldID(name string) string { return f.id + "-" + name }

// note is the line under a field: its error, a request to type a cleared
// secret again, or the hint. problem tells the error style.
func (f formState) note(name, hint string) (text string, problem bool) {
	switch {
	case f.field == name:
		return f.problem, true
	case name == "client_secret" && f.again != "":
		return f.again, true
	}
	return hint, false
}

func (f formState) input(name, hint string, args components.InputArgs) components.InputArgs {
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
	credentialSpec  = formSpec{id: formCredential, keep: []string{"name"}}
	rateSpec        = formSpec{id: formRate, keep: []string{"rate"}}
	budgetSpec      = formSpec{id: formBudget, keep: []string{admin.BudgetReadField, admin.BudgetWriteField}}
)

// rejected returns the form state after a FormError, and false when the
// error is not about a field of this form (for example a bad slug in the
// URL of a rename).
func (spec formSpec) rejected(r *http.Request, invalid admin.FormError) (formState, bool) {
	if !slices.Contains(spec.keep, invalid.Field) && !(spec.again != "" && invalid.Field == "client_secret") {
		return formState{}, false
	}
	form := formState{id: spec.id, values: map[string]string{}, field: invalid.Field, problem: invalid.Message}
	if spec.again != "" && r.PostForm.Get("client_secret") != "" {
		form.again = spec.again
	}
	for _, name := range spec.keep {
		form.values[name] = r.PostForm.Get(name)
	}
	return form, true
}

// changeEnd says where the operator goes after a change of one object, and
// with which notice.
type changeEnd struct {
	done    noticeKind
	subject string // the object that the notice names
	page    string // the page of the object
	// gone is the notice when the object no longer exists; home is where the
	// operator goes then.
	gone noticeKind
	home string
	// revoked is the notice when the object refuses changes because it was
	// revoked.
	revoked noticeKind
}

// finishChange ends a change that has no form to show again: back to the page
// with a notice, also when the object changed in the meantime.
func (d dashboard) finishChange(w http.ResponseWriter, r *http.Request, err error, end changeEnd) {
	var invalid admin.FormError
	switch {
	case err == nil:
		d.setNotice(w, end.done, end.subject)
		goTo(w, r, end.page)
	case errors.Is(err, admin.ErrCredentialRevoked) && end.revoked != "":
		d.setNotice(w, end.revoked, end.subject)
		goTo(w, r, end.page)
	case errors.As(err, &invalid), errors.Is(err, storage.ErrNotFound):
		d.setNotice(w, end.gone, end.subject)
		goTo(w, r, end.home)
	default:
		serverError(w)
	}
}

// goTo sends the browser to target. A redirect from an event stream needs an
// inline script, which the CSP blocks, so a Datastar request gets the goto
// signal that the page follows.
func goTo(w http.ResponseWriter, r *http.Request, target string) {
	if datastarRequest(r) {
		_ = datastar.NewSSE(w, r).PatchSignals([]byte(`{"goto":` + jsString(target) + `}`))
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// finishForm ends a POST of a short form. A FormError for a field of the form
// shows the form again with the error under the field: Datastar replaces the
// form element (replace, not morph: a morph keeps a typed client secret), a
// plain POST gets the whole page with status 400. rejected builds both from
// the form state. Everything else ends like finishChange.
func (d dashboard) finishForm(w http.ResponseWriter, r *http.Request, err error, end changeEnd, spec formSpec, rejected func(formState) (templ.Component, func())) {
	var invalid admin.FormError
	if errors.As(err, &invalid) {
		if form, ok := spec.rejected(r, invalid); ok {
			fragment, page := rejected(form)
			showAgain(w, r, fragment, page)
			return
		}
	}
	d.finishChange(w, r, err, end)
}

// showAgain answers a form POST with new content: a Datastar request replaces
// the element of the fragment, a plain POST runs page.
func showAgain(w http.ResponseWriter, r *http.Request, fragment templ.Component, page func()) {
	if datastarRequest(r) {
		_ = datastar.NewSSE(w, r).PatchElementTempl(fragment, datastar.WithMode(datastar.ElementPatchModeReplace))
		return
	}
	page()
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

// postForm is the Datastar action that sends the closest form.
func postForm(path string) string {
	return post(path, "contentType: 'form'")
}

// post is the only way to write a Datastar action that changes state. It never
// retries by itself (D0060): a lost connection must not repeat a create or a
// change, so the operator sees that nothing answered and decides.
func post(path, options string) string {
	return "@post(" + jsString(path) + ", {" + options + ", retry: 'never'})"
}

// addFormTarget keeps the action and cancel link of an add form together.
type addFormTarget struct {
	action, back string
	dialog       bool
}

func (target addFormTarget) submit() string {
	if target.dialog {
		return dialogPost(target.action)
	}
	return postForm(target.action)
}

func (target addFormTarget) cancel() templ.Attributes {
	if target.dialog {
		return templ.Attributes{"data-leaves": true, "data-on:click__prevent": components.DialogClose}
	}
	return nil
}

func problemID(problem, id string) string {
	if problem == "" {
		return ""
	}
	return id
}
