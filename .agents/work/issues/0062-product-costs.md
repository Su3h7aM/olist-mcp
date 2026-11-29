# 0062: Ingest product cost history and variations

- status: open
- agent: -
- branch: issue/0062-product-costs
- depends-on: 0060
- touches: internal/sync, internal/replica, internal/storage/migrations, internal/vocabulary (relation names), tests
- docs: ARCH.md (replica), docs/olist-api.md (facts and sources)

## Goal

An agent must answer "how did this product's cost move over a year" from the replica. The upstream documents it: `GET /produtos/{idProduto}/custos` with `dataInicial` and `dataFinal`, and the same per variation; each row carries `data`, `custoMedio`, `precoCusto`, `saldoAnterior`, `saldoAtual`, `precoVenda`, `impostosRecuperaveis`. The product detail also embeds a partial `custos[]` ("histórico dos últimos custos"), which is not a substitute for the windowed endpoint.

Today the replica materializes only the current sale price as a generated column (`internal/storage/migrations/011_agent_reference_fields.sql:9`). No cost row, no variation, no variation cost exists, so long-range questions cannot be answered and the demand planner has nothing to load.

## Acceptance criteria

- [ ] Tables `product_costs`, `product_variations`, `variation_costs` in the `replica` schema, with the documented fields, money as `numeric`, dates as `date`, the standard bookkeeping columns of `internal/replica/README.md`, and `UNIQUE (account_id, olist_id)` where Olist gives an ID.
- [ ] Variations are children of products and variation costs are children of the variation; a cost row of a product is not shared with a variation.
- [ ] Indexes on the keys the queries use: `(account_id, product_id, date DESC)` and the variation equivalent.
- [ ] Sync loads the windowed endpoint, not the embedded array, in overlapping windows for incremental updates; an upsert is idempotent; a cost row removed upstream is tombstoned only after the two-scan rule of the replica conventions.
- [ ] Vocabulary and descriptor expose the relations as `product.costs`, `product.variations`, `variation.costs`, with English field names per D0063.
- [ ] Integration tests against the fake Olist: a one-year window, a later correction of an existing row, and a removed row.
- [ ] A query of one year of one product's costs returns in one call from the replica, with zero upstream calls, and the test asserts the call count.

## Notes

- Verify the endpoint's paging and date format in `.refs/olist-api-v3/swagger.json` before writing the loader; record the facts in `docs/olist-api.md` with the source.
- Do not fetch the embedded `custos[]` as the source of truth: it is partial by definition.

## Log

## Follow-ups

## Result
