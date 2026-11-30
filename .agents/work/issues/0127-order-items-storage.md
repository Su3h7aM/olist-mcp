# 0127: Order items: collection observation and line total

- status: done
- agent: agent-2
- branch: issue/0127-order-items-storage
- depends-on: 0124 (merged)
- touches: internal/replica/orders.go and the order-item registry entry, internal/storage/migrations (054 and next, yours only), replica and sync tests, docs/replica-parity.md
- docs: docs/replica-parity.md

## Goal

Storage part of work item F of P0123-1, accepted as D0083 (read P0123-1 "Dimensions and multiempresa", the `order_items` paragraph). The query root comes later (after the dimension and admission issues). Here: make order items provably complete per order and give each line a total.

## Acceptance criteria

- [x] The order `items` collection has its own observation (D0079 pattern, as other owned collections): set with item replacement in the same transaction only by a response that carries the `itens` array; an explicit `[]` proves zero items; absent or null gives no proof; a changed or tombstoned parent invalidates it.
- [x] Backfill for existing orders: set the marker from a stored array only; queue the remaining orders for detail work.
- [x] `line_total = quantity * unit_price` as a shared `numeric` expression or generated column, BRL money, null when an operand is null, no early rounding. Gross value (the contract gives discount only at order level: `olist-api` `schemas/ItemPedidoResponseModel.md`, `schemas/ObterPedidoModelResponse.md`).
- [x] Tests: empty and missing arrays, replacement, parent tombstone, two accounts with the same Olist IDs. Focused integration and gate green.

## Notes

- Do not add the `order_items` MCP root or `internal/query` changes (agent-1 owns internal/query now).

## Log

- Sales order details supply `itens` and order-level `valorDesconto`. Item rows supply `quantidade` and `valorUnitario`. See `olist-api olist-api-v3/schemas/ObterPedidoModelResponse.md:68` and `:127` and `olist-api olist-api-v3/schemas/ItemPedidoResponseModel.md:18` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- The order store keeps its ordinal replacement and records the observation through `markCollectionObserved`. The registered collection lets sweep reconciliation clear the proof when it tombstones the parent. See `olistmcp-src internal/replica/orders.go:146`, `internal/replica/child_collection.go:1`, `internal/replica/registry.go:428`, and `internal/replica/scan.go:75` (`80d161a5`).
- Migration 054 follows the stored-array rule in `olistmcp-src internal/storage/migrations/051_purchase_order_collection_observations.sql:1` (`80d161a5`). A separate `items_pending` flag gives old orders with no current proof one check in the existing detail worker. The worker uses the existing date order and index. The parent mirror uses `detail_pending` to admit stored details, as `TestBusinessFieldMigration` confirmed. See `olistmcp-src internal/sync/detail.go:229` and `internal/query/orders.go:32` (`cba65a3a`).

## Result

Migration 054 records the item observation on each order and adds an exact `numeric` `line_total` in BRL. A current stored array seeds legacy proof. The existing detail worker checks other live orders once. Changes and tombstones end the previous proof. An array, including an empty one, replaces item rows and records new proof in the same transaction.

Ten focused PostgreSQL integration tests passed with `-race`. The checks covered item storage, migration, sync, tombstones, query and mirror parity, and the pending-detail index. `mise run gate` passed on `cba65a3a`.

## Follow-ups

- Add the `order_items` MCP root after the dimension and admission work in P0123-1.
