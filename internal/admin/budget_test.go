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
	schedule *accounts.Schedule
	changes  int
}

func (s *budgetStore) UpdateBudgetSchedule(_ context.Context, slug string, schedule *accounts.Schedule, event storage.AuditEvent) (string, error) {
	s.slug, s.schedule, s.event = slug, schedule, event
	s.changes++
	return "id", nil
}

var (
	weekdays = accounts.WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday)
	weekend  = accounts.WeekdaySet(time.Saturday, time.Sunday)
)

func TestEditBudgetStoresAFixedShareOrASchedule(t *testing.T) {
	store := &budgetStore{}
	useCases := NewAccounts(store, nil)
	actor := Actor{ID: "operator"}
	// A fixed share is one range for the whole week; the rows do not count.
	fixed := BudgetForm{Mode: BudgetModeFixed, Share: "35", Rows: []BudgetRow{{Start: "bad"}}}
	if err := useCases.EditBudget(t.Context(), actor, "north", fixed); err != nil || store.schedule == nil || store.schedule.BaseShare != 35 || !slices.Equal(store.schedule.Ranges, accounts.FixedSchedule(35).Ranges) || store.changes != 1 {
		t.Fatalf("fixed mode: %v, schedule %v, changes %d", err, store.schedule, store.changes)
	}
	rows := []BudgetRow{
		{Days: weekdays, Start: "08:00", End: "18:00", Percent: "10"},
		{Days: weekdays, Start: "18:00", End: "08:00", Percent: "90"},
		{Days: weekend, Start: "08:00", End: "08:00", Percent: "90"},
	}
	if err := useCases.EditBudget(t.Context(), actor, "north", BudgetForm{Mode: BudgetModeSchedule, BaseShare: "45", Rows: rows}); err != nil {
		t.Fatal(err)
	}
	want := &accounts.Schedule{BaseShare: 45, Ranges: []accounts.Range{
		{Days: weekdays, Start: 8 * 60, End: 18 * 60, Percent: 10},
		{Days: weekdays, Start: 18 * 60, End: 8 * 60, Percent: 90},
		{Days: weekend, Start: 8 * 60, End: 8 * 60, Percent: 90},
	}}
	if store.schedule.BaseShare != want.BaseShare || !slices.Equal(store.schedule.Ranges, want.Ranges) || store.slug != "north" || store.event.Action != "account.budget" || store.event.ActorID != "operator" {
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
		"unknown mode": {"other", nil, FormErrors{{BudgetModeField, "Choose a budget mode."}}},
		"bad fields": {BudgetModeSchedule, []BudgetRow{good, {Start: "24:00", End: "12", Percent: "0"}}, FormErrors{
			{BudgetRowField(1, BudgetDaysPart), "Choose at least one day."},
			{BudgetRowField(1, BudgetStartPart), BudgetStartRule},
			{BudgetRowField(1, BudgetEndPart), BudgetEndRule},
			{BudgetRowField(1, BudgetPercentPart), BudgetPercentRule},
		}},
		"share with a sign": {BudgetModeSchedule, []BudgetRow{{Days: accounts.AllWeekdays, Start: "00:00", End: "00:00", Percent: "+5"}}, FormErrors{
			{BudgetRowField(0, BudgetPercentPart), BudgetPercentRule},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			store := &budgetStore{}
			err := NewAccounts(store, nil).EditBudget(t.Context(), Actor{}, "north", BudgetForm{Mode: tc.mode, BaseShare: "45", Rows: tc.rows})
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

func TestEditBudgetRejectsABadFixedShare(t *testing.T) {
	for _, share := range []string{"", "0", "101", "+5", "05", "50%", "x"} {
		store := &budgetStore{}
		err := NewAccounts(store, nil).EditBudget(t.Context(), Actor{}, "north", BudgetForm{Mode: BudgetModeFixed, Share: share})
		var field FormError
		if !errors.As(err, &field) || field != (FormError{BudgetShareField, BudgetPercentRule}) || store.changes != 0 {
			t.Errorf("share %q: error = %#v, changes %d", share, err, store.changes)
		}
	}
}

func TestEditBudgetReadsTimesOnA24HourClock(t *testing.T) {
	full := func(start, end string) []BudgetRow {
		return []BudgetRow{{Days: accounts.AllWeekdays, Start: start, End: end, Percent: "50"}}
	}
	for name, tc := range map[string]struct {
		rows []BudgetRow
		want FormErrors
	}{
		"24:00 as a start": {full("24:00", "24:00"), FormErrors{{BudgetRowField(0, BudgetStartPart), BudgetStartRule}}},
		"after 24:00":      {full("00:00", "24:01"), FormErrors{{BudgetRowField(0, BudgetEndPart), BudgetEndRule}}},
		"25:00 as an end":  {full("00:00", "25:00"), FormErrors{{BudgetRowField(0, BudgetEndPart), BudgetEndRule}}},
		"AM and PM": {full("08:00 AM", "7:00 PM"), FormErrors{
			{BudgetRowField(0, BudgetStartPart), BudgetStartRule}, {BudgetRowField(0, BudgetEndPart), BudgetEndRule},
		}},
		"invalid minutes": {full("08:60", "19:75"), FormErrors{
			{BudgetRowField(0, BudgetStartPart), BudgetStartRule}, {BudgetRowField(0, BudgetEndPart), BudgetEndRule},
		}},
		"blank times": {full("", ""), FormErrors{
			{BudgetRowField(0, BudgetStartPart), BudgetStartRule}, {BudgetRowField(0, BudgetEndPart), BudgetEndRule},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			store := &budgetStore{}
			err := NewAccounts(store, nil).EditBudget(t.Context(), Actor{}, "north", BudgetForm{Mode: BudgetModeSchedule, BaseShare: "45", Rows: tc.rows})
			fields := FormErrors{}
			var one FormError
			if !errors.As(err, &fields) {
				if !errors.As(err, &one) {
					t.Fatalf("error = %v", err)
				}
				fields = FormErrors{one}
			}
			if !slices.Equal(fields, tc.want) || store.changes != 0 {
				t.Fatalf("field errors = %#v, changes %d; want %#v", fields, store.changes, tc.want)
			}
		})
	}
	for name, tc := range map[string]struct {
		rows []BudgetRow
		want *accounts.Schedule
	}{
		"whole day with 24:00": {full("00:00", "24:00"), &accounts.Schedule{BaseShare: 45, Ranges: []accounts.Range{{Days: accounts.AllWeekdays, Start: 0, End: 0, Percent: 50}}}},
		"whole day with 00:00": {full("00:00", "00:00"), &accounts.Schedule{BaseShare: 45, Ranges: []accounts.Range{{Days: accounts.AllWeekdays, Start: 0, End: 0, Percent: 50}}}},
		"24 hours from 08:00":  {full("08:00", "08:00"), &accounts.Schedule{BaseShare: 45, Ranges: []accounts.Range{{Days: accounts.AllWeekdays, Start: 8 * 60, End: 8 * 60, Percent: 50}}}},
		"weekday nights to 24:00": {[]BudgetRow{
			{Days: weekdays, Start: "00:00", End: "19:00", Percent: "20"},
			{Days: weekdays, Start: "19:00", End: "24:00", Percent: "80"},
			{Days: weekend, Start: "00:00", End: "24:00", Percent: "100"},
		}, &accounts.Schedule{BaseShare: 45, Ranges: []accounts.Range{
			{Days: weekdays, Start: 0, End: 19 * 60, Percent: 20},
			{Days: weekdays, Start: 19 * 60, End: 0, Percent: 80},
			{Days: weekend, Start: 0, End: 0, Percent: 100},
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			store := &budgetStore{}
			if err := NewAccounts(store, nil).EditBudget(t.Context(), Actor{}, "north", BudgetForm{Mode: BudgetModeSchedule, BaseShare: "45", Rows: tc.rows}); err != nil {
				t.Fatal(err)
			}
			if store.schedule.BaseShare != tc.want.BaseShare || !slices.Equal(store.schedule.Ranges, tc.want.Ranges) {
				t.Fatalf("stored %v, want %v", store.schedule, tc.want)
			}
		})
	}
}

func TestBudgetRowIndexReadsOnlyRowFields(t *testing.T) {
	for _, index := range []int{0, 7, 12} {
		for _, part := range []string{BudgetStartPart, BudgetDayPart(time.Sunday)} {
			if got, ok := BudgetRowIndex(BudgetRowField(index, part)); !ok || got != index {
				t.Errorf("BudgetRowIndex(%q) = %d, %t", BudgetRowField(index, part), got, ok)
			}
		}
	}
	for _, field := range []string{"mode", "csrf", "range_", "range_x_start", "range_-1_start", "range_01_start", "range_+1_start", "range_1", "ranges_1_start"} {
		if index, ok := BudgetRowIndex(field); ok {
			t.Errorf("BudgetRowIndex(%q) = %d, true", field, index)
		}
	}
}

func TestBudgetEndTextShowsMidnightAsTheEndOfTheDay(t *testing.T) {
	for end, want := range map[accounts.TimeOfDay]string{0: BudgetDayEnd, 8 * 60: "08:00", 23*60 + 59: "23:59"} {
		if got := BudgetEndText(end); got != want {
			t.Errorf("BudgetEndText(%d) = %q, want %q", end, got, want)
		}
	}
}

func TestEditBudgetChecksOverlap(t *testing.T) {
	for name, tc := range map[string]struct {
		rows []BudgetRow
		want string
	}{
		"gap": {[]BudgetRow{
			{Days: weekdays, Start: "08:00", End: "18:00", Percent: "10"},
			{Days: weekdays, Start: "19:00", End: "08:00", Percent: "90"},
			{Days: weekend, Start: "08:00", End: "08:00", Percent: "90"},
		}, ""},
		"overlap": {[]BudgetRow{
			{Days: accounts.AllWeekdays, Start: "00:00", End: "12:00", Percent: "10"},
			{Days: accounts.AllWeekdays, Start: "11:00", End: "00:00", Percent: "20"},
		}, "Ranges 1 and 2 overlap on Monday from 11:00 to 12:00."},
		"weekend that ends at noon": {[]BudgetRow{
			{Days: weekdays, Start: "00:00", End: "19:00", Percent: "20"},
			{Days: weekdays, Start: "19:00", End: "24:00", Percent: "80"},
			{Days: weekend, Start: "00:00", End: "12:00", Percent: "100"},
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			store := &budgetStore{}
			err := NewAccounts(store, nil).EditBudget(t.Context(), Actor{}, "north", BudgetForm{Mode: BudgetModeSchedule, BaseShare: "45", Rows: tc.rows})
			if tc.want == "" {
				if err != nil || store.changes != 1 {
					t.Fatalf("save with base share = %v, changes %d", err, store.changes)
				}
				return
			}
			var field FormError
			if !errors.As(err, &field) || field != (FormError{BudgetScheduleField, tc.want}) || store.changes != 0 {
				t.Fatalf("error = %#v, changes %d; want %q", err, store.changes, tc.want)
			}
		})
	}
}
