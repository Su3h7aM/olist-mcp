# 0035: Dashboard page for sync status per account and resource

- status: in-progress
- agent: agent-4
- branch: issue/0035-sync-status-page
- depends-on: 0020, 0026
- touches: internal/web, internal/admin (queries only)
- docs: README.md

## Goal
The operator sees, per account and resource, whether the replica is complete and current (ARCH.md, Replica: coverage; G3, G9). Split out of 0026 so that the UI work goes to a UI agent.

## Acceptance criteria
- [ ] Page with the coverage of each account and resource: initial load done, last sync, lag, last error (sanitized), and jobs paused for an account that needs reauthorization.
- [ ] Follows `.agents/skills/dashboard-ui` and passes `.agents/skills/dashboard-ui-review`.
- [ ] Handler tests. Gate green.

## Log

- 2026-11-28: Started in workspace `agent-4`. Plan: (1) `--input` border contrast, (2) coverage rules, queries and the `admin` read use case, (3) the page, demo seed, UI review and docs. No migration.
- Input borders: `--input` is `#858c9a` in Light (3.38:1 on the card, 3.12:1 on the page) and `#69707e` in Dark (3.35:1 and 3.64:1; 3.04:1 against the field fill). The dark fills moved from `input/30` to `input/10` (hover `/50` to `/20`) so they look as before. `internal/web/theme_test.go` holds the 3:1 rule. `.agents/skills/dashboard-ui/SKILL.md` already states it (control borders of 3:1 or more), so it did not change.
- Coverage rules: `replica.Resource` (`Orders`, 15 min), `replica.SyncedResources` and the two fixed `last_error` texts moved to `internal/replica/coverage.go`; `internal/sync/orders.go` uses them. `storage.ReplicaCoverage` and `storage.PausedAccounts` read the data; `admin.Sync` computes the state. Outside `touches:` as reads and shared constants: `internal/replica`, `internal/sync`, `internal/storage`.
- States: Not started (no row), Incomplete (initial load not done), Current, Behind. Lag is the age of the newest complete data (`now - last_sync` plus the stored `lag`), not the stored cycle time alone. Behind means a lag over two sync intervals (30 min for orders).
- Sanitizing: `admin.SyncFailure` is a closed set. An unknown `last_error` text becomes a plain failure, and the text never leaves `admin`.

## Follow-ups

## Result
