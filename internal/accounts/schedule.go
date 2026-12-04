package accounts

import (
	"bytes"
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

// Schedule is the weekly share of an account. A nil schedule uses the
// environment default. The base share applies outside the exception ranges.
type Schedule struct {
	BaseShare int     `json:"base_share"`
	Ranges    []Range `json:"ranges"`
}

func (s *Schedule) UsesDefault() bool { return s == nil }

// FixedSchedule uses the existing whole-week range to identify Fixed share.
// An empty range list can therefore stay in Schedule mode after a save.
func FixedSchedule(percent int) *Schedule {
	return &Schedule{BaseShare: percent, Ranges: []Range{{Days: AllWeekdays, Percent: percent}}}
}

func (s *Schedule) FixedShare() (percent int, ok bool) {
	if s == nil || len(s.Ranges) != 1 || s.Ranges[0] != (Range{Days: AllWeekdays, Percent: s.BaseShare}) {
		return 0, false
	}
	return s.BaseShare, true
}

func (s *Schedule) Validate() error {
	_, err := s.Expand()
	return err
}

// DayEnd is the 24:00 boundary of one day.
const DayEnd = TimeOfDay(minutesPerDay)

// Segment is part of one weekday. Row is the one-based exception row, or 0
// for the base share. An overlap has no effective share.
type Segment struct {
	Day        time.Weekday
	Start, End TimeOfDay
	Percent    int
	Row        int
	Overlap    bool
}

// Timeline is the resolved week in day and time order, starting on Monday.
type Timeline []Segment

type boundary struct {
	minute int
	row    int
	end    int // zero for an end boundary
}

// Expand resolves each day, including gaps filled by the base share and
// all overlapping spans. It also returns the first overlap error.
func (s *Schedule) Expand() (Timeline, error) {
	if s == nil {
		return nil, nil
	}
	if !ValidBudgetPercent(s.BaseShare) {
		return nil, errors.New("base share must be from 1 to 100 percent")
	}
	var days [7][]boundary
	for index, r := range s.Ranges {
		row := index + 1
		switch {
		case r.Days == 0 || r.Days > AllWeekdays:
			return nil, fmt.Errorf("range %d needs at least one weekday", row)
		case !r.Start.Valid() || !r.End.Valid():
			return nil, fmt.Errorf("range %d needs times from 00:00 to 23:59", row)
		case !ValidBudgetPercent(r.Percent):
			return nil, fmt.Errorf("range %d needs a share from 1 to 100 percent", row)
		}
		parts, n := r.spans()
		for _, day := range WeekFromMonday {
			if r.Days.Has(day) {
				for _, part := range parts[:n] {
					days[day] = append(days[day], boundary{part.start, row, part.end}, boundary{part.end, row, 0})
				}
			}
		}
	}
	week := make(Timeline, 0, len(WeekFromMonday)+2*len(s.Ranges))
	var firstOverlap error
	for _, day := range WeekFromMonday {
		events := days[day]
		slices.SortFunc(events, func(a, b boundary) int {
			return cmp.Compare(a.minute, b.minute)
		})
		var active []boundary // sorted by row so ties report the same pair
		for start := 0; start < minutesPerDay; {
			for len(events) > 0 && events[0].minute == start {
				event := events[0]
				events = events[1:]
				i, _ := slices.BinarySearchFunc(active, event.row, func(a boundary, row int) int {
					return cmp.Compare(a.row, row)
				})
				if event.end == 0 {
					active = slices.Delete(active, i, i+1)
				} else {
					active = slices.Insert(active, i, event)
				}
			}
			end := minutesPerDay
			if len(events) > 0 {
				end = events[0].minute
			}
			segment := Segment{Day: day, Start: TimeOfDay(start), End: TimeOfDay(end)}
			switch len(active) {
			case 0:
				segment.Percent = s.BaseShare
			case 1:
				segment.Row = active[0].row
				segment.Percent = s.Ranges[segment.Row-1].Percent
			default:
				segment.Overlap = true
				if firstOverlap == nil {
					a, b := active[0], active[1]
					firstOverlap = fmt.Errorf("ranges %d and %d overlap on %s from %s to %s", a.row, b.row, day, segment.Start, TimeOfDay(min(a.end, b.end)))
				}
			}
			week = append(week, segment)
			start = end
		}
	}
	return week, firstOverlap
}

func weekMinute(day time.Weekday, at TimeOfDay) int {
	return (int(day)+6)%7*minutesPerDay + int(at)
}

// At returns the effective share and the next instant when it changes.
func (s *Schedule) At(t time.Time) (percent int, next time.Time) {
	week, err := s.Expand()
	if err != nil {
		return 0, time.Time{}
	}
	return week.At(t)
}

// At evaluates a timeline from a valid schedule. Adjacent segments with the
// same share do not cause a rate change.
func (week Timeline) At(t time.Time) (percent int, next time.Time) {
	if len(week) == 0 {
		return 0, time.Time{}
	}
	local := t.In(ScheduleZone)
	weekStart := time.Date(local.Year(), local.Month(), local.Day()-(int(local.Weekday())+6)%7, 0, 0, 0, 0, ScheduleZone)
	minute := weekMinute(local.Weekday(), TimeOfDay(local.Hour()*60+local.Minute()))
	index := sort.Search(len(week), func(i int) bool { return weekMinute(week[i].Day, week[i].End) > minute })
	percent = week[index].Percent
	for step := 1; step < len(week); step++ {
		following := week[(index+step)%len(week)]
		if following.Percent != percent {
			start := weekMinute(following.Day, following.Start) + (index+step)/len(week)*minutesPerWeek
			return percent, time.Date(weekStart.Year(), weekStart.Month(), weekStart.Day()+start/minutesPerDay, start%minutesPerDay/60, start%60, 0, 0, ScheduleZone)
		}
	}
	return percent, time.Time{}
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

// MarshalJSON writes the object format with an array even for zero ranges.
func (s Schedule) MarshalJSON() ([]byte, error) {
	type stored Schedule
	value := stored(s)
	if value.Ranges == nil {
		value.Ranges = []Range{}
	}
	return json.Marshal(value)
}

// UnmarshalJSON reads new objects and the full-week legacy arrays from 059.
func (s *Schedule) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	type stored Schedule
	if len(data) == 0 || data[0] != '[' {
		return json.Unmarshal(data, (*stored)(s))
	}
	var ranges []Range
	if err := json.Unmarshal(data, &ranges); err != nil {
		return err
	}
	if len(ranges) == 0 {
		return errors.New("legacy schedule needs at least one range")
	}
	// The legacy format covers the whole week. Its first share only matters
	// if an operator later removes one of the old ranges.
	value := Schedule{BaseShare: ranges[0].Percent, Ranges: ranges}
	week, err := value.Expand()
	if err != nil {
		return err
	}
	for _, segment := range week {
		if segment.Row == 0 {
			return fmt.Errorf("legacy schedule has no range on %s from %s to %s", segment.Day, segment.Start, segment.End)
		}
	}
	*s = value
	return nil
}

// ParseSchedule reads the stored form of a schedule and validates it.
func ParseSchedule(data []byte) (*Schedule, error) {
	var s *Schedule
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return s, s.Validate()
}
