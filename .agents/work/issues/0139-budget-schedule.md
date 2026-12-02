# 0139: One budget share with weekly time ranges

- status: done
- agent: agent-3
- branch: issue/0139-budget-schedule
- depends-on: -
- touches: internal/accounts (share and schedule types, validation), internal/ratelimit (rate from the schedule, boundary timer), internal/config (budget variables), internal/storage (migration, accounts store), internal/gateway (budget wiring), internal/admin (budget form fields), internal/web (account budget form), scripts/preflight and compose files (variable rename), docs (configuration, runbooks), tests
- docs: docs/configuration (where GATEWAY_BUDGET_* is documented), docs/runbooks/go-live.md, docs/status.md

## Goal

Developer decision D0084 (read it in `.agents/DECISIONS.md`; it refines D0080 from 0119). Today each account has a read share and a write share. Make it one share for reads and writes, and let the operator set, per account, a weekly schedule of time ranges, each with its own share: for example Monday to Friday 08:00 to 18:00 at 10%, and the other hours at 90%. The operator adds as many ranges as needed.

## Target behavior

- `GATEWAY_BUDGET_DEFAULT_PERCENT` (1..100, default 50) is the one default. `GATEWAY_BUDGET_DEFAULT_READ_PERCENT` and `GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT` stop the Gateway at start and name the replacement (same pattern as the variables removed in 0119). `gateway budget-config` and `scripts/preflight` report the one default.
- Per account: "use the default" or a schedule. A range = weekdays (a set), start time, end time (HH:MM), share 1..100. Time zone America/Sao_Paulo. End not after start = crosses midnight into the next day (the range belongs to its start day).
- A schedule covers all 7 × 24 h with no gap and no overlap. Validation lives in one place (the domain type in `internal/accounts`) and is used by the dashboard form, the admin layer and the store. The error names the first gap or overlap (weekday and time).
- The budget (`internal/ratelimit`) takes the share in effect from the schedule, and changes the rate at each boundary through its existing clock and timer, without clearing blocks, tokens or queued work (like `SetShare` today). Apply the share to both the read and the write quota (Olist still reports separate limits).
- Migration (next free number; note that two `057_` files exist, check how the runner orders them): replace the two share columns with the schedule storage. An account with an explicit share gets one whole-week range with `min(read, write)` of its explicit values (one explicit side and one inherited side: use the explicit value). NULL on both sides = "use the default". Choose the storage shape (child table or a validated JSON column) and state why in the log.
- Dashboard account dialog: a choice "Use the default (N%)" or "Schedule". In schedule mode, a list of rows (weekday toggles, start, end, share) with add and remove row buttons, and a short hint. Show the share in effect now and calls per minute when a limit is known (as today). Works with JavaScript disabled for at least save of the current rows (follow the dashboard skill). Keep the audit event for a budget change.

## Acceptance criteria

- [ ] Unit tests for schedule validation: whole week in one range; business hours plus rest; a range across midnight; a gap; an overlap; overlap through a midnight range; Sunday to Monday wrap; invalid times and shares.
- [ ] Unit tests for the budget: rate at a time inside each range; the change at a boundary with a fake clock, with queued waiters kept; read and write quotas both follow the share; "use the default".
- [ ] Config tests: new variable, range error, each removed variable stops start with the replacement name.
- [ ] Migration and store tests: explicit equal shares, different shares (lower wins), one side inherited, both inherited; round trip of a multi-range schedule.
- [ ] Dashboard tests in the existing web test style: default mode save, schedule save, rejected schedule with the field error, add and remove rows. Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md`.
- [ ] Docs, go-live runbook and preflight updated. `docs/status.md` gets one line for the manual pilot check.
- [ ] `mise run gate` green; focused integration only (rule-integration.md).

## Notes

Keep it clean: one schedule type with its validation and a "share at time t / next change after t" API in `internal/accounts` (or a small package if that is cleaner; say why), used by ratelimit, storage, admin and web. No copy of the validation. Size the changes: domain and ratelimit first, then config, storage and migration, then the dashboard.

## Log

- Read D0084, D0080, D0057 and the 0119 log first. The domain type lives in `internal/accounts/schedule.go`: `Schedule` (a list of `Range`: weekday set, start, end, share), `Validate` (the one validation, used by the store, the admin layer, the budget and the form), `At(t)` (share in effect and the next change) and a JSON form. One package only, no new package: the type uses `ValidBudgetPercent` and sits next to `Account`, and every user (`ratelimit`, `storage`, `admin`, `web`) already imports `accounts`.
- Cover check: every range is cut into intervals in week minutes (Monday 00:00 = 0, a range that runs past Sunday 24:00 wraps to the start of the week), sorted, then walked once. The first interval that starts after the covered minute is a gap, the first that starts before it is an overlap. The error names the weekday and time (`No range covers Monday 00:00 to Monday 08:00.`, `ranges 1 and 3 overlap at ...`). An end equal to the start is a range of 24 hours.
- `At` merges following ranges with the same share, so the boundary timer does not fire for a boundary that changes nothing. A schedule that never changes (one share all week) returns a zero next time and starts no timer.
- Budget (`internal/ratelimit`): `Config.DefaultPercent` replaces the two defaults; `Budget.SetSchedule` replaces `SetShare`. `applyShare` takes the share at `now`, sets the rate of both quotas (`minuteQuota.percent` is gone; the budget holds one `percent`), and starts one `AfterFunc` on the existing clock for the next boundary. A generation counter (`shareID`) drops a late timer after a new schedule. It never clears blocks, tokens or queued work, and calls `dispatch`, as `SetShare` did. `Usage` reports the share in effect and the default.
- Config: `GATEWAY_BUDGET_DEFAULT_PERCENT`; `GATEWAY_BUDGET_DEFAULT_READ_PERCENT` and `GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT` join the removed list and name the replacement. `gateway budget-config` and `scripts/preflight` report the one default. `compose.yaml` and `scripts/sandbox-up` use the new name.
- Migration: the next free number is 059 (`057_product_category_path.sql` and `057_read_window_coverage.sql` both exist; the runner sorts by file name, so both run before 058). Storage shape: one nullable `jsonb` column `budget_schedule` on `accounts`, NULL for "use the default". A child table would need an ordering column, a transaction per save and a join in `AccountSummaries`, and the database cannot check the cover of a week with a CHECK anyway; the row is small, always read and written whole, and the domain type is the one validator (store refuses a bad schedule on write and `AccountSummaries` validates on read). The database checks only that the value is a non-empty array. The migration turns an explicit share into one whole-week range (`LEAST` skips a NULL side, so an explicit side wins over an inherited one) and drops the two old columns.
- Admin: `Accounts.EditBudget(ctx, actor, slug, mode, rows)` maps the typed rows to a `Schedule`, reports field errors per row (days, start, end, share) and the cover error on the schedule as a whole. The names of the form fields come from `admin` constants, shared by the validation and the page. `collectFormErrors` now accepts a `FormErrors` value as one result.
- Dashboard: the account dialog has a "Share" choice ("Use the default (N%)" or "Schedule"), a list of rows (weekday boxes, start and end `time` inputs, share) and "Add range". Add and remove post the whole form to `POST /accounts/{slug}/budget/rows`, which shows the form again with the typed values kept and saves nothing. A new row starts where the last one ends. With JavaScript off, the form saves the rows that the page shows; the mode choice shows the rows through CSS (`group-has` on the checked option). The page shows the share in effect and calls per minute, as before. The audit action `account.budget` stays.
- The old `accounts.BudgetShare` type had no user left and is deleted.
- Dashboard review (`dashboard-ui-review`): demo on port 8851, headless Chromium with `playwright-core`; script, `report.json` and screenshots are in `.agents/scratch/0139/`. The account dialog was measured at 390, 639, 640, 1024, 1440 and 1920 px, light and dark, for a schedule account and a default account: no horizontal overflow, every input and button 40 px high, dialog 343 / 592 / 593 / 672 px wide. Flows passed: save disabled until a change; rows hidden in default mode; add, keep typed values, new row starts at the previous end; gap error shown in place and named; save; reload shows the rows; remove; back to default; save with JavaScript disabled. No console error. Not checked in this round: every list and page of the dashboard (only the account dialog changed), the no-flash theme checks, a contrast computation and a blind review.
- XERJ and references: the index shows the default workspace, so it showed the old code. It was used for the first hits on `internal/ratelimit/budget.go`, `internal/gateway/budgets.go`, `internal/storage/accounts.go` and `internal/web/budget.templ` (base `04902c2`). No corpus hit shaped the code (no Olist endpoint changed).
- Environment note: `scripts/gate` stops at the secret scan in this workspace because the scan copies the tree to `/tmp` and mise does not trust the config there. With `MISE_TRUSTED_CONFIG_PATHS=/tmp` the scan passes (no leaks found). Every earlier gate step passed without it.
- Changes: the domain type is its own change. The rest is one change, because the share type changes in `ratelimit`, `storage`, `gateway`, `admin` and `web` together; a split would leave a layer that does not build.

## Follow-ups

- Pilot check by the coordinator (line in `docs/status.md`): set a schedule on the pilot account and watch the share change at a boundary.
- A dashboard preview of the week (a 7-day bar of the schedule) would help to read a long schedule. Not in scope of D0084.

## Result

One share per account for reads and writes, set by a weekly schedule (D0084). `GATEWAY_BUDGET_DEFAULT_PERCENT` (default 50) replaces the two default variables; both old variables stop the Gateway at start and name the new one. In the account dialog, choose "Use the default (N%)" or "Schedule", and add ranges (weekdays, start, end, share). Times are São Paulo time. The ranges must cover the whole week; the form names the first gap or overlap. The budget changes its rate at each boundary through its clock, without clearing blocks, tokens or queued work. Migration 059 turns an explicit share into one whole-week range with the lower value.

Checks: `mise run gate` passed on `dev` at `ebc23cf3` (the secret scan needs `MISE_TRUSTED_CONFIG_PATHS=/tmp` in this workspace). Focused PostgreSQL tests passed: `TestDashboardBudgetChangeAppliesToRunningGateway`, `TestBudgetScheduleMigration`, `TestAccountCredentialsFailureAndDeletePostgres`, `TestServeMigratesForUserCommands`. Dashboard demo checks passed as in the log.

Known gaps: the manual pilot check in `docs/status.md`; the dashboard checks that the log lists as not done.
