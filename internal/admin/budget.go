package admin

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

// The budget form has a mode, a fixed share and rows. Each row has a day box
// for each weekday, a start, an end and a share. A field name of a row is the
// row index and one of the parts below, so the page and the validation agree
// on the names.
const (
	BudgetModeField     = "mode"
	BudgetModeFixed     = "fixed"
	BudgetModeSchedule  = "schedule"
	BudgetShareField    = "share"    // the share of the fixed mode
	BudgetScheduleField = "schedule" // the error of the schedule as a whole

	BudgetStartPart   = "start"
	BudgetEndPart     = "end"
	BudgetPercentPart = "percent"
	BudgetDaysPart    = "days" // the error of the day boxes of a row

	BudgetPercentRule    = "Enter a whole number from 1 to 100."
	BudgetPercentPattern = `[1-9][0-9]?|100`

	// BudgetDayEnd is an End only: midnight at the end of the start day. It
	// is stored as 00:00, which an End also accepts.
	BudgetDayEnd       = "24:00"
	BudgetStartRule    = "Enter a start time from 00:00 to 23:59, like 08:00."
	BudgetEndRule      = "Enter an end time from 00:00 to 24:00, like 19:00."
	BudgetStartPattern = `([01][0-9]|2[0-3]):[0-5][0-9]`
	BudgetEndPattern   = BudgetStartPattern + "|" + BudgetDayEnd
)

// BudgetEndText is the text of a stored End: midnight is the end of the day,
// so it shows as BudgetDayEnd.
func BudgetEndText(end accounts.TimeOfDay) string {
	if end == 0 {
		return BudgetDayEnd
	}
	return end.String()
}

const budgetRowPrefix = "range_"

// BudgetRowField is the form field of one part of a row.
func BudgetRowField(index int, part string) string {
	return budgetRowPrefix + strconv.Itoa(index) + "_" + part
}

// BudgetRowIndex reads the row index of a field that BudgetRowField named.
// ok is false for any other name.
func BudgetRowIndex(field string) (index int, ok bool) {
	rest, found := strings.CutPrefix(field, budgetRowPrefix)
	digits, _, cut := strings.Cut(rest, "_")
	index, err := strconv.Atoi(digits)
	if !found || !cut || err != nil || index < 0 || strconv.Itoa(index) != digits {
		return 0, false
	}
	return index, true
}

// BudgetDayPart is the part of a row that holds the box of one weekday.
func BudgetDayPart(day time.Weekday) string { return "day_" + strconv.Itoa(int(day)) }

// BudgetRow is one range of the budget form, as the operator typed it.
type BudgetRow struct {
	Days                accounts.Weekdays
	Start, End, Percent string
}

// BudgetForm is the budget form as the operator typed it. The mode tells
// which of Share and Rows counts.
type BudgetForm struct {
	Mode, Share string
	Rows        []BudgetRow
}

// EditBudget replaces the budget of an account: one share at all times
// (accounts.FixedSchedule), or the schedule of the rows. The schedule is
// checked as a whole (accounts.Schedule), so a gap or an overlap is one error
// on BudgetScheduleField.
func (a *Accounts) EditBudget(ctx context.Context, actor Actor, slug string, form BudgetForm) error {
	schedule, scheduleErr := budgetSchedule(form)
	if err := collectFormErrors(scheduleErr, validateSlug(slug)); err != nil {
		return err
	}
	_, err := a.store.UpdateBudgetSchedule(ctx, slug, schedule, actor.audit("account.budget"))
	return err
}

func budgetSchedule(form BudgetForm) (accounts.Schedule, error) {
	switch form.Mode {
	case BudgetModeFixed:
		percent, err := budgetPercent(BudgetShareField, form.Share)
		if err != nil {
			return nil, err
		}
		return accounts.FixedSchedule(percent), nil
	case BudgetModeSchedule:
	default:
		return nil, FormError{BudgetModeField, "Choose a fixed share or a schedule."}
	}
	rows := form.Rows
	if len(rows) == 0 {
		return nil, FormError{BudgetScheduleField, "Add at least one range."}
	}
	schedule := make(accounts.Schedule, 0, len(rows))
	var problems []error
	for index, row := range rows {
		start, startErr := budgetTime(BudgetRowField(index, BudgetStartPart), row.Start, BudgetStartRule)
		end, endErr := budgetTime(BudgetRowField(index, BudgetEndPart), budgetEnd(row.End), BudgetEndRule)
		percent, percentErr := budgetPercent(BudgetRowField(index, BudgetPercentPart), row.Percent)
		var daysErr error
		if row.Days == 0 {
			daysErr = FormError{BudgetRowField(index, BudgetDaysPart), "Choose at least one day."}
		}
		problems = append(problems, daysErr, startErr, endErr, percentErr)
		schedule = append(schedule, accounts.Range{Days: row.Days, Start: start, End: end, Percent: percent})
	}
	if err := collectFormErrors(problems...); err != nil {
		return nil, err
	}
	if err := schedule.Validate(); err != nil {
		return nil, FormError{BudgetScheduleField, sentence(err.Error())}
	}
	return schedule, nil
}

func budgetTime(field, text, rule string) (accounts.TimeOfDay, error) {
	at, err := accounts.ParseTimeOfDay(text)
	if err != nil {
		return 0, FormError{field, rule}
	}
	return at, nil
}

// budgetEnd reads BudgetDayEnd as the midnight that ends the day.
func budgetEnd(text string) string {
	if text == BudgetDayEnd {
		return accounts.TimeOfDay(0).String()
	}
	return text
}

func budgetPercent(field, text string) (int, error) {
	percent, ok := ParseBudgetPercent(text)
	if !ok {
		return 0, FormError{field, BudgetPercentRule}
	}
	return percent, nil
}

// ParseBudgetPercent reads a share as BudgetPercentRule asks for it.
func ParseBudgetPercent(text string) (int, bool) {
	percent, err := strconv.Atoi(text)
	return percent, err == nil && accounts.ValidBudgetPercent(percent) && strconv.Itoa(percent) == text
}

// sentence makes an error text of the domain a sentence for the operator.
func sentence(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + strings.TrimSuffix(text[size:], ".") + "."
}
