# 0040: Contatos and produtos with full coverage

- status: done
- agent: -
- branch: issue/0040-contacts-products
- depends-on: 0037
- touches: internal/replica, internal/sync, internal/query, internal/proxy (read path), internal/storage/migrations, tests/mockolist, tests/integration
- docs: ARCH.md, docs/olist-api.md

## Goal
Contatos and produtos are in the replica today only as references of orders (filled by the order sync). Their coverage is partial, so the MCP reports customer and product results as incomplete, and their mirror routes still go live to Olist. Make them full resources on the shared slice path of 0037: their own initial load and incremental sync, coverage, mirror from the replica with read-through, and parity tests.

## Acceptance criteria
- [x] Contatos and produtos have their own sync (list, details by priority, update filter of the contract with overlapping windows, two-scan deletion), registered in `replica.SyncedResources()` with their interval, so the Sync page and the MCP report them.
- [x] The order sync and the new syncs write the same rows without conflict (the newer observation wins; no duplicate fetches where the dependency is already current).
- [x] Mirror routes of contatos and produtos served from the replica with the official parameters; parity tests for every supported parameter; filters without a contract rule stay read-through (P0026-1, P0037-1).
- [x] MCP customer and product tools report complete when coverage is current.
- [x] A replica read that fails (database error, not "no data") is logged with the request ID before the read-through fallback, so the failure is visible (review note from 0026). No query text, no data, no tokens in the log.
- [x] No copied logic: use the shared resource path; reshape it as its own change if needed.
- [x] Gate green.

## Log

- The contact and product jobs share the list, detail and two-scan reconciliation path. The order job still reads missing standalone details and keeps its existing checkpoint format compatible when an old job is in the reference stage. Resource jobs now own the incremental update lists.
- XERJ and the pinned OpenAPI contract confirm the list and detail routes. `olist-api olist-api-v3/operations/get_contatos.md:1`, `get_contatos-idContato.md:1`, `get_produtos.md:1`, `get_produtos-idProduto.md:1`, and `get_produtos.md:67` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The peer hits did not define API behavior and were not used.
- The worker registration in `internal/gateway/replica_sync.go` connects the new jobs to the normal Gateway schedule. Focused race tests and PostgreSQL tests for contact, product, order and receivable sync passed.

- The mirror uses the observed list order with paging and `situacao` for both resources, plus `idVendedor` for contacts. Other official filters stay on read-through with the effective parameter values. A response from a filtered list does not replace the default list snapshot.
- The Gateway and request observer wiring send a warning with the generated request ID before a failed replica read falls back. The warning omits the database error text. Tests cover that warning, replica misses, fixed filters, shared IDs across accounts, and current Sync page and MCP coverage.

## Follow-ups

- Verify Olist's date boundary, time-zone and text matching rules before adding those filters to replica queries. The incremental jobs use the documented date-time shape and a 48-hour overlap. The checks use a fake Olist server.

## Result

The Gateway schedules `sync-contacts` and `sync-products` per account. Both resources use a 15-minute sync interval, active-first detail loading, and the shared two-scan deletion rule. The standalone jobs and order dependencies update the same rows through the common revision guard. The mirror serves the documented list and detail routes, and the MCP reports current coverage for complete customer and product results.

