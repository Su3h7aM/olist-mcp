package ratelimit

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

// local is a time in the zone of the schedules; day 0 is Monday 2026-11-30.
func local(day, hour, minute, second int) time.Time {
	return time.Date(2026, time.November, 30+day, hour, minute, second, 0, accounts.ScheduleZone)
}

// businessSchedule gives 10% from Monday to Friday between 08:00 and 18:00
// and 90% the rest of the week.
func businessSchedule() accounts.Schedule {
	weekdays := accounts.WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday)
	weekend := accounts.WeekdaySet(time.Saturday, time.Sunday)
	return accounts.Schedule{
		{Days: weekdays, Start: 8 * 60, End: 18 * 60, Percent: 10},
		{Days: weekdays, Start: 18 * 60, End: 8 * 60, Percent: 90},
		{Days: weekend, Start: 8 * 60, End: 8 * 60, Percent: 90},
	}
}

// correctedSchedule gives 20% from Monday to Friday until 19:00, 80% until
// midnight, and 100% on the weekend. Each midnight end is "24:00" in the form.
func correctedSchedule() accounts.Schedule {
	weekdays := accounts.WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday)
	weekend := accounts.WeekdaySet(time.Saturday, time.Sunday)
	return accounts.Schedule{
		{Days: weekdays, Start: 0, End: 19 * 60, Percent: 20},
		{Days: weekdays, Start: 19 * 60, End: 0, Percent: 80},
		{Days: weekend, Start: 0, End: 0, Percent: 100},
	}
}

// dayAndNightSchedule is the schedule of D0088: 25% from Monday to Friday
// between 07:00 and 19:00, 75% for the rest of each weekday (19:00 to 07:00
// wraps inside the day), and 100% on the weekend.
func dayAndNightSchedule() accounts.Schedule {
	weekdays := accounts.WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday)
	weekend := accounts.WeekdaySet(time.Saturday, time.Sunday)
	return accounts.Schedule{
		{Days: weekdays, Start: 7 * 60, End: 19 * 60, Percent: 25},
		{Days: weekdays, Start: 19 * 60, End: 7 * 60, Percent: 75},
		{Days: weekend, Start: 0, End: 0, Percent: 100},
	}
}

// newScheduledBudget returns a budget on a fake clock that starts at the given
// time, with Olist limits of 60 reads and 30 writes a minute.
func newScheduledBudget(t *testing.T, at time.Time, schedule accounts.Schedule) (*Budget, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	clock.now = at
	cfg := testConfig()
	cfg.Clock = clock
	budget := newRegistry(t, cfg).For("empresa_01")
	if err := budget.SetSchedule(schedule); err != nil {
		t.Fatal(err)
	}
	budget.Observe(LaneLive, http.StatusOK, headers(headerLimit, "60"))
	budget.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "30"))
	return budget, clock
}

func assertShare(t *testing.T, budget *Budget, percent int) {
	t.Helper()
	read, write := budget.quotas[readQuota].limiter.Limit(), budget.quotas[writeQuota].limiter.Limit()
	if budget.percent != percent || read != perMinute(60*float64(percent)/100) || write != perMinute(30*float64(percent)/100) {
		t.Fatalf("share = %d%%, read %v and write %v per second; want %d%%, %v and %v",
			budget.percent, read, write, percent, perMinute(60*float64(percent)/100), perMinute(30*float64(percent)/100))
	}
}

func TestScheduleSetsTheShareOfBothQuotas(t *testing.T) {
	for name, tc := range map[string]struct {
		at      time.Time
		percent int
	}{
		"Monday night before business hours": {local(0, 7, 59, 0), 90},
		"business hours start":               {local(0, 8, 0, 0), 10},
		"business hours":                     {local(2, 12, 0, 0), 10},
		"business hours end":                 {local(4, 18, 0, 0), 90},
		"Friday night":                       {local(5, 3, 0, 0), 90},
		"Saturday":                           {local(5, 12, 0, 0), 90},
		"Sunday night":                       {local(6, 23, 0, 0), 90},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				budget, _ := newScheduledBudget(t, tc.at, businessSchedule())
				assertShare(t, budget, tc.percent)
			})
		})
	}
}

func TestScheduleBoundaryKeepsBlocksAndQueuedWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget, clock := newScheduledBudget(t, local(0, 17, 59, 59), businessSchedule())
		assertShare(t, budget, 10)
		for range 2 {
			mustGrant(t, start(t.Context(), budget))()
		}
		budget.Observe(LaneLive, http.StatusOK, headers(headerRemaining, "0", headerReset, "30"))
		waiting := start(t.Context(), budget)
		clock.advance(time.Second)
		assertShare(t, budget, 90)
		mustPending(t, waiting)
		if got := budget.blockedFor(); got != 29*time.Second {
			t.Fatalf("block after the boundary = %s, want 29s", got)
		}
		clock.advance(29 * time.Second)
		mustGrant(t, waiting)()
		// The timer plans the next boundary: Tuesday 08:00.
		clock.advance(local(1, 8, 0, 0).Sub(clock.Now()) - time.Nanosecond)
		assertShare(t, budget, 90)
		clock.advance(time.Nanosecond)
		assertShare(t, budget, 10)
	})
}

func TestScheduleMidnightBoundariesOfTheWeekend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget, clock := newScheduledBudget(t, local(4, 23, 59, 59), correctedSchedule())
		assertShare(t, budget, 80)
		clock.advance(time.Second - time.Nanosecond)
		assertShare(t, budget, 80)
		clock.advance(time.Nanosecond) // Saturday 00:00
		assertShare(t, budget, 100)
		clock.advance(local(7, 0, 0, 0).Sub(clock.Now()) - time.Nanosecond)
		assertShare(t, budget, 100)
		clock.advance(time.Nanosecond) // Monday 00:00
		assertShare(t, budget, 20)
		clock.advance(local(7, 19, 0, 0).Sub(clock.Now()))
		assertShare(t, budget, 80)
	})
}

// advanceTo moves the clock to one nanosecond before at, checks that the share
// is still before, and then moves it to at.
func advanceTo(t *testing.T, budget *Budget, clock *fakeClock, at time.Time, before, after int) {
	t.Helper()
	clock.advance(at.Sub(clock.Now()) - time.Nanosecond)
	assertShare(t, budget, before)
	clock.advance(time.Nanosecond)
	assertShare(t, budget, after)
}

func TestScheduleWrapsInsideEachWeekday(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Sunday 23:00 before the week of 2026-11-30.
		budget, clock := newScheduledBudget(t, local(-1, 23, 0, 0), dayAndNightSchedule())
		assertShare(t, budget, 100)
		advanceTo(t, budget, clock, local(0, 0, 0, 0), 100, 75) // Monday midnight
		advanceTo(t, budget, clock, local(0, 7, 0, 0), 75, 25)
		advanceTo(t, budget, clock, local(0, 19, 0, 0), 25, 75)
		// Monday night and Tuesday morning have the same share.
		advanceTo(t, budget, clock, local(1, 0, 0, 0), 75, 75)
		advanceTo(t, budget, clock, local(1, 7, 0, 0), 75, 25)
		advanceTo(t, budget, clock, local(4, 19, 0, 0), 25, 75) // Friday 19:00
		advanceTo(t, budget, clock, local(5, 0, 0, 0), 75, 100) // Saturday midnight
		advanceTo(t, budget, clock, local(7, 0, 0, 0), 100, 75) // next Monday midnight
		advanceTo(t, budget, clock, local(7, 7, 0, 0), 75, 25)
	})
}

func TestScheduleBoundaryWakesAWaiterEarly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget, clock := newScheduledBudget(t, local(0, 17, 59, 59), businessSchedule())
		for range 2 {
			mustGrant(t, start(t.Context(), budget))()
		}
		waiting := start(t.Context(), budget)
		clock.advance(time.Second)
		assertShare(t, budget, 90)
		mustPending(t, waiting)
		clock.advance(900 * time.Millisecond)
		mustPending(t, waiting)
		clock.advance(200 * time.Millisecond)
		mustGrant(t, waiting)()
	})
}

func TestEmptyScheduleReturnsToTheDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget, clock := newScheduledBudget(t, local(0, 9, 0, 0), businessSchedule())
		assertShare(t, budget, 10)
		if err := budget.SetSchedule(nil); err != nil {
			t.Fatal(err)
		}
		assertShare(t, budget, 50)
		if budget.shareTimer != nil {
			t.Fatal("the default share still has a boundary timer")
		}
		clock.advance(24 * time.Hour)
		assertShare(t, budget, 50)
		// An invalid schedule changes nothing.
		if err := budget.SetSchedule(accounts.Schedule{{Days: accounts.AllWeekdays, Percent: 101}}); err == nil {
			t.Fatal("invalid schedule accepted")
		}
		assertShare(t, budget, 50)
	})
}

func TestUsageShowsTheShareInEffect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := newFakeClock()
		clock.now = local(1, 10, 0, 0)
		cfg := testConfig()
		cfg.Clock = clock
		registry := newRegistry(t, cfg)
		budget := registry.For("empresa_01")
		if usage := registry.Usage("empresa_01"); usage.Percent != 50 || usage.DefaultPercent != 50 {
			t.Fatalf("usage with the default share = %+v", usage)
		}
		if err := budget.SetSchedule(businessSchedule()); err != nil {
			t.Fatal(err)
		}
		budget.Observe(LaneLive, http.StatusOK, headers(headerLimit, "60"))
		usage := registry.Usage("empresa_01")
		if usage.Percent != 10 || usage.DefaultPercent != 50 || usage.ReadPerMinute != 6 || usage.WritePerMinute != 0 {
			t.Fatalf("usage in business hours = %+v", usage)
		}
	})
}
