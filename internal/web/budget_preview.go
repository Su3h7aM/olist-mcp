package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/starfederation/datastar-go/datastar"
)

func budgetPreviewAction(path string) string { return path + "/budget/preview" }

func budgetPreviewOnInput(path, draft string) string {
	return `el.isConnected && el.elements.mode.value === 'schedule' && ` + postForm(budgetPreviewAction(path)+"?draft="+draft)
}

func (d dashboard) previewBudget(w http.ResponseWriter, r *http.Request, current session) {
	input, ok := budgetInputFrom(r.PostForm)
	if !ok {
		invalidForm(w)
		return
	}
	input.Mode = admin.BudgetModeSchedule
	if datastarRequest(r) {
		draft := r.URL.Query().Get("draft")
		if draft == "" || strings.Trim(draft, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			invalidForm(w)
			return
		}
		// A preview can arrive after a row action replaces its form.
		selector := `[data-budget-draft="` + draft + `"] #budget-preview`
		_ = datastar.NewSSE(w, r).PatchElementTempl(budgetPreview(input), datastar.WithSelector(selector), datastar.WithMode(datastar.ElementPatchModeReplace))
		return
	}
	state := budgetState{formState: formState{formSpec: budgetSpecFor(len(input.Rows))}, input: input, submitted: true, dirty: true}
	d.showAccount(w, r, current, http.StatusOK, accountForms{budget: state})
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
