# 0040: Contatos and produtos with full coverage

- status: in-progress
- agent: -
- branch: issue/0040-contacts-products
- depends-on: 0037
- touches: internal/replica, internal/sync, internal/query, internal/proxy (read path), internal/storage/migrations, tests/mockolist, tests/integration
- docs: ARCH.md, docs/olist-api.md

## Goal
Contatos and produtos are in the replica today only as references of orders (filled by the order sync). Their coverage is partial, so the MCP reports customer and product results as incomplete, and their mirror routes still go live to Olist. Make them full resources on the shared slice path of 0037: their own initial load and incremental sync, coverage, mirror from the replica with read-through, and parity tests.

## Acceptance criteria
- [ ] Contatos and produtos have their own sync (list, details by priority, update filter of the contract with overlapping windows, two-scan deletion), registered in `replica.SyncedResources()` with their interval, so the Sync page and the MCP report them.
- [ ] The order sync and the new syncs write the same rows without conflict (the newer observation wins; no duplicate fetches where the dependency is already current).
- [ ] Mirror routes of contatos and produtos served from the replica with the official parameters; parity tests for every supported parameter; filters without a contract rule stay read-through (P0026-1, P0037-1).
- [ ] MCP customer and product tools report complete when coverage is current.
- [ ] A replica read that fails (database error, not "no data") is logged with the request ID before the read-through fallback, so the failure is visible (review note from 0026). No query text, no data, no tokens in the log.
- [ ] No copied logic: use the shared resource path; reshape it as its own change if needed.
- [ ] Gate green.

## Log

- The contact and product jobs share the list, detail and two-scan reconciliation path. The order job still reads missing standalone details and keeps its existing checkpoint format compatible when an old job is in the reference stage. Resource jobs now own the incremental update lists.
- XERJ and the pinned OpenAPI contract confirm the list and detail routes. `olist-api olist-api-v3/operations/get_contatos.md:1`, `get_contatos-idContato.md:1`, `get_produtos.md:1`, `get_produtos-idProduto.md:1`, and `get_produtos.md:67` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The peer hits did not define API behavior and were not used.
- The worker registration in `internal/gateway/replica_sync.go` connects the new jobs to the normal Gateway schedule. Focused race tests and PostgreSQL tests for contact, product, order and receivable sync passed.

## Follow-ups

## Result
