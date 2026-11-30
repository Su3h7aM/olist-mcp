# 0123: Design: dates, sort, period groups, dimensions and range coverage

- status: done
- agent: agent-2
- branch: issue/0123-query-surface-design
- depends-on: none
- touches: .agents/PROPOSALS.md, .agents/PROPOSALS-INDEX.md, this issue file (design only, no code)
- docs: -

## Goal

Write one proposal (P0123-1) that the coordinator can accept and split into implementation issues. Decision D0082 (text in the brief) sets the direction: items 4, 5 and 6. Inputs: `.agents/scratch/report-review/` (report, two reviews, comparison), and the developer request for range coverage: "list reads answer from the replica per covered date range (newest range first, date-windowed list sweeps with tombstones inside the window, coverage per range, read gate by range). Olist lists have dataInicial/dataFinal and orderBy."

## The proposal must cover

1. **Predicates:** which date, status and key fields become filterable per root entity (with `gte`/`lte`/`eq`/`in`), the index migration, and the typed `orders.created_at` (today text). Include product `sku` and contact `tax_id`.
2. **Range coverage:** how a read with a date range answers when that range is fully loaded, before the whole resource is loaded. Coverage unit (per account, resource, date field and window), how list sweeps by window keep tombstones correct inside the window, how detail-only fields fit (D0064, D0074, D0078), and what a read without a date range does. Check the Olist list date parameters per resource in the `olist-api` corpus; say which resources have no date parameter.
3. **Sort:** `order_by` on typed dates (and other fields if needed), descending, immutable ID as tie-breaker, cursor format change (refines D0064 paging).
4. **Groups:** `day`/`week`/`month` truncation with the business time zone, group limit and group paging.
5. **Dimensions:** group and filter through a to-one relation (seller, customer, category). Order items as a root entity, and its line total from the contract.
6. **Multiempresa (D0082 item 6):** accounts share contacts and products, each with its own Olist ID. A multi-account read filters and groups by `sku` and `tax_id`, never an Olist ID. State the rule for each dimension (seller has only ID and name), how a relation key resolves per account, and the personal-data rule for returning `tax_id`.
7. **`total` on request and the compact `describe`** (D0082 items 1 and 3): their shape.
8. **Split:** a list of implementation issues with order, dependencies, `touches:` and size, so two or three agents can work in parallel with small overlap.

## Acceptance criteria

- [x] P0123-1 in `.agents/PROPOSALS.md` and its line under `## Open` in `.agents/PROPOSALS-INDEX.md`, checked against `ARCH.md`, D0050, D0063 to D0067, D0074, D0078.
- [x] Every upstream claim cites the `olist-api` corpus path; every code claim cites file:line.
- [x] No code change. Gate green.


## Log

- 2026-11-30. Read the pilot report, both code reviews and their comparison. Checked P0123-1 against `ARCH.md`, D0050, D0063 to D0067, D0072, D0074, D0077 to D0079 and the supplied D0082. The proposal keeps `data_not_ready` for a gap and the account-scoped replica model.
- XERJ code anchors at `8ab0dd33`. `olistmcp-src internal/replica/scan.go:45`, `internal/replica/registry.go:260`, `internal/replica/registry.go:330`, `internal/sync/cycle.go:363`, `internal/query/extent.go:112`, and `internal/query/read_schema.go:85`. Read each in the issue workspace.
- XERJ contract anchors at SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`. `olist-api operations/get_pedidos.md:64`, `operations/get_notas.md:61`, `operations/get_contatos.md:105`, `operations/get_produtos.md:69`, `operations/get_vendedores.md:1`, `operations/get_categorias-todas.md:1`, and `schemas/ItemPedidoResponseModel.md:18`. Verified the pinned original and the split corpus files. P0123-1 has the full route matrix. The contract gives invoice creation filters and an issue date in the result. The equivalence of those dates is unconfirmed.
- `mise run gate` passed. Five focused PostgreSQL integration tests passed with a disposable database: `TestOrderSweepReconciliation`, `TestTypedMCPRead`, `TestTypedMCPListObservations`, `TestMCPCompactDiscovery`, and `TestFirstLoadListOnlyReadAnswers`.

## Result

P0123-1 is open for the coordinator. It covers typed business fields, list-window coverage and deletion, date and group paging, to-one dimensions, order-item gross totals, multiempresa identity, optional totals and compact discovery. Its implementation table gives dependencies, file scope and acceptance checks for each slice. The change contains documentation only.

## Follow-ups

- The coordinator decides P0123-1, records the approved design, and assigns implementation issues.
- D0063 requires authorized checks of the list parameters before an implementation enables coverage for any date field. The pinned contract does not establish stable ties, boundary behavior, or equivalence between invoice creation and issue dates. The proposal keeps whole-list proof for those gaps.
