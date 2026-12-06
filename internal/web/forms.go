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
// server rejected it. Only a full page response restores submitted values.
type formState struct {
	formSpec
	values   map[string]string
	problems map[string]string
	first    string
	inPlace  bool
	reenter  bool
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

func (f formState) rejected() bool { return f.first != "" }

func (f formState) fieldID(name string) string { return f.id + "-" + name }

// note is the line under a field: its error, a request to type a cleared
// secret again, or the hint. problem tells the error style.
func (f formState) note(name string) (text string, problem bool) {
	switch {
	case f.problems[name] != "":
		return f.problems[name], true
	case name == "client_secret" && f.reenter:
		return f.again, true
	}
	for _, field := range f.fields {
		if field.name == name {
			return field.hint, false
		}
	}
	return "", false
}

func (f formState) input(name string, args components.InputArgs) components.InputArgs {
	args.ID, args.Name, args.Value = f.fieldID(name), name, f.values[name]
	if text, _ := f.note(name); text != "" {
		args.DescribedBy = f.fieldID(name) + "-note"
	}
	args.Invalid, args.Focus = f.problems[name] != "", f.first == name
	return args
}

// formSpec names the fields and their hints. A secret is never copied from
// the request into formState.
type formSpec struct {
	id, again string
	fields    []formFieldSpec
}

type formFieldSpec struct{ name, hint string }

var (
	addSpec = formSpec{id: formAdd, again: "Enter the client secret again.", fields: []formFieldSpec{
		{"name", ""}, {"slug", admin.SlugRule}, {"client_id", clientIDHint},
		{"client_secret", "Shown with the client ID in the Olist developer area. It is stored encrypted."},
	}}
	renameSpec      = formSpec{id: formRename, fields: []formFieldSpec{{"name", ""}}}
	credentialsSpec = formSpec{id: formCredentials, again: "Type the new client secret again, or leave it empty to keep the stored one.", fields: []formFieldSpec{
		{"client_id", clientIDHint}, {"client_secret", "A secret is stored. Type a new one to replace it."},
	}}
	credentialSpec = formSpec{id: formCredential, fields: []formFieldSpec{{"name", "The client that uses it. It shows in the access log."}}}
	rateSpec       = formSpec{id: formRate, fields: []formFieldSpec{{"rate", "Empty: only the limit of each account applies."}}}
)

const clientIDHint = "From the app you created in the Olist developer area."

func (spec formSpec) rejected(r *http.Request, err error) (formState, bool) {
	var invalid admin.FormErrors
	if !errors.As(err, &invalid) {
		var field admin.FormError
		if !errors.As(err, &field) {
			return formState{}, false
		}
		invalid = admin.FormErrors{field}
	}
	if len(invalid) == 0 {
		return formState{}, false
	}
	form := formState{formSpec: spec, problems: make(map[string]string, len(invalid)), inPlace: datastarRequest(r)}
	for _, field := range invalid {
		if !slices.ContainsFunc(spec.fields, func(item formFieldSpec) bool { return item.name == field.Field }) {
			return formState{}, false
		}
		form.problems[field.Field] = field.Message
	}
	form.first = invalid[0].Field
	if form.inPlace {
		return form, true
	}
	form.reenter = spec.again != "" && r.PostForm.Get("client_secret") != ""
	form.values = make(map[string]string, len(spec.fields))
	for _, field := range spec.fields {
		if field.name != "client_secret" {
			form.values[field.name] = r.PostForm.Get(field.name)
		}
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
func (d dashboard) finishChange(w http.ResponseWriter, r *http.Request, err error, end changeEnd) error {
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
		return err
	}
	return nil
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

// finishForm patches the notes of a rejected Datastar form. A plain POST
// gets the full page. Errors outside the form go through finishChange.
func (d dashboard) finishForm(w http.ResponseWriter, r *http.Request, err error, end changeEnd, spec formSpec, page func(formState) error) error {
	form, ok := spec.rejected(r, err)
	if !ok {
		return d.finishChange(w, r, err, end)
	}
	if form.inPlace {
		_ = datastar.NewSSE(w, r).PatchElementTempl(validationNotes(form), datastar.WithMode(datastar.ElementPatchModeReplace))
		return nil
	}
	return page(form)
}

var syncFieldNote = "const field = document.getElementById(el.id.slice(0, -5)); if (!field) return; " +
	"if (el.hasAttribute('data-field-error')) field.setAttribute('aria-invalid', 'true'); else field.removeAttribute('aria-invalid'); " +
	"if (el.hidden) field.removeAttribute('aria-describedby'); else field.setAttribute('aria-describedby', el.id); " +
	"if (el.hasAttribute('data-field-focus')) { const form = field.closest('form'); if (form.matches('[data-warn-unsaved]')) form.setAttribute('data-dirty', ''); " +
	focusField("field") + " }"

// focusField focuses the element that the JavaScript name holds. A fieldset
// cannot take the focus, so its first control takes it.
func focusField(name string) string {
	return "(" + name + ".matches('fieldset') ? " + name + ".elements[0] : " + name + ").focus()"
}

// errInvalidForm answers a form that the dashboard did not send.
var errInvalidForm = statusError{http.StatusBadRequest, "Invalid form"}

// showAgain answers a form POST with new content: a Datastar request replaces
// the element of the fragment, a plain POST runs page.
func showAgain(w http.ResponseWriter, r *http.Request, fragment templ.Component, page func() error) error {
	if datastarRequest(r) {
		_ = datastar.NewSSE(w, r).PatchElementTempl(fragment, datastar.WithMode(datastar.ElementPatchModeReplace))
		return nil
	}
	return page()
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

// newAddTarget is the target of an add form. first is set with no item yet:
// the page of the form then has no list to cancel to.
func newAddTarget(r *http.Request, action, back string, first bool) addFormTarget {
	target := addFormTarget{action: action, back: back, dialog: opensDetail(r) || inDialog(r)}
	if first && !target.dialog {
		target.back = ""
	}
	return target
}

// showAdd answers an add form: over its list it is a dialog, else its page.
func (d dashboard) showAdd(w http.ResponseWriter, r *http.Request, current session, status int, view Detail, section section, content templ.Component) error {
	if opensDetail(r) {
		openDetailDialog(w, r, view)
		return nil
	}
	return d.show(w, r, current, status, Page{Title: view.Title, Section: section, Content: content})
}

func (target addFormTarget) submit() string {
	if target.dialog {
		return dialogPost(target.action)
	}
	return postForm(target.action)
}

func problemID(problem, id string) string {
	if problem == "" {
		return ""
	}
	return id
}
