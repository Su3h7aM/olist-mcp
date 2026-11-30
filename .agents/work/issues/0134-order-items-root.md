# 0134: order_items as an MCP root entity

- status: done
- agent: agent-2
- branch: issue/0134-order-items-root
- depends-on: 0127, 0130, 0132 (merged)
- touches: internal/query (root registration, extent through the parent), internal/replica (order-item registry entry, read-surface data only), query and MCP integration tests, docs/mcp.md
- docs: docs/mcp.md

## Goal

The last part of work item F of P0123-1 (D0083). Read the P0123-1 `order_items` paragraph and the report example "top five products in October". 0127 stored the items observation and `line_total`; 0130 added relation-path dimensions; 0132 added range admission.

## Acceptance criteria

- [x] `order_items` is a list-only MCP root, authorized through the parent Orders list capability and its fixed filters.
- [x] The row plan starts from the authorized candidate orders (including a proved date window on `order.created_at` from 0132), requires the `items` observation for every candidate order, and joins their item rows. A missing observation wakes detail work and returns `data_not_ready` naming the path.
- [x] Fields `quantity`, `unit_price` (money), `line_total` (money), and paths `order.created_at`, `order.status`, `order.seller.*`, `order.customer.*`, `product.sku`, `product.id` for `where`, `group_by` and metric sort (0126). Groups per account (D0083: no combined scope).
- [x] The report example works in one call: `{"entity":"order_items","where":[order.created_at gte/lte October],"group_by":["product.sku"],"sum":["quantity","line_total"],"order_by":[{"metric":"sum","field":"quantity","direction":"desc"}],"limit":5}`.
- [x] Tests: empty and missing item arrays, out-of-range parents, fixed filters on orders, ranks across two accounts with the same SKU and different IDs. Gate and focused integration green.

## Log

- Used the registered collection observation and typed values. The read plan takes its list permission and fixed filters from Orders. It applies the parent proof and checks `items` before it joins any child rows. The result cursor uses account, parent order ID and item position.
- A collection gap needs a small change in `internal/sync`, `internal/gateway` and `internal/mcp`. The existing list demand checks detail readiness, which can be true when the detail did not carry the array. The collection demand marks an eligible parent pending and wakes its existing detail job. A recent detail without an array keeps the usual refresh interval under D0079.
- XERJ sources used: `olistmcp-agents PROPOSALS.md:710`, `olistmcp-src internal/query/extent.go:18`, `internal/query/read_model.go:91`, `internal/query/typed_request.go:112`, `internal/replica/registry.go:332`, `internal/replica/orders.go:202`, `internal/replica/window.go:62`, `internal/sync/cycle.go:163` and `internal/sync/demand.go:36` (base `8b9fd010f7a4`). `olist-api olist-api-v3/schemas/ItemPedidoResponseModel.md:18` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`) defines quantity and unit price.

## Result

Use `describe` with `{"entity":"order_items"}` to see the list and aggregate schema. The October report in `docs/mcp.md` groups by SKU per account and ranks the groups by summed quantity. Item lists can use the parent order date for filtering and sorting. A missing item array returns `data_not_ready` with `relation items` in the message.

`mise run gate` passed on `dev` base `04902c2a116d`. The focused race run passed in 66.174 s on a disposable PostgreSQL container. Its `-run` expression was `^(TestMCP(OrderItemsRoot|ReadWindowAdmission|RelationDimensions|ProductDimensions|CompactDiscovery|ReadParity|ReadRelationIndexes|DatePages|GroupPagesAndTotals|GroupInstantAndLongKey)|TestGatewayMCP|TestOrderItemObservation(Migration|s)|TestTypedMCPRead)$`.
