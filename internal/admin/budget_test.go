package admin

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type budgetStore struct {
	accountStore
	slug     string
	schedule accounts.Schedule
	changes  int
}

func (s *budgetStore) UpdateBudgetSchedule(_ context.Context, slug string, schedule accounts.Schedule, event storage.AuditEvent) (string, error) {
	s.slug, s.schedule, s.event = slug, schedule, event
	s.changes++
	return "id", nil
}

var (
	weekdays = accounts.WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday)
	weekend  = accounts.WeekdaySet(time.Saturday, time.Sunday)
)

func TestEditBudgetStoresTheDefaultOrASchedule(t *testing.T) {
	store := &budgetStore{}
	useCases := NewAccounts(store, nil)
	actor := Actor{ID: "operator"}
	// Rows are ignored in default mode.
	if err := useCases.EditBudget(t.Context(), actor, "north", BudgetModeDefault, []BudgetRow{{Start: "bad"}}); err != nil || !store.schedule.UsesDefault() || store.changes != 1 {
		t.Fatalf("default mode: %v, schedule %v, changes %d", err, store.schedule, store.changes)
	}
	rows := []BudgetRow{
		{Days: weekdays, Start: "08:00", End: "18:00", Percent: "10"},
		{Days: weekdays, Start: "18:00", End: "08:00", Percent: "90"},
		{Days: weekend, Start: "08:00", End: "08:00", Percent: "90"},
	}
	if err := useCases.EditBudget(t.Context(), actor, "north", BudgetModeSchedule, rows); err != nil {
		t.Fatal(err)
	}
	want := accounts.Schedule{
		{Days: weekdays, Start: 8 * 60, End: 18 * 60, Percent: 10},
		{Days: weekdays, Start: 18 * 60, End: 8 * 60, Percent: 90},
		{Days: weekend, Start: 8 * 60, End: 8 * 60, Percent: 90},
	}
	if !slices.Equal(store.schedule, want) || store.slug != "north" || store.event.Action != "account.budget" || store.event.ActorID != "operator" {
		t.Fatalf("stored %v for %q with event %+v", store.schedule, store.slug, store.event)
	}
}

func TestEditBudgetRejectsWithFieldErrors(t *testing.T) {
	good := BudgetRow{Days: accounts.AllWeekdays, Start: "00:00", End: "00:00", Percent: "50"}
	for name, tc := range map[string]struct {
		mode string
		rows []BudgetRow
		want FormErrors
	}{
		"unknown mode": {"other", nil, FormErrors{{BudgetModeField, "Choose the default share or a schedule."}}},
		"no rows":      {BudgetModeSchedule, nil, FormErrors{{BudgetScheduleField, "Add at least one range."}}},
		"bad fields": {BudgetModeSchedule, []BudgetRow{good, {Start: "24:00", End: "12", Percent: "0"}}, FormErrors{
			{BudgetRowField(1, BudgetDaysPart), "Choose at least one day."},
			{BudgetRowField(1, BudgetStartPart), "Enter a time from 00:00 to 23:59, like 08:00."},
			{BudgetRowField(1, BudgetEndPart), "Enter a time from 00:00 to 23:59, like 08:00."},
			{BudgetRowField(1, BudgetPercentPart), BudgetPercentRule},
		}},
		"share with a sign": {BudgetModeSchedule, []BudgetRow{{Days: accounts.AllWeekdays, Start: "00:00", End: "00:00", Percent: "+5"}}, FormErrors{
			{BudgetRowField(0, BudgetPercentPart), BudgetPercentRule},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			store := &budgetStore{}
			err := NewAccounts(store, nil).EditBudget(t.Context(), Actor{}, "north", tc.mode, tc.rows)
			var fields FormErrors
			if len(tc.want) == 1 {
				var one FormError
				if !errors.As(err, &one) {
					t.Fatalf("error = %v", err)
				}
				fields = FormErrors{one}
			} else if !errors.As(err, &fields) {
				t.Fatalf("error = %v", err)
			}
			if !slices.Equal(fields, tc.want) || store.changes != 0 {
				t.Fatalf("field errors = %#v, changes %d; want %#v", fields, store.changes, tc.want)
			}
		})
	}
}

func TestEditBudgetNamesTheFirstGapOrOverlap(t *testing.T) {
	for name, tc := range map[string]struct {
		rows []BudgetRow
		want string
	}{
		"gap": {[]BudgetRow{
			{Days: weekdays, Start: "08:00", End: "18:00", Percent: "10"},
			{Days: weekdays, Start: "19:00", End: "08:00", Percent: "90"},
			{Days: weekend, Start: "08:00", End: "08:00", Percent: "90"},
		}, "No range covers Monday 18:00 to Monday 19:00."},
		"overlap": {[]BudgetRow{
			{Days: accounts.AllWeekdays, Start: "00:00", End: "12:00", Percent: "10"},
			{Days: accounts.AllWeekdays, Start: "11:00", End: "00:00", Percent: "20"},
		}, "Ranges 1 and 2 overlap at Monday 11:00."},
	} {
		t.Run(name, func(t *testing.T) {
			store := &budgetStore{}
			err := NewAccounts(store, nil).EditBudget(t.Context(), Actor{}, "north", BudgetModeSchedule, tc.rows)
			var field FormError
			if !errors.As(err, &field) || field != (FormError{BudgetScheduleField, tc.want}) || store.changes != 0 {
				t.Fatalf("error = %#v, changes %d; want %q", err, store.changes, tc.want)
			}
		})
	}
}
