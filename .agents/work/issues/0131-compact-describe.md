# 0131: Compact describe with a relation map

- status: done
- agent: agent-1
- branch: issue/0131-compact-describe
- depends-on: 0122, 0126 (merged)
- touches: internal/mcp/describe.go, internal/query/read_schema.go (discovery output only), MCP discovery tests, docs/mcp.md
- docs: docs/mcp.md

## Goal

Work item G of P0123-1 and D0082 item 3 (read P0123-1 "Optional total and discovery"). The report measured `describe(orders)` at 55 KB, 67% repeated include definitions. With full grants, the median root description must be at most 4 KiB. The coordinator allowed a maximum of 10 KiB after the relation dimensions from 0130 were added.

## Acceptance criteria

- [x] `describe {"entity": X}` returns the root `input_schema` with a compact include shape and `relations`: a flat map of direct relations, each with `target`, `cardinality` (`one`/`many`) and `default_limit` (1 for to-one; 10 for to-many when the caller omits `limit`, charged to the row budget; change the planner default accordingly). Fields carry `detail_only`, type, filter and sort operators, group periods and page caps (from 0122 and 0126).
- [x] `describe {"entity": X, "relation": ["items", "product"]}` returns the full selector for that path plus its direct relation map. Unknown and ungranted paths share the structured unavailable error.
- [x] Generated from the runtime descriptor. A test asserts the size bound for every entity (record the sizes in the log) and that every advertised relation is accepted by `read`.
- [x] Expose the relation dimensions from 0130 in compact describe and verify the combined line.
- [x] Gate and full integration pass on `dev` with 0132 and 0130.

## Log

- XERJ located the discovery code, predicate metadata, planner, and result wrapper: `olistmcp-src internal/query/read_schema.go:54`, `internal/query/arguments.go:17`, `internal/query/plan.go:66`, `internal/query/extent.go:234`, `internal/query/read_model.go:230`, and `internal/mcp/result.go:17` (base `b43a95e9`). The read model provides all field and relation choices.
- `internal/query/plan.go` and `internal/query/typed_request.go` share the row defaults. The MCP reader interface carries the response with its separate relation map. The integration tests that inspected recursive include definitions now follow the relation map. The parity fixture explicitly records completed details. The Gateway pool has one connection in that test so the sync worker cannot change the fixture.
- The wire size check measures one `structuredContent` object. The MCP result also carries the JSON text copy. Fields with the same type and detail requirements share one enum, and group and sum arguments refer to those choices.
- The merge suite found one stale schema reader in `TestBusinessFieldMigration`. XERJ references for `DescribeRead`, `describe`, and the test helpers found the migration reader (`olistmcp-src tests/integration/business_fields_test.go:187`, base `9f6582a0`) and the MCP discovery, parity, grant, shipment, and document tests. The migration test now reads `input_schema` and checks every field name in each predicate branch. This checks operators and date formats before and after migration. The document tests use the tool schema and keep the same assertions.
- Rebased onto `8b9fd010` after 0132 and 0130. Compact describe uses the existing dimension resolver for path discovery. `group_by` refers to the path enums in `where`. The path metadata gives the field type, label, business key field, and single-account restriction. The predicate and grouping schemas give operators, formats, and periods. Four roots exceeded 8 KiB, so the per-description test uses the approved 10 KiB bound.

### Description sizes

Measured in bytes for the 36 root entities with full read grants on the six fictional accounts. The median is 3,327.5 bytes. The maximum is 10,102 bytes.

| Entity | Bytes |
| --- | ---: |
| `bank_accounts` | 1782 |
| `bank_statements` | 3752 |
| `brands` | 1744 |
| `cash_entries` | 5063 |
| `company_details` | 2105 |
| `contact_types` | 1860 |
| `contacts` | 5716 |
| `crm_stages` | 1828 |
| `crm_subjects` | 5020 |
| `deposits` | 1732 |
| `financial_accounts` | 1830 |
| `intermediaries` | 1833 |
| `invoices` | 8744 |
| `orders` | 7155 |
| `payables` | 5371 |
| `payment_methods` | 2538 |
| `payment_types` | 1812 |
| `picking_orders` | 8655 |
| `price_lists` | 3125 |
| `product_categories` | 7102 |
| `products` | 8500 |
| `purchase_orders` | 10102 |
| `quote_templates` | 4955 |
| `quotes` | 5947 |
| `receivables` | 5400 |
| `receiving_methods` | 1816 |
| `revenue_expense_categories` | 1772 |
| `sellers` | 2849 |
| `service_orders` | 6287 |
| `services` | 2261 |
| `shipments` | 3713 |
| `shipping_methods` | 3530 |
| `stock_items` | 5834 |
| `tag_groups` | 1734 |
| `tags` | 2739 |
| `users` | 1849 |

## Result

`describe` returns `input_schema`, the direct `relations` map, and `dimensions` when the selected root or include has available dimension paths. To-one includes default to 1 row. Collections default to 10 rows, with lookahead charged to the row budget. Tests compile the advertised relations and use the discovery results to execute parity reads against PostgreSQL.

`mise run gate` and the full `mise run integration` passed on base `8b9fd010`. The integration suite used a dedicated PostgreSQL container. Focused race tests also passed for migration, dimension discovery, and read parity.
