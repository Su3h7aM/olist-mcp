# 0139: One budget share with weekly time ranges

- status: in-progress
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

## Follow-ups

## Result
