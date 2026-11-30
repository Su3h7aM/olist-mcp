# 0132: Range-aware MCP admission and demand

- status: done
- agent: agent-3
- branch: issue/0132-range-admission
- depends-on: 0126, 0128 (merged)
- touches: internal/query (extent, demand and execution files only), MCP read wiring, query and MCP integration tests, docs/mcp.md
- docs: docs/mcp.md

## Goal

Work item D of P0123-1, accepted as D0083 (read P0123-1 "Range coverage", the planner bullets, and the 0128 issue file for the window API: proof table from migration 055, `sync.RequestWindows`). This is the developer's main request: a query with a date range answers as soon as the months of that range are loaded, without waiting for the whole resource.

## Acceptance criteria

- [x] The planner derives a finite set of business-calendar spans from date `eq`, `in`, or `gte`+`lte` on a field that has a window mapping in the registry (after fixed filters). A query whose spans lie in fresh window proofs in every selected account answers from the replica, even when the whole-resource initial load is not done.
- [x] Missing or stale windows: request them with `sync.RequestWindows` and return `data_not_ready` with a delay and a hint to narrow the range or wait. A range in one account or field never proves another.
- [x] Unbounded queries, fields without a mapping, and detail-only fields keep the whole-list proof (D0074, D0078, D0079). A fresh whole-list proof answers any range at once.
- [x] Detail fields inside a proved window: candidate rows need their detail observation before a detail field filters, sorts, groups or sums them (same rule as now, inside the window).
- [x] The cursor binds a fixed-size digest of the proof generations used (0126 left the extension point); a changed proof invalidates the cursor with the restart hint.
- [x] Nothing about windows, sync or coverage appears in results (D0058).
- [x] Tests (fake Olist, PostgreSQL): range answered during the initial load; gap in one account; month not yet loaded triggers the window request; unbounded query still waits; a stale window; cursor invalidated by a new proof. Gate and focused integration green.

## Log

- Reused the snapshot extent check and cursor digest from `olistmcp-src internal/query/extent.go:18` and `internal/query/cursor.go:104` (commit `9f6582a0`). The same membership condition limits detail candidates and response rows to proved units. Whole-list proof takes priority for each account.
- Reused the calendar mappings, publication rules and demand path from `olistmcp-src internal/replica/window.go:1`, `internal/replica/window_scan.go:107`, `internal/sync/window_schedule.go:24` and `internal/sync/window_cycle.go:141` (commit `9f6582a0`). The first account with a gap requests up to eight missing units. The replica and sync package edits share this existing limit with the reader.
- Added migration 057 because the replica reader role needs proof rows in the same snapshot as the result. The function uses the account check and privilege pattern from `olistmcp-src internal/storage/migrations/006_replica_foundation.sql:36` and `internal/storage/migrations/037_continuous_list_coverage.sql:21` (commit `9f6582a0`). MCP calls request work through the existing sync queue.

## Result

MCP reads can answer from fresh date proofs while the whole resource is still loading. The Gateway checks each selected account, uses the requested days of a split month, and includes the proof generations in the cursor digest. Missing or stale proofs return `data_not_ready` with a retry delay and a hint to narrow the range. Result fields are the standard MCP read fields.

`mise run gate` passed. Focused race tests passed on a disposable PostgreSQL server for window admission, date pages, grouped pages and totals, first-load detail checks, and window sync resume and backfill. The new MCP test also checks split-month demand, fresh empty days, mixed whole-list and window proofs, and cursor invalidation.
