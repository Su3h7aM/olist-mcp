package web

import (
	"net/http"
	"net/url"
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
	dirty       bool
	previewOpen bool
}

// budgetScheduleHint stays under the ranges, also next to an error.
const budgetScheduleHint = "Use São Paulo time. An earlier end, such as 19:00 to 07:00, covers both 00:00–07:00 and 19:00–24:00 on each selected day."

// budgetTextParts are the parts that every row sends; a day box is sent only
// when it is checked.
var budgetTextParts = [...]string{admin.BudgetStartPart, admin.BudgetEndPart, admin.BudgetPercentPart}

// budgetInputOf keeps the current share as the starting value for either
// explicit mode. A switch to Schedule starts with no exception windows.
func budgetInputOf(schedule *accounts.Schedule, defaultPercent int) budgetInput {
	share := strconv.Itoa(defaultPercent)
	if schedule.UsesDefault() {
		return budgetInput{Mode: admin.BudgetModeDefault, Share: share, BaseShare: share}
	}
	base := strconv.Itoa(schedule.BaseShare)
	if _, fixed := schedule.FixedShare(); fixed {
		return budgetInput{Mode: admin.BudgetModeFixed, Share: base, BaseShare: base}
	}
	input := budgetInput{Mode: admin.BudgetModeSchedule, Share: base, BaseShare: base, Rows: make([]admin.BudgetRow, len(schedule.Ranges))}
	for index, r := range schedule.Ranges {
		input.Rows[index] = admin.BudgetRow{Days: r.Days, Start: r.Start.String(), End: admin.BudgetEndText(r.End), Percent: strconv.Itoa(r.Percent)}
	}
	return input
}

// budgetInputFrom reads the budget form of a request. The rows are numbered
// from 0 with no hole, and each one sends all of budgetTextParts. The page
// always sends them so, so a form with a missing part is refused as a whole:
// reading up to the hole would drop the rows after it in silence.
func budgetInputFrom(post url.Values) (budgetInput, bool) {
	input := budgetInput{Mode: post.Get(admin.BudgetModeField), Share: post.Get(admin.BudgetShareField), BaseShare: post.Get(admin.BudgetBaseField)}
	rows := 0
	for field := range post {
		if index, ok := admin.BudgetRowIndex(field); ok {
			if index >= len(post)/len(budgetTextParts) {
				return budgetInput{}, false
			}
			rows = max(rows, index+1)
		}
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
		{admin.BudgetBaseField, "Applies at all other times."},
		{admin.BudgetScheduleField, ""},
	}}
	for index := range rows {
		for _, part := range []string{admin.BudgetDaysPart, admin.BudgetStartPart, admin.BudgetEndPart, admin.BudgetPercentPart} {
			spec.fields = append(spec.fields, formFieldSpec{admin.BudgetRowField(index, part), ""})
		}
	}
	return spec
}

// removeRow removes the row that the text index names. ok is false when it
// names no row.
func (input budgetInput) removeRow(text string) (budgetInput, bool) {
	index, err := strconv.Atoi(text)
	if err != nil || index < 0 || index >= len(input.Rows) || strconv.Itoa(index) != text {
		return input, false
	}
	input.Rows = slices.Delete(input.Rows, index, index+1)
	return input, true
}

func (d dashboard) editBudget(w http.ResponseWriter, r *http.Request, current session) error {
	slug := r.PathValue("slug")
	input, ok := budgetInputFrom(r.PostForm)
	if !ok {
		return errInvalidForm
	}
	err := d.accounts.EditBudget(r.Context(), current.operator(r), slug, admin.BudgetForm(input))
	return d.finishForm(w, r, err, d.accountEnd(noticeBudget, slug), budgetSpecFor(len(input.Rows)), func(form formState) error {
		return d.showAccount(w, r, current, http.StatusBadRequest, accountForms{budget: budgetState{formState: form, input: input, submitted: true, previewOpen: r.PostForm.Get("preview_open") == "true"}})
	})
}

// budgetRows adds a row to the budget form or removes one, and shows the form
// again with the other values as they are. It saves nothing.
func (d dashboard) budgetRows(w http.ResponseWriter, r *http.Request, current session) error {
	input, ok := budgetInputFrom(r.PostForm)
	if !ok {
		return errInvalidForm
	}
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return err
	}
	account, ok := findAccount(list, r.PathValue("slug"))
	if !ok {
		return storage.ErrNotFound
	}
	usage := d.accountBudget(account)
	input.Mode = admin.BudgetModeSchedule
	if query := r.URL.Query(); query.Has(budgetRemoveQuery) {
		if input, ok = input.removeRow(query.Get(budgetRemoveQuery)); !ok {
			return errInvalidForm
		}
	} else {
		input.Rows = append(input.Rows, admin.BudgetRow{})
	}
	state := budgetState{formState: formState{formSpec: budgetSpecFor(len(input.Rows))}, input: input, submitted: true, dirty: true, previewOpen: r.PostForm.Get("preview_open") == "true"}
	fragment := budgetForm(d.accountPath(account.Slug), current.csrf, usage, state)
	return showAgain(w, r, fragment, func() error {
		return d.showAccount(w, r, current, http.StatusOK, accountForms{budget: state})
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
	attributes["aria-label"] = "Remove exception window " + number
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

func budgetModeOptions(defaultPercent int) [3]budgetModeOption {
	return [3]budgetModeOption{
		{admin.BudgetModeDefault, "Use environment default (" + percentText(defaultPercent) + ")"},
		{admin.BudgetModeFixed, "Fixed share"},
		{admin.BudgetModeSchedule, "Schedule"},
	}
}

type budgetModeOption struct{ value, label string }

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
	text := percentText(account.Percent)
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

// The picker holds a draft until Apply, so closing it leaves the form alone.
const budgetRangeOpen = `const dialog = el.closest('dialog');
	if (evt.newState !== 'open') {
		if (dialog && el._budgetRangeScroll) dialog.removeEventListener('scroll', el._budgetRangeScroll);
		return;
	}
	if (dialog) {
		const panel = el;
		const reposition = () => {
			if (!panel.isConnected) { dialog.removeEventListener('scroll', reposition); return; }
			const trigger = panel.previousElementSibling.getBoundingClientRect();
			panel.classList.toggle('budget-range-above', trigger.top > innerHeight - trigger.bottom);
			panel.classList.toggle('budget-range-refresh');
		};
		el._budgetRangeScroll = reposition;
		dialog.addEventListener('scroll', reposition, {passive: true});
		reposition();
	}
	$range.draftStart = document.getElementById(el.dataset.start).value;
	$range.draftEnd = document.getElementById(el.dataset.end).value;
	for (const name of ['start', 'end']) {
		const field = document.getElementById(el.dataset[name]);
		const draft = el.querySelector('[data-range-draft="' + name + '"]');
		for (const attr of ['aria-invalid', 'aria-describedby']) {
			if (field.hasAttribute(attr)) draft.setAttribute(attr, field.getAttribute(attr));
			else draft.removeAttribute(attr);
		}
	}
	$range.choosingEnd = false`

const budgetRangeChoose = `const button = evt.target.closest('[data-hour]');
	if (!button) return;
	if (!$range.choosingEnd && button.dataset.hour !== '24') {
		$range.draftStart = button.dataset.hour + ':00';
		$range.draftEnd = '';
		$range.choosingEnd = true;
	} else if ($range.choosingEnd) {
		$range.draftEnd = button.dataset.hour + ':00';
		$range.choosingEnd = false;
	}`

const budgetRangeDraw = `const start = $range.draftStart, end = $range.draftEnd;
	const valid = /^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(start) && /^(([01][0-9]|2[0-3]):[0-5][0-9]|24:00)$/.test(end);
	const a = Number(start.slice(0,2)), b = Number(end.slice(0,2));
	const earlier = end < start;
	for (const button of el.querySelectorAll('[data-hour]')) {
		const h = Number(button.dataset.hour);
		const edge = (start && h === a) || (end && h === b);
		const inside = valid && (start === end ? h !== a : earlier ? h > a || h < b || (a === b && h !== a) : h > a && h < b);
		button.classList.toggle('bg-primary', !!edge);
		button.classList.toggle('text-primary-foreground', !!edge);
		button.classList.toggle('bg-accent', !edge && inside);
		button.setAttribute('aria-pressed', String(!!edge));
	}`

const budgetRangePreset = `const button = evt.target.closest('[data-range]');
	if (!button) return;
	[$range.draftStart, $range.draftEnd] = button.dataset.range.split(',');
	$range.choosingEnd = false`

const budgetRangeApply = `const panel = el.closest('[popover]');
	for (const [id, value] of [[panel.dataset.start, $range.draftStart], [panel.dataset.end, $range.draftEnd]]) {
		const field = document.getElementById(id);
		field.value = value;
		field.dispatchEvent(new Event('input', {bubbles: true}));
	}
	$range.start = $range.draftStart;
	$range.end = $range.draftEnd;
	panel.hidePopover()`

const budgetRangeFocus = `if (!el.classList.contains('sr-only') || evt.target.tagName !== 'INPUT') return;
	const panel = el.parentElement.querySelector('[popover]');
	if (!panel.matches(':popover-open')) panel.showPopover();
	const name = evt.target.id === panel.dataset.start ? 'start' : 'end';
	panel.querySelector('[data-range-draft="' + name + '"]').focus()`

func budgetPreviewAction(path string) string { return path + "/budget/preview" }

func budgetPreviewOnInput(path, draft string) string {
	return `el.isConnected && el.elements.mode.value === 'schedule' && ` + postForm(budgetPreviewAction(path)+"?draft="+draft)
}

func (d dashboard) previewBudget(w http.ResponseWriter, r *http.Request, current session) error {
	input, ok := budgetInputFrom(r.PostForm)
	if !ok {
		return errInvalidForm
	}
	input.Mode = admin.BudgetModeSchedule
	if datastarRequest(r) {
		draft := r.URL.Query().Get("draft")
		if draft == "" || strings.Trim(draft, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			return errInvalidForm
		}
		// A preview can arrive after a row action replaces its form.
		selector := `[data-budget-draft="` + draft + `"] #budget-preview`
		_ = datastar.NewSSE(w, r).PatchElementTempl(budgetPreview(input), datastar.WithSelector(selector), datastar.WithMode(datastar.ElementPatchModeReplace))
		return nil
	}
	state := budgetState{formState: formState{formSpec: budgetSpecFor(len(input.Rows))}, input: input, submitted: true, dirty: true}
	return d.showAccount(w, r, current, http.StatusOK, accountForms{budget: state})
}

const (
	budgetBaseBand      = "budget-band-base"
	budgetExceptionBand = "budget-band-exception"
	budgetOverlapBand   = "budget-band-overlap"
)

var budgetAxis = [...]accounts.TimeOfDay{0, accounts.DayEnd / 4, accounts.DayEnd / 2, accounts.DayEnd * 3 / 4, accounts.DayEnd}

func percentText(percent int) string { return strconv.Itoa(percent) + "%" }

type budgetPreviewDay struct {
	day      time.Weekday
	segments []accounts.Segment
}

func budgetPreviewDays(week accounts.Timeline) [7]budgetPreviewDay {
	var days [7]budgetPreviewDay
	for i, day := range accounts.WeekFromMonday {
		days[i].day = day
		end := 0
		for end < len(week) && week[end].Day == day {
			end++
		}
		days[i].segments, week = week[:end], week[end:]
	}
	return days
}

func budgetBand(segment accounts.Segment) (class, kind, text string) {
	switch {
	case segment.Overlap:
		return budgetOverlapBand, "Overlap", "Overlap"
	case segment.Row != 0:
		return budgetExceptionBand, "Exception window", percentText(segment.Percent)
	default:
		return budgetBaseBand, "Base share", percentText(segment.Percent)
	}
}
