# 0070: Replica parity inventory and dependency tiers

- status: done
- agent: agent-3
- branch: issue/0070-parity-inventory
- depends-on: -
- touches: .agents/work/research/0070 (new), docs/replica-parity.md (new)
- docs: docs/replica-parity.md

## Goal

Developer priority (2026-11-29): replica parity. The coordinator needs the full map to split the work across agents: which upstream data we must replicate, what each record depends on, and in what order the tables can be built. This issue is documentation only; it changes no code.

## Acceptance criteria

- [x] `docs/replica-parity.md` has one row per documented GET operation of the pinned spec (`.refs/olist-api-v3/swagger.json`, 148 paths): operation ID, path, kind (list, detail, child list, child detail, singleton, binary, other), the replica table that holds it today (or `none`), the proposed English table name from `internal/vocabulary`, and the status (`replicated`, `partial`, `missing`, `exclude` with reason).
- [x] For each resource to replicate: its references to other resources (field path in the response, target resource), whether the reference is always present, whether the target has its own list endpoint, and the list filters for incremental sync (update-date parameter and its format, if any).
- [x] A dependency graph and a tier order: tier 0 = resources with no reference to another resource; tier N = only references to tiers below N. Cycles are named with the edge to break.
- [x] For `partial` rows: what is missing (no own list sync, missing typed columns, missing children such as order installments or product variations).
- [x] A short proposed issue split: groups of resources that can be built in parallel by different agents without touching the same tables.
- [x] Every fact cites its source (`olist-api` corpus path:line, or repository path:line). Nothing is guessed; an unclear contract is marked `unclear` with the question.

## Notes

- Use XERJ (`xerj code olist-api "<operationId>"`, `xerj search --prefix olistmcp-src`). Do not grep.
- The existing replica: `internal/storage/migrations/*.sql`, `internal/replica`, `internal/sync`.
- Commit as one `docs(replica): ...` change with `Refs: 0070`. No gate run needed beyond `mise run secret-scan` and the Markdown rules in AGENTS.md.

## Log

- Rebased the bookmark onto the current `dev` first, then read `PLAN.md`, `ARCH.md`, `TESTING.md`, the decisions for the area (D0063 to D0068), `internal/vocabulary`, the replica migrations and the sync.
- Extracted the 89 `GET` operations from the pinned document with `jq` plus a JSON walker (resolves `$ref` and `allOf`), and kept the raw extraction as evidence: `.agents/work/research/0070/operations.tsv` and its `README.md`. Kinds come from the route shape, not from the response model, because five documented models disagree with their operation.
- Current replica, measured: five resources with a coverage row and a list/detail sweep (`internal/replica/coverage.go:23` to `:38`), one order child table (`internal/storage/migrations/008_orders.sql:90`), fourteen reference-only tables (thirteen from `internal/storage/migrations/008_orders.sql:5`, plus `forma_pagamento` at `internal/storage/migrations/016_payables.sql:1`), and no replica table for the resources of the rest of the contract.
- Update filters: five list operations have one, in three different value layouts. Orders send `YYYY-MM-DD` (`internal/sync/orders.go:20`), contacts and products send `YYYY-MM-DD HH:MM:SS` (`internal/sync/references.go:24`, `:29`, `:36`), receivables send the same layout in `America/Sao_Paulo` (`internal/replica/financial_accounts.go:18`, `:49`). Stock has `dataAlteracao` with no documented format. `ARCH.md` "Sync" already names the five.
- Graph: 41 resources; three cycles (orders ⇄ invoices, products → products, product_categories → product_categories); 15 reference-bearing fields for orders and 10 plus a polymorphic one for invoices.
- The invoice field `origem` (`olist-api-v3/schemas/NotaFiscalOrigemModelResponse.md:19`) is one string `id` for five target types. That is the edge to break for the orders ⇄ invoices cycle, and it cannot be a D0067 relation, because D0067 needs a typed target with a proven foreign key.
- Wrote proposal **P0070-1** (one naming pass before the parity issues): the vocabulary names upstream paths, not tables, so every data issue would otherwise choose its own table name and edit the shared `internal/vocabulary/overrides.tsv` at the same time. Noted in section 4 of the document.
- XERJ hits that shaped the result: `olist-api olist-api-v3/operations/get_pedidos.md:84`, `get_contas-receber.md:168`, `get_contatos.md:116`, `get_produtos.md:84`, `get_estoque.md:24` (the update filters); `olist-api-v3/schemas/BaseNotaFiscalModel.md:77`, `:98`, `:101`, `:105` (invoice references); `olist-api-v3/schemas/ObterPedidoModelResponse.md:20`, `:177` (order to invoice, both forms); `olist-api-v3/operations/get_meios-recebimento.md:167` (the only `required` reference). Repository lookups that mattered: `internal/sync/references.go:24` (the contact update filter), `internal/replica/order_references.go:112` (`ReferenceLoaded` skips a row that already has a detail).
- `dev` moved during the work and 0063 landed (`refactor(replica): rename database identifiers to English`). Rebased onto it, then updated the "table today" column, section 2.0 and section 2.4: the five synced tables and the fourteen reference tables already carry the English names this file proposes (`internal/storage/migrations/023_english_replica_identifiers.sql:2` to `:25`). The coverage keys stay upstream values (`internal/replica/coverage.go:23`). The only naming question left is the child tables, and P0070-1 says so.
- Checks: `mise run secret-scan` passed (no leaks). Every Markdown table in the page has the same column count in all its rows. The gate and the integration suite were not run: the change is Markdown only, and `TESTING.md` needs them for code.

## Follow-ups

- `docs/olist-api.md` should record two contract gaps this inventory found, because a later reader will look for them there: two list operations documented with a single-record model (`get_contas-pagar.md`, `get_ordem-servico.md`), and fifteen operations with no response schema at all. That page is outside this issue's `touches`.
- The vocabulary has no resource row for `ecommerce`, and no table names for any child collection. P0070-1 asks for one pass that settles both.
- The contract states no boundary rule for any update filter (inclusive or exclusive, and in which time zone for orders, contacts, products and stock). A live check on the pilot account settles it; it was not authorized for this issue, so the document marks the stock format `unclear` and question 3 open.
- `ARCH.md` "Replica" names the old Portuguese tables as examples. The coordinator owns that file; 0063 and this inventory both point at a refresh after the merge.

## Result

`docs/replica-parity.md`: the full parity map. It has the 89-row operation table (operation ID, path, kind, table today, proposed table, status with the reason for `exclude`), the 41-resource registry with today's tables and proposed English tables, a 94-row reference table (field, target, whether the field is required, whether the target has a list endpoint, corpus line), the incremental-sync filters with the exact value layout the Gateway sends, the gaps of every `partial` row, the edge list, six tiers, the three cycles with the edge to break in each, a fifteen-group issue split that names its table ownership and its dependencies, and ten open questions.

How to use it: read section 2.1 to choose a resource, section 2.2 to know what it needs, section 3.2 for the build order, section 4 for who can work next to whom. Section 1 is the audit list: one row per documented `GET`, so a later change can be checked against it.

Known gaps: the response shape of the fifteen operations marked `†` is unverified (no live call was made); the boundary rule of the update filters is undocumented; four reference fields name something the API cannot read and are marked `unclear`; the table names of child collections are proposals, not vocabulary rows (P0070-1).
