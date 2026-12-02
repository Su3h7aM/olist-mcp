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

// budgetInput is what the budget form holds: the mode and one row for each
// range. The rows are the text that the operator typed, so a rejected form
// shows the same text again.
type budgetInput struct {
	mode string
	rows []admin.BudgetRow
}

// budgetState is the budget form after the server answered it. A zero input
// means the stored budget of the account.
type budgetState struct {
	formState
	input budgetInput
	// dirty marks a form that the server changed (a row added or removed) and
	// that the operator did not save yet.
	dirty bool
}

func budgetInputOf(schedule accounts.Schedule) budgetInput {
	if schedule.UsesDefault() {
		return budgetInput{mode: admin.BudgetModeDefault}
	}
	input := budgetInput{mode: admin.BudgetModeSchedule, rows: make([]admin.BudgetRow, len(schedule))}
	for index, r := range schedule {
		input.rows[index] = admin.BudgetRow{Days: r.Days, Start: r.Start.String(), End: r.End.String(), Percent: strconv.Itoa(r.Percent)}
	}
	return input
}

// budgetInputFrom reads the budget form of a request: a row exists while its
// start field is in the request.
func budgetInputFrom(post url.Values) budgetInput {
	input := budgetInput{mode: post.Get(admin.BudgetModeField)}
	for index := 0; post.Has(admin.BudgetRowField(index, admin.BudgetStartPart)); index++ {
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
		input.rows = append(input.rows, row)
	}
	return input
}

// budgetSpecFor names the fields of a form with that many rows.
func budgetSpecFor(rows int) formSpec {
	spec := formSpec{id: formBudget, fields: []formFieldSpec{
		{admin.BudgetModeField, ""},
		{admin.BudgetScheduleField, "The ranges cover the whole week, with no gap and no overlap. Times are São Paulo time. A range that ends before it starts goes on to the next day."},
	}}
	for index := range rows {
		for _, part := range []string{admin.BudgetDaysPart, admin.BudgetStartPart, admin.BudgetEndPart, admin.BudgetPercentPart} {
			spec.fields = append(spec.fields, formFieldSpec{admin.BudgetRowField(index, part), ""})
		}
	}
	return spec
}

// addRow adds a range. The first one covers the whole week at the default
// share, so a schedule is valid from the start; the next one begins where the
// last one ends.
func (input budgetInput) addRow(defaultPercent int) budgetInput {
	row := admin.BudgetRow{Days: accounts.AllWeekdays, Start: "00:00", End: "00:00", Percent: strconv.Itoa(defaultPercent)}
	if last := len(input.rows) - 1; last >= 0 {
		row = admin.BudgetRow{Start: input.rows[last].End}
	}
	input.rows = append(input.rows[:len(input.rows):len(input.rows)], row)
	return input
}

func (input budgetInput) removeRow(index int) budgetInput {
	if index < 0 || index >= len(input.rows) {
		return input
	}
	rows := make([]admin.BudgetRow, 0, len(input.rows)-1)
	rows = append(rows, input.rows[:index]...)
	input.rows = append(rows, input.rows[index+1:]...)
	return input
}

func (d dashboard) editBudget(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	input := budgetInputFrom(r.PostForm)
	err := d.accounts.EditBudget(r.Context(), current.operator(r), slug, input.mode, input.rows)
	d.finishForm(w, r, err, d.accountEnd(noticeBudget, slug), budgetSpecFor(len(input.rows)), func(form formState) {
		d.showAccount(w, r, current, http.StatusBadRequest, accountForms{budget: budgetState{formState: form, input: input}})
	})
}

// budgetRows adds a row to the budget form or removes one, and shows the form
// again with the other values as they are. It saves nothing.
func (d dashboard) budgetRows(w http.ResponseWriter, r *http.Request, current session) {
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
	input := budgetInputFrom(r.PostForm)
	input.mode = admin.BudgetModeSchedule
	if remove := r.URL.Query().Get("remove"); remove != "" {
		index, _ := strconv.Atoi(remove)
		input = input.removeRow(index)
	} else {
		input = input.addRow(usage.DefaultPercent)
	}
	state := budgetState{formState: formState{formSpec: budgetSpecFor(len(input.rows))}, input: input, dirty: true}
	fragment := budgetForm(d.accountPath(account.Slug), current.csrf, usage, state)
	showAgain(w, r, fragment, func() {
		d.showAccount(w, r, current, http.StatusOK, accountForms{budget: state})
	})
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

func budgetModeOptions(defaultPercent int) []budgetModeOption {
	return []budgetModeOption{
		{admin.BudgetModeDefault, "Use the default (" + strconv.Itoa(defaultPercent) + "%)"},
		{admin.BudgetModeSchedule, "Schedule"},
	}
}

type budgetModeOption struct{ value, label string }

// rowInput is the input of one part of a row. A row is not in form.values: its
// text is the value that the page got.
func (f formState) rowInput(name, value string, attributes templ.Attributes) components.InputArgs {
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
