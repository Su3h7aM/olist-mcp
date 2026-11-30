# 0094: A partitioned list sweep accepts a record in more than one partition, and a sweep restart is logged

- status: done
- agent: agent-7
- branch: issue/0094-overlapping-partitions
- depends-on: 0093
- touches: internal/sync (list stage, partition checkpoint, restart path), internal/replica (scan position, sweep completion), tests
- docs: docs/replica-parity.md (service orders)

## Goal

Found on the pilot after 0093 (coordinator, 2026-11-30). The service-order sweep walks the eight `situacao` values (0093, coordinator decision). The coordinator assumed the values partition the records; they do not. Pilot evidence (counts only): the first page of `situacao=0` (total 1244) has 100 rows, and 72 of them are already stored from `situacao=3` (total 1056) in the same sweep. The sum over all values is 2302, but the distinct count is lower.

Result: when the sweep enters `situacao=0`, `setPosition` finds a row that already has the current scan revision and returns `ErrSweepChanged`. `cycle.run` then clears the stage and restarts the sweep one minute later, with no log line. The sweep never completes (pilot: 1056 rows, `initial_load_done=false`, the checkpoint stops at partition index 2 every cycle).

## Acceptance criteria

- [x] In a partitioned sweep, a record already observed in the current sweep (same scan revision) is not a change: the store keeps the first position (or updates it), does not fail, and does not count it twice. A record seen with a different list item in a later partition of the same sweep updates the row normally. No per-resource branch.
- [x] Sweep completion for a partitioned list compares the distinct rows observed in the sweep, not the sum of the partition totals. The per-partition total check between pages (list changed during pagination) stays. Tombstones still need two complete sweeps.
- [x] A sweep restart (`ErrSweepChanged` path in `cycle.run`) writes one warn line with resource, stage, offset, partition index (when partitioned) and the declared reason, through the 0093 failure fields. A restart that repeats on every cycle must be visible in the log.
- [x] Fake-Olist integration test: two partitions that share records, a full sweep completes, the distinct count is right, a second sweep with one record removed from both partitions tombstones it only after two sweeps. Revert-check: the test fails on the current code (note it in the log).
- [x] `mise run gate` and `mise run integration` green.

## Log

- Reproduced on `6866ad20` with the fake Olist fixture. `TestServiceOrderSync` failed after five seconds. The checkpoint had an empty stage, offset 1 and partition index 6. The job had returned to pending with no coverage error.
- The store uses the partition start position to accept an earlier observation. A repeat in the same partition still fails. A later partition can update the row and its position. The checkpoint stores the database count of distinct rows for the completed scan.
- The final page, list coverage and distinct count commit in one transaction. Added `Work.SaveCheckpoint` in `internal/jobs/work.go` next to `Work.Save` so the list step can save progress calculated by its writes.
- XERJ sources: `olistmcp-src internal/replica/scan.go:25` and `:107`, `internal/replica/registry_l.go:234`, `internal/sync/list_partition.go:34`, `internal/sync/cycle.go:55` and `:217`, `internal/jobs/work.go:40`, `internal/telemetry/cause.go:43`, and `tests/integration/service_orders_sync_test.go:22` (`6866ad20`). Contract: `olist-api olist-api-v3/operations/get_ordem-servico.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- The focused race tests passed. The fake Olist test confirmed the distinct count, the later row update, both omission sweeps, and the warning when a partition total changes.

## Follow-ups

- The coordinator must verify the first complete service-order sweep on the pilot after deployment.

## Result

Partitioned list sweeps accept records from earlier partitions and publish the distinct count. Sweep restarts write one warning with the resource, stage, offset, partition index when active, and the declared cause. The store still marks a record as deleted only after two complete sweeps miss it.

`mise run gate` passed. `mise run integration` passed in 288.555 seconds on the disposable database. Pilot deployment and verification are pending.
