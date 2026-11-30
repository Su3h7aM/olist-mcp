# 0120: Sandbox check on dev before V1: classify and fix the last failures

- status: done
- agent: agent-1
- branch: issue/0120-sandbox-v1
- depends-on: none
- touches: cmd/olist-fake (or wherever the fake and checker live), scripts/sandbox-*, internal/* only for a confirmed product defect, tests, docs/sandbox.md, docs/status.md
- docs: docs/sandbox.md, docs/status.md

## Goal

The full sandbox run on `dev` 029b0c9f (all V1 lines merged) gave 169 ok and 11 fail. Log: /home/su3h7am/Projects/olist-mcp/.agents/scratch/coordinator/sandbox-v1/run.log. Classify each failure as a product defect (Gateway, replica, MCP) or a sandbox artifact (fake, seed, checker), fix it at the source, and get a green sandbox run.

Failures:
1. Stock: `read/stock_items` answers `data_not_ready`; six stock writes (`create_purchase_order_stock_entries`, `create_service_order_stock_entries` plus its `stock_effect` row, `post_order_stock`, `create_invoice_stock_entries`, `reverse_invoice_stock`, `reverse_order_stock`) fail with "invalid stock response for the fictional part". Stock (0102) was merged today, so the pilot dump probably has no stock rows yet and the fake has no stock to serve. Check whether the fake answers stock from the seed in the new shape, whether the sandbox Gateway syncs stock from the fake, and whether the read answers once the stock list completes.
2. Brands: `create_brand` and `update_brand`: the write succeeds, the read answers `data_not_ready`.
3. `delete_service`: MCP transport failed or timed out.

## Acceptance criteria

- [x] Each failure classified with evidence in the issue log.
- [x] Product defects fixed with a test; sandbox artifacts fixed in the fake, seed or checker (never by skipping a check or weakening it).
- [x] A full sandbox run (`sandbox-reset` or `sandbox-up`, then `sandbox-check`) with 0 fail, its summary in the log and in `docs/status.md`.
- [x] Gate passes.

## Log

| Failed checks | Classification and evidence | Fix |
| --- | --- | --- |
| `read/stock_items` | Sandbox seed. The copy had 3,227 active stock positions and only four detail observations. The repeat returned `data_not_ready` after three fake detail responses with HTTP 200. A fictional fixture reproduced the invalid detail body. Projecting the stock list row into the detail schema dropped `idProduto` and `sku` without adding `id` or `codigo`. The inverse projection dropped the identity from a detail-only row. | Map the identity and code for both response shapes when the copy has only one observation. The focused HTTP test covers both directions. |
| `create_purchase_order_stock_entries`, `create_service_order_stock_entries`, `create_service_order_stock_entries/stock_effect`, `post_order_stock`, `create_invoice_stock_entries`, `reverse_invoice_stock`, `reverse_order_stock` | Sandbox seed. The six writes use the same stock detail route to check the starting balance. A response with HTTP 200 and no `id` fails that check before the write. The service-order effect then cannot run. | The stock detail fix restores all six writes and the separate service-order stock effect. |
| `create_brand`, `update_brand` | Sandbox timing. The writes use a filtered read-back, which cannot publish a complete list. The checker uses a list with an ID predicate because brands have no detail route. That read needs fresh list coverage. The copy had budget overrides below the sandbox default for both quotas, and the fake did not report a limit. The original run did not keep a coverage snapshot, so the exact age at the two failures is unconfirmed. `create_brand` passed in the unchanged repeat with fresh copied coverage. Both operations passed after the fix, and the fake recorded two successful read-backs. | Clear the copied overrides and report the fake's fixed limit. Keep the list freshness check. |
| `delete_service` | Sandbox timing. This was the last row in the original run. After 314 seconds, the unchanged repeat had only reached `create_purchase_order_entries`, so it was stopped before reset. The original transport error did not identify the expired deadline. The exact cause remains unconfirmed from that log. The fixed run finished in 105 seconds. The fake recorded one successful service delete with HTTP 204, and the checker verified the replica and MCP read-back. | Use the sandbox budget and report whether the checker deadline, request timeout, or transport failed. Report whether the error occurred during tool discovery or the write call. |

XERJ references checked against base `029b0c9f` were `olistmcp-src internal/replica/registry_h.go:1`, `internal/writes/refresh.go:67`, `internal/query/extent.go:18`, `internal/storage/accounts.go:70`, and `internal/ratelimit/observe.go:29`. The stock response shapes came from `olist-api olist-api-v3/schemas/ListagemEstoqueItemResponseModel.md:1` and `olist-api-v3/schemas/ObterEstoqueProdutoModelResponse.md:1`. The brand filter and delete status came from `olist-api-v3/operations/get_marcas.md:1` and `olist-api-v3/operations/delete_servicos-idServico.md:33`. The contract pin is SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`.

## Result

`mise run sandbox-reset` followed by `mise run sandbox-check` gave 180 ok and 0 fail. This covers 36 read entities, 143 write tools, and one separate stock effect. The Gateway then published stock list coverage for 3,228 positions from the fake. A separate MCP list probe returned one row from that observation. The sandbox was removed after the probe.

`mise run gate` passed. The focused race tests `TestStockSync`, `TestProductCatalogueSync`, `TestGatewayMCPWrites`, and `TestMCPContractMutationSchemaAndReadBack` passed on a disposable PostgreSQL container.
