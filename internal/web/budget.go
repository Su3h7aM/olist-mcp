package web

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
	"github.com/a-h/templ"
)

// budgetInput is what the budget form holds: the text that the operator
// typed, so a rejected form shows the same text again.
type budgetInput admin.BudgetForm

// budgetState is the budget form after the server answered it. A form that
// was not submitted shows the stored budget of the account.
type budgetState struct {
	formState
	input budgetInput
	// submitted marks input that came from the request, so that the page shows
	// it also when its mode is missing.
	submitted bool
	// dirty marks a form that the server changed (a row added or removed) and
	// that the operator did not save yet.
	dirty bool
}

// budgetScheduleHint stays under the ranges, also next to an error.
const budgetScheduleHint = "Use 24-hour São Paulo time. Each range applies to the days you select. Use 24:00 for the end of the day; an earlier end (such as 19:00 to 07:00) covers 00:00–07:00 and 19:00–24:00 on those days."

// budgetTextParts are the parts that every row sends; a day box is sent only
// when it is checked.
var budgetTextParts = [...]string{admin.BudgetStartPart, admin.BudgetEndPart, admin.BudgetPercentPart}

// budgetInputOf is the form of a stored budget. An account with no budget of
// its own shows the default as a fixed share. A fixed share also fills the
// first range, so a switch to a schedule starts from the same share.
func budgetInputOf(schedule accounts.Schedule, defaultPercent int) budgetInput {
	percent, fixed := schedule.FixedShare()
	if schedule.UsesDefault() {
		percent, fixed = defaultPercent, true
	}
	if fixed {
		share := strconv.Itoa(percent)
		return budgetInput{Mode: admin.BudgetModeFixed, Share: share, Rows: []admin.BudgetRow{wholeWeekRow(share)}}
	}
	input := budgetInput{Mode: admin.BudgetModeSchedule, Share: strconv.Itoa(defaultPercent), Rows: make([]admin.BudgetRow, len(schedule))}
	for index, r := range schedule {
		input.Rows[index] = admin.BudgetRow{Days: r.Days, Start: r.Start.String(), End: admin.BudgetEndText(r.End), Percent: strconv.Itoa(r.Percent)}
	}
	return input
}

// wholeWeekRow is a range of every day from 00:00 to 24:00 at one share.
func wholeWeekRow(percent string) admin.BudgetRow {
	return admin.BudgetRow{Days: accounts.AllWeekdays, Start: accounts.TimeOfDay(0).String(), End: admin.BudgetDayEnd, Percent: percent}
}

// budgetInputFrom reads the budget form of a request. The rows are numbered
// from 0 with no hole, and each one sends all of budgetTextParts. The page
// always sends them so, so a form with a missing part is refused as a whole:
// reading up to the hole would drop the rows after it in silence.
func budgetInputFrom(post url.Values) (budgetInput, bool) {
	input := budgetInput{Mode: post.Get(admin.BudgetModeField), Share: post.Get(admin.BudgetShareField)}
	rows := 0
	for field := range post {
		if index, ok := admin.BudgetRowIndex(field); ok {
			rows = max(rows, index+1)
		}
	}
	if rows*len(budgetTextParts) > len(post) {
		return budgetInput{}, false
	}
	for index := range rows {
		for _, part := range budgetTextParts {
			if !post.Has(admin.BudgetRowField(index, part)) {
				return budgetInput{}, false
			}
		}
		row := admin.BudgetRow{
			Start:   post.Get(admin.BudgetRowField(index, admin.BudgetStartPart)),
			End:     post.Get(admin.BudgetRowField(index, admin.BudgetEndPart)),
			Percent: post.Get(admin.BudgetRowField(index, admin.BudgetPercentPart)),
		}
		for _, day := range accounts.WeekFromMonday {
			if post.Has(admin.BudgetRowField(index, admin.BudgetDayPart(day))) {
				row.Days |= accounts.WeekdaySet(day)
			}
		}
		input.Rows = append(input.Rows, row)
	}
	return input, true
}

// budgetSpecFor names the fields of a form with that many rows.
func budgetSpecFor(rows int) formSpec {
	spec := formSpec{id: formBudget, fields: []formFieldSpec{
		{admin.BudgetModeField, ""},
		{admin.BudgetShareField, ""},
		{admin.BudgetScheduleField, ""},
	}}
	for index := range rows {
		for _, part := range []string{admin.BudgetDaysPart, admin.BudgetStartPart, admin.BudgetEndPart, admin.BudgetPercentPart} {
			spec.fields = append(spec.fields, formFieldSpec{admin.BudgetRowField(index, part), ""})
		}
	}
	return spec
}

// addRow adds a range. The first one covers the whole week at the fixed
// share of the form, or the default when that share is not valid, so a
// schedule is valid from the start. The next one is empty: the end of the
// last row is not always the start that the operator wants.
func (input budgetInput) addRow(defaultPercent int) budgetInput {
	row := admin.BudgetRow{}
	if len(input.Rows) == 0 {
		share := strconv.Itoa(defaultPercent)
		if _, ok := admin.ParseBudgetPercent(input.Share); ok {
			share = input.Share
		}
		row = wholeWeekRow(share)
	}
	input.Rows = append(input.Rows[:len(input.Rows):len(input.Rows)], row)
	return input
}

// removeRow removes the row that the text index names. ok is false when it
// names no row.
func (input budgetInput) removeRow(text string) (budgetInput, bool) {
	index, err := strconv.Atoi(text)
	if err != nil || index < 0 || index >= len(input.Rows) || strconv.Itoa(index) != text {
		return input, false
	}
	rows := make([]admin.BudgetRow, 0, len(input.Rows)-1)
	rows = append(rows, input.Rows[:index]...)
	input.Rows = append(rows, input.Rows[index+1:]...)
	return input, true
}

func (d dashboard) editBudget(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	input, ok := budgetInputFrom(r.PostForm)
	if !ok {
		invalidForm(w)
		return
	}
	err := d.accounts.EditBudget(r.Context(), current.operator(r), slug, admin.BudgetForm(input))
	d.finishForm(w, r, err, d.accountEnd(noticeBudget, slug), budgetSpecFor(len(input.Rows)), func(form formState) {
		d.showAccount(w, r, current, http.StatusBadRequest, accountForms{budget: budgetState{formState: form, input: input, submitted: true}})
	})
}

// budgetRows adds a row to the budget form or removes one, and shows the form
// again with the other values as they are. It saves nothing.
func (d dashboard) budgetRows(w http.ResponseWriter, r *http.Request, current session) {
	input, ok := budgetInputFrom(r.PostForm)
	if !ok {
		invalidForm(w)
		return
	}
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
	usage := d.accountBudget(account)
	input.Mode = admin.BudgetModeSchedule
	if query := r.URL.Query(); query.Has(budgetRemoveQuery) {
		if input, ok = input.removeRow(query.Get(budgetRemoveQuery)); !ok {
			invalidForm(w)
			return
		}
	} else {
		input = input.addRow(usage.DefaultPercent)
	}
	state := budgetState{formState: formState{formSpec: budgetSpecFor(len(input.Rows))}, input: input, submitted: true, dirty: true}
	fragment := budgetForm(d.accountPath(account.Slug), current.csrf, usage, state)
	showAgain(w, r, fragment, func() {
		d.showAccount(w, r, current, http.StatusOK, accountForms{budget: state})
	})
}

// budgetRemoveQuery names the row that the rows action removes; without it,
// the action adds a row.
const budgetRemoveQuery = "remove"

// budgetRowsAction is the address of the action that adds a row, or removes
// the row at index when index is not negative.
func budgetRowsAction(path string, index int) string {
	if index < 0 {
		return path + "/budget/rows"
	}
	return path + "/budget/rows?" + budgetRemoveQuery + "=" + strconv.Itoa(index)
}

// budgetUnchanged disables Save until the operator changes the form.
const budgetUnchanged = "!$budgetChanged"

// budgetRowsButton is a submit button of the rows action. Without scripts it
// sends the form to that action; with them, Datastar sends it in place.
func budgetRowsButton(path string, index int) templ.Attributes {
	action := budgetRowsAction(path, index)
	return templ.Attributes{"formaction": action, "data-on:click__prevent": postForm(action)}
}

func budgetRemoveButton(path string, index int, number string) templ.Attributes {
	attributes := budgetRowsButton(path, index)
	attributes["aria-label"] = "Remove range " + number
	return attributes
}

// budgetTimeAttributes make a plain text field for a 24-hour time: a time
// input follows the locale of the browser and can show AM and PM, and a
// numeric keyboard has no colon. Only an end takes 24:00.
func budgetTimeAttributes(end bool) templ.Attributes {
	pattern, placeholder := admin.BudgetStartPattern, "e.g. 08:00"
	if end {
		pattern, placeholder = admin.BudgetEndPattern, "e.g. "+admin.BudgetDayEnd
	}
	return templ.Attributes{"pattern": pattern, "maxlength": "5", "placeholder": placeholder, "spellcheck": "false"}
}

// accountBudget is the budget of an account with its live usage.
func (d dashboard) accountBudget(account storage.AccountSummary) admin.AccountBudgetUsage {
	if d.activity == nil {
		return admin.AccountBudgetUsage{AccountSummary: account}
	}
	return d.activity.AccountBudget(account)
}

var weekdayLabels = map[time.Weekday]string{
	time.Monday: "Mon", time.Tuesday: "Tue", time.Wednesday: "Wed", time.Thursday: "Thu",
	time.Friday: "Fri", time.Saturday: "Sat", time.Sunday: "Sun",
}

var budgetModeOptions = [...]budgetModeOption{
	{admin.BudgetModeFixed, "Fixed share"},
	{admin.BudgetModeSchedule, "Schedule"},
}

type budgetModeOption struct{ value, label string }

// budgetFixedHint says that a fixed share applies at all times, and which
// share applies before an account has a budget of its own.
func budgetFixedHint(usage admin.AccountBudgetUsage) string {
	if usage.Budget.UsesDefault() {
		return "Applies at all times. Until you save, this account uses the environment default of " + strconv.Itoa(usage.DefaultPercent) + "%."
	}
	return "Applies at all times."
}

// budgetPercentAttributes make a field for a whole share.
func budgetPercentAttributes() templ.Attributes {
	return templ.Attributes{"inputmode": "numeric", "pattern": admin.BudgetPercentPattern}
}

// budgetFieldInput is the input of one budget field. The budget form is not in
// form.values: its text is the value that the page got.
func (f formState) budgetFieldInput(name, value string, attributes templ.Attributes) components.InputArgs {
	args := f.input(name, components.InputArgs{Autocomplete: "off", Attributes: attributes})
	args.Value = value
	return args
}

// budgetShareText is the share in effect, and where it comes from.
func budgetShareText(account admin.AccountBudgetUsage) string {
	text := strconv.Itoa(account.Percent) + "%"
	if account.Budget.UsesDefault() {
		return text + " (default)"
	}
	if _, fixed := account.Budget.FixedShare(); fixed {
		return text + " (fixed)"
	}
	return text + " (schedule)"
}

func budgetUsageRate(perMinute float64) string {
	if perMinute <= 0 {
		return "–"
	}
	return budgetRateText(perMinute)
}

// budgetNowText says the share in effect now and the calls it allows when
// Olist has reported a limit.
func budgetNowText(usage admin.AccountBudgetUsage) string {
	text := "In effect now: " + strconv.Itoa(usage.Percent) + "%."
	if usage.ReadPerMinute > 0 {
		text += " Reads " + budgetRateText(usage.ReadPerMinute) + "."
	}
	if usage.WritePerMinute > 0 {
		text += " Writes " + budgetRateText(usage.WritePerMinute) + "."
	}
	return text
}

func budgetRateText(perMinute float64) string {
	return strconv.FormatFloat(perMinute, 'f', -1, 64) + " calls/min"
}
