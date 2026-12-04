# 0149: Budget scheduler 24-hour inputs (`24:00` end alias) and form/validation fixes

- status: in-progress
- agent: agent-1
- branch: issue/0149-budget-scheduler-24h-and-form-fixes
- depends-on: -
- touches: internal/accounts/schedule.go, internal/accounts/schedule_test.go, internal/admin/budget.go, internal/admin/budget_test.go, internal/ratelimit/schedule_test.go, internal/web/budget.go, internal/web/budget.templ, internal/web/budget_templ.go, internal/web/accounts.go, internal/web/forms.go, internal/web/accounts_test.go, internal/web/assets/
- docs: docs/runbooks/go-live.md

## Goal

Fix the weekly budget scheduler UX and validation bugs diagnosed from real usage (D0084, D0070, D0060):
1. Replace locale-dependent `<input type="time">` (which renders AM/PM in en-US browsers and makes midnight/full-day boundaries confusing) with plain text 24-hour `HH:MM` inputs that never show AM/PM.
2. Support `24:00` in **End** as an explicit alias for midnight at the end of the selected start day, render stored midnight ends as `24:00`, and keep accepting `00:00` as an end for existing submissions.
3. Fix the form-parsing, focus, error-persistence, and tie-breaker bugs found in the audit.

## Acceptance criteria

- [ ] **Admin parsing (`internal/admin/budget.go`, `budget_test.go`):**
  - Keep strict `HH:MM` parsing for Start (`00:00`–`23:59`) and ordinary End values (`00:00`–`23:59`), plus one shared constant for the End-only `24:00` alias converted to `TimeOfDay(0)` before validation.
  - Give Start and End clear, distinct validation errors/patterns. Reject `24:00` as Start, `24:01`, AM/PM text, invalid minutes, and blank fields; accept legacy `00:00` End and full-day (`00:00–24:00`) / weekday-night (`19:00–24:00`) schedules.
- [ ] **Schedule tie-breaker & regressions (`internal/accounts/schedule.go`, `schedule_test.go`, `internal/ratelimit/schedule_test.go`):**
  - Use row order as deterministic tie-breaker for equal-start overlaps.
  - Add regression tests for: screenshot gap (`Sat-Sun 00:00–12:00`) and corrected schedule (`Mon-Fri 00:00–19:00` 20%, `Mon-Fri 19:00–24:00` 80%, `Sat-Sun 00:00–24:00` 100%), Friday ending at midnight and at `08:00`, Sunday spilling into Monday, equal non-midnight endpoints (`08:00–08:00`), and fake-clock quota checks immediately before and at Friday/Sunday midnight boundaries.
  - Keep existing JSON storage format and migrations unchanged.
- [ ] **24-hour Dashboard UI & form fixes (`internal/web/budget.go`, `budget.templ`, `accounts.go`, `forms.go`, `accounts_test.go`):**
  - Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md`.
  - Render plain text `HH:MM` inputs (no `<input type="time">`, regular text keyboard so `:` is always available on mobile) and display stored midnight ends as `24:00`.
  - Keep a persistent hint visible even when an error is shown: `"Use 24-hour São Paulo time. Each range starts on the days you select. Use 24:00 for the end of a day. Earlier or equal end times finish the next day."`
  - Seed the first row with all days and `00:00`–`24:00`; leave newly added rows blank (do not copy previous End blindly).
  - Validate row structure before save so missing Start keys or missing row indexes cannot silently drop later rows; reject invalid remove indexes instead of treating them as `0`; initialize saved form state only when no submitted state exists (missing mode must not overwrite submitted rows on plain error page).
  - Add a focusable schedule error target and focus the first weekday checkbox when day selection fails.
  - Preserve raw submitted text on plain POST and patch only notes on rejected Datastar saves; keep native form actions for Add/Remove with existing Datastar enhancement (D0060).
  - Regenerate `internal/web/budget_templ.go` and CSS via `mise run generate`.
- [ ] **Verification & UI review:**
  - Focused race tests (`go test -race ./internal/accounts/... ./internal/admin/... ./internal/ratelimit/... ./internal/web/...`), `mise run gate`, and focused budget integration tests pass.
  - Complete browser verification per `dashboard-ui-review` (`en-US` and `pt-BR`, keyboard navigation/focus, mobile width, light and dark themes, no-JS flow) confirming every schedule value and error uses 24-hour text with zero AM/PM.

## Notes

- Keep historical/future DST clock-transition handling in `internal/ratelimit` out of scope here (record as follow-up).
- Read `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md` before editing `internal/web/`.

## Log

## Follow-ups

## Result
