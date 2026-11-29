# 0058: The sync page always shows the progress of the sync

- status: done
- agent: agent-3
- branch: issue/0058-sync-progress
- depends-on: 0057
- touches: internal/web (sync page and detail, components), internal/admin (sync status, only if the view model needs it), .agents/skills/dashboard-ui, tests/dashboarddemo, tests/integration (dashboard sync)
- docs: -

## Goal
Developer (pilot, 2026-11-29): the Sync page no longer shows the progress bar of the pilot account. It shows only "Needs attention" and "Behind: Payables". The progress bar must always be visible and say if the sync is complete or not; an alert is shown next to it, never instead of it.

Cause (coordinator, read in code and in the pilot coverage table, no secrets): `admin.AccountSync.Health()` returns `HealthFailing` as soon as one resource is `behind` (`internal/admin/sync_status.go:141`). `rowLoad` (`internal/web/sync.go:157`) shows the bar only when the health is `HealthLoading`, and `syncHeadline` shows the "Behind" text instead of the load. On the pilot, Contacts still runs its initial load, and Payables is behind (lag about 11 h 36 min, no recorded error). So the alert hides the load of Contacts.

## Acceptance criteria
- [x] Each account row and the account sync detail always show how complete the sync is (for example resources complete of total, and the bar of a running initial load with its estimate), in every health state except where the account cannot sync (disabled, authorization needed), where the reason stays the main fact.
- [x] Alerts (behind, failed attempt) are shown in addition, with the existing colour rule (amber = action needed, red = error); one badge only for the status.
- [x] The page summary says how many accounts are complete, loading and need attention, without losing the alert count.
- [x] Demo data covers an account that loads one resource while another is behind, and an account that is complete. Tests for each combination.
- [x] Rules in `.agents/skills/dashboard-ui/SKILL.md`. Review evidence from `dashboard-ui-review`. Gate and integration green.

## Notes
- Do not change how the sync decides "behind" or retries: that is backend work for the next stage. Show the facts; do not change them.

## Log

- The Sync view counts current and behind resources as complete. It shows the active load with the longest estimate in the row and each measured load in the detail. The page counts initial-load progress and attention separately.
- The dashboard demo has a complete account and an account with Contacts loading, Payables behind, and an Orders failure. The focused Sync tests pass.
- Chromium checked the Sync list and detail at 320, 390, 639, 640, 1024, 1440, 1920, and 2560 px in light and dark. There was no horizontal overflow. The card reached 1440 px and shared its left and right edges with the header controls. The dialog kept at least 16 px at each side. The progress fill contrast was 6.89:1 in light and 5.43:1 in dark. The amber and red text both reached 6.63:1 or higher.
- Enter opened the filtered row. Tab stayed off the page behind the dialog, and Escape restored focus to the row. The filter stayed set. Light and dark persisted on reload. System followed the device and worked with JavaScript off. The console showed no errors. Measurements and screenshots are in `.agents/scratch/0058/` in the implementation workspace. The review covered the Sync list and detail. It did not measure delayed paint frames or run flows on other tabs.

## Follow-ups

- The next backend stage owns the rules for stale data and retries.

## Result

Open **Sync**. Active accounts show resources complete of total. When a resource has a measured initial load, its progress bar and estimate appear in the row. Open the account for its resource counts and progress bars. A stale resource can still have a complete initial load. An account can count in the attention total and in the complete or loading total. Disabled accounts and accounts that need authorization show why sync stopped.

`scripts/gate` and `scripts/integration` pass on `dev` base `e0e38d61`, with a disposable loopback PostgreSQL instance for integration. The dashboard integration test verifies the complete account and the account that loads Contacts while Payables is behind.
