# 0037: Second slice: contas a receber replicated and served by the mirror

- status: in-progress
- agent: agent-2
- branch: issue/0037-receivables
- depends-on: 0026, 0029
- touches: internal/replica, internal/sync, internal/query, internal/proxy, internal/storage/migrations, tests/mockolist, tests/integration
- docs: ARCH.md, docs/olist-api.md

## Goal
Phase F of `PLAN.md`: the second resource, after orders. Contas a receber is the resource the first partner (collection company) needs, with fixed filters such as `situacao=atrasadas` (ARCH.md, HTTP API). The slice reuses the path that 0026 proved: replica tables, durable sync jobs, coverage, query layer, mirror from the replica with read-through.

## Acceptance criteria
- [ ] Tables for contas a receber and what joins need (the contact already exists), with the conventions of `internal/replica/README.md`.
- [ ] Initial load and incremental sync with the update filter the contract gives, overlapping windows, durable jobs on the sync lane, coverage rows kept current (the Sync page shows the new resource).
- [ ] Mirror routes of contas a receber served from the replica with the official parameters; parity tests against the fake Olist for every supported parameter; a parameter without a replica predicate goes read-through (P0026-1 rule).
- [ ] Fixed filter `situacao=atrasadas`: reproduce what Olist returns when the rule is defined by the contract; otherwise read-through and a proposal.
- [ ] Shared logic with the order slice is shared code, not a copy (AGENTS.md: no duplication). If the order code must be reshaped first, do that as its own change.
- [ ] Gate green.

## Notes
Do not sum money across accounts unless the query states the accounts. Writes of contas a receber are not in scope (the write path covers orders and orçamentos).

## Log

- Shared the page parser, scan generation, SQL paging, durable cycle, detail loading and read-through page recording with the order slice. The public `internal/query` order interface is the same. The focused order integration and fake Olist race tests passed on PostgreSQL 18.

## Follow-ups

## Result
