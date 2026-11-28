# 0042: Contas a pagar slice

- status: in-progress
- agent: agent-2
- branch: issue/0042-payables
- depends-on: 0040
- touches: internal/replica, internal/sync, internal/query, internal/proxy (read path), internal/storage/migrations, tests/mockolist, tests/integration
- docs: ARCH.md, docs/olist-api.md

## Goal
PLAN.md phase F lists contas a pagar as a resource still to cover. Their mirror routes (`/contas-pagar`, `/contas-pagar/{idContaPagar}` and its markers) still go live to Olist. Bring them into the replica on the shared slice path of 0037 and 0040: initial load, incremental sync, coverage, mirror from the replica with read-through, and parity tests. Contas a receber (0037) is the nearest model.

## Acceptance criteria
- [ ] Contas a pagar have their own sync (list, details by priority, the update filter of the contract with overlapping windows, two-scan deletion), registered in `replica.SyncedResources()` with their interval, so the Sync page and the MCP coverage report them.
- [ ] The replica table is account-scoped with RLS and the same-account reference rule (`protect_table`, `protect_reference`); a reference to a contato uses the shared reference path, not a new one. Migration number: 016.
- [ ] Mirror routes served from the replica with the official parameters; parity tests for every supported parameter; filters without a contract rule stay read-through (P0026-1, P0037-1 for `situacao=atrasadas`).
- [ ] Account isolation tested, including the same Olist ID in two accounts.
- [ ] No copied logic: if receivables and payables would repeat code, reshape the shared path in its own change first.
- [ ] Gate green.

## Log

- Extracted the shared financial account store, sync and mirror paths. Verified that receivables still load through both sync and the mirror.

## Follow-ups

## Result
