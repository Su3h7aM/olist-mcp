# 0114: List reads during the first detail load

- status: done
- agent: agent-2
- branch: issue/0114-first-load-reads
- depends-on: 0100
- touches: internal/query (freshness / extent), internal/sync (only the coverage flag if the defect is there), internal/mcp only for the error mapping, tests
- docs: issue log; a proposal if the rule in D0072/D0074 does not decide the case

## Goal

Pilot, 2026-11-30 06:40Z, after the 0100 deploy (D0074): `invoices`, `service_orders` and `cash_entries` have `replica_coverage.initial_load_done = false`. The invoices list was last observed complete at 2026-11-29 23:02Z; 1096 of 1390 invoices are `detail_pending` (the detail load runs at about 120 per hour, limited by our call budget). An MCP read with list-only fields (`{"entity":"invoices","fields":["id"],"limit":3}`, also `service_orders` `["id"]`) answers `data_not_ready`. D0074 says nested list reads answer during the first detail load and long detail sweeps: a list read proves each observation it uses on its own.

## Acceptance criteria

- [ ] Find what refuses the read (read-only pilot SELECTs on `replica_coverage`, `podman logs`, and code). State it in the log with file:line.
- [ ] Decide by D0072 and D0074 (read both): if the complete list observation exists (`list_observed_at` set and within the rule) and the read uses only list fields, the read answers; detail-only fields of pending rows keep `data_not_ready` (or the per-row rule of D0074). If `initial_load_done` means "list sweep complete" but the flag is held false by the detail stage, separate the two meanings in the shared code, not per resource. If D0072/D0074 do not decide it, write a proposal, implement nothing for that part, and report.
- [ ] Also explain why the invoices list has not completed a new observation since 23:02Z (7.5 h) with a 15-minute interval: is the list stage waiting behind the detail stage for budget? If the sync order starves list refreshes, describe it with numbers and propose the fix (do not change the budget values; the developer decides the plan limit).
- [ ] Integration test: a resource with a complete list and pending details answers a list-only read, and refuses (or answers per D0074) a detail-only field.
- [ ] `mise run gate` green; integration green under the shared lock.

## Log

- Read the brief, set status in-progress, described the working-copy change as wip.
- XERJ memory recall (namespace olist-mcp): traps on update-parameter names, coverage freshness test form, tolerant decoders, pending-detail index. No direct hit for this defect.
- Pilot reads (read-only): `replica_coverage` shows invoices `initial_load_done=false`, `list_observed_at=2026-11-29 23:02:09Z`, `lag=00:12:59`; cash_entries `2026-11-29 22:38:25Z`; service_orders `2026-11-30 01:07:26Z`. Gateway logs show every job completing in `stage=detail` with 1 Olist call per run for invoices. Jobs table: invoices checkpoint `Stage=detail Started=2026-11-29T23:02:09Z Total=1390 Offset=1390 Sweep=31494 Attempts=683`; 1089 invoices still `detail_pending`.
- Refusal point: `internal/query/extent.go` `proveExtent` list branch requires `list_revision` present and `Freshness` within the resource interval; on failure it returns a gap, and `internal/query/execute.go` `execute` turns a list gap (`plan.ID == 0`) into `Demand` then `notReady` (`data_not_ready`). `initial_load_done` is written only in `internal/sync/cycle.go:322` (`finish`) and read by no query, MCP or mirror path; `replica.read_coverage` (`internal/storage/migrations/037_continuous_list_coverage.sql`) returns only the list observation. The MCP mapping (`internal/mcp/typed_read.go` `typedReadError` via `PublicReadError`) passes the code through; pilot logs confirm `code=data_not_ready`.
- D0072/D0074 verdict: they decide the field rule (fresh complete list answers list-only reads; detail-only fields of pending rows wait). They do not decide the stale-list case (last complete list older than the interval during the first detail load) nor the sync ordering (one sequential job per resource; next list starts only in `finish` via `nextListStart` in `internal/sync/schedule.go:8`; `RequestRun` in `internal/jobs/queue.go:329` only advances pending attempt-0 jobs, so demand cannot start a new list mid-detail). Wrote P0114-1, implemented nothing for that part.
- Starvation: list pages done at 23:02Z (`Offset=1390=Total`), then the job stays in the detail stage; `ObserveList` (`internal/replica/coverage.go:74`) last ran at the list end, so `list_observed_at` ages out and every list read waits. Circa 300 details in 7.7 h (about 39 per hour, 1 call per run, budget wait about 1.7 s per call, not the limit); 1089 pending means about one more day stale at that pace.
- XERJ hits that shaped the work: `internal/replica/coverage.go:74` (`ObserveList`), `internal/query/execute.go:122` (`notReady`), `internal/query/extent.go:1` (`proveExtent`), `internal/storage/migrations/037_continuous_list_coverage.sql:25` (`read_coverage`), `internal/sync/schedule.go:8` (`nextListStart`). No invented Olist fields; invoice fixtures reuse `tests/integration/invoice_sync_test.go` bodies.
- Added `tests/integration/first_load_reads_test.go` `TestFirstLoadListOnlyReadAnswers`: list completes while the detail always fails; list-only read answers one row; `notes` (detail-only) waits with `data_not_ready`; aged list makes even the list-only read wait (pins the P0114-1 premise). Passes with `-race`.

## Follow-ups

- P0114-1 open: coordinator chooses between a longer age bound for list-only reads during the first detail load and an interleaved list refresh (or a mix). No code for either part yet.
- Live check of the pilot after the decision lands is a manual step for the coordinator.

## Result

- List-only reads during the first detail load answer when the list observation is fresh (D0074, tested). Detail-only fields of pending rows answer `data_not_ready` (tested). The initial-load flag stays false until details finish; it gates no read. The stale-list refusal and the list-behind-detail ordering wait on P0114-1.
