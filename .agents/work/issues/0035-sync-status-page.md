# 0035: Dashboard page for sync status per account and resource

- status: done
- agent: agent-4
- branch: issue/0035-sync-status-page
- depends-on: 0020, 0026
- touches: internal/web, internal/admin (queries only)
- docs: README.md

## Goal
The operator sees, per account and resource, whether the replica is complete and current (ARCH.md, Replica: coverage; G3, G9). Split out of 0026 so that the UI work goes to a UI agent.

## Acceptance criteria
- [x] Page with the coverage of each account and resource: initial load done, last sync, lag, last error (sanitized), and jobs paused for an account that needs reauthorization.
- [x] Follows `.agents/skills/dashboard-ui` and passes `.agents/skills/dashboard-ui-review`.
- [x] Handler tests. Gate green.

## Log

- 2026-11-28: Started in workspace `agent-4`. Plan: (1) `--input` border contrast, (2) coverage rules, queries and the `admin` read use case, (3) the page, demo seed, UI review and docs. No migration.
- Input borders: `--input` is `#858c9a` in Light (3.38:1 on the card, 3.12:1 on the page) and `#69707e` in Dark (3.35:1 and 3.64:1; 3.07:1 against the field fill). The dark fills moved from `input/30` to `input/10` (hover `/50` to `/20`) so they look as before. `internal/web/theme_test.go` holds the 3:1 rule. `.agents/skills/dashboard-ui/SKILL.md` already states it (control borders of 3:1 or more), so it did not change.
- Coverage rules: `replica.Resource` (`Orders`, 15 min), `replica.SyncedResources` and the two fixed `last_error` texts moved to `internal/replica/coverage.go`; `internal/sync/orders.go` uses them. `storage.ReplicaCoverage` and `storage.PausedAccounts` read the data; `admin.Sync` computes the state. Outside `touches:` as reads and shared constants: `internal/replica`, `internal/sync`, `internal/storage`.
- States: Not started (no row), Incomplete (initial load not done), Current, Behind. Lag is the age of the newest complete data (`now - last_sync` plus the stored `lag`), not the stored cycle time alone. Behind means a lag over two sync intervals (30 min for orders).
- Sanitizing: `admin.SyncFailure` is a closed set. An unknown `last_error` text becomes a plain failure, and the text never leaves `admin`.
- Page `GET /sync` (`internal/web/sync.templ`, `sync.go`): one card, one section per account in name order, a count of the accounts that need attention, and per resource the badge, initial load, last sync and lag. A failed attempt shows in the shared `errorPanel` (extracted from the account page). A stopped or paused sync shows one note with the next action: authorize or reauthorize (existing `authorizeButton`), enable (`enableButton`, extracted), or open the account when Olist rejected the client credentials. The account badge shows only when the account is not active.
- Navigation: **Sync** is the second entry. The gap went from 20 px to 12 px at every width, so six entries stay on one row at 390 px (350 of 358 px).
- Outside `touches:`, small changes: `internal/gateway/gateway.go` (one line of wiring), `tests/demo` (`Env.Pool`), `tests/dashboarddemo` (new account `valley`, coverage, pauses, jobs that are not due for a year so that the demo worker does not replace the states).
- XERJ: `olistmcp-src internal/storage/migrations/006_replica_foundation.sql:24` and `internal/sync/orders.go:85` (index of the default workspace; I read both files in this workspace at `a4acd230`) located the writers of coverage; `xerj_references replica_coverage` listed all of them. The two `dashboard-ui` searches (input border contrast; sync status list) found nothing useful. The memory recall returned the two traps of issue 0020. No outside code was copied.
- UI review (headless Chromium, 390, 639, 640, 1024 and 1440 px; `review.mjs`, `flows.mjs`, `empty.mjs`, `report.json`, `flows.json` and `shots/` in `.agents/scratch/0035/`): brand left = card left and Sign out right = card right at every width; one navigation row on the 7 measured pages; no horizontal scroll; action buttons 44 px with one right edge (324 px wide at 390 px, 176 px from 640 px). Lowest text contrast on the measured pages 4.98:1 in Light and 5.76:1 in Dark. Field borders 3.12:1 to 3.38:1 in Light and 3.07:1 to 3.64:1 in Dark; placeholder 5.66:1 and 5.88:1. Keyboard: visual order, visible focus on each stop of the sync page. System follows live; Light and Dark persist after reload. Flows: reauthorize through the fake consent, pause cleared by the scheduler within 32 s, enable, open account. Console: no errors on the dashboard; the fake consent server answers 404 for its icon. Empty state checked on the demo database. Not verified: a screen reader, browsers other than Chromium, theme flash on load, a blind review.
- UI deviations: the account list stays one page on a phone (about 2000 px for 8 accounts) and not a switcher, because the page exists to compare all accounts; a failed attempt has no time, because the coverage row stores none; the theme choices are 38 px high from 640 px (not changed here); light outline buttons keep the `--border` token (1.3:1).

## Follow-ups

- `replica_coverage` has no time for `last_error`, so the page cannot say when an attempt failed. It needs a migration.
- The sync clears `last_error` only after a complete cycle. A message can stay for hours during a long initial load, also after the cause is gone.
- The stored `lag` is the duration of the last cycle. The page shows the age of the data (`now - last_sync + lag`). A caller that reports completeness (0028, MCP) should use the same rule, for example through `internal/admin` or a shared function in `internal/replica`.
- A job that failed five times is `dead` for up to about 30 s before the scheduler restarts it; the page shows only the recorded failure.
- Light outline buttons draw their border with `--border` (1.3:1), below the 3:1 rule for control borders.
- The page has no live update.

## Result

Sign in to the dashboard and open **Sync**. For each account and synced resource (orders) the page shows Not started, Incomplete, Current or Behind, the initial load, the last sync and the lag, a failed attempt since the last complete sync, and why a sync waits or is paused, with the next action. Only fixed texts reach the page: `admin.Sync` maps `last_error` to a category. `--input` borders now reach 3:1 in both themes. No migration. `scripts/dashboard-demo` seeds every state.

Known gaps: see Follow-ups and the UI deviations in the log. The developer's visual inspection is pending.
