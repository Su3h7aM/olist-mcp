# 0042: Contas a pagar slice

- status: done
- agent: agent-2
- branch: issue/0042-payables
- depends-on: 0040
- touches: internal/replica, internal/sync, internal/query, internal/proxy (read path), internal/storage/migrations, tests/mockolist, tests/integration
- docs: ARCH.md, docs/olist-api.md

## Goal
PLAN.md phase F lists contas a pagar as a resource still to cover. Their mirror routes (`/contas-pagar`, `/contas-pagar/{idContaPagar}` and its markers) still go live to Olist. Bring them into the replica on the shared slice path of 0037 and 0040: initial load, incremental sync, coverage, mirror from the replica with read-through, and parity tests. Contas a receber (0037) is the nearest model.

## Acceptance criteria
- [x] Contas a pagar have their own full list sync, priority detail checks and two-scan deletion. `replica.SyncedResources()` lists the 15-minute interval for the Sync page and MCP coverage. P0042-1 replaces the overlapping-window criterion because the contract has no update filter.
- [x] The replica table is account-scoped with RLS and the same-account reference rule (`protect_table`, `protect_reference`); a reference to a contato uses the shared reference path, not a new one. Migration number: 016.
- [x] Mirror routes served from the replica with the official parameters; parity tests for every supported parameter; filters without a contract rule stay read-through (P0026-1, P0037-1 for `situacao=atrasadas`).
- [x] Account isolation tested, including the same Olist ID in two accounts.
- [x] No copied logic: if receivables and payables would repeat code, reshape the shared path in its own change first.
- [x] Gate green.

## Log

- Extracted the shared financial account store, sync and mirror paths. Verified that receivables still load through both sync and the mirror.

- The pinned contract has no payables update filter or timestamp. The coordinator accepted P0042-1 with the condition that unchanged details use a rolling sweep. List pages accept only the catalog paging arguments in the job.
- XERJ sources: `olist-api olist-api-v3/operations/get_contas-pagar.md:1`, `olist-api olist-api-v3/operations/get_contas-pagar-idContaPagar.md:1`, `olist-api olist-api-v3/operations/get_contas-pagar-idContaPagar-marcadores.md:1`, `olist-api olist-api-v3/schemas/ListagemContasPagarResponseModel.md:1` `olist-api olist-api-v3/schemas/ObterContaPagarModelResponse.md:1` and `olist-api olist-api-v3/operations/get_formas-pagamento-idFormaPagamento.md:1` (Swagger SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). Shared reference path: `olistmcp-src internal/replica/order_references.go:127` (`1cdbfcd3`). Overdue filter rule: `olistmcp-agents PROPOSALS.md:167` (`1cdbfcd3`).
- Gateway worker registration requires one change in `internal/gateway/replica_sync.go`, outside `touches:`.

- Focused PostgreSQL tests confirmed priority checks, coverage lag, rolling refresh of a detail-only change, two-scan deletion and account isolation. Mirror parity covers all official parameters with the fake Olist. The forwarding fixtures check exact parameters and do not establish Olist's filter semantics.
- Rebased onto `dev` at `c1b7a20d`. `mise run gate` and `mise run integration` passed on PostgreSQL 18.

## Follow-ups

- In the pilot, measure queue delay and time to finish a rolling sweep at real account volumes. Confirm filter semantics with Olist before adding replica predicates for text, dates, markers, explicit ordering or overdue status.

## Result

The Gateway schedules `sync-payables` on the existing sync lane with its 25% cap. Migration 016 stores payables and their account-scoped references. The list, detail and marker routes use the replica with read-through. A complete list supports `limit`, `offset`, `idContato` and exact `situacao` values other than `atrasadas`.

Each full list scan is due 15 minutes after the previous cycle. The job fetches new or changed details first, then checks up to 20 unchanged details in an active rolling sweep. It starts these sweeps at most once an hour and checks open, partial and overdue records first. A detail-only edit is visible when that check runs or when the mirror reads through a miss. For a stable set of `N` records, allow up to `1 hour + 2 × (ceil(N / 20) + 1) × 15 minutes` of scheduled waits for a revisit, plus request and queue time. Rate limits, retries and new or changed detail work can extend the time. Coverage uses the older of the list scan start and the oldest detail check in that list. The separate marker route is populated on demand.
