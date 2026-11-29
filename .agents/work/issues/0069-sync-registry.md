# 0069: One sync registry: a replicated resource is a data entry and a migration

- status: done
- agent: agent-1
- branch: issue/0069-sync-registry
- depends-on: 0063 (merged)
- touches: internal/sync, internal/replica, internal/storage/migrations, cmd/gateway (job wiring), tests
- docs: ARCH.md (sync, replica; coordinator after merge), internal/replica/README.md

## Goal

Developer priority (2026-11-29): replica parity first. Every resource the Olist API exposes must be replicated, with correct relations, before the MCP and API work continues. Production target: Monday 2026-12-01.

Today `internal/sync` has a generic `cycle` (list pages, update window, detail stage), but each resource is wired by hand (`orders.go`, `references.go` for contacts and products, `payable_details.go`, `financial_accounts.go`). 13 reference tables (`vendedor`, `deposito`, `forma_envio`, `lista_preco`, ...) are filled only as order dependencies, never from their own list endpoint. Adding about 25 resources this way duplicates logic.

This issue makes the registry, so that the parity issues after it are one registry entry, one migration and tests each.

## Acceptance criteria

- [x] One registry in Go lists every replicated resource as data: table, list operation, detail operation (or none), update filter and its format, active predicate, parent (for a child resource), page decoder, and the relations it declares. The existing resources (orders, contacts, products, receivables, payables, financial accounts) move onto it with no behaviour change. No per-resource Go type remains where data is enough.
- [x] The job set is built from the registry; adding an entry schedules its job for every connected account. No hand-written job constant per resource.
- [x] A standalone list sync for a reference resource that has its own list endpoint exists and is proved on two of them (for example `vendedores` and `depositos`), filling the existing tables, keeping the order-dependency path working.
- [x] A parity test reads the catalog: every documented GET list or detail operation is either in the registry or in one reviewed exclusion list with a reason (write action, binary document, account info). The test names each unclassified operation. Today most fail: mark them `pending` in the exclusion file with the reason `parity backlog`, so the gate stays green and the backlog is visible (`go test -run Parity -v` lists it).
- [x] Every table and column uses the English names of D0063 (0063 renames the existing replica first; this issue builds on it).
- [x] The registry is the single place a resource is described for storage and sync. Issue 0060 (query descriptors, running in parallel) reads table names from it; do not create a second resource model. If you must change `replica.Resource`, keep the change additive and log it.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- Detail refresh is part of the resource description: put the detail policy (batch size, sweep interval, what triggers a detail reload) in the registry entry as data, not in a per-resource Go file. Issue 0071 then fixes the payable lag (pilot: 17-24 h, because `refreshPayableDetails` reloads only 20 details per lease and sweeps hourly over 1551 rows, and the coverage lag is `now - min(detail_checked_at)`). Do not change that behaviour here; just make it data.

- Keep `internal/replica/README.md` conventions (revision, tombstone two-scan rule, RLS, `protect_table`, `protect_reference`).
- Split into changes: registry and move of existing resources (no behaviour change), then the standalone reference list sync, then the parity test.

## Log

- The worker lives in `internal/gateway/replica_sync.go`. This is the job wiring named in `touches`. It takes its handlers from the registry.
- XERJ project sources at `b5e7dc59bc28`: `internal/sync/cycle.go:33`, `internal/sync/checkpoint.go:39`, `internal/sync/orders.go:18`, `internal/sync/references.go:25`, `internal/sync/financial_accounts.go:24`, `internal/sync/payable_details.go:16`, `internal/gateway/replica_sync.go:39`, and `internal/replica/coverage.go:12`.
- `internal/replica/registry.go` exports `Registry`, `ResourceByName`, and `ResourceSpec`. Issue 0060 can use the embedded `Resource.TableName` and `Relations`. `Resource` retains its comparable identity and its existing fields. The five existing job keys and checkpoint encoding are the same.
- XERJ `olist-api` confirmed the list contracts and the deposit detail route in `olist-api-v3/operations/get_vendedores.md:67`, `olist-api-v3/operations/get_depositos.md:13`, and `olist-api-v3/operations/get_depositos-idDeposito.md:37` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The seller name comes from `schemas/ListagemVendedoresModelResponse.md:16`, and the deposit name comes from `schemas/DetalheDepositoResponseModel.md:16` (same pin).
- `internal/storage/sync_status.go` reads `Resource.HasDetailStage` so the existing status queries count list-only tables without detail columns. XERJ project sources at `e11e355d2097`: `internal/storage/sync_status.go:90`, `internal/replica/order_references.go:18`, and `internal/storage/migrations/006_replica_foundation.sql:45`.
- The sync status tests in `internal/admin` use the registry job key. The sync page tests in `internal/web` and `tests/integration/coverage_freshness_test.go` use the registry resource count so each later list entry can add a job without editing the dashboard fixtures.
- The parity test checks every catalog GET, including child lists and operations whose catalog entry does not indicate pagination. The review follows `docs/replica-parity.md` at `e11e355d2097`. Shipping labels return URLs per XERJ `olist-api` `olist-api-v3/schemas/ObterEtiquetasResponseModel.md:5` (same pin). `/info` and `/contas-financeiras` are pending in the inventory and the test. The previous `FinancialAccounts` worker only ran receivables and payables.

## Follow-ups

- Issue 0071 can tune `Payables` through its `Detail.Refresh` entry. Parity additions remove their operation IDs from `internal/sync/testdata/parity_exclusions.tsv` as they add loaders.

## Result

`replica.Registry()` describes 20 resource tables and 22 foreign keys. The worker schedules seven list jobs per active account. The five existing jobs keep their keys and checkpoint format. The payable detail refresh policy is in the payable entry.

Migration `024_reference_sweeps.sql` adds scan state to sellers and deposits. Tests verify both list shapes, reuse of the order reference rows, deposit detail loading, and the two-sweep tombstone rule.

`go test -run Parity -v ./internal/sync` reports 22 registered GET operations, 62 pending and five exclusions. `mise run gate` and `mise run integration` passed on the line based on `dev` at `8a5471047a12`. Integration used a disposable database and fake Olist responses.
