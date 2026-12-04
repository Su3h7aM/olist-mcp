package accounts

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ScheduleZone is the time zone of every schedule time (D0084).
var ScheduleZone = func() *time.Location {
	zone, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err)
	}
	return zone
}()

const (
	minutesPerDay  = 24 * 60
	minutesPerWeek = 7 * minutesPerDay
)

// WeekFromMonday lists the weekdays in the order that the operator reads them.
var WeekFromMonday = [7]time.Weekday{
	time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday,
}

// Weekdays is a set of weekdays: bit n is time.Weekday n.
type Weekdays uint8

// AllWeekdays holds the seven weekdays.
const AllWeekdays Weekdays = 1<<7 - 1

func WeekdaySet(days ...time.Weekday) Weekdays {
	var set Weekdays
	for _, day := range days {
		set |= 1 << day
	}
	return set
}

func (w Weekdays) Has(day time.Weekday) bool { return w>>day&1 == 1 }

// TimeOfDay is a time of day with minute precision: the minutes after midnight.
type TimeOfDay int

// ParseTimeOfDay reads the form "HH:MM", from 00:00 to 23:59.
func ParseTimeOfDay(text string) (TimeOfDay, error) {
	digits := func(s string) bool { return strings.Trim(s, "0123456789") == "" }
	if len(text) != 5 || text[2] != ':' || !digits(text[:2]) || !digits(text[3:]) {
		return 0, errors.New("use the form HH:MM")
	}
	hours, _ := strconv.Atoi(text[:2])
	minutes, _ := strconv.Atoi(text[3:])
	if hours > 23 || minutes > 59 {
		return 0, errors.New("use a time from 00:00 to 23:59")
	}
	return TimeOfDay(hours*60 + minutes), nil
}

func (t TimeOfDay) Valid() bool { return t >= 0 && t < minutesPerDay }

func (t TimeOfDay) String() string { return fmt.Sprintf("%02d:%02d", int(t)/60, int(t)%60) }

// Range is a share for some weekdays between two times. It applies only
// inside each of its days (D0088): an End that is not after Start wraps to the
// start of the same day, an End of midnight is the end of the day, and an
// equal Start and End cover the whole day.
type Range struct {
	Days       Weekdays
	Start, End TimeOfDay
	Percent    int
}

// span is a part of one day: [start, end) in minutes after midnight.
type span struct{ start, end int }

// spans returns the parts of each of its days that the range covers, in
// order. A range covers one part, or two when its End wraps.
func (r Range) spans() (parts [2]span, n int) {
	start, end := int(r.Start), int(r.End)
	switch {
	case start == end:
		parts[0] = span{0, minutesPerDay}
	case end == 0:
		parts[0] = span{start, minutesPerDay}
	case start < end:
		parts[0] = span{start, end}
	default:
		return [2]span{{0, end}, {start, minutesPerDay}}, 2
	}
	return parts, 1
}

// Schedule is the weekly share of an account. An empty schedule means that
// the account uses the default share. A schedule that is not empty covers
// every minute of the week once, with no gap and no overlap (Validate).
type Schedule []Range

// UsesDefault reports that the account has no schedule of its own.
func (s Schedule) UsesDefault() bool { return len(s) == 0 }

// FixedSchedule is one share at all times: one range of 24 hours from
// midnight on every day.
func FixedSchedule(percent int) Schedule { return Schedule{{Days: AllWeekdays, Percent: percent}} }

// FixedShare returns the share of a schedule that FixedSchedule makes. ok is
// false for any other schedule.
func (s Schedule) FixedShare() (percent int, ok bool) {
	if len(s) != 1 || s[0] != FixedSchedule(s[0].Percent)[0] {
		return 0, false
	}
	return s[0].Percent, true
}

// Validate checks every range and the cover of the week. The error of the
// cover names the first gap or overlap, with its weekday and time.
func (s Schedule) Validate() error {
	_, err := s.intervals()
	return err
}

// weekMinute is a minute of the week from Monday 00:00, so that the first gap
// or overlap of a week is the first one that an operator reads.
func weekMinute(day time.Weekday, at TimeOfDay) int {
	return (int(day)+6)%7*minutesPerDay + int(at)
}

func describeWeekMinute(minute int) string {
	return WeekFromMonday[minute/minutesPerDay%7].String() + " " + TimeOfDay(minute%minutesPerDay).String()
}

// interval is the part of the week with one share: [start, end) in week minutes.
type interval struct {
	start, end int
	percent    int
	row        int
}

// intervals checks the schedule and returns its cover, sorted by start.
func (s Schedule) intervals() ([]interval, error) {
	var list []interval
	for row, r := range s {
		switch {
		case r.Days == 0 || r.Days > AllWeekdays:
			return nil, fmt.Errorf("range %d needs at least one weekday", row+1)
		case !r.Start.Valid() || !r.End.Valid():
			return nil, fmt.Errorf("range %d needs times from 00:00 to 23:59", row+1)
		case !ValidBudgetPercent(r.Percent):
			return nil, fmt.Errorf("range %d needs a share from 1 to 100 percent", row+1)
		}
		for _, day := range WeekFromMonday {
			if !r.Days.Has(day) {
				continue
			}
			dayStart := weekMinute(day, 0)
			parts, n := r.spans()
			for _, part := range parts[:n] {
				list = append(list, interval{dayStart + part.start, dayStart + part.end, r.Percent, row})
			}
		}
	}
	if len(list) == 0 {
		return nil, nil
	}
	// Row order breaks a tie, so an overlap always names the same two rows.
	slices.SortFunc(list, func(a, b interval) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.row, b.row)) })
	covered, owner := 0, 0
	for _, iv := range list {
		switch {
		case iv.start > covered:
			return nil, fmt.Errorf("no range covers %s to %s", describeWeekMinute(covered), describeWeekMinute(iv.start))
		case iv.start < covered:
			return nil, fmt.Errorf("ranges %d and %d overlap at %s", min(owner, iv.row)+1, max(owner, iv.row)+1, describeWeekMinute(iv.start))
		}
		covered, owner = iv.end, iv.row
	}
	if covered < minutesPerWeek {
		return nil, fmt.Errorf("no range covers %s to %s", describeWeekMinute(covered), describeWeekMinute(minutesPerWeek))
	}
	return list, nil
}

// At returns the share in effect at t and the instant of its next change, or
// the zero time when the share never changes. A boundary between two ranges
// with the same share is no change. The schedule must be valid and not empty.
func (s Schedule) At(t time.Time) (percent int, next time.Time) {
	list, err := s.intervals()
	if err != nil || len(list) == 0 {
		return 0, time.Time{}
	}
	local := t.In(ScheduleZone)
	weekStart := time.Date(local.Year(), local.Month(), local.Day()-(int(local.Weekday())+6)%7, 0, 0, 0, 0, ScheduleZone)
	minute := weekMinute(local.Weekday(), TimeOfDay(local.Hour()*60+local.Minute()))
	index := sort.Search(len(list), func(i int) bool { return list[i].start > minute }) - 1
	percent, end := list[index].percent, list[index].end
	for step := 1; ; step++ {
		if step > len(list) {
			return percent, time.Time{}
		}
		following := list[(index+step)%len(list)]
		if following.percent != percent {
			break
		}
		end = following.end + (index+step)/len(list)*minutesPerWeek
	}
	return percent, time.Date(weekStart.Year(), weekStart.Month(), weekStart.Day()+end/minutesPerDay, end%minutesPerDay/60, end%60, 0, 0, ScheduleZone)
}

// rangeJSON is the stored form of a range: weekday numbers (Sunday is 0) and
// times as "HH:MM".
type rangeJSON struct {
	Days    []int  `json:"days"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Percent int    `json:"percent"`
}

func (r Range) MarshalJSON() ([]byte, error) {
	value := rangeJSON{Days: []int{}, Start: r.Start.String(), End: r.End.String(), Percent: r.Percent}
	for day := time.Sunday; day <= time.Saturday; day++ {
		if r.Days.Has(day) {
			value.Days = append(value.Days, int(day))
		}
	}
	return json.Marshal(value)
}

func (r *Range) UnmarshalJSON(data []byte) error {
	var value rangeJSON
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	start, startErr := ParseTimeOfDay(value.Start)
	end, endErr := ParseTimeOfDay(value.End)
	if err := errors.Join(startErr, endErr); err != nil {
		return err
	}
	var days Weekdays
	for _, day := range value.Days {
		if day < 0 || day > 6 {
			return fmt.Errorf("weekday %d is not between 0 and 6", day)
		}
		days |= 1 << day
	}
	*r = Range{Days: days, Start: start, End: end, Percent: value.Percent}
	return nil
}

// ParseSchedule reads the stored form of a schedule and validates it.
func ParseSchedule(data []byte) (Schedule, error) {
	var s Schedule
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return s, s.Validate()
}
