# 0150: Within-day budget schedule semantics and project-styled 24-hour `TimeInput` picker

- status: in-progress
- agent: agent-1
- branch: issue/0150-budget-day-semantics-and-time-picker
- depends-on: -
- touches: internal/accounts/schedule.go, internal/accounts/schedule_test.go, internal/ratelimit/schedule_test.go, internal/web/components/, internal/web/budget.go, internal/web/budget.templ, internal/web/budget_templ.go, internal/web/accounts_test.go, internal/web/assets/, docs/runbooks/go-live.md
- docs: docs/runbooks/go-live.md

## Goal

Implement D0088:
1. **Within-day range semantics (`internal/accounts/schedule.go`):** A range applies strictly within each selected weekday `d` (never spilling into the next day). Specifically, on each selected weekday `d`:
   - `Start < End`: covers `[Start, End)` on day `d`.
   - `Start > End` with `End == 0` (midnight `24:00`/`00:00`): covers `[Start, 24:00)` on day `d`.
   - `Start > End` with `End > 0` (e.g. `19:00–07:00`): covers `[00:00, End)` AND `[Start, 24:00)` on day `d`.
   - `Start == End` (e.g. `00:00–00:00` / `00:00–24:00`): covers `[00:00, 24:00)` on day `d`.
   With this rule, the developer's schedule (`Mon–Fri 07:00–19:00` at 25%, `Mon–Fri 19:00–07:00` at 75%, `Sat–Sun 00:00–24:00` at 100%) covers 100% of the week with zero gaps and zero overlaps.
2. **Project-styled 24-hour `TimeInput` component (`internal/web/components/time_input.templ` + `time_input.go`):** Match `DateTimeInput` (`date_time.templ`) with a themed `popover="auto"` clock picker (`bg-card`, `border`, `text-foreground`, `shadow-lg`, Solar clock icon trigger, Datastar-only per D0060, zero native `<input type="time">` AM/PM popup) allowing fast 24-hour selection (`00`–`23`, plus `24:00` when End) and minute selection, while keeping direct `HH:MM` typing and full no-JS support.

## Acceptance criteria

- [ ] **Within-day schedule semantics (`internal/accounts/schedule.go`, `schedule_test.go`, `internal/ratelimit/schedule_test.go`):**
  - Update interval expansion in `internal/accounts/schedule.go` so every range expands strictly within each selected weekday `d` per D0088.
  - Verify `Mon–Fri 07:00–19:00` (25%) + `Mon–Fri 19:00–07:00` (75%) + `Sat–Sun 00:00–24:00` (100%) validates with zero gaps and zero overlaps, and evaluates to 75% on Mon `00:00–06:59`, 25% on Mon `07:00–18:59`, 75% on Mon `19:00–23:59`, 75% on Fri `23:59`, and 100% on Sat `00:00` and Sun `23:59`.
  - Verify overlaps within a day (e.g. `Mon 19:00–07:00` and `Mon 00:00–08:00` overlap on `Mon 00:00–07:00`), gaps within a day, deterministic row-order tie-breaking, and fake-clock quota transitions at `07:00`, `19:00`, and midnight boundaries.
  - Keep existing JSON storage format and migrations unchanged.
- [ ] **Project-styled 24-hour `TimeInput` component (`internal/web/components/`):**
  - Follow `.agents/skills/dashboard-ui/SKILL.md` and `DateTimeInput` (`internal/web/components/date_time.templ`).
  - Render an `@Input` with a Solar clock icon trigger (`popovertarget`) opening a themed `popover="auto"` panel (`bg-card`, `border`, `text-foreground`, `shadow-lg`) with 24-hour hour buttons (`00`–`23`, plus `24:00` quick/end button when `AllowDayEnd` is true) and minute buttons (e.g. `00`, `05`, ..., `55` or step + direct `HH:MM` input) that updates the field value in `HH:MM` 24-hour format with zero AM/PM.
  - Works with keyboard, Light/Dark/System themes, mobile (390 px) and desktop (1440 px+), and degrades cleanly to the `HH:MM` text input when scripts are disabled (D0060).
  - Add a Solar clock icon if one is not already vendored in `internal/web/components/solar/` (check existing icons first; follow D0061).
- [ ] **Budget form & copy (`internal/web/budget.templ`, `budget.go`, `docs/runbooks/go-live.md`):**
  - Use `components.TimeInput` for Start (`AllowDayEnd: false`) and End (`AllowDayEnd: true`).
  - Update the persistent hint to explain the within-day rule clearly: e.g. `"Use 24-hour São Paulo time. Each range applies to the days you select. Use 24:00 for the end of the day; an earlier end (such as 19:00 to 07:00) covers 00:00–07:00 and 19:00–24:00 on those days."`
  - Update `docs/runbooks/go-live.md` to match D0088.
  - Run `mise run generate` to update generated `.templ` and CSS files.
- [ ] **Tests, Gate & Full `dashboard-ui-review`:**
  - `go test -race ./internal/accounts/... ./internal/admin/... ./internal/ratelimit/... ./internal/web/...`, `mise run gate`, and focused PostgreSQL budget integration tests pass.
  - Complete `dashboard-ui-review` in Chromium across all 7 widths (`390, 639, 640, 1024, 1440, 1920, 2560 px`), Light/Dark/System themes, `en-US`/`pt-BR`, contrast, no-flash, keyboard + popover open/select/close, and no-JS flow. Stop your temporary demo by exact PID only!

## Notes

- Read D0088 in `.agents/DECISIONS.md`, `internal/web/components/date_time.templ`, and both dashboard skills before editing.

## Log

- 2026-12-04, agent-1: `Range.spans()` in `internal/accounts/schedule.go` returns the one or two parts of a day that a range covers (D0088); `intervals()` adds them per selected weekday, so no range reaches the next day. The unused `Range.Minutes()` is removed. Tests: within-day overlaps and gaps, the D0088 schedule (`dayAndNight`) at 00:00, 06:59, 07:00, 18:59, 19:00, 23:59, Friday 23:59, Saturday 00:00 and Sunday 23:59, and a fake-clock walk in `internal/ratelimit` through Monday midnight, 07:00, 19:00, Tuesday midnight (same share, no change), Friday 19:00, Saturday midnight and the next Monday. JSON format and migrations unchanged.
- The schedule hint (`budgetScheduleHint`) and both runbooks now state the within-day rule. `docs/runbooks/gateway-compose.md` is outside `touches:`; it stated the old next-day rule, so I changed only that sentence.

## Follow-ups

## Result
