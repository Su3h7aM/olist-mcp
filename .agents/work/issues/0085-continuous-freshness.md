# 0085: A list read stays answerable while its resource syncs

- status: done
- agent: agent-6
- branch: issue/0085-continuous-freshness
- depends-on: 0074
- touches: internal/sync (cycle scheduling), internal/replica (coverage freshness), internal/query (data_not_ready retry delay), tests
- docs: ARCH.md (sync; coordinator)

## Goal

Found at the 0074 review (coordinator, 2026-11-29). D0064: the freshness bound of a list read is the sync interval. Since 0071 the list freshness is `now - list_observed_at` (the start of the last complete list) and the next cycle is scheduled at `Started + Interval`. So the age passes the bound exactly when the next cycle starts, and stays above it until that cycle has observed the whole list. During every cycle of every resource, the typed MCP read answers `data_not_ready` for list queries, with `retry_after` equal to the whole interval (900 s) although the running cycle ends in seconds or minutes. The dashboard also shows "outdated" in that window.

## Acceptance criteria

- [x] A cycle starts early enough that its list observation normally completes before the previous one passes the bound: the next run is `Started + Interval - expected list duration - margin` (expected duration from the last complete list, as data in coverage; margin as a constant with a reason), never earlier than now and never before the previous cycle ended. One rule for every resource, no per-resource branch.
- [x] When a list read is still stale (first load, a slow cycle, a failure), `data_not_ready.retry_after` is the expected time until the running or next cycle has observed the list (bounded, at least 1 s), not the interval.
- [x] Integration test with the fake Olist and a controlled clock: across three consecutive cycles of a resource whose list takes a measurable time, a list read at any point between cycles answers from the replica; a read during a failed cycle answers `data_not_ready` with a short `retry_after`.
- [x] Upstream request volume per interval does not grow by more than the early-start share (state the measured number of list calls per hour before and after in the log).
- [x] `mise run gate` and `mise run integration` green.

## Log

- P0085-1 records the coordinator decision. Preserve typed list coverage and the cursor generation during full sweeps. The HTTP mirror can read through during a full sweep because it needs upstream list positions.
- Measure the last scheduled list from its start through ingestion of the final page. Start the next cycle that much earlier, with 5 seconds for polling and small changes in duration. A complete HTTP read-through can advance coverage and preserves the measured duration.
- The controlled-clock order fixture made one list call per each of three cycles. With its measured 20-second list duration, the old 900-second cadence gives 4.000 list calls per hour and the new 875-second cadence gives 4.114. The 2.86% increase comes from the 25-second early start. No additional list calls occurred during normal reads.
- Small changes outside the listed paths pass the retry estimate through the existing MCP and Gateway demand callback, and add the coverage migration and dashboard status lookup. The query package still reads replica data through the replica role.
- XERJ references checked in this workspace: `olistmcp-src internal/sync/cycle.go:163` and `internal/replica/coverage.go:70` (indexed `d22e244ffa08`); `internal/replica/scan.go:14` and `tests/integration/mcp_test.go:251` (indexed `d22e244ffa08`). Olist list contract: `olist-api olist-api-v3/operations/get_pedidos.md:1` (spec SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The XERJ reference lookup for `RequestRun` returned no hits. Confirmed it in `internal/jobs/queue.go` in the assigned workspace.

## Follow-ups

The coordinator owns the `ARCH.md` update for P0085-1.

## Result

Typed list reads use the last complete generation during sync while that coverage is fresh. A stale list returns `data_not_ready` with a retry estimate of 1 to 60 seconds. No setting is needed. The controlled-clock test passed with the race detector, including cursor invalidation at full-sweep publication. `mise run gate` and `mise run integration` passed on base `1730539f`.

An upgraded account with a ready scan keeps that complete generation. If the upgrade starts while its scan is incomplete, typed list coverage becomes available when a full sweep next succeeds.
