# 0118: Write verification part 2 (the last 25 writes)

- status: in-progress
- agent: agent-6
- branch: issue/0118-write-verification-part2
- depends-on: 0110 (part 1, merged), 0104 (merged), 0107, 0102, 0103, 0105, 0106 (land during this issue)
- touches: internal/olistfake, cmd/olist-fake, scripts/sandbox*, docs/sandbox.md, docs/status.md (validation rows), internal/writes and internal/mcp only for defects the check proves, tests
- docs: docs/status.md, docs/sandbox.md

## Goal

0110 part 1 verified 118 of 143 writes in the sandbox. The 25 rows in `docs/status.md` marked `fail` wait on replica groups: price lists (0104, merged), picking (0107, merging now), stock (0102), shipments and groupings (0103), quotes (0105), purchase orders (0106). Finish them as each group lands, so that on go-live every write is `ok` or an accepted transport-only row.

## Acceptance criteria

- [ ] Now: `create_price_list` and, after 0107 lands, `update_picking_status` verify `ok` in `mise run sandbox-check`.
- [x] Now, without waiting: the fake Olist applies the contract effect of every remaining write (stock post and reversal for orders and invoices, product stock update, grouping create, sources, shipment and completion, one-step shipping, quote create, update, status, markers and delete, purchase order create, update, status, markers and stock entries), as data-driven behavior from the contract, with unit tests in internal/olistfake.
- [ ] As each group lands on `dev` (rebase then): its rows verify `ok`, or each remaining row has a cause outside our code that the coordinator accepts (transport-only rule of 0110: one call with the contract body, a replay with the same key makes no call).
- [ ] `docs/status.md`: each row has result, date and the manual step for the real account.
- [ ] `mise run gate` green; focused integration tests only (rule: /home/su3h7am/Projects/olist-mcp/.agents/scratch/briefs/rule-integration.md).

## Notes

- Never point the sandbox at the real Olist. The sandbox pod is shared: start it, run, and stop it; do not leave it running for hours.
- Report progress to the coordinator after the first two rows and the fake effects (a short message), then continue as groups land.

## Log

- A fictional database dump let `mise run sandbox-check` use the existing reset path without access to the pilot. `create_price_list` passed through MCP and the replica on `b5dd18e9`. `update_picking_status` reached the fake and still lacked an MCP read target on that base.
- The fake preserves quote and purchase-order response types, totals and list identities. It publishes shipment updates through the grouping detail and emits stock list rows and movement logs in their GET shapes. The pinned `olist-api` sources are `olist-api-v3/operations/post_listas-precos.md:1`, `put_separacao-idSeparacao-situacao.md:1`, `put_expedicao-idAgrupamento-expedicao-idExpedicao.md:1`, `post_expedicao-idAgrupamento-concluir.md:1`, `post_notas-idNota-estornar-estoque.md:1`, `post_estoque-idProduto.md:1`, `post_orcamentos.md:1` and `post_ordem-compra.md:1`, with schemas `ItemOrcamentoRequestModel.md:1`, `ObterOrdemCompraModelResponse.md:1`, `LogMovimentacaoEstoqueResponseModel.md:1` and `OneStepShippingItemModel.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). `olistmcp-src` `internal/replica/registry_j.go:58` (`e7ad3cac`) supplies the price-list read and its exception store.
- Fake and checker race tests passed with the pinned contract. The base gate passed. The focused PostgreSQL run passed `^(TestPriceListSync|TestPriceListExceptionReplacement|TestGatewayMCPWrites|TestMCPContractMutationSchemaAndReadBack|TestMirrorQuoteCreateAndDelete)$`.
