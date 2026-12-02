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

// The budget form has a mode and rows. Each row has a day box for each
// weekday, a start, an end and a share. A field name is the row index and one
// of the parts below, so the page and the validation agree on the names.
const (
	BudgetModeField     = "mode"
	BudgetModeDefault   = "default"
	BudgetModeSchedule  = "schedule"
	BudgetScheduleField = "schedule" // the error of the schedule as a whole

	BudgetStartPart   = "start"
	BudgetEndPart     = "end"
	BudgetPercentPart = "percent"
	BudgetDaysPart    = "days" // the error of the day boxes of a row

	BudgetPercentRule    = "Enter a whole number from 1 to 100."
	BudgetPercentPattern = `[1-9][0-9]?|100`
	BudgetTimePattern    = `([01][0-9]|2[0-3]):[0-5][0-9]`
)

// BudgetRowField is the form field of one part of a row.
func BudgetRowField(index int, part string) string {
	return "range_" + strconv.Itoa(index) + "_" + part
}

// BudgetDayPart is the part of a row that holds the box of one weekday.
func BudgetDayPart(day time.Weekday) string { return "day_" + strconv.Itoa(int(day)) }

// BudgetRow is one range of the budget form, as the operator typed it.
type BudgetRow struct {
	Days                accounts.Weekdays
	Start, End, Percent string
}

// EditBudget replaces the budget of an account: the default share, or the
// schedule of the rows. The schedule is checked as a whole (accounts.Schedule),
// so a gap or an overlap is one error on BudgetScheduleField.
func (a *Accounts) EditBudget(ctx context.Context, actor Actor, slug, mode string, rows []BudgetRow) error {
	schedule, scheduleErr := budgetSchedule(mode, rows)
	if err := collectFormErrors(scheduleErr, validateSlug(slug)); err != nil {
		return err
	}
	_, err := a.store.UpdateBudgetSchedule(ctx, slug, schedule, actor.audit("account.budget"))
	return err
}

func budgetSchedule(mode string, rows []BudgetRow) (accounts.Schedule, error) {
	switch mode {
	case BudgetModeDefault:
		return nil, nil
	case BudgetModeSchedule:
	default:
		return nil, FormError{BudgetModeField, "Choose the default share or a schedule."}
	}
	if len(rows) == 0 {
		return nil, FormError{BudgetScheduleField, "Add at least one range."}
	}
	schedule := make(accounts.Schedule, 0, len(rows))
	var problems []error
	for index, row := range rows {
		start, startErr := budgetTime(BudgetRowField(index, BudgetStartPart), row.Start)
		end, endErr := budgetTime(BudgetRowField(index, BudgetEndPart), row.End)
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

func budgetTime(field, text string) (accounts.TimeOfDay, error) {
	at, err := accounts.ParseTimeOfDay(text)
	if err != nil {
		return 0, FormError{field, "Enter a time from 00:00 to 23:59, like 08:00."}
	}
	return at, nil
}

func budgetPercent(field, text string) (int, error) {
	percent, err := strconv.Atoi(text)
	if err != nil || !accounts.ValidBudgetPercent(percent) || strconv.Itoa(percent) != text {
		return 0, FormError{field, BudgetPercentRule}
	}
	return percent, nil
}

// sentence makes an error text of the domain a sentence for the operator.
func sentence(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + strings.TrimSuffix(text[size:], ".") + "."
}
