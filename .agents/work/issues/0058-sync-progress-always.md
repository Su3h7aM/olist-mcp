# 0058: The sync page always shows the progress of the sync

- status: open
- agent: -
- branch: issue/0058-sync-progress
- depends-on: 0057
- touches: internal/web (sync page and detail, components), internal/admin (sync status, only if the view model needs it), .agents/skills/dashboard-ui, tests/dashboarddemo, tests/integration (dashboard sync)
- docs: -

## Goal
Developer (pilot, 2026-11-29): the Sync page no longer shows the progress bar of the pilot account. It shows only "Needs attention" and "Behind: Payables". The progress bar must always be visible and say if the sync is complete or not; an alert is shown next to it, never instead of it.

Cause (coordinator, read in code and in the pilot coverage table, no secrets): `admin.AccountSync.Health()` returns `HealthFailing` as soon as one resource is `behind` (`internal/admin/sync_status.go:141`). `rowLoad` (`internal/web/sync.go:157`) shows the bar only when the health is `HealthLoading`, and `syncHeadline` shows the "Behind" text instead of the load. On the pilot, Contacts still runs its initial load, and Payables is behind (lag about 11 h 36 min, no recorded error). So the alert hides the load of Contacts.

## Acceptance criteria
- [ ] Each account row and the account sync detail always show how complete the sync is (for example resources complete of total, and the bar of a running initial load with its estimate), in every health state except where the account cannot sync (disabled, authorization needed), where the reason stays the main fact.
- [ ] Alerts (behind, failed attempt) are shown in addition, with the existing colour rule (amber = action needed, red = error); one badge only for the status.
- [ ] The page summary says how many accounts are complete, loading and need attention, without losing the alert count.
- [ ] Demo data covers an account that loads one resource while another is behind, and an account that is complete. Tests for each combination.
- [ ] Rules in `.agents/skills/dashboard-ui/SKILL.md`. Review evidence from `dashboard-ui-review`. Gate and integration green.

## Notes
- Do not change how the sync decides "behind" or retries: that is backend work for the next stage. Show the facts; do not change them.

## Log

## Follow-ups

## Result
