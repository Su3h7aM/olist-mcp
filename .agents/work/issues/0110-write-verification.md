# 0110: Every MCP write verified end to end in the sandbox

- status: in-progress
- agent: agent-3
- branch: issue/0110-write-verification
- depends-on: 0099, 0101
- touches: internal/olistfake, cmd/olist-fake, scripts/sandbox*, docs/sandbox.md, internal/writes and internal/mcp only for defects that the check proves, tests
- docs: docs/sandbox.md, docs/status.md (validation table)

## Goal

Developer, 2026-11-30: every read and write of the MCP validated in the isolated sandbox; the developer then repeats only validated steps on the real account. The first combined run (0101 + 0099) verified 64 of 143 writes. Remaining: 42 unchanged snapshots (the fake records some state transitions without applying them, or the Gateway read-back misses the change), 15 HTTP 404s (invoice links, invoice XML, shipping labels: no payload in the copy), 21 missing read-back targets (resources that 0102 to 0107 add to the replica), 1 `data_not_ready` (fixed by 0100).

## Acceptance criteria

- [ ] For each of the 42 unchanged snapshots: find whether the fake or the Gateway is wrong. Fake: apply the contract's effect (status change, stock post or reversal, markers, account posting) as data-driven behavior. Gateway: fix the read-back or refresh defect in its own package with a test.
- [x] The 15 documents: the fake serves fictional payloads for seeded IDs, as D0075 does for invoice proofs; extend D0075 in the issue log if you need a new form.
- [ ] After 0102 to 0107 land on `dev` (rebase when they do), the 21 read-back targets verify.
- [ ] `mise run sandbox-check` on the final line: 143 of 143 writes `ok` and every read entity `ok`, or each remaining failure listed with a cause that is outside our code (for example a contract operation that cannot have an observable effect), accepted by the coordinator.
- [ ] `docs/status.md` gets a validation table: tool, operation, result, date, and the manual step for the real account (the developer runs those).
- [ ] `mise run gate` green; `mise run integration` green if Go code outside `internal/olistfake` and `cmd/olist-fake` changed.

## Notes

- You built the sandbox in 0101; reuse it. Never point it at the real Olist. Copied data stays under the ignored state directory.
- Parity groups 0102 to 0107 land on `dev` during your work. Rebase when `dev` moves.


## Log

- The pinned contract documents JSON shapes for the invoice link and XML and the two shipping label reads (`olist-api` `olist-api-v3/operations/get_notas-idNota-link.md:1`, `get_notas-idNota-xml.md:1`, `get_expedicao-idAgrupamento-etiquetas.md:1`, and `get_expedicao-idAgrupamento-expedicao-idExpedicao-etiquetas.md:1`, SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The fake extends D0075 to these four reads. It uses reserved `example.invalid` URLs and fixed XML. Unknown owners return 404.
- Baseline on `400b7116` plus 0099 `e7baad72` passed all 30 reads and verified 64 of 143 writes. The other 79 results were 38 unchanged snapshots, 21 with no read-back target, 15 HTTP 404 responses, four read-back `not_found` results, and one `data_not_ready`. The 404s came from write routes for stock, bank movements, CRM children, a shipment child, picking, product costs, and product price lists. The document GETs are a separate gap.
- The checker kept the parent read ID when a write returned a child ID. It also selects a valid product for the stock write and checks reversals after the corresponding posts. The first run with these changes verified 70 writes. The run with product collection effects and service-order response fields verified 75 of 143 writes and all 30 reads.
- A temporary combined build reported safe refresh causes. Product detail rejected tag rows with invalid IDs. The pinned `TagProdutoModelResponse` uses `id` while `BaseTagProdutoRequestModel` uses `idTag`. Receivable refresh rejected the `marcadores` field in detail. The checker still verifies markers through the separate route. The quote conversion had SQLSTATE `22P02`. The fake now builds an order from typed quote fields instead of copying the quote into the order response.
- `olist-api` `olist-api-v3/operations/post_produtos-custos.md:1` and `post_produtos-idProduto-variacoes-custos.md:1` define the two batch cost writes. Cost updates keep other history rows and return the changed IDs. `olistmcp-src` `internal/replica/registry_e.go:274` verifies the tag identity needed during a product refresh.
- `olist-api` `olist-api-v3/operations/post_extratos-bancarios.md:1` and `schemas/MovimentacaoExtratoBancarioResponseModel.md:1` define an uploaded statement and movement status. Each fictional import creates one pending movement. Reconciliation changes the statement and creates or reverses its cash entry when the route requires that effect. `olistmcp-src` `internal/replica/registry_m.go:177` stores the children from the statement detail.
- Order stock posting and reversal update the product and its deposit. Posting accounts creates a fake payable or receivable from the source; reversal removes the entry created by that post. The fake derives quantities and money from the source fields. See the pinned `olist-api` `olist-api-v3/operations/post_pedidos-idPedido-lancar-estoque.md:1`, `post_pedidos-idPedido-lancar-contas.md:1`, and `post_notas-idNota-estornar-estoque.md:1`. Unit tests verify the fake effects. These routes still need replica evidence in the full check.
- Rebased onto `dev` at `28d0bd03`, which includes 0099, and removed the temporary combined line. The sandbox verified 105 of 143 writes and all 30 reads. Fixes for reversed CRM path arguments and nested cost snapshots passed through MCP. Shipment writes reached the fake and succeeded. Their replica read-back still needs 0103.
- XML cancellation changed the fake invoice but left the replica unchanged. Its documented response contains the invoice number and series. The Gateway now filters `GET /notas` by number, requires a unique match by series on a complete page, and reads the invoice detail by ID. See `olist-api` `olist-api-v3/operations/post_notas-xml-cancelar.md:1`, `get_notas.md:37` and `schemas/BaseNotaFiscalModel.md:1` (contract SHA-256 above). Focused race tests passed for the fake, checker, and write service.
- A complete child page confirmed CRM annotation deletion, but the shared scan rule required two absences before hiding the row. A successful DELETE with an absent ID on a complete parent page now records a tombstone in the same transaction. See `olistmcp-src` `internal/replica/child_collection.go:44` and `internal/replica/registry_o.go:73` (`28d0bd03`). The next sandbox run verified XML cancellation, CRM annotation deletion and price-list exception deletion. It verified 108 writes and all 30 reads. The remaining 35 results include parity targets on open issue lines.
- The coordinator accepted four transport-only checks on 2026-11-30. Order production has no documented production order GET. Service conversion returns 204 and gives no resulting product ID or relation. Purchase-order and service-order account posting give no source filter or resulting account ID. The checker requires one upstream attempt, a success after contract validation, and an idempotent replay. Orders and sales invoices keep a receivable replica check using `idVenda` and `idNota` from `olist-api` `olist-api-v3/operations/get_contas-receber.md:127` (contract SHA-256 above).
- The coordinator also accepted transport proof for service-order stock posting. The contract accepts part IDs in service-order create and update, exposes only the total cost of parts in service-order detail, and requires a product ID for stock reads. The fake keeps the write-only parts. The checker separately reads the known part through `GET /estoque/{idProduto}` and verifies the stock decrease. See `olist-api` `olist-api-v3/schemas/OrdemServicoAssistenciaTecnicaRequestModel.md:1` and `operations/get_ordem-servico-idOrdemServico.md:37` (contract SHA-256 above).
- The next run verified 118 of 143 write tools and all 30 read entities. It verified order and invoice account postings and reversals through MCP receivables, plus variant-cost deletion. All other failed write rows require parity targets. The separate service-order stock row ran against a fake built before it kept the part list. Rebuild the fake and checker together before counting that row.
