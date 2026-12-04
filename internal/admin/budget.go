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
	BudgetModeDefault   = "default"
	BudgetModeFixed     = "fixed"
	BudgetModeSchedule  = "schedule"
	BudgetBaseField     = "base_share"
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
	budgetMidnight     = "00:00"
	BudgetStartRule    = "Enter a start time from 00:00 to 23:59, like 08:00."
	BudgetEndRule      = "Enter an end time from 00:00 to 24:00, like 19:00."
	BudgetStartPattern = `([01][0-9]|2[0-3]):[0-5][0-9]`
	BudgetEndPattern   = BudgetStartPattern + "|" + BudgetDayEnd
)

// BudgetEndText is the text of a stored End: midnight is the end of the day,
// so it shows as BudgetDayEnd.
func BudgetEndText(end accounts.TimeOfDay) string {
	return budgetEndClock(end.String(), BudgetDayEnd)
}

// budgetEndClock writes either midnight spelling in the requested form.
func budgetEndClock(text, midnight string) string {
	if text == BudgetDayEnd || text == budgetMidnight {
		return midnight
	}
	return text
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
	Mode, Share, BaseShare string
	Rows                   []BudgetRow
}

// EditBudget saves the selected budget mode and records the change.
func (a *Accounts) EditBudget(ctx context.Context, actor Actor, slug string, form BudgetForm) error {
	schedule, scheduleErr := budgetSchedule(form)
	if err := collectFormErrors(scheduleErr, validateSlug(slug)); err != nil {
		return err
	}
	_, err := a.store.UpdateBudgetSchedule(ctx, slug, schedule, actor.audit("account.budget"))
	return err
}

func budgetSchedule(form BudgetForm) (*accounts.Schedule, error) {
	switch form.Mode {
	case BudgetModeDefault:
		return nil, nil
	case BudgetModeFixed:
		percent, err := budgetPercent(BudgetShareField, form.Share)
		if err != nil {
			return nil, err
		}
		return accounts.FixedSchedule(percent), nil
	case BudgetModeSchedule:
		schedule, err := form.exceptionSchedule()
		if err != nil {
			return nil, err
		}
		if err := schedule.Validate(); err != nil {
			return nil, FormError{BudgetScheduleField, sentence(err.Error())}
		}
		return schedule, nil
	default:
		return nil, FormError{BudgetModeField, "Choose a budget mode."}
	}
}

// Preview shows complete rows while the operator fills in other rows.
func (form BudgetForm) Preview() (timeline accounts.Timeline, incomplete bool) {
	schedule, fieldErr := form.exceptionSchedule()
	timeline, _ = schedule.Expand()
	return timeline, fieldErr != nil
}

func (form BudgetForm) exceptionSchedule() (*accounts.Schedule, error) {
	base, baseErr := budgetPercent(BudgetBaseField, form.BaseShare)
	schedule := &accounts.Schedule{BaseShare: base, Ranges: make([]accounts.Range, 0, len(form.Rows))}
	problems := []error{baseErr}
	for index, row := range form.Rows {
		start, startErr := budgetTime(BudgetRowField(index, BudgetStartPart), row.Start, BudgetStartRule)
		end, endErr := budgetTime(BudgetRowField(index, BudgetEndPart), budgetEndClock(row.End, budgetMidnight), BudgetEndRule)
		percent, percentErr := budgetPercent(BudgetRowField(index, BudgetPercentPart), row.Percent)
		var daysErr error
		if row.Days == 0 || row.Days > accounts.AllWeekdays {
			daysErr = FormError{BudgetRowField(index, BudgetDaysPart), "Choose at least one day."}
		}
		if err := collectFormErrors(daysErr, startErr, endErr, percentErr); err != nil {
			problems = append(problems, err)
			continue
		}
		schedule.Ranges = append(schedule.Ranges, accounts.Range{Days: row.Days, Start: start, End: end, Percent: percent})
	}
	return schedule, collectFormErrors(problems...)
}

func budgetTime(field, text, rule string) (accounts.TimeOfDay, error) {
	at, err := accounts.ParseTimeOfDay(text)
	if err != nil {
		return 0, FormError{field, rule}
	}
	return at, nil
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
