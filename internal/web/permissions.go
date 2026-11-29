package web

import (
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/starfederation/datastar-go/datastar"
)

// permissionForm is the permission editor of one credential.
type permissionForm struct {
	credential storage.Credential
	// edit is the account whose access the operator opened; empty for new
	// access.
	edit     *accountChoice
	accounts []accountChoice
	groups   []operationGroup
	// selected are the grants that the form would save on each account.
	selected []storage.OperationGrant
	problem  admin.FormError
	// confirm is set while a save waits for the operator.
	confirm *confirmation
}

type accountChoice struct {
	slug, name string
	status     accounts.Status
	checked    bool
	// operations counts what the credential can do on the account now.
	operations int
}

// operationGroup is the operations of one catalog tag.
type operationGroup struct {
	tag        string
	open       bool
	operations []operationChoice
}

type operationChoice struct {
	id, summary, route string
	method             string
	// blocked says why the operation cannot be granted.
	blocked     string
	deniedOn    string
	checked     bool
	filtersOpen bool
	filters     []filterChoice
}

// filterChoice is the fixed filter on one query parameter.
type filterChoice struct {
	field, name, help, value, reviewed string
	// options are the allowed values; empty for a free value.
	options []string
	list    bool
}

// buildPermissionForm builds the editor from the form values: the stored
// grants on the first visit, the submitted values after a rejection.
func buildPermissionForm(credential storage.Credential, list []storage.AccountSummary, values url.Values, problem admin.FormError, denials map[string]time.Time) permissionForm {
	draft := parseDraft(values)
	form := permissionForm{credential: credential, selected: draft.Selected(), problem: problem}
	for _, account := range sortedAccounts(list) {
		choice := accountChoice{
			slug: account.Slug, name: account.Name, status: account.Status,
			checked:    slices.Contains(draft.Accounts, account.Slug),
			operations: len(admin.GrantsOf(credential, account.Slug)),
		}
		form.accounts = append(form.accounts, choice)
		if values.Get("edit") == account.Slug && slices.Contains(credential.Accounts, account.Slug) {
			form.edit = &choice
		}
	}
	chosen := map[string]bool{}
	for _, id := range draft.Operations {
		chosen[id] = true
	}
	for _, resource := range admin.Resources() {
		group := operationGroup{tag: resource.Name}
		for _, op := range resource.Operations {
			choice := buildOperationChoice(op, chosen[op.ID], values, problem)
			if when, ok := denials[op.ID]; ok {
				choice.deniedOn = when.UTC().Format(time.DateOnly)
			}
			group.open = group.open || choice.checked || choice.filtersOpen || choice.deniedOn != ""
			group.operations = append(group.operations, choice)
		}
		form.groups = append(form.groups, group)
	}
	return form
}

func buildOperationChoice(op catalog.Operation, chosen bool, values url.Values, problem admin.FormError) operationChoice {
	blocked := admin.Ungrantable(op)
	choice := operationChoice{id: op.ID, summary: op.Summary, route: op.Method + " " + op.Path, method: op.Method, blocked: blocked, checked: chosen && blocked == ""}
	if blocked != "" {
		return choice
	}
	for _, parameter := range policy.Filterable(op) {
		field := admin.FilterField(op.ID, parameter.Name)
		filter := filterChoice{field: field, name: parameter.Name, help: parameter.Description, value: values.Get(field), reviewed: values.Get(reviewedFilterField(field)), options: parameter.Enum, list: parameter.Array}
		if len(filter.options) == 0 && parameter.Type == "boolean" {
			filter.options = []string{"true", "false"}
		}
		choice.filters = append(choice.filters, filter)
	}
	// A value for a parameter that is gone from the catalog keeps its field,
	// so the operator sees the restriction and removes it knowingly.
	for _, field := range slices.Sorted(maps.Keys(values)) {
		operationID, name, ok := admin.ParseFilterField(field)
		value, reviewed := values.Get(field), values.Get(reviewedFilterField(field))
		if !ok || operationID != op.ID || (value == "" && reviewed == "") || slices.ContainsFunc(choice.filters, func(filter filterChoice) bool { return filter.field == field }) {
			continue
		}
		choice.filters = append(choice.filters, filterChoice{field: field, name: name, help: admin.UnknownFilter, value: value, reviewed: reviewed})
	}
	choice.filtersOpen = slices.ContainsFunc(choice.filters, func(filter filterChoice) bool {
		return filter.value != "" || problem.Field == filter.field
	})
	return choice
}

func reviewedFilterField(field string) string { return "reviewed." + field }

// parseDraft reads the permission form. A filter on a list parameter holds its
// values separated by commas.
func parseDraft(form url.Values) admin.PermissionDraft {
	draft := admin.PermissionDraft{
		Accounts: form["account"], Operations: form["op"], Filters: map[string]map[string][]string{},
		Loaded: form["edit"], Confirmed: form.Get("confirm"),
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
		if reviewed := form.Get(reviewedFilterField(field)); reviewed != "" {
			draft.ReviewedFilters = append(draft.ReviewedFilters, reviewed)
		}
	}
	return draft
}

// storedValues are the form values that show the stored access of a credential
// to one account; no account starts an empty form.
func storedValues(credential storage.Credential, slug string) url.Values {
	values := url.Values{}
	if !slices.Contains(credential.Accounts, slug) {
		return values
	}
	values.Set("edit", slug)
	values.Set("account", slug)
	stored := make(map[string]map[string][]string)
	for _, grant := range admin.GrantsOf(credential, slug) {
		values.Add("op", grant.OperationID)
		stored[grant.OperationID] = grant.FixedFilters
		for name, filter := range grant.FixedFilters {
			values.Set(admin.FilterField(grant.OperationID, name), strings.Join(filter, ", "))
		}
	}
	// Mark only filters the editor can show and submit without changing.
	for _, grant := range parseDraft(values).Selected() {
		op, ok := catalog.ByID(grant.OperationID)
		if !ok || len(grant.FixedFilters) == 0 {
			continue
		}
		for _, filter := range buildOperationChoice(op, true, values, admin.FormError{}).filters {
			old, shown := stored[op.ID][filter.name]
			if shown && slices.Equal(old, grant.FixedFilters[filter.name]) && (len(filter.options) == 0 || slices.Contains(filter.options, filter.value)) {
				values.Set(reviewedFilterField(filter.field), storage.FixedFilterRevision(credential.ID, slug, op.ID, filter.name, old))
			}
		}
	}
	return values
}

func (d dashboard) permissionsPage(w http.ResponseWriter, r *http.Request, current session) {
	credential, ok := d.editable(w, r)
	if !ok {
		return
	}
	d.showPermissions(w, r, current, credential, storedValues(credential, r.URL.Query().Get("account")), admin.FormError{})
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

// editorForm reads what the editor shows beside the form values.
func (d dashboard) editorForm(r *http.Request, credential storage.Credential, values url.Values, problem admin.FormError) (permissionForm, []storage.AccountSummary, error) {
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return permissionForm{}, nil, err
	}
	var denials map[string]time.Time
	if slug := values.Get("edit"); d.activity != nil && slices.Contains(credential.Accounts, slug) {
		if denials, err = d.activity.OlistDenials(r.Context(), slug); err != nil {
			return permissionForm{}, nil, err
		}
	}
	return buildPermissionForm(credential, list, values, problem, denials), list, nil
}

// showPermissions renders the editor: the page, or after a rejection the form
// for Datastar.
func (d dashboard) showPermissions(w http.ResponseWriter, r *http.Request, current session, credential storage.Credential, values url.Values, problem admin.FormError) {
	form, _, err := d.editorForm(r, credential, values, problem)
	if err != nil {
		serverError(w)
		return
	}
	status := http.StatusOK
	if problem.Field != "" {
		status = http.StatusBadRequest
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

// choiceCancel is the button that leaves a confirmation. With scripts it only
// closes the dialog; without them it shows the form again.
const choiceCancel = "cancel"

func (d dashboard) savePermissions(w http.ResponseWriter, r *http.Request, current session) {
	if r.PostForm.Get("set") != "" {
		if credential, ok := d.editable(w, r); ok {
			d.showPermissions(w, r, current, credential, r.PostForm, admin.FormError{})
		}
		return
	}
	id := r.PathValue("id")
	err := d.credentials.Grant(r.Context(), current.operator(r), id, parseDraft(r.PostForm))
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
		d.finishChange(w, r, err, d.credentialEnd(noticePermissions, id))
	}
}

// askConfirmation shows what the posted form would change: Datastar gets the
// dialog, a plain POST the form with it.
func (d dashboard) askConfirmation(w http.ResponseWriter, r *http.Request, current session, credential storage.Credential, plan admin.SavePlan) {
	form, list, err := d.editorForm(r, credential, r.PostForm, admin.FormError{})
	if err != nil {
		serverError(w)
		return
	}
	form.confirm = buildConfirmation(credential, list, plan)
	if datastarRequest(r) {
		_ = datastar.NewSSE(w, r).PatchElementTempl(confirmationOutlet(form.confirm))
		return
	}
	d.datastarPolicy(w)
	render(w, r, http.StatusOK, permissionsView(d.base, current.csrf, form))
}

// checkPermissions shows what the form would grant, with its warnings, while
// the operator edits. It changes nothing.
func (d dashboard) checkPermissions(w http.ResponseWriter, r *http.Request, _ session) {
	_ = datastar.NewSSE(w, r).PatchElementTempl(grantReview(parseDraft(r.PostForm).Selected()))
}
