# 0040: Contatos and produtos with full coverage

- status: open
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

## Follow-ups

## Result
