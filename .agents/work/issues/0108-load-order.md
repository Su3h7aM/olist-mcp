# 0108: First detail load fills recent records first; sync logs Olist calls per cycle

- status: done
- agent: agent-10
- branch: issue/0108-load-order
- depends-on: -
- touches: internal/sync (detail stage order, cycle log line, checkpoint counters), internal/proxy (FetchForSync returns its Report), internal/ratelimit (Acquire reports its wait), internal/gateway/replica_sync.go (log fields), internal/replica (only the pending-detail query and an index if needed), internal/storage/migrations (048 only if an index is needed), internal/web (only if the sync page shows the new counters), tests
- docs: docs/operations or the sync section that describes log lines

## Goal

Pilot, 2026-11-30: the first detail load is slow (invoices about 45 per hour; 1,236 of 1,390 invoices, 985 of 1,827 cash entries and 1,108 of 1,244 service orders still pending). Users ask about recent records first. The coordinator assumes the shared Olist rate limit is the cause, but the sync writes no record of its Olist calls, so this cannot be measured.

## Acceptance criteria

- [x] The detail stage picks pending records newest first (by the list's update or issue date where the resource has one, else by Olist ID descending), for every resource, from registry data. Resuming after a restart keeps the order and never skips a record.
- [x] Each cycle log line ("replica sync cycle completed") and each job log line add: number of Olist calls, number of 429 answers, and total time waiting on the rate limit budget (`ratelimit` lanes). No record IDs or values (telemetry rules of 0076 and 0093).
- [x] The dashboard sync page may show calls per hour and wait time per resource if it is a small change that uses the existing design (`.agents/skills/dashboard-ui/SKILL.md`); otherwise list it as a follow-up.
- [x] Tests for the order (unit and one integration test with mixed dates) and for the counters.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- Read `internal/sync/detail.go`, `internal/sync/cycle.go`, `internal/telemetry`, `internal/ratelimit`, D0072.
- Do not change the rate limit values. Do not let sync starve live requests or writes (PLAN: sync never blocks live requests or writes).
- Migration number 048 is yours if you need one.

## Log

- 2026-11-30, coordinator scope decision (answers the stop below): the touches above are extended. `proxy.FetchForSync` returns the call report (attempts, 429 count, budget wait) instead of discarding it; `ratelimit.Budget.Acquire` reports the time it waited; the sync adds the numbers into the checkpoint so a cycle that spans several job leases sums them; the job log line and the cycle log line print them. Detail order: keep `ActivePredicate` as the first sort key only if it means "records that need work first"; inside it, newest first by the registry order. If `ActivePredicate` sorts older active records before newer ones for no correctness reason, make the date order primary. Continue without asking again; note any further choice here.

- The pending-detail query in `internal/sync/detail.go` uses `DetailPolicy.OrderBy`, but prepends `ActivePredicate`. Thus an older active record can precede a newer record. The registry already defines date or ID order for resources; each policy still needs verification. XERJ: `internal/replica/registry.go:141`, `internal/replica/registry_l.go:58`, `internal/sync/detail.go:35` (base `e1bb02fd`).
- Sync invokes `proxy.FetchForSync`, which discards its `Report`; retries and HTTP attempts occur inside the proxy. Budget wait time is measured inside `ratelimit.Budget.Acquire`. The sync cycle spans separate durable job leases, and failure logs are emitted in `internal/gateway/replica_sync.go`. Accurate per-job and per-cycle counters therefore need changes across `internal/proxy`, `internal/ratelimit`, `internal/jobs` or the gateway, and `internal/sync`, beyond the stated `touches:`. XERJ: `internal/proxy/fetch.go:16`, `internal/proxy/fetch.go:123`, `internal/ratelimit/budget.go:111`, `internal/sync/checkpoint.go:33` (base `e1bb02fd`).
- Stopped for coordinator scope review as required for an issue larger than described. No implementation or test changes made. Dashboard counters remain a follow-up.

- 2026-11-30: The pending selector uses dates from the registry, puts missing dates last and uses descending Olist ID for ties and resources without a list date. The rolling refresh keeps its active-record priority and existing order. Each lease selects again from pending rows. Migration 048 adds partial indexes for the invoice and cash entry date orders. Service orders already have a matching index. XERJ `olistmcp-src internal/replica/contact_product.go:24`, `internal/storage/migrations/036_service_orders.sql:60`, `internal/sync/cycle.go:298`, `internal/telemetry/cause.go:43` (base `e1bb02fd`).
- Checked the pinned Olist list schemas for date fields. XERJ `olist-api operations/get_contatos.md:1`, `operations/get_notas.md:1`, `operations/get_crm-assuntos.md:1`, `schemas/ListagemProdutosResponseModel.md:1`, `schemas/ListagemCrmAssuntoAcoesResponseModel.md:1` (contract SHA-256 starts `5a2bc5456c4f1965`).
- The account budget reports elapsed queue time. The proxy reports attempted API calls and actual HTTP 429 responses. Each lease logs its own totals, and a committed checkpoint adds them to the cycle. This includes failed leases that can still save a checkpoint. The write service and the dashboard activity test use the revised budget signature. The dashboard page is a follow-up because hourly rates need a time window across cycles.
- Focused race tests passed for the budget, proxy, replica and sync packages. The mixed-date integration test restarted the runner after a failed detail and its successful retry. The cycle reported 7 calls, one 429 and 250 ms of budget wait. The Gateway failure log test also passed.

- The first full integration run found previous order expectations in the contact, product and payable tests. The contact and product fixtures have no date on the two pending records, so the tests now check descending ID. The payable test now checks issue date before the row with no date. It still checks that rolling refresh prefers open rows.

## Result

Pending details load by the registry date, with missing dates last and descending ID for ties. Resources with no list date use descending ID. Migration 048 indexes the pending invoice and cash entry orders. The rolling refresh still gives active records priority where the registry specifies it.

Each sync job log reports `olist_calls`, `olist_429s` and `rate_limit_wait_ms` for its lease. The completion log sums the saved counters for the cycle, including failures that can save a checkpoint. The runbook defines the fields.

`mise run gate` and `mise run integration` passed on this line with the disposable PostgreSQL 19 database. The integration suite took 304 seconds. Pilot throughput and dashboard counters are follow-ups.

## Follow-ups

- Add calls per hour and queue wait by resource to the dashboard when the Gateway has a time window for these observations.
- Confirm load progress and rate-limit wait in the pilot after deployment. No live Olist requests were part of these checks.
