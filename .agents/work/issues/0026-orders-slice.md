# 0026: First slice: orders replicated and served by the mirror

- status: open
- agent: -
- branch: issue/0026-orders-slice
- depends-on: 0024, 0025, 0032, 0033
- touches: internal/replica (order tables), internal/sync (orders), internal/query (new), internal/proxy or internal/mirror, tests/mockolist, tests/integration
- docs: ARCH.md, docs/olist-api.md

## Goal
The first resource end to end: Olist -> replica -> mirror. Phase D of `PLAN.md`.

## Acceptance criteria
- [ ] Tables for `pedido`, `pedido_item`, and the records orders reference that are needed for joins (`contato`, `produto`, and others found in the spec), with foreign keys.
- [ ] Initial load in two phases (list, then detail by priority), incremental sync with `dataAlteracao`/`dataAtualizacao` and overlapping windows, dependency order, durable jobs.
- [ ] Read-through: a detail or list not yet replicated for the account is fetched from Olist, stored and answered.
- [ ] Mirror routes of orders served from the replica with the official parameters; parity tests against the fake Olist (same request, same answer) for every supported parameter; a parameter without a replica predicate goes read-through.
- [ ] Coverage rows (`replica_coverage`) kept current by the sync, so the dashboard page (0035) can show them.
- [ ] Gate green.

## Notes
Order items have no Olist ID: key from the order, replace with the order. Do not sum stock across accounts (multiempresa scope unknown).

## Log

## Follow-ups

## Result
