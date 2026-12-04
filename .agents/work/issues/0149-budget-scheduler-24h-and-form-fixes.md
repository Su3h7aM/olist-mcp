# 0149: Budget scheduler 24-hour inputs (`24:00` end alias) and form/validation fixes

- status: done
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

- [x] **Admin parsing (`internal/admin/budget.go`, `budget_test.go`):**
  - Keep strict `HH:MM` parsing for Start (`00:00`–`23:59`) and ordinary End values (`00:00`–`23:59`), plus one shared constant for the End-only `24:00` alias converted to `TimeOfDay(0)` before validation.
  - Give Start and End clear, distinct validation errors/patterns. Reject `24:00` as Start, `24:01`, AM/PM text, invalid minutes, and blank fields; accept legacy `00:00` End and full-day (`00:00–24:00`) / weekday-night (`19:00–24:00`) schedules.
- [x] **Schedule tie-breaker & regressions (`internal/accounts/schedule.go`, `schedule_test.go`, `internal/ratelimit/schedule_test.go`):**
  - Use row order as deterministic tie-breaker for equal-start overlaps.
  - Add regression tests for: screenshot gap (`Sat-Sun 00:00–12:00`) and corrected schedule (`Mon-Fri 00:00–19:00` 20%, `Mon-Fri 19:00–24:00` 80%, `Sat-Sun 00:00–24:00` 100%), Friday ending at midnight and at `08:00`, Sunday spilling into Monday, equal non-midnight endpoints (`08:00–08:00`), and fake-clock quota checks immediately before and at Friday/Sunday midnight boundaries.
  - Keep existing JSON storage format and migrations unchanged.
- [x] **24-hour Dashboard UI & form fixes (`internal/web/budget.go`, `budget.templ`, `accounts.go`, `forms.go`, `accounts_test.go`):**
  - Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md`.
  - Render plain text `HH:MM` inputs (no `<input type="time">`, regular text keyboard so `:` is always available on mobile) and display stored midnight ends as `24:00`.
  - Keep a persistent hint visible even when an error is shown: `"Use 24-hour São Paulo time. Each range starts on the days you select. Use 24:00 for the end of a day. Earlier or equal end times finish the next day."`
  - Seed the first row with all days and `00:00`–`24:00`; leave newly added rows blank (do not copy previous End blindly).
  - Validate row structure before save so missing Start keys or missing row indexes cannot silently drop later rows; reject invalid remove indexes instead of treating them as `0`; initialize saved form state only when no submitted state exists (missing mode must not overwrite submitted rows on plain error page).
  - Add a focusable schedule error target and focus the first weekday checkbox when day selection fails.
  - Preserve raw submitted text on plain POST and patch only notes on rejected Datastar saves; keep native form actions for Add/Remove with existing Datastar enhancement (D0060).
  - Regenerate `internal/web/budget_templ.go` and CSS via `mise run generate`.
- [x] **Verification & UI review:**
  - Focused race tests (`go test -race ./internal/accounts/... ./internal/admin/... ./internal/ratelimit/... ./internal/web/...`), `mise run gate`, and focused budget integration tests pass.
  - Complete browser verification per `dashboard-ui-review` (`en-US` and `pt-BR`, keyboard navigation/focus, mobile width, light and dark themes, no-JS flow) confirming every schedule value and error uses 24-hour text with zero AM/PM.

## Notes

- Keep historical/future DST clock-transition handling in `internal/ratelimit` out of scope here (record as follow-up).
- Read `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md` before editing `internal/web/`.

## Log

- 2026-12-04, agent-1: Read the issue, `dashboard-ui` and `dashboard-ui-review`. Plan in three changes: domain tie-breaker and regressions, admin parsing, web form.
- `accounts`: intervals sort by start, then row (`slices.SortFunc` with `cmp.Or`). Equal starts only occur in overlaps, so the tie-breaker changes only which rows the overlap error names. JSON format and migrations unchanged.
- `admin`: `BudgetDayEnd = "24:00"` is the one constant for the End alias; `budgetEnd` converts it to `00:00` before the strict parser. `BudgetStartRule`/`BudgetEndRule` and `BudgetStartPattern`/`BudgetEndPattern` replace the shared copy and `BudgetTimePattern`. `BudgetEndText` renders a stored midnight End as `24:00`. `BudgetRowIndex` reads a row index from a field name, next to `BudgetRowField`, so the name format has one owner. `internal/admin/accounts_test.go` (outside `touches`) changed one string to `BudgetStartRule`.
- `web`: `budgetInputFrom` returns `ok=false` for a hole in the row indexes, a missing Start/End/Share key, or more rows than form keys; save and rows actions answer `400 Invalid form` (`invalidForm`, now shared with `validForm` in `web.go`, one line outside `touches`). `removeRow` refuses an index that is not a canonical number of an existing row. `budgetState.submitted` replaces the `mode == ""` test, so a missing mode no longer replaces submitted rows with the stored budget.
- Focus: the schedule group is `#budget-schedule` (`role="group"`, `tabindex="-1"`, `outline-none`), the target of the schedule note. `syncFieldNote` now uses `focusField`, which focuses the first control of a fieldset, and `closest('form')`, because a `div` has no `form` property. The full page uses the same `focusField("el")` in `data-init`.
- Add and Remove range became submit buttons with `formaction` plus `data-on:click__prevent` (`postForm`, D0060). Implicit submission presses the first submit button in tree order, which would then be "Remove range 1", so a visually hidden Save (`sr-only`, `aria-hidden`, `tabindex="-1"`, same disabled binding) comes first. Checked in the browser with and without scripts: Enter saves.
- Incident (first round): to stop my demo I sent SIGINT to every process that matched `scripts/dashboard-demo`. The pattern also matched the `deploy` workspace demo (user unit `olist-dashboard-demo`, port 8788). The unit has `Restart=always` and came back at 12:15:15 (NRestarts=1), but its demo database was seeded again. Stop demos by exact PID only.
- 2026-12-04, follow-up after the cross-check review (`gpt-6-luna`, 0 defects) and a developer request: "Use the default" became "Fixed share".
    - `accounts.FixedSchedule(percent)` is one whole-week range from midnight; `Schedule.FixedShare()` recognizes it. No storage or migration change.
    - `admin.BudgetForm{Mode, Share, Rows}` replaces the mode and rows arguments of `EditBudget`. `BudgetModeFixed` and `BudgetShareField` replace `BudgetModeDefault`. A fixed share saves `FixedSchedule`, and the rows are ignored. `ParseBudgetPercent` is the one share parser (the form and the seed row use it).
    - `web`: `budgetInput` is a defined type of `admin.BudgetForm`. A stored fixed share, or no budget, opens as "Fixed share" (no budget shows the environment default and the hint "Until you save, this account uses the environment default of N%."). The hidden first range is seeded with every day, `00:00`–`24:00` and the fixed share, so the CSS mode switch shows a valid schedule with or without scripts. The Usage page says "(fixed)". The select label is now "Mode", so it does not compete with "Share (%)".
    - Decision for the coordinator: the dashboard can no longer return an account to the environment default (`nil` budget); a saved fixed share stays when `GATEWAY_BUDGET_DEFAULT_PERCENT` changes later. This follows the request ("stays on the fallback until saved"). Both runbooks say so.
    - `components.Checkbox` takes `focus` like `InputArgs.Focus` (`autofocus` plus `data-init="el.focus()"`); the first day box of a day error uses it, also without scripts. The two calls in `permissions.templ` pass `false`.
    - Outside `touches`: `internal/accounts/schedule.go` helpers (in scope by package), `internal/web/components/checkbox.templ`, `internal/web/permissions.templ` (two call sites), `tests/integration/budget_test.go` (fixed mode, `(fixed)` label), `docs/runbooks/gateway-compose.md` (it told operators to choose "Use the default").
    - Demo stopped by exact PID (process group of the `setsid` session I started); `olist-dashboard-demo` on 8788 kept its start time and restart count.

## Follow-ups

- The `Section` padding (`px-4 sm:px-6`) moves form controls 8 px at 639→640 px, and Save becomes right-aligned (its `Action` arrangement). Both are dashboard-wide and older than this issue; the rule "sizes stay fixed across breakpoints" may want a coordinator look at `Section`.
- A way back to the environment default (`nil` budget) from the dashboard, if the developer wants one.
- DST transitions of the schedule clock in `internal/ratelimit` stay out of scope (see Notes).

## Result

Landed in three changes on `issue/0149-budget-scheduler-24h-and-form-fixes`:

1. `fix(accounts)`: equal interval starts sort by row order. Regressions for the reported weekend gap, the corrected schedule, Friday to midnight and to 08:00, Sunday into Monday, `08:00`–`08:00`, and fake-clock read/write quotas just before and at Friday and Sunday midnight.
2. `feat(admin)`: `24:00` (`BudgetDayEnd`) is an End-only alias of `00:00`. A legacy End of `00:00` is still accepted. Start and End have their own patterns and messages. Adds `BudgetEndText` and `BudgetRowIndex`.
3. `fix(web)`: plain text `HH:MM` fields (no `type="time"`, no `inputmode`, `maxlength="5"`, "e.g." placeholders). Stored midnight ends show as `24:00`, and the hint stays visible next to an error. The first row is seeded `00:00`–`24:00`; later rows start blank. The server refuses incomplete row structures and bad remove indexes (`400 Invalid form`). Submitted rows survive a missing mode. The schedule group and the first day box take the focus. Native Add and Remove work, with a hidden first Save for Enter. The go-live runbook explains the 24-hour input.

Use: in the account dialog, choose Schedule and type times such as `19:00` to `24:00`.

Checks:

- `go test -race ./internal/accounts/... ./internal/admin/... ./internal/ratelimit/... ./internal/web/...`: pass.
- `mise run gate`: passed (log in `.agents/scratch/0149/gate.log`).
- Focused integration tests (`-run Budget`, throwaway PostgreSQL on port 55449): `TestBudgetScheduleMigration`, `TestDashboardBudgetChangeAppliesToRunningGateway`, `TestWaitForTheBudgetShowsInTheMetrics` and `TestMirrorDuplicateWritesDoNotWaitForBudget` pass. The container was removed.

UI review (`dashboard-ui-review`, demo on port 8849, headless Chromium with Playwright, browser time zone `America/New_York`; evidence in `.agents/scratch/0149/report.json`, `report-noscript.json` and `*.png`):

- `en-US` and `pt-BR` × light and dark × 390 and 1440 px. Every Start/End field is `type="text"` with no `inputmode`; there are 0 `input[type=time]`; the form text has no AM/PM in any state. The first row is `00:00`/`24:00`, and the second row is blank. Saved midnight ends reload as `24:00`. Field height is 40 px. No horizontal overflow and no console errors.
- The reported weekend gap (Sat–Sun `00:00`–`12:00`) shows "No range covers Saturday 12:00 to Sunday 00:00." and the hint stays visible. Focus goes to `#budget-schedule`. Enter in a time field saves and keeps 3 rows. A day error focuses `range_0_day_1` (Mon).
- Keyboard: Tab goes Remove range 1 → Mon … Sun → Start → End → Share → Remove range 2, the visual order.
- Scripts off, 390 px: Add range (4 → 5 rows) and Remove range 2 (5 → 4) post to `/budget/rows`. Enter in a field posts to `/budget`, not to Remove. Typed values and the hint stay on the error page.
- Not checked: widths 639/640/1024/1920/2560 (the layout grid of the form did not change), the no-flash checks and the contrast ratios (no new colors or tokens).

Follow-up commit 4, `feat(web)`: Fixed share mode (1–100%, stored as one whole-week range, no migration), Schedule mode seeded from the fixed share, "(fixed)" on Usage, and no-script focus of the first day box (`components.Checkbox` focus flag). Unit tests, `tests/integration/budget_test.go`, `go-live.md` and `gateway-compose.md` updated.

Checks of the follow-up:

- `mise run gate`: passed (`.agents/scratch/0149/gate2.log`).
- Integration on a throwaway PostgreSQL (port 55449, `-run 'Budget|DashboardDemo'`): `TestBudgetScheduleMigration`, `TestDashboardBudgetChangeAppliesToRunningGateway`, `TestDashboardDemoSeed`, `TestWaitForTheBudgetShowsInTheMetrics`, `TestMirrorDuplicateWritesDoNotWaitForBudget` pass; container removed.
- Full `dashboard-ui-review` (demo port 8849; `.agents/scratch/0149/review/report.json`, `review.mjs`, `fresh.mjs`, screenshots):
    - Widths 390, 639, 640, 1024, 1440, 1920, 2560 × Light, Dark, System-light, System-dark × `en-US` and `pt-BR` (56 views): no horizontal overflow, every control 40 px, 0 `type="time"`, no AM/PM, no console error. Dialog: 1 rem from the edges up to 1023 px, 672 px wide and centred from 1024 px.
    - 639 vs 640: only the dashboard-wide `Section` padding and the `Action` arrangement of Save change (see Follow-ups).
    - System follows a live change of `prefers-color-scheme` (dialog `rgb(255,255,255)` → `rgb(27,30,36)`).
    - No flash: with `dashboard.css` blocked, the page luminance is 0.96 (light) and 0.09 (dark) in each theme, also System without scripts. Screencast of reload plus tab switch with 250 ms latency: 15 frames per theme, 0 in the other theme. Header and card edges match between tabs (`[0, 104, 24, 1401]`). The tab switch loaded no asset. The first load and the reload did fetch `dashboard.css` and `datastar.js` again: the reload revalidates, and the context was new. Not caused by this change.
    - Contrast (light / dark): label 17.41 / 14.63, hint 6.12 / 6.43, error 6.65 / 7.31, input text 17.41 / 14.63, input border 3.38 / 3.35, invalid border 6.65 / 7.31, checkbox border 6.12 / 6.43.
    - Flows: an account with no budget opens as Fixed share 50% with the default hint, and switching to Schedule shows range 1 as every day, `00:00`–`24:00`, 50%. Share `0` gives an error with focus on the field; `35` saves and reopens as Fixed share 35% ("Applies at all times."). A day error focuses Mon. The weekend gap names Saturday 12:00 to Sunday 00:00 and keeps the hint. The corrected schedule reloads with `24:00` ends.
    - Keyboard: Fixed: Mode → Share (%) → Save budget. Schedule: Mode → Remove range 1 → Mon…Sun → Start → End → Share. Every stop shows a focus ring.
    - Scripts off (`pt-BR`, 390 px): the share error focuses the share field, a day error focuses Mon (`autofocus`), and Enter saves.

Known gaps: see Follow-ups.
