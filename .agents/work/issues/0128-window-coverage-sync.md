# 0128: Window coverage: proof storage, windowed list sweeps and reconciliation

- status: in-progress
- agent: agent-3
- branch: issue/0128-window-coverage-sync
- depends-on: 0124 (merged), 0125 (live check results in docs/status.md)
- touches: internal/sync, internal/replica (scan, coverage and registry window declarations), internal/jobs if needed, internal/storage/migrations (055 and next, yours only), sync and replica tests, internal/olistfake (date-window filters only), docs/replica-parity.md
- docs: docs/replica-parity.md, ARCH.md is coordinator-owned (propose text in your log)

## Goal

Work item B of P0123-1, accepted as D0083. Read P0123-1 "Range coverage" in `.agents/PROPOSALS.md` in full, D0072, D0074, D0078, D0079 and D0083 in `.agents/DECISIONS.md`, and the live results in `docs/status.md` section "Live window checks, 2026-11-30". Build the coverage per calendar window and the sync that fills it, newest month first. The read admission that uses it is a later issue (item D); do not change `internal/query`.

## Acceptance criteria

- [ ] Registry data declares a window mapping per resource and date field only where the live check marks it usable (orders `created_at`; receivables and payables issue and due dates; invoices `issue_date` from `dataEmissao`; cash entries `date`; quotes `date`; purchase orders `date`; service orders `date` with all status partitions, deduplicated by ID; check the table for the exact list). No `resource == X` branch in shared code.
- [ ] Coverage table keyed by `(account_id, resource, date_field, window_start, window_end)`, canonical business-calendar months `[start, end)` in `America/Sao_Paulo`, each proof with generation, observation time and duration. Checkpoint and seen-ID set per work unit, shared across retries and partitions.
- [ ] Window jobs: current month first, then backward; refresh and backfill interleaved in the list lane; explicit demand for a missing window (an API the later admission issue calls); bounded active jobs per resource; account budget, list lease and D0078 gap rules reused. The existing whole-resource sweep keeps its schedule.
- [ ] A run is accepted only after all pages finish with consistent totals and distinct IDs per partition and valid dates. Duplicate IDs inside a partition, rows outside the window, or failed pages fail the proof. Publication of membership, misses and coverage in one transaction under account replica lock, coverage, then job lock.
- [ ] Reconciliation: absence counts only for rows with a proven list date inside the exact window; at most one miss per completed sweep; cleared by a newer positive observation; tombstone after two complete absences only for an immutable membership date (creation and issue dates), otherwise only by the whole sweep or a detail confirmation. Movable due dates move membership and invalidate affected proofs.
- [ ] The fake Olist honors the date-window parameters the registry declares.
- [ ] Tests (fake Olist, PostgreSQL): newest-first order, retries and restart from checkpoint, tied dates across pages, empty windows, partition overlap (service orders), page failure, a moved due date, a write during a sweep, two absences then tombstone, two accounts with the same Olist IDs. Gate and focused integration green.

## Notes

- Split into two or three commits (proof storage and reconciliation, then job wiring).
- Keep observation time and progress internal (D0058, D0074): nothing new in client results.
- Service order status partitions overlap (live check: partitions 0 and 3 shared IDs): dedupe by ID across partitions, do not count overlap as a duplicate.

## Log

- Added calendar mappings from the verified list fields in `docs/status.md` (0125), the replica registry, and `olist-api` `operations/get_pedidos.md:64`, `get_contas-receber.md:71`, `get_contas-pagar.md:71`, `get_notas.md:61`, `get_caixa.md:44`, `get_orcamentos.md:53`, `get_ordem-compra.md:34`, and `get_ordem-servico.md:63` (OpenAPI SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). XERJ retrieved service-order and payable parameter passages. Several searches by document name returned no match, so the exact pinned files supplied the remaining parameter checks.
- Reused the account lock, list upserts and revision rules from XERJ `olistmcp-src internal/replica/scan.go:34`, `internal/replica/orders.go:83` and `internal/replica/decode.go:36` (base `e3cb83ca`). The proof publishes the seen union and exact-window absences in one transaction. The PostgreSQL tests passed for two absences, account isolation, a confirmed write during a sweep, and a due-date move.
