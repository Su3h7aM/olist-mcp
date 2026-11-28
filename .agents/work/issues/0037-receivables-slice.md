# 0037: Second slice: contas a receber replicated and served by the mirror

- status: done
- agent: agent-2
- branch: issue/0037-receivables
- depends-on: 0026, 0029
- touches: internal/replica, internal/sync, internal/query, internal/proxy, internal/storage/migrations, tests/mockolist, tests/integration
- docs: ARCH.md, docs/olist-api.md

## Goal
Phase F of `PLAN.md`: the second resource, after orders. Contas a receber is the resource the first partner (collection company) needs, with fixed filters such as `situacao=atrasadas` (ARCH.md, HTTP API). The slice reuses the path that 0026 proved: replica tables, durable sync jobs, coverage, query layer, mirror from the replica with read-through.

## Acceptance criteria
- [x] Tables for contas a receber and what joins need (the contact already exists), with the conventions of `internal/replica/README.md`.
- [x] Initial load and incremental sync with the update filter the contract gives, overlapping windows, durable jobs on the sync lane, coverage rows kept current (the Sync page shows the new resource).
- [x] Mirror routes of contas a receber served from the replica with the official parameters; parity tests against the fake Olist for every supported parameter; a parameter without a replica predicate goes read-through (P0026-1 rule).
- [x] Fixed filter `situacao=atrasadas`: reproduce what Olist returns when the rule is defined by the contract; otherwise read-through and a proposal.
- [x] Shared logic with the order slice is shared code, not a copy (AGENTS.md: no duplication). If the order code must be reshaped first, do that as its own change.
- [x] Gate green.

## Notes
Do not sum money across accounts unless the query states the accounts. Writes of contas a receber are not in scope (the write path covers orders and orçamentos).

## Log

- Shared the page parser, scan generation, SQL paging, durable cycle, detail loading and read-through page recording with the order slice. The public `internal/query` order interface is the same. The focused order integration and fake Olist race tests passed on PostgreSQL 18.

- Migration `012` adds receivables with same-account contact, category and payment-method links. The sync uses Brasília timestamps with 48 hours of overlap and stores the timestamp returned by the list. The integration test verified the window, decimal amounts and account isolation for identical receivable and contact IDs.
- XERJ located `olist-api olist-api-v3/operations/get_contas-receber.md:1`, `olist-api olist-api-v3/operations/get_contas-receber-idContaReceber.md:1`, `olist-api olist-api-v3/operations/get_contas-receber-idContaReceber-marcadores.md:1`, `olist-api olist-api-v3/schemas/ListagemContasReceberResponseModel.md:65`, and `olist-api olist-api-v3/schemas/ObterContaReceberResponseModel.md:1` (swagger SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The operation describes the update timestamp and the list returns it. The detail does not. P0037-1 records the missing `atrasadas` rule.

- Gateway startup registers and schedules the new job on the existing sync lane. The coverage registry now lists both resources. The required wiring touches `internal/gateway`, and the status test in `internal/admin` checks the number of configured resources. The query layer adds the mirror entry point and keeps the existing order signature.
- Fake Olist parity covers both accounts, the list parameters, details, markers and combined paging. For parameters without replica predicates, it checks forwarding and returns a canned response. This does not confirm the real provider's filter rules.

- Rebased onto `dev` at `65547d00`. The shared order read preserves the agent query cleanup and order predicates. Coverage uses the shared freshness rule from 0038. `mise run gate` and `mise run integration` passed on PostgreSQL 18, and the focused HTTP test confirmed that the Sync page shows receivables for the loaded account.

## Follow-ups

- P0037-1 records the missing overdue rule. Confirm it with Olist before adding a replica predicate. The fake Olist result is only a test of forwarding.

## Result

The Gateway replicates receivables by account under `conta_receber`. The mirror can answer `GET /v1/contas-receber`, its detail route and its marker route. From a complete unfiltered scan, the list supports `limit`, `offset` and exact `situacao` values other than `atrasadas`. Other parameters use read-through with the original filters. The `atrasadas` fixed filter always goes to Olist. The sync records coverage so the Sync page shows `conta_receber` for each account.
