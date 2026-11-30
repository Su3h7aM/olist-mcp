package replica

import (
	"slices"
	"time"
)

// MaxWindowDemand limits the number of units that one demand can queue.
const MaxWindowDemand = 8

// WindowMapping connects a list-backed date column to a verified Olist filter.
type WindowMapping struct {
	DateField, StartParameter, EndParameter string
	Immutable                               bool
}

// WindowMappings lists the verified date axes in backfill order.
func (spec ResourceSpec) WindowMappings() []WindowMapping {
	return slices.Clone(windowMappings[spec.Resource])
}

// WindowMapping looks up a date axis and its list payload key.
func (spec ResourceSpec) WindowMapping(field string) (WindowMapping, string, bool) {
	for _, mapping := range windowMappings[spec.Resource] {
		if mapping.DateField == field {
			for _, typed := range spec.typedFields {
				if typed.column == field && !typed.detailOnly {
					return mapping, typed.listPayloadPath(), true
				}
			}
		}
	}
	return WindowMapping{}, "", false
}

type WindowFilter struct {
	ListKey string
	Upper   bool
}

// ListWindowFilters gives the list payload key for each verified bound of an operation.
func ListWindowFilters(operation string) map[string]WindowFilter {
	for _, spec := range registry {
		if spec.ListOperation != operation {
			continue
		}
		filters := make(map[string]WindowFilter)
		for _, axis := range windowMappings[spec.Resource] {
			_, source, ok := spec.WindowMapping(axis.DateField)
			if ok {
				filters[axis.StartParameter] = WindowFilter{source, false}
				filters[axis.EndParameter] = WindowFilter{source, true}
			}
		}
		return filters
	}
	return nil
}

// Each mapping was checked against a live list. See docs/status.md, issue 0125.
var windowMappings = map[Resource][]WindowMapping{
	Orders:         {{"created_at", "dataInicial", "dataFinal", true}},
	Receivables:    financialWindows,
	Payables:       financialWindows,
	invoices:       {{"issue_date", "dataInicial", "dataFinal", true}},
	cashEntries:    {{"date", "dataInicial", "dataFinal", false}},
	quotes:         {{"date", "dataInicio", "dataFim", false}},
	PurchaseOrders: {{"date", "dataInicial", "dataFinal", false}},
	ServiceOrders:  {{"date", "dataInicialEmissao", "dataFinalEmissao", false}},
}

var financialWindows = []WindowMapping{
	{"issue_date", "dataInicialEmissao", "dataFinalEmissao", true},
	{"due_date", "dataInicialVencimento", "dataFinalVencimento", false},
}

// Window holds business dates with an exclusive end. Dates are represented at
// midnight UTC after the choice of calendar day, so SQL date arguments and
// serialized checkpoints retain the same day in any process time zone.
type Window struct {
	DateField  string
	Start, End time.Time
}

func MonthWindow(field string, instant time.Time) Window {
	local := instant.In(brasilia)
	start := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, time.UTC)
	return Window{field, start, start.AddDate(0, 1, 0)}
}

func (w Window) Valid() bool {
	day := w.Start.UTC().Truncate(24 * time.Hour)
	return w.Start.Equal(day) && day.Year() >= 1 && day.Year() <= 9999 &&
		(w.End.Equal(day.AddDate(0, 0, 1)) || day.Day() == 1 && w.End.Equal(day.AddDate(0, 1, 0)))
}
