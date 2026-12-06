package web

import (
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

// Names of the editor's form fields beside the accounts, module levels and fixed
// filters of a draft.
const (
	// fieldLoaded names each account whose stored access the editor showed,
	// and fieldReviewed holds the revisions of the levels and filters it showed.
	fieldLoaded   = "edit"
	fieldReviewed = "reviewed"
	// fieldDropValue is the value of the checkbox admin.FieldDropFilters.
	fieldDropValue = "on"
	// fieldChoice is the button that changes the form without saving it: one of
	// the choices below.
	fieldChoice = "set"
	// fieldCopy names the account whose access choiceCopy loads.
	fieldCopy = "copy"

	choiceAccounts = "accounts"
	choiceCopy     = "copy"
	// choiceCancel leaves a confirmation. With scripts the button only closes
	// the dialog; without them it shows the form again.
	choiceCancel = "cancel"
	// choiceLevel followed by a level, or by choiceNone, sets every module.
	choiceLevel = "level:"
	choiceNone  = "none"
)

// permissionForm is the permission editor of one credential: the access that
// the form holds, projected once for every part of the page.
type permissionForm struct {
	credential storage.Credential
	// loaded are the accounts whose stored access the operator opened; empty
	// for new access.
	loaded, accounts []accountView
	reviewed         []string
	// modules are the rows of the matrix: the modules that offer a level.
	modules []moduleView
	// chosen are the levels that the form holds, as scope IDs.
	chosen []string
	// The rest is what the form would save on each selected account: how many
	// accounts and modules, the access at each level and its filters.
	selected, granted, filters int
	levels                     []levelAccess
	exposures                  []exposureNote
	// excluded are the entered filters that the chosen levels do not include,
	// and dropFilters is the choice to remove them.
	excluded    []admin.ExcludedFilter
	dropFilters bool
	problem     admin.FormError
	// dialog is set when the editor is in the dialog of the credential.
	dialog bool
	// confirm is set while a save waits for the operator.
	confirm *confirmation
	// dirty marks values that differ from the page that the operator opened.
	dirty bool
}

// moduleView is one row of the matrix: the level of a module, and its
// operations behind a disclosure. A row starts open when the operator must see
// something in it.
type moduleView struct {
	id, name               string
	level                  admin.Level
	operations             []operationView
	open, filtered, denied bool
}

func (m moduleView) offers(level admin.Level) bool {
	return slices.Contains(catalog.OfferedLevels(m.id), level)
}

// at returns the operations that one level adds.
func (m moduleView) at(level admin.Level) []operationView {
	var found []operationView
	for _, op := range m.operations {
		if op.blocked == "" && admin.LevelOf(op.Operation) == level {
			found = append(found, op)
		}
	}
	return found
}

type operationView struct {
	catalog.Operation
	// blocked says why the operation cannot be granted.
	blocked string
	// deniable is set when Olist denied the operation on any account, and
	// denials are those of the selected accounts.
	deniable bool
	denials  []denial
	filters  []filterView
}

// filterView is the fixed filter on one query parameter.
type filterView struct {
	field, name, help, value string
	// options are the allowed values; empty for a free value.
	options []string
	list    bool
	// unknown marks a parameter that the catalog no longer lists; its note
	// always shows.
	unknown bool
}

// splitFilters separates the filters that hold a value, or an error, from the
// empty ones.
func splitFilters(filters []filterView, problem admin.FormError) (set, empty []filterView) {
	for _, filter := range filters {
		if filter.value != "" || problem.Field == filter.field {
			set = append(set, filter)
		} else {
			empty = append(empty, filter)
		}
	}
	return set, empty
}

// buildPermissionForm builds the editor from the form values, which hold the
// stored grants on the first visit and the submitted values afterwards, and
// from the draft that they decode to.
func buildPermissionForm(credential storage.Credential, list []storage.AccountSummary, values url.Values, draft admin.PermissionDraft, problem admin.FormError, denials denialsByAccount) permissionForm {
	form := permissionForm{
		credential: credential, reviewed: draft.Reviewed, problem: problem, chosen: draft.Levels,
		accounts: accountViews(credential, list), excluded: draft.Excluded(), dropFilters: draft.DropFilters,
	}
	for i, account := range form.accounts {
		if form.accounts[i].checked = slices.Contains(draft.Accounts, account.slug); form.accounts[i].checked {
			form.selected++
		}
		if slices.Contains(draft.Loaded, account.slug) && slices.Contains(credential.Accounts, account.slug) {
			form.loaded = append(form.loaded, account)
		}
	}
	// A level that cannot be granted never counts, whatever the form says.
	grants := slices.DeleteFunc(draft.Selected(), func(grant storage.ModuleGrant) bool { return !grant.Scope().Offered() })
	resources := admin.Resources()
	for _, resource := range resources {
		if len(catalog.OfferedLevels(resource.ID)) == 0 {
			continue
		}
		module := moduleView{id: resource.ID, name: resource.Name}
		for _, level := range levels {
			if module.offers(level) && slices.Contains(draft.Levels, catalog.Scope{Module: resource.ID, Capability: level}.String()) {
				module.level = level
			}
		}
		for _, op := range resource.Operations {
			view := buildOperationView(op, values)
			if view.blocked == "" {
				for _, account := range form.accounts {
					if refused, ok := denials.of(op.ID, account.slug, account.name); ok {
						view.deniable = true
						if account.checked {
							view.denials = append(view.denials, refused)
						}
					}
				}
				set, _ := splitFilters(view.filters, problem)
				module.open = module.open || len(set) > 0 || len(view.denials) > 0
				module.denied = module.denied || len(view.denials) > 0
				module.filtered = module.filtered || module.level.Includes(admin.LevelOf(op)) && slices.ContainsFunc(view.filters, func(filter filterView) bool { return filter.value != "" })
			}
			module.operations = append(module.operations, view)
		}
		form.modules = append(form.modules, module)
	}
	form.granted, form.exposures = len(grants), exposureNotes(grants)
	form.levels = accessLevels(resources, admin.Included(grants))
	for _, grant := range grants {
		for _, parameters := range grant.FixedFilters {
			form.filters += len(parameters)
		}
	}
	return form
}

// filterOptions are the values that the control of a parameter offers; none
// for a free value.
func filterOptions(parameter catalog.Parameter) []string {
	if len(parameter.Enum) == 0 && parameter.Type == "boolean" {
		return []string{"true", "false"}
	}
	return parameter.Enum
}

func buildOperationView(op catalog.Operation, values url.Values) operationView {
	view := operationView{Operation: op, blocked: admin.Ungrantable(op)}
	if view.blocked != "" {
		return view
	}
	for _, parameter := range policy.Filterable(op) {
		field := admin.FilterField(op.ID, parameter.Name)
		view.filters = append(view.filters, filterView{field: field, name: parameter.Name, help: parameter.Description, value: values.Get(field), options: filterOptions(parameter), list: parameter.Array})
	}
	// A value for a parameter that is gone from the catalog keeps its field,
	// so the operator sees the restriction and removes it knowingly.
	for _, field := range slices.Sorted(maps.Keys(values)) {
		operationID, name, ok := admin.ParseFilterField(field)
		if !ok || operationID != op.ID || values.Get(field) == "" || slices.ContainsFunc(view.filters, func(filter filterView) bool { return filter.field == field }) {
			continue
		}
		view.filters = append(view.filters, filterView{field: field, name: name, help: admin.UnknownFilter, value: values.Get(field), unknown: true})
	}
	return view
}

// title names what the editor changes.
func (f permissionForm) title() string {
	switch len(f.loaded) {
	case 0:
		return f.action()
	case 1, 2:
		names := make([]string, len(f.loaded))
		for i, account := range f.loaded {
			names[i] = account.name
		}
		return "Edit access to " + joinNames(names)
	}
	return "Edit access to " + count(len(f.loaded), "account")
}

// action names what the operator does in the editor.
func (f permissionForm) action() string {
	if len(f.loaded) == 0 {
		return "Add access"
	}
	return "Edit access"
}

// copySources are the accounts whose access the form can load.
func (f permissionForm) copySources() []accountView {
	return slices.DeleteFunc(slices.Clone(f.accounts), func(account accountView) bool { return len(account.grants) == 0 })
}

// post is the action that sends the editor to an address.
func (f permissionForm) post(path string) string {
	if f.dialog {
		return dialogPost(path)
	}
	return postForm(path)
}

// cancelAttributes leave the editor. In the dialog, Cancel shows the
// credential in its place; the form guard asks before changes are lost.
func (f permissionForm) cancelAttributes(path string) templ.Attributes {
	if !f.dialog {
		return nil
	}
	attributes := openInDialog(path)
	attributes["data-leaves"] = true
	return attributes
}

// idleChoice draws a button that would change nothing like a disabled one. It
// is not disabled, because that takes the focus away from the button that the
// operator just pressed.
const idleChoice = "aria-disabled:cursor-default aria-disabled:text-muted-foreground aria-disabled:opacity-50 aria-disabled:shadow-none aria-disabled:hover:bg-background aria-disabled:hover:text-muted-foreground"

// choiceButton is a button that changes the form without a save: Datastar
// sends the form with it to the check, and without scripts it submits the
// form, which then holds values that are not saved. idle marks a button that
// would change nothing.
func (f permissionForm) choiceButton(path, id, label, choice, class string, idle bool) templ.Component {
	attributes := templ.Attributes{
		"id": id, "name": fieldChoice, "value": choice,
		"data-on:click__prevent": "el.form.toggleAttribute('data-dirty', true); " + f.post(path+"/permissions/check"),
	}
	if idle {
		attributes["aria-disabled"] = "true"
	}
	return components.Button(components.ButtonArgs{Type: "submit", Variant: "outline", Class: class, Attributes: attributes, Label: label})
}

func (f permissionForm) accountsButton(path string) templ.Component {
	return f.choiceButton(path, "choose-accounts", "Select all accounts", choiceAccounts, idleChoice, f.selected == len(f.accounts))
}

// bulkButtons set every module: to no access, or to a level.
func (f permissionForm) bulkButtons(path string) []templ.Component {
	current := slices.Sorted(slices.Values(f.chosen))
	buttons := []templ.Component{f.choiceButton(path, "bulk-"+choiceNone, "None", choiceLevel+choiceNone, idleChoice, len(current) == 0)}
	for _, level := range levels {
		class := idleChoice
		if level == admin.LevelDelete {
			class += " text-destructive hover:text-destructive"
		}
		every := slices.Sorted(slices.Values(admin.EveryModule(level)))
		buttons = append(buttons, f.choiceButton(path, "bulk-"+string(level), levelTitle(level), choiceLevel+string(level), class, slices.Equal(current, every)))
	}
	return buttons
}

// unsupportedGroup is the operations that cannot be granted for one reason.
type unsupportedGroup struct {
	reason string
	names  []string
}

// unsupported groups the operations that cannot be granted by their reason, and
// counts them.
func unsupported(operations []operationView) (groups []unsupportedGroup, n int) {
	for _, op := range operations {
		if op.blocked == "" {
			continue
		}
		n++
		at := slices.IndexFunc(groups, func(group unsupportedGroup) bool { return group.reason == op.blocked })
		if at < 0 {
			at = len(groups)
			groups = append(groups, unsupportedGroup{reason: op.blocked})
		}
		groups[at].names = append(groups[at].names, op.Summary)
	}
	return groups, n
}

// parseDraft reads the permission form. A filter on a list parameter holds its
// values separated by commas.
func parseDraft(form url.Values) admin.PermissionDraft {
	draft := admin.PermissionDraft{
		Accounts: form["account"], Filters: map[string]map[string][]string{},
		Loaded: form[fieldLoaded], Reviewed: form[fieldReviewed],
		DropFilters: form.Get(admin.FieldDropFilters) == fieldDropValue, Confirmed: form.Get("confirm"),
	}
	for field, values := range form {
		if admin.IsLevelField(field) {
			if level := form.Get(field); level != "" {
				draft.Levels = append(draft.Levels, level)
			}
			continue
		}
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
	var first []storage.ModuleGrant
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
		values.Add(fieldReviewed, storage.LevelsRevision(credential.ID, slug, grants))
		values[fieldReviewed] = append(values[fieldReviewed], shownRevisions(credential.ID, slug, grants)...)
	}
	return values
}

// setAccess puts the module levels and fixed filters of grants into the form
// values, in place of those that it holds. A level that is no longer offered
// shows the highest offered level below it; a save confirms the difference.
func setAccess(values url.Values, grants []storage.ModuleGrant) {
	maps.DeleteFunc(values, func(field string, _ []string) bool {
		_, _, filter := admin.ParseFilterField(field)
		return filter || admin.IsLevelField(field)
	})
	values.Del(admin.FieldDropFilters)
	for _, grant := range grants {
		if level := catalog.CapLevel(grant.Module, grant.Level); level != "" {
			setLevel(values, catalog.Scope{Module: grant.Module, Capability: level})
		}
		for operation, parameters := range grant.FixedFilters {
			for name, filter := range parameters {
				values.Set(admin.FilterField(operation, name), strings.Join(filter, ", "))
			}
		}
	}
}

func setLevel(values url.Values, scope catalog.Scope) {
	values.Set(admin.LevelField(scope.Module), scope.String())
}

// setEveryModule gives every module the level, or the highest level below it
// that the module offers; an empty level gives none. The filters stay.
func setEveryModule(values url.Values, level admin.Level) {
	maps.DeleteFunc(values, func(field string, _ []string) bool { return admin.IsLevelField(field) })
	for _, scope := range admin.EveryModule(level) {
		setLevel(values, catalog.ParseScope(scope))
	}
}

// shownRevisions names the stored filters that the editor can show and submit
// without changing their values.
func shownRevisions(credentialID, slug string, grants []storage.ModuleGrant) []string {
	var revisions []string
	for _, grant := range grants {
		for id, filters := range grant.FixedFilters {
			op, ok := catalog.ByID(id)
			if !ok || admin.Ungrantable(op) != "" {
				continue
			}
			for _, name := range slices.Sorted(maps.Keys(filters)) {
				stored, value := filters[name], strings.Join(filters[name], ", ")
				field := admin.FilterField(op.ID, name)
				// The level of the operation itself includes it, whatever the grant
				// holds now.
				shown := url.Values{field: {value}}
				setLevel(shown, op.Scope())
				submitted := parseDraft(shown).Selected()
				parameter, _ := op.QueryParameter(name)
				options := filterOptions(parameter)
				if slices.Equal(submitted[0].FixedFilters[id][name], stored) && (len(options) == 0 || slices.Contains(options, value)) {
					revisions = append(revisions, storage.FixedFilterRevision(credentialID, slug, op.ID, name, stored))
				}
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
	case choiceLevel + choiceNone:
		setEveryModule(values, "")
	default:
		if name, ok := strings.CutPrefix(choice, choiceLevel); ok && slices.Contains(levels, admin.Level(name)) {
			setEveryModule(values, admin.Level(name))
		}
	}
}

func (d dashboard) permissionsPage(w http.ResponseWriter, r *http.Request, current session) error {
	credential, err := d.editable(r)
	if err != nil {
		return err
	}
	values := storedValues(credential, r.URL.Query()["account"])
	return d.showPermissions(w, r, current, credential, values, parseDraft(values), admin.FormError{})
}

// editable returns the credential of the path when its access can change. The
// error of a revoked credential ends the request (see answer).
func (d dashboard) editable(r *http.Request) (storage.Credential, error) {
	credential, err := d.credentials.Get(r.Context(), r.PathValue("id"))
	if err == nil && revoked(credential) {
		err = admin.ErrCredentialRevoked
	}
	return credential, routeMiss(err)
}

// editableWithAccounts reads the credential of the path and the accounts that
// its editor offers.
func (d dashboard) editableWithAccounts(r *http.Request) (storage.Credential, []storage.AccountSummary, error) {
	credential, err := d.editable(r)
	if err != nil {
		return credential, nil, err
	}
	list, err := d.accounts.List(r.Context())
	return credential, list, err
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
func (d dashboard) editorForm(r *http.Request, credential storage.Credential, list []storage.AccountSummary, values url.Values, draft admin.PermissionDraft, problem admin.FormError) (permissionForm, error) {
	slugs := make([]string, len(list))
	for i, account := range list {
		slugs[i] = account.Slug
	}
	denials, err := d.olistDenials(r, slugs)
	if err != nil {
		return permissionForm{}, err
	}
	form := buildPermissionForm(credential, list, values, draft, problem, denials)
	form.dialog = inDialog(r)
	return form, nil
}

func (d dashboard) permissionsDocument(w http.ResponseWriter, r *http.Request, current session, status int, form permissionForm) error {
	return d.show(w, r, current, status, Page{
		Title: "Access of " + form.credential.Name, Section: sectionCredentials,
		Content: permissionsView(d.credentialPath(form.credential.ID), current.csrf, form),
	})
}

// showPermissions renders the editor: the page, or after a rejection the form
// for Datastar.
func (d dashboard) showPermissions(w http.ResponseWriter, r *http.Request, current session, credential storage.Credential, values url.Values, draft admin.PermissionDraft, problem admin.FormError) error {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return err
	}
	form, err := d.editorForm(r, credential, list, values, draft, problem)
	if err != nil {
		return err
	}
	// A POST shows values that are not saved yet.
	form.dirty = r.Method == http.MethodPost
	path := d.credentialPath(credential.ID)
	// A link in the dialog of the credential opens the editor in its place.
	if form.dialog && r.Method == http.MethodGet {
		// The query of the request also holds the Datastar signals.
		address := editorAddress(path, r.URL.Query()["account"]...)
		sendDetail(w, r, Detail{Title: form.action(), Address: address, Back: d.base + "/credentials", Width: components.WideDialog, Body: dialogEditor(path, current.csrf, form)})
		return nil
	}
	if problem.Field == "" {
		return d.permissionsDocument(w, r, current, http.StatusOK, form)
	}
	return showAgain(w, r, permissionsFields(path, current.csrf, form), func() error {
		return d.permissionsDocument(w, r, current, http.StatusBadRequest, form)
	})
}

func (d dashboard) savePermissions(w http.ResponseWriter, r *http.Request, current session) error {
	// Without scripts, every button of the editor sends the form here.
	if choice := r.PostForm.Get(fieldChoice); choice != "" {
		credential, list, err := d.editableWithAccounts(r)
		if err != nil {
			return err
		}
		applyChoice(r.PostForm, choice, credential, list)
		return d.showPermissions(w, r, current, credential, r.PostForm, parseDraft(r.PostForm), admin.FormError{})
	}
	draft := parseDraft(r.PostForm)
	err := d.credentials.Grant(r.Context(), current.operator(r), r.PathValue("id"), draft)
	var invalid admin.FormError
	var pending *admin.ConfirmationError
	switch {
	case errors.As(err, &invalid), errors.As(err, &pending):
		credential, err := d.editable(r)
		if err != nil {
			return err
		}
		if pending != nil {
			return d.askConfirmation(w, r, current, credential, draft, pending.Plan)
		}
		return d.showPermissions(w, r, current, credential, r.PostForm, draft, invalid)
	}
	return d.finishAccess(w, r, current, err, noticePermissions)
}

// askConfirmation shows what the posted form would change: Datastar gets the
// dialog, a plain POST the form with it.
func (d dashboard) askConfirmation(w http.ResponseWriter, r *http.Request, current session, credential storage.Credential, draft admin.PermissionDraft, plan admin.SavePlan) error {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return err
	}
	view := buildConfirmation(credential, list, plan)
	if datastarRequest(r) {
		_ = datastar.NewSSE(w, r).PatchElementTempl(confirmationOutlet(view))
		return nil
	}
	form, err := d.editorForm(r, credential, list, r.PostForm, draft, admin.FormError{})
	if err != nil {
		return err
	}
	form.confirm, form.dirty = view, true
	return d.permissionsDocument(w, r, current, http.StatusOK, form)
}

// checkPermissions answers a change of the editor and saves nothing. A change
// by the operator gets the counts and warnings of the new values. A bulk
// button gets the checkboxes and radio buttons too, and a copy of access the
// whole form: a patch replaces them, because a morph keeps the checked state
// and the values that the browser holds.
func (d dashboard) checkPermissions(w http.ResponseWriter, r *http.Request, current session) error {
	credential, list, err := d.editableWithAccounts(r)
	if err != nil {
		return err
	}
	choice := r.Form.Get(fieldChoice)
	if choice != "" {
		applyChoice(r.PostForm, choice, credential, list)
	}
	form, err := d.editorForm(r, credential, list, r.PostForm, parseDraft(r.PostForm), admin.FormError{})
	if err != nil {
		return err
	}
	sse := datastar.NewSSE(w, r)
	replace := datastar.WithMode(datastar.ElementPatchModeReplace)
	path := d.credentialPath(credential.ID)
	switch choice {
	case choiceCopy:
		form.dirty = true
		_ = sse.PatchElementTempl(permissionsFields(path, current.csrf, form), replace)
		return nil
	case "":
	default:
		if err := sse.PatchElementTempl(editorChecks(form), replace); err != nil {
			return nil
		}
	}
	_ = sse.PatchElementTempl(editorStatus(path, form))
	return nil
}
