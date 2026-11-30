# 0130: Dimensions through to-one relations and multiempresa keys

- status: in-progress
- agent: agent-2
- branch: issue/0130-dimensions-multiempresa
- depends-on: 0124, 0126 (merged)
- touches: internal/query (field references, plan, compile, extent proof for relation paths, descriptor metadata), query and MCP integration tests, docs/mcp.md. Not internal/mcp/describe.go (agent-1 owns it in 0131; expose path metadata through the descriptor and agent-1 renders it).
- docs: docs/mcp.md

## Goal

Work item E of P0123-1, accepted as D0083 (read P0123-1 "Dimensions and multiempresa" and D0082 item 6, D0083 items 1 to 3). Agents group and filter by seller, customer, category and product through declared to-one relation paths, and across accounts by business keys.

## Acceptance criteria

- [ ] `where` and `group_by` accept reviewed dot-separated to-one paths from the descriptor, for example `seller.id`, `seller.tax_id`, `customer.id`, `customer.tax_id`, `category.id`, `product.sku`. Each hop is a declared relation (FK, same-account trigger, index, target grant, fixed filters, observation). `group_by` works without `include`. Fail closed if a hop cannot be proved.
- [ ] Group results for an ID path carry `{id, label}` (seller name, category path); the label is not part of the identity.
- [ ] Multi-account reads: filter and group only by business keys (`product.sku`, `customer.tax_id`, seller CPF from 0124). An Olist ID path with several accounts is rejected with `invalid_arguments` that names the business key to use. A key is resolved per account; never one account's Olist ID in another account. Groups stay per account (D0083 item 3: no combined scope).
- [ ] `tax_id` and seller CPF are returned as stored (D0083 item 1: no redaction or opaque identifier).
- [ ] An absent optional reference is a null group; a pending or unresolved target is not counted as null (data_not_ready path from 0122 names it).
- [ ] Tests: same Olist IDs in two accounts, the same business key with different IDs, duplicate and missing keys, label grouping, fixed filters, denied module for the target. Gate and focused integration green.

## Log

- The category tree supplies the parent structure and names. Migration 057 and the category list store keep a typed path for group labels. The existing `full_path` can come from embedded product data. The new column preserves that value. Existing categories gain a group label when the next category tree loads. Sources: `internal/replica/registry_b.go:30` and `internal/replica/catalogue_b.go:165` (`b43a95e9`), `olist-api olist-api-v3/schemas/ListarArvoreCategoriasModelResponse.md:1` (same contract SHA-256).
