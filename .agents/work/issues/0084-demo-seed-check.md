# 0084: The integration suite runs the dashboard demo seed

- status: done
- agent: agent-1
- branch: issue/0084-demo-seed-check
- depends-on: -
- touches: tests/dashboarddemo, tests/integration, TESTING.md (one line, if the suite list changes)
- docs: -

## Goal

Twice on 2026-11-29 a merge passed the gate and the integration suite but broke the dashboard demo: the seed in `tests/dashboarddemo/sync.go` wrote columns or rows that a new replica table does not accept (0069: a reference table without `detail`; 0079: the `company_details` singleton). The coordinator found each break only when `update-services` failed. The seed must be checked on every integration run.

## Acceptance criteria

- [x] An integration test migrates a clean database and runs the demo seed exactly as the demo service does (same entry point, no copy of the seed logic). It fails when the seed fails for any resource in `replica.Registry()`.
- [x] The test also checks one property per seeded account that the dashboard relies on (for example: coverage rows exist for every synced resource), so a seed that silently writes nothing fails.
- [x] The seed takes its per-table rules from the registry (`Reference`, `Singleton`, detail columns) and has no per-table branch. If a rule is missing from the registry, add the registry data, not a seed branch.
- [x] Revert-check: with the 0079 singleton clamp removed locally, the new test fails (note the result in the log; do not commit the revert).
- [x] `mise run gate` and `mise run integration` green.

## Log

- Moved the existing seed into `tests/dashboarddemo/fixture`. The service and the test both call `fixture.Seed`. The test migrates its own database and checks the expected coverage for all eight accounts. It derives full coverage from the registry entries that have a list operation.
- The seed uses `Reference` for the detail flag, `HasDetailStage` for the detail body and `Singleton` for the row limit.
- With the singleton limit removed, `TestDashboardDemoSeed` failed on `company_details_singleton_check` with SQLSTATE `23514`. Restored the limit.
- XERJ hits: `olistmcp-src tests/dashboarddemo/sync.go:54 (d22e244ffa08)`, `olistmcp-src internal/replica/coverage.go:36 (d22e244ffa08)`, and `olistmcp-src tests/integration/env_test.go:218 (d22e244ffa08)`. Checked each file in the issue workspace.

## Follow-ups

## Result

`mise run gate` passed. `mise run integration` passed with the issue database in 175.482 seconds. No proposals or follow-ups.
