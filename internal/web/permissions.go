package web

import (
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/starfederation/datastar-go/datastar"
)

// Names of the editor's form fields beside the accounts, operations and fixed
// filters of a draft.
const (
	// fieldLoaded names each account whose stored access the editor showed,
	// and fieldReviewed holds the revisions of the fixed filters it showed.
	fieldLoaded   = "edit"
	fieldReviewed = "reviewed"
	// fieldChoice is the button that changes the form without saving it: a
	// bulk change of admin, or one of the choices below.
	fieldChoice = "set"
	// fieldCopy names the account whose access choiceCopy loads.
	fieldCopy = "copy"

	choiceAccounts = "accounts"
	choiceCopy     = "copy"
	// choiceCancel leaves a confirmation. With scripts the button only closes
	// the dialog; without them it shows the form again.
	choiceCancel = "cancel"
)

// permissionForm is the permission editor of one credential.
type permissionForm struct {
	credential storage.Credential
	// loaded are the accounts whose stored access the operator opened; empty
	// for new access.
	loaded   []accountChoice
	accounts []accountChoice
	reviewed []string
	// reads holds each resource with its reads and with the operations that
	// cannot be granted; changes holds the writes and deletes that can.
	reads, changes []resourceChoice
	selection      selection
	problem        admin.FormError
	// dialog is set when the editor is in the dialog of the credential.
	dialog bool
	// confirm is set while a save waits for the operator.
	confirm *confirmation
	// dirty marks values that differ from the page that the operator opened.
	dirty bool
}

type accountChoice struct {
	slug, name string
	// shared is set when another account has the same name.
	shared  bool
	status  accounts.Status
	checked bool
	// operations counts what the credential can do on the account now.
	operations int
}

// selection is what the form would save on each selected account.
type selection struct {
	accounts    int
	allAccounts bool
	// levels is the chosen access at each level, in the order of levels.
	levels    []levelAccess
	filters   int
	exposures []exposureNote
}

func (s selection) level(level admin.Level) levelAccess {
	return s.levels[slices.Index(levels, level)]
}

// operations counts the chosen operations.
func (s selection) operations() int {
	var n int
	for _, access := range s.levels {
		n += access.granted()
	}
	return n
}

// resourceChoice is the operations of one resource in one zone of the editor.
type resourceChoice struct {
	// key names the elements of the resource in the page.
	key, name        string
	open             bool
	filtered, denied bool
	toggles          []levelToggle
	operations       []operationChoice
}

// levelToggle selects or clears the operations of one level of a resource.
type levelToggle struct {
	level          admin.Level
	granted, total int
	value          string
}

// state is the toggle as aria-checked writes it.
func (t levelToggle) state() string {
	switch t.granted {
	case 0:
		return "false"
	case t.total:
		return "true"
	}
	return "mixed"
}

type operationChoice struct {
	id, summary, route string
	level              admin.Level
	// blocked says why the operation cannot be granted.
	blocked string
	// deniable is set when Olist denied the operation on any account, and
	// denials are those of the selected accounts.
	deniable bool
	denials  []denial
	checked  bool
	// filtered is set when a filter holds a value or the error of the form.
	filtered bool
	filters  []filterChoice
}

// filterChoice is the fixed filter on one query parameter.
type filterChoice struct {
	field, name, help, value string
	// options are the allowed values; empty for a free value.
	options []string
	list    bool
	// unknown marks a parameter that the catalog no longer lists; its note
	// always shows.
	unknown bool
}

// denial is the latest refusal by Olist of one operation on one account.
type denial struct{ operation, account, date string }

// buildPermissionForm builds the editor from the form values: the stored
// grants on the first visit, the submitted values afterwards.
func buildPermissionForm(credential storage.Credential, list []storage.AccountSummary, values url.Values, problem admin.FormError, denials denialsByAccount) permissionForm {
	draft := parseDraft(values)
	form := permissionForm{credential: credential, reviewed: values[fieldReviewed], problem: problem}
	var selected int
	shared := sharedNames(list, accountName)
	for _, account := range sortedAccounts(list) {
		choice := accountChoice{
			slug: account.Slug, name: account.Name, shared: shared[strings.ToLower(account.Name)], status: account.Status,
			checked:    slices.Contains(draft.Accounts, account.Slug),
			operations: len(admin.GrantsOf(credential, account.Slug)),
		}
		form.accounts = append(form.accounts, choice)
		if choice.checked {
			selected++
		}
		if slices.Contains(values[fieldLoaded], account.Slug) && slices.Contains(credential.Accounts, account.Slug) {
			form.loaded = append(form.loaded, choice)
		}
	}
	resources := admin.Resources()
	chosen := idSet(draft.Operations)
	for index, resource := range resources {
		var reads, changes []operationChoice
		for _, op := range resource.Operations {
			choice := buildOperationChoice(op, chosen[op.ID], values, problem)
			for _, account := range form.accounts {
				if refused, ok := denials.of(op.ID, account.slug, account.name); ok && choice.blocked == "" {
					choice.deniable = true
					if account.checked {
						choice.denials = append(choice.denials, refused)
					}
				}
			}
			if choice.blocked == "" && choice.level != admin.LevelRead {
				changes = append(changes, choice)
			} else {
				reads = append(reads, choice)
			}
		}
		key := strconv.Itoa(index)
		form.reads = append(form.reads, buildResourceChoice("read-"+key, resource, reads, admin.LevelRead))
		if len(changes) > 0 {
			form.changes = append(form.changes, buildResourceChoice("change-"+key, resource, changes, admin.LevelWrite, admin.LevelDelete))
		}
	}
	// An operation that cannot be granted never counts, whatever the form says.
	grants := slices.DeleteFunc(draft.Selected(), func(grant storage.OperationGrant) bool {
		op, ok := catalog.ByID(grant.OperationID)
		return !ok || admin.Ungrantable(op) != ""
	})
	form.selection = selection{accounts: selected, allAccounts: selected == len(form.accounts), exposures: exposureNotes(grants)}
	for _, level := range levels {
		form.selection.levels = append(form.selection.levels, accessAt(resources, chosen, level))
	}
	for _, grant := range grants {
		form.selection.filters += len(grant.FixedFilters)
	}
	return form
}

// buildResourceChoice gives the operations of one zone their toggles. A
// resource starts open when the operator must see something in it.
func buildResourceChoice(key string, resource admin.Resource, operations []operationChoice, zone ...admin.Level) resourceChoice {
	choice := resourceChoice{key: key, name: resource.Name, operations: operations}
	for _, op := range operations {
		choice.open = choice.open || op.filtered || len(op.denials) > 0
		choice.denied = choice.denied || len(op.denials) > 0
		choice.filtered = choice.filtered || op.checked && slices.ContainsFunc(op.filters, func(filter filterChoice) bool { return filter.value != "" })
	}
	for _, level := range zone {
		toggle := levelToggle{level: level, value: admin.BulkChange{Mode: admin.BulkToggle, Levels: []admin.Level{level}, Resource: resource.Name}.String()}
		for _, op := range operations {
			if op.level == level && op.blocked == "" {
				toggle.total++
				if op.checked {
					toggle.granted++
				}
			}
		}
		// A level that the resource does not have has no toggle, except the
		// reads: their row keeps its place.
		if toggle.total > 0 || level == admin.LevelRead {
			choice.toggles = append(choice.toggles, toggle)
		}
	}
	return choice
}

// filterOptions are the values that the control of a parameter offers; none
// for a free value.
func filterOptions(parameter catalog.Parameter) []string {
	if len(parameter.Enum) == 0 && parameter.Type == "boolean" {
		return []string{"true", "false"}
	}
	return parameter.Enum
}

func buildOperationChoice(op catalog.Operation, chosen bool, values url.Values, problem admin.FormError) operationChoice {
	blocked := admin.Ungrantable(op)
	choice := operationChoice{id: op.ID, summary: op.Summary, route: op.Method + " " + op.Path, level: admin.LevelOf(op), blocked: blocked, checked: chosen && blocked == ""}
	if blocked != "" {
		return choice
	}
	for _, parameter := range policy.Filterable(op) {
		field := admin.FilterField(op.ID, parameter.Name)
		choice.filters = append(choice.filters, filterChoice{field: field, name: parameter.Name, help: parameter.Description, value: values.Get(field), options: filterOptions(parameter), list: parameter.Array})
	}
	// A value for a parameter that is gone from the catalog keeps its field,
	// so the operator sees the restriction and removes it knowingly.
	for _, field := range slices.Sorted(maps.Keys(values)) {
		operationID, name, ok := admin.ParseFilterField(field)
		if !ok || operationID != op.ID || values.Get(field) == "" || slices.ContainsFunc(choice.filters, func(filter filterChoice) bool { return filter.field == field }) {
			continue
		}
		choice.filters = append(choice.filters, filterChoice{field: field, name: name, help: admin.UnknownFilter, value: values.Get(field), unknown: true})
	}
	set, _ := splitFilters(choice.filters, problem)
	choice.filtered = len(set) > 0
	return choice
}

// parseDraft reads the permission form. A filter on a list parameter holds its
// values separated by commas.
func parseDraft(form url.Values) admin.PermissionDraft {
	draft := admin.PermissionDraft{
		Accounts: form["account"], Operations: form["op"], Filters: map[string]map[string][]string{},
		Loaded: form[fieldLoaded], ReviewedFilters: form[fieldReviewed], Confirmed: form.Get("confirm"),
	}
	for field, values := range form {
		operationID, name, ok := admin.ParseFilterField(field)
		if !ok {
			continue
		}
		if op, ok := catalog.ByID(operationID); ok {
			if parameter, ok := op.QueryParameter(name); ok && parameter.Array {
				values = strings.Split(strings.Join(values, ","), ",")
			}
		}
		if draft.Filters[operationID] == nil {
			draft.Filters[operationID] = map[string][]string{}
		}
		draft.Filters[operationID][name] = values
	}
	return draft
}

// storedValues are the form values that show the stored access of a credential
// to the requested accounts. The form holds one access, so it loads the first
// granted account and those with the same access. No granted account starts an
// empty form.
func storedValues(credential storage.Credential, requested []string) url.Values {
	values := url.Values{}
	var first []storage.OperationGrant
	for _, slug := range requested {
		if !slices.Contains(credential.Accounts, slug) || slices.Contains(values[fieldLoaded], slug) {
			continue
		}
		grants := admin.GrantsOf(credential, slug)
		if len(values[fieldLoaded]) == 0 {
			first = grants
			setAccess(values, grants)
		} else if !admin.SameAccess(first, grants) {
			continue
		}
		values.Add(fieldLoaded, slug)
		values.Add("account", slug)
		values[fieldReviewed] = append(values[fieldReviewed], shownRevisions(credential.ID, slug, grants)...)
	}
	return values
}

// setAccess puts the operations and fixed filters of grants into the form
// values, in place of those that it holds. A grant that no longer works has no
// field.
func setAccess(values url.Values, grants []storage.OperationGrant) {
	values.Del("op")
	maps.DeleteFunc(values, func(field string, _ []string) bool {
		_, _, filter := admin.ParseFilterField(field)
		return filter
	})
	for _, grant := range grants {
		if op, ok := catalog.ByID(grant.OperationID); !ok || admin.Ungrantable(op) != "" {
			continue
		}
		values.Add("op", grant.OperationID)
		for name, filter := range grant.FixedFilters {
			values.Set(admin.FilterField(grant.OperationID, name), strings.Join(filter, ", "))
		}
	}
}

// shownRevisions names the stored filters of an account that the editor can
// show and submit without changing.
func shownRevisions(credentialID, slug string, grants []storage.OperationGrant) []string {
	var revisions []string
	for _, grant := range grants {
		op, ok := catalog.ByID(grant.OperationID)
		if !ok || admin.Ungrantable(op) != "" {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(grant.FixedFilters)) {
			stored, value := grant.FixedFilters[name], strings.Join(grant.FixedFilters[name], ", ")
			submitted := parseDraft(url.Values{"op": {op.ID}, admin.FilterField(op.ID, name): {value}}).Selected()
			parameter, _ := op.QueryParameter(name)
			options := filterOptions(parameter)
			if slices.Equal(submitted[0].FixedFilters[name], stored) && (len(options) == 0 || slices.Contains(options, value)) {
				revisions = append(revisions, storage.FixedFilterRevision(credentialID, slug, op.ID, name, stored))
			}
		}
	}
	return revisions
}

// applyChoice changes the form values as a button of the editor asks.
func applyChoice(values url.Values, choice string, credential storage.Credential, list []storage.AccountSummary) {
	switch choice {
	case choiceAccounts:
		values.Del("account")
		for _, account := range list {
			values.Add("account", account.Slug)
		}
	case choiceCopy:
		if source := values.Get(fieldCopy); slices.Contains(credential.Accounts, source) {
			setAccess(values, admin.GrantsOf(credential, source))
		}
	default:
		if change, ok := admin.ParseBulkChange(choice); ok {
			values["op"] = change.Apply(admin.Resources(), values["op"])
		}
	}
}

func (d dashboard) permissionsPage(w http.ResponseWriter, r *http.Request, current session) {
	credential, ok := d.editable(w, r)
	if !ok {
		return
	}
	d.showPermissions(w, r, current, credential, storedValues(credential, r.URL.Query()["account"]), admin.FormError{})
}

// editable returns the credential of the path when its access can change; else
// it answers the request.
func (d dashboard) editable(w http.ResponseWriter, r *http.Request) (storage.Credential, bool) {
	credential, err := d.credentials.Get(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, storage.ErrNotFound):
		d.notFound(w, r)
	case err != nil:
		serverError(w)
	case revoked(credential):
		d.finishChange(w, r, admin.ErrCredentialRevoked, d.credentialEnd("", credential.ID))
	default:
		return credential, true
	}
	return storage.Credential{}, false
}

// olistDenials reads the latest denials of each account.
func (d dashboard) olistDenials(r *http.Request, slugs []string) (denialsByAccount, error) {
	denials := denialsByAccount{}
	if d.activity == nil {
		return denials, nil
	}
	for _, slug := range slugs {
		found, err := d.activity.OlistDenials(r.Context(), slug)
		if err != nil {
			return nil, err
		}
		denials[slug] = found
	}
	return denials, nil
}

// editorForm reads what the editor shows beside the form values: the denials of
// every account, because the operator can select any of them.
func (d dashboard) editorForm(r *http.Request, credential storage.Credential, list []storage.AccountSummary, values url.Values, problem admin.FormError) (permissionForm, error) {
	slugs := make([]string, len(list))
	for i, account := range list {
		slugs[i] = account.Slug
	}
	denials, err := d.olistDenials(r, slugs)
	if err != nil {
		return permissionForm{}, err
	}
	form := buildPermissionForm(credential, list, values, problem, denials)
	form.dialog = inDialog(r)
	return form, nil
}

// post is the action that sends the editor to an address.
func (f permissionForm) post(path string) string {
	if f.dialog {
		return dialogPost(path)
	}
	return postForm(path)
}

// showPermissions renders the editor: the page, or after a rejection the form
// for Datastar.
func (d dashboard) showPermissions(w http.ResponseWriter, r *http.Request, current session, credential storage.Credential, values url.Values, problem admin.FormError) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	form, err := d.editorForm(r, credential, list, values, problem)
	if err != nil {
		serverError(w)
		return
	}
	// A POST shows values that are not saved yet.
	form.dirty = r.Method == http.MethodPost
	status := http.StatusOK
	if problem.Field != "" {
		status = http.StatusBadRequest
	}
	// A link in the dialog of the credential opens the editor in its place.
	if form.dialog && r.Method == http.MethodGet {
		path := d.credentialPath(credential.ID)
		// The query of the request also holds the Datastar signals.
		address := editorAddress(path, r.URL.Query()["account"]...)
		d.showDetail(w, r, rowDetail{title: editorAction(form.loaded), url: address, back: d.base + "/credentials", wide: true, body: dialogEditor(path, current.csrf, form)}, nil)
		return
	}
	page := func() {
		d.datastarPolicy(w)
		render(w, r, status, permissionsView(d.base, current.csrf, form))
	}
	if problem.Field == "" {
		page()
		return
	}
	showAgain(w, r, permissionsFields(d.credentialPath(credential.ID), current.csrf, form), page)
}

func (d dashboard) savePermissions(w http.ResponseWriter, r *http.Request, current session) {
	// Without scripts, every button of the editor sends the form here.
	if choice := r.PostForm.Get(fieldChoice); choice != "" {
		credential, ok := d.editable(w, r)
		if !ok {
			return
		}
		list, err := d.accounts.List(r.Context())
		if err != nil {
			serverError(w)
			return
		}
		applyChoice(r.PostForm, choice, credential, list)
		d.showPermissions(w, r, current, credential, r.PostForm, admin.FormError{})
		return
	}
	err := d.credentials.Grant(r.Context(), current.operator(r), r.PathValue("id"), parseDraft(r.PostForm))
	var invalid admin.FormError
	var pending *admin.ConfirmationError
	switch {
	case errors.As(err, &invalid):
		if credential, ok := d.editable(w, r); ok {
			d.showPermissions(w, r, current, credential, r.PostForm, invalid)
		}
	case errors.As(err, &pending):
		if credential, ok := d.editable(w, r); ok {
			d.askConfirmation(w, r, current, credential, pending.Plan)
		}
	default:
		d.finishAccess(w, r, current, err, noticePermissions)
	}
}

// askConfirmation shows what the posted form would change: Datastar gets the
// dialog, a plain POST the form with it.
func (d dashboard) askConfirmation(w http.ResponseWriter, r *http.Request, current session, credential storage.Credential, plan admin.SavePlan) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	view := buildConfirmation(credential, list, plan)
	if datastarRequest(r) {
		_ = datastar.NewSSE(w, r).PatchElementTempl(confirmationOutlet(view))
		return
	}
	form, err := d.editorForm(r, credential, list, r.PostForm, admin.FormError{})
	if err != nil {
		serverError(w)
		return
	}
	form.confirm, form.dirty = view, true
	d.datastarPolicy(w)
	render(w, r, http.StatusOK, permissionsView(d.base, current.csrf, form))
}

// checkPermissions answers a change of the editor and saves nothing. A change
// by the operator gets the counts and warnings of the new values. A bulk
// button gets the checkboxes too, and a copy of access the whole form: a patch
// replaces them, because a morph keeps the checked state and the values that
// the browser holds.
func (d dashboard) checkPermissions(w http.ResponseWriter, r *http.Request, current session) {
	credential, ok := d.editable(w, r)
	if !ok {
		return
	}
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w)
		return
	}
	choice := r.Form.Get(fieldChoice)
	if choice != "" {
		applyChoice(r.PostForm, choice, credential, list)
	}
	form, err := d.editorForm(r, credential, list, r.PostForm, admin.FormError{})
	if err != nil {
		serverError(w)
		return
	}
	sse := datastar.NewSSE(w, r)
	replace := datastar.WithMode(datastar.ElementPatchModeReplace)
	switch choice {
	case choiceCopy:
		form.dirty = true
		_ = sse.PatchElementTempl(permissionsFields(d.credentialPath(credential.ID), current.csrf, form), replace)
		return
	case "":
	default:
		if err := sse.PatchElementTempl(editorChecks(form), replace); err != nil {
			return
		}
	}
	_ = sse.PatchElementTempl(editorStatus(d.credentialPath(credential.ID), form))
}
