package accounts

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	weekdays = WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday)
	weekend  = WeekdaySet(time.Saturday, time.Sunday)
)

func clock(t *testing.T, text string) TimeOfDay {
	t.Helper()
	at, err := ParseTimeOfDay(text)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func rng(t *testing.T, days Weekdays, start, end string, percent int) Range {
	t.Helper()
	return Range{Days: days, Start: clock(t, start), End: clock(t, end), Percent: percent}
}

func TestScheduleValidate(t *testing.T) {
	// The whole week in one range: 24 hours on each day.
	whole := &Schedule{BaseShare: 50, Ranges: []Range{{Days: AllWeekdays, Percent: 40}}}
	// Business hours, then the rest of each weekday night and the weekend.
	businessAndRest := func(t *testing.T) *Schedule {
		return &Schedule{BaseShare: 50, Ranges: []Range{
			rng(t, weekdays, "08:00", "18:00", 10),
			rng(t, weekdays, "18:00", "08:00", 90),
			// Equal times cover the whole of Saturday and Sunday.
			rng(t, weekend, "08:00", "08:00", 90),
		}}
	}
	for _, tc := range []struct {
		name     string
		schedule func(t *testing.T) *Schedule
		want     string // empty: valid
	}{
		{"default", func(*testing.T) *Schedule { return nil }, ""},
		{"base only", func(*testing.T) *Schedule { return &Schedule{BaseShare: 50} }, ""},
		{"invalid base", func(*testing.T) *Schedule { return &Schedule{BaseShare: 101} }, "base share must be from 1 to 100 percent"},
		{"whole week in one range", func(*testing.T) *Schedule { return whole }, ""},
		{"business hours and the rest", businessAndRest, ""},
		{"range across midnight on every day", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, AllWeekdays, "22:00", "06:00", 80), rng(t, AllWeekdays, "06:00", "22:00", 20)}}
		}, ""},
		{"Sunday night wraps inside Sunday", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, WeekdaySet(time.Sunday), "20:00", "08:00", 70), rng(t, WeekdaySet(time.Sunday), "08:00", "20:00", 10),
				rng(t, WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday), "00:00", "00:00", 10)}}
		}, ""},
		{"Sunday night does not reach Monday", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, WeekdaySet(time.Sunday), "20:00", "08:00", 70), rng(t, WeekdaySet(time.Sunday), "08:00", "20:00", 10),
				rng(t, WeekdaySet(time.Monday), "08:00", "00:00", 10), rng(t, WeekdaySet(time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday), "00:00", "00:00", 10)}}
		}, ""},
		{"gap on the weekend", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, weekdays, "00:00", "00:00", 50)}}
		}, ""},
		{"gap inside a day", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, weekdays, "08:00", "18:00", 10), rng(t, weekdays, "19:00", "08:00", 90), rng(t, weekend, "08:00", "08:00", 90)}}
		}, ""},
		{"gap at the end of the week", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday), "00:00", "00:00", 50),
				rng(t, WeekdaySet(time.Sunday), "00:00", "23:00", 50)}}
		}, ""},
		{"overlap", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, AllWeekdays, "00:00", "12:00", 10), rng(t, AllWeekdays, "11:00", "00:00", 20)}}
		}, "ranges 1 and 2 overlap on Monday from 11:00 to 12:00"},
		{"overlap through a wrapped range", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, WeekdaySet(time.Monday), "22:00", "02:00", 10), rng(t, AllWeekdays, "00:00", "00:00", 20)}}
		}, "ranges 1 and 2 overlap on Monday from 00:00 to 02:00"},
		{"overlap with the morning of a wrapped range", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, WeekdaySet(time.Monday), "19:00", "07:00", 75), rng(t, WeekdaySet(time.Monday), "00:00", "08:00", 25)}}
		}, "ranges 1 and 2 overlap on Monday from 00:00 to 07:00"},
		{"overlap with the evening of a wrapped range", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, WeekdaySet(time.Monday), "19:00", "07:00", 75), rng(t, WeekdaySet(time.Monday), "07:00", "20:00", 25)}}
		}, "ranges 1 and 2 overlap on Monday from 19:00 to 20:00"},
		{"gap inside a wrapped day", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, AllWeekdays, "19:00", "07:00", 75), rng(t, AllWeekdays, "08:00", "19:00", 25)}}
		}, ""},
		{"equal starts name the first rows in row order", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, AllWeekdays, "00:00", "00:00", 10), rng(t, AllWeekdays, "00:00", "12:00", 20), rng(t, AllWeekdays, "00:00", "06:00", 30)}}
		}, "ranges 1 and 2 overlap on Monday from 00:00 to 12:00"},
		{"equal starts in reverse row order", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, AllWeekdays, "00:00", "06:00", 30), rng(t, AllWeekdays, "00:00", "12:00", 20), rng(t, AllWeekdays, "00:00", "00:00", 10)}}
		}, "ranges 1 and 2 overlap on Monday from 00:00 to 06:00"},
		// The schedule of the report: the weekend ended at noon.
		{"weekend that ends at noon leaves a gap", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, weekdays, "00:00", "19:00", 20), rng(t, weekdays, "19:00", "00:00", 80), rng(t, weekend, "00:00", "12:00", 100)}}
		}, ""},
		{"corrected schedule with midnight ends", correctedSchedule, ""},
		{"day and night of each weekday, and whole weekend days", dayAndNight, ""},
		{"equal times that are not midnight cover the whole day", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, AllWeekdays, "08:00", "08:00", 40)}}
		}, ""},
		{"no weekday", func(t *testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, 0, "08:00", "18:00", 10)}}
		}, "range 1 needs at least one weekday"},
		{"share too high", func(*testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{{Days: AllWeekdays, Percent: 101}}}
		}, "range 1 needs a share from 1 to 100 percent"},
		{"share zero", func(*testing.T) *Schedule { return &Schedule{BaseShare: 50, Ranges: []Range{{Days: AllWeekdays}}} }, "range 1 needs a share from 1 to 100 percent"},
		{"time out of range", func(*testing.T) *Schedule {
			return &Schedule{BaseShare: 50, Ranges: []Range{{Days: AllWeekdays, Start: 24 * 60, Percent: 10}}}
		}, "range 1 needs times from 00:00 to 23:59"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.schedule(t).Validate()
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("Validate() = %v", err)
			case tc.want != "" && (err == nil || err.Error() != tc.want):
				t.Fatalf("Validate() = %v, want %q", err, tc.want)
			}
		})
	}
}

// correctedSchedule is the schedule of the report after the fix: 20% on
// weekdays until 19:00, 80% until midnight, and 100% on the weekend.
func correctedSchedule(t *testing.T) *Schedule {
	return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, weekdays, "00:00", "19:00", 20), rng(t, weekdays, "19:00", "00:00", 80), rng(t, weekend, "00:00", "00:00", 100)}}
}

// dayAndNight is the schedule of D0088: 25% on weekdays from 07:00 to 19:00,
// 75% for the rest of each weekday (19:00 to 07:00 wraps inside the day), and
// 100% on the weekend. The form shows each weekend End of 00:00 as 24:00.
func dayAndNight(t *testing.T) *Schedule {
	return &Schedule{BaseShare: 50, Ranges: []Range{rng(t, weekdays, "07:00", "19:00", 25), rng(t, weekdays, "19:00", "07:00", 75), rng(t, weekend, "00:00", "00:00", 100)}}
}

func TestScheduleAtMidnightBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		schedule func(t *testing.T) *Schedule
		when     time.Time
		percent  int
		next     time.Time
	}{
		{"Friday last minute before midnight", correctedSchedule, at(4, 23, 59), 80, at(5, 0, 0)},
		{"Saturday midnight", correctedSchedule, at(5, 0, 0), 100, at(7, 0, 0)},
		{"Sunday last minute before midnight", correctedSchedule, at(6, 23, 59), 100, at(7, 0, 0)},
		{"Monday midnight", correctedSchedule, at(7, 0, 0), 20, at(7, 19, 0)},
		{"weekday night until midnight", correctedSchedule, at(1, 19, 0), 80, at(2, 0, 0)},
		{"Monday midnight starts the weekday night", dayAndNight, at(0, 0, 0), 75, at(0, 7, 0)},
		{"Monday before 07:00", dayAndNight, at(0, 6, 59), 75, at(0, 7, 0)},
		{"Monday 07:00", dayAndNight, at(0, 7, 0), 25, at(0, 19, 0)},
		{"Monday before 19:00", dayAndNight, at(0, 18, 59), 25, at(0, 19, 0)},
		{"Monday 19:00 runs to Tuesday 07:00", dayAndNight, at(0, 19, 0), 75, at(1, 7, 0)},
		{"Monday before midnight", dayAndNight, at(0, 23, 59), 75, at(1, 7, 0)},
		{"Friday before midnight", dayAndNight, at(4, 23, 59), 75, at(5, 0, 0)},
		{"Saturday midnight", dayAndNight, at(5, 0, 0), 100, at(7, 0, 0)},
		{"Sunday before midnight", dayAndNight, at(6, 23, 59), 100, at(7, 0, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			percent, next := tc.schedule(t).At(tc.when)
			if percent != tc.percent || !next.Equal(tc.next) {
				t.Fatalf("At(%s) = %d, %s; want %d, %s", tc.when, percent, next, tc.percent, tc.next)
			}
		})
	}
}

func TestExpandSeparatesBaseExceptionAndOverlap(t *testing.T) {
	monday := WeekdaySet(time.Monday)
	schedule := &Schedule{BaseShare: 75, Ranges: []Range{
		rng(t, monday, "19:00", "07:00", 25),
		rng(t, monday, "06:00", "08:00", 50),
	}}
	week, err := schedule.Expand()
	if err == nil || err.Error() != "ranges 1 and 2 overlap on Monday from 06:00 to 07:00" {
		t.Fatalf("Expand overlap = %v", err)
	}
	want := []Segment{
		{Day: time.Monday, Start: 0, End: 360, Row: 1, Percent: 25},
		{Day: time.Monday, Start: 360, End: 420, Overlap: true},
		{Day: time.Monday, Start: 420, End: 480, Row: 2, Percent: 50},
		{Day: time.Monday, Start: 480, End: 1140, Percent: 75},
		{Day: time.Monday, Start: 1140, End: DayEnd, Row: 1, Percent: 25},
	}
	for _, day := range WeekFromMonday[1:] {
		want = append(want, Segment{Day: day, End: DayEnd, Percent: 75})
	}
	if !slices.Equal(week, want) {
		t.Fatalf("Expand = %+v, want %+v", week, want)
	}
}

func TestRangeSpans(t *testing.T) {
	for _, tc := range []struct {
		start, end string
		want       []span
	}{
		{"07:00", "19:00", []span{{7 * 60, 19 * 60}}},
		{"19:00", "00:00", []span{{19 * 60, minutesPerDay}}},
		{"19:00", "07:00", []span{{0, 7 * 60}, {19 * 60, minutesPerDay}}},
		{"23:59", "00:01", []span{{0, 1}, {23*60 + 59, minutesPerDay}}},
		{"00:00", "00:00", []span{{0, minutesPerDay}}},
		{"08:00", "08:00", []span{{0, minutesPerDay}}},
	} {
		parts, n := rng(t, AllWeekdays, tc.start, tc.end, 10).spans()
		if !slices.Equal(parts[:n], tc.want) {
			t.Errorf("%s to %s covers %v, want %v", tc.start, tc.end, parts[:n], tc.want)
		}
	}
}

func TestFixedShare(t *testing.T) {
	if percent, ok := FixedSchedule(35).FixedShare(); !ok || percent != 35 || FixedSchedule(35).Validate() != nil {
		t.Fatalf("FixedSchedule(35).FixedShare() = %d, %t", percent, ok)
	}
	for name, schedule := range map[string]*Schedule{
		"default":         nil,
		"some days":       {BaseShare: 35, Ranges: []Range{rng(t, weekdays, "00:00", "00:00", 35)}},
		"base only":       {BaseShare: 35},
		"24 hours from 8": {BaseShare: 35, Ranges: []Range{rng(t, AllWeekdays, "08:00", "08:00", 35)}},
		"two ranges":      {BaseShare: 35, Ranges: []Range{rng(t, AllWeekdays, "00:00", "12:00", 35), rng(t, AllWeekdays, "12:00", "00:00", 35)}},
	} {
		if percent, ok := schedule.FixedShare(); ok {
			t.Errorf("%s: FixedShare() = %d, true", name, percent)
		}
	}
}

func TestParseTimeOfDay(t *testing.T) {
	for text, want := range map[string]TimeOfDay{"00:00": 0, "08:30": 510, "23:59": 1439} {
		if got, err := ParseTimeOfDay(text); err != nil || got != want || got.String() != text {
			t.Errorf("ParseTimeOfDay(%q) = %v, %v", text, got, err)
		}
	}
	for _, text := range []string{"", "8:00", "24:00", "12:60", "12-00", "ab:cd", "-1:00", "+1:00", "12:0", "12:000", " 8:00"} {
		if _, err := ParseTimeOfDay(text); err == nil {
			t.Errorf("ParseTimeOfDay(%q) accepted", text)
		}
	}
}

func at(day int, hour, minute int) time.Time {
	// 2026-11-30 is a Monday.
	return time.Date(2026, time.November, 30+day, hour, minute, 0, 0, ScheduleZone)
}

func TestScheduleAt(t *testing.T) {
	schedule := &Schedule{BaseShare: 90, Ranges: []Range{rng(t, weekdays, "08:00", "18:00", 10)}}
	if err := schedule.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		when    time.Time
		percent int
		next    time.Time
	}{
		{"business hours start", at(0, 8, 0), 10, at(0, 18, 0)},
		{"inside business hours", at(2, 12, 34), 10, at(2, 18, 0)},
		{"last minute of business hours", at(4, 17, 59), 10, at(4, 18, 0)},
		{"evening", at(1, 18, 0), 90, at(2, 8, 0)},
		{"early morning of a weekday", at(2, 3, 0), 90, at(2, 8, 0)},
		{"Monday morning", at(0, 0, 0), 90, at(0, 8, 0)},
		{"Friday night runs through the weekend", at(4, 23, 0), 90, at(7, 8, 0)},
		{"Sunday evening", at(6, 20, 0), 90, at(7, 8, 0)},
		{"another zone gives the same instant", at(0, 12, 0).UTC(), 10, at(0, 18, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			percent, next := schedule.At(tc.when)
			if percent != tc.percent || !next.Equal(tc.next) {
				t.Fatalf("At(%s) = %d, %s; want %d, %s", tc.when, percent, next, tc.percent, tc.next)
			}
		})
	}
	if percent, next := FixedSchedule(40).At(at(3, 9, 0)); percent != 40 || !next.IsZero() {
		t.Fatalf("whole week range: At = %d, %s", percent, next)
	}
	// Two ranges with the same share are no change.
	same := &Schedule{BaseShare: 30, Ranges: []Range{rng(t, AllWeekdays, "00:00", "12:00", 30), rng(t, AllWeekdays, "12:00", "00:00", 30)}}
	if percent, next := same.At(at(1, 5, 0)); percent != 30 || !next.IsZero() {
		t.Fatalf("same share: At = %d, %s", percent, next)
	}
}

func TestScheduleJSONRoundTrip(t *testing.T) {
	schedule := &Schedule{BaseShare: 50, Ranges: []Range{
		rng(t, weekdays, "08:00", "18:00", 10),
		rng(t, weekdays, "18:00", "08:00", 90),
		rng(t, weekend, "08:00", "08:00", 90),
	}}
	data, err := json.Marshal(schedule)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"days":[1,2,3,4,5],"start":"08:00","end":"18:00","percent":10},{"days":[1,2,3,4,5],"start":"18:00","end":"08:00","percent":90},{"days":[0,6],"start":"08:00","end":"08:00","percent":90}]`
	if string(data) != `{"base_share":50,"ranges":`+want+`}` {
		t.Fatalf("schedule JSON = %s", data)
	}
	for index, encoded := range [][]byte{data, []byte(want)} {
		got, err := ParseSchedule(encoded)
		base := 50
		if index == 1 {
			base = 10
		}
		if err != nil || got.BaseShare != base || !slices.Equal(got.Ranges, schedule.Ranges) {
			t.Fatalf("ParseSchedule(%s) = %v, %v", encoded, got, err)
		}
	}
	for _, bad := range []string{
		`[{"days":[7],"start":"08:00","end":"18:00","percent":10}]`,
		`[{"days":[1],"start":"8:00","end":"18:00","percent":10}]`,
		`[{"days":[1],"start":"08:00","end":"18:00","percent":10}]`, // a gap
		`{}`,
	} {
		if _, err := ParseSchedule([]byte(bad)); err == nil {
			t.Errorf("ParseSchedule(%s) accepted", bad)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("ParseSchedule(%s) gave an empty error", bad)
		}
	}
}
