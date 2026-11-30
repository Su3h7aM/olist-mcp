# 0115: Compact MCP tool schemas

- status: in-progress
- agent: agent-6
- branch: issue/0115-compact-read-schema
- depends-on: 0099, 0100
- touches: internal/mcp, internal/query (schema generation only), internal/writes (schema generation only), tests, docs/mcp.md (or the MCP doc that exists)
- docs: the MCP doc; a proposal in .agents/PROPOSALS.md (P0115-1)

## Goal

The MCP `tools/list` answer is about 150 KB on the pilot (read schema with every entity, field enum, where shape and include tree inlined as `$defs`) and grows with every parity group (0102 to 0107 add more). Every agent that connects pays it in context on each session. P0102-1 raised it. The developer goal is an MCP that agents can use well, reads and writes, by Monday.

## Step 1: proposal (short, then continue)

Measure: bytes of `tools/list` per tool, per entity, and what dominates (field enums, where operators, include trees, write bodies). Then write P0115-1 with 2 or 3 options and one recommendation. Options to consider:
- a compact `read` schema (entity enum plus generic `fields`/`where`/`include` shapes) and a discovery path for the full per-entity shape (a `describe` tool, or MCP resources per entity), with the server still validating every argument against the full typed plan (D0064, D0066 stay: typed queries, hard budgets, compiled permission proof D0065);
- deduplication of repeated `$defs` (same include shape emitted many times: `include_items_41`, `_49`, `_66`, ...);
- the same for write tools (0099: 143 mutations).
State what the client loses (schema-side validation, autocomplete) and how errors guide it (D0058: every read answers; `invalid_arguments` names the entity and the argument).
Write it, set your issue log "waiting on P0115-1", and CONTINUE with the part that every option needs (deduplication of identical `$defs`, measured before and after). The coordinator reads the proposal and answers by a message in your thread.

## Acceptance criteria

- [ ] Measurements in the issue log (before and after).
- [x] P0115-1 written with a recommendation.
- [x] Identical read schema fragments emitted once. The expanded schemas agree before and after.
- [ ] After the coordinator's answer: the chosen option implemented, with tests that every entity and every write is still reachable and validated, and an MCP integration test that an agent can discover and run a read with an include using only the compact schema plus discovery.
- [ ] `mise run gate` and integration green.

## Log

- The coordinator accepted P0115-1 option 3 (D0077).
- Baseline at `e7ad3cac`. Measured the JSON-RPC response through the HTTP handler with two fictional accounts and every catalog scope. The PostgreSQL schema came from `storage.Migrate`. A writer stub rejects any call. No upstream requests.
- The wire response uses 360,039 bytes. The read tool uses 145,133 bytes and its input schema uses 144,898 bytes. Its 264 definitions include 79,897 bytes for include shapes, 16,746 for field choices, and 16,693 for predicates (entry sizes include separators). The 143 write tool objects use 214,691 bytes. Their body schemas and `$defs` use 125,837 bytes.
- The deduplicated response uses 346,738 bytes. The read tool uses 131,832 bytes and has 232 definitions, 32 fewer than before. All read branches match the baseline after expansion of each `$ref`.
- XERJ locators used: `olistmcp-src internal/query/read_schema.go:15`, `internal/query/execute.go:40`, and `internal/mcp/tools.go:58` (index `0acc44bff393`, confirmed in `e7ad3cac`). P0102-1 was not present in the proposals index or the XERJ issue results.

Each entity has a root branch shared in the list. Its standalone bytes include all reachable definitions, so these totals overlap.

| Entity | Branch bytes | Standalone schema bytes |
|---|---:|---:|
| `orders` | 1639 | 71096 |
| `receivables` | 1208 | 16154 |
| `contacts` | 1375 | 18593 |
| `products` | 1300 | 23233 |
| `payables` | 1182 | 16017 |
| `sellers` | 758 | 9597 |
| `deposits` | 661 | 1151 |
| `invoices` | 3621 | 52304 |
| `financial_accounts` | 714 | 1299 |
| `bank_accounts` | 721 | 1266 |
| `revenue_expense_categories` | 737 | 1285 |
| `intermediaries` | 787 | 1312 |
| `users` | 689 | 1277 |
| `services` | 933 | 1592 |
| `company_details` | 923 | 1781 |
| `crm_stages` | 774 | 1290 |
| `crm_subjects` | 1860 | 23212 |
| `cash_entries` | 1130 | 15497 |
| `bank_statements` | 1080 | 17702 |
| `service_orders` | 1623 | 26546 |
| `contact_types` | 694 | 1309 |
| `payment_types` | 685 | 1247 |
| `receiving_methods` | 697 | 1267 |
| `payment_methods` | 747 | 1923 |
| `shipping_methods` | 936 | 4696 |
| `brands` | 669 | 1169 |
| `product_categories` | 910 | 3474 |
| `tag_groups` | 667 | 1161 |
| `tags` | 775 | 2135 |
| `price_lists` | 1000 | 17265 |

Write tool bytes, measured per tool object.

`add_bank_statement_movement_entry` 1487, `add_consumer_invoice_xml` 1055, `add_grouping_sources` 2774, `add_invoice_xml` 1038, `add_order_markers` 980, `add_product_attachments` 832, `add_product_cost` 1234, `add_product_costs` 1394, `add_product_variant_cost` 1386, `add_quote_markers` 985, `add_supplier_invoice_xml` 1055, `add_variant_costs_in_batch` 977, `archive_crm_subject` 834, `authorize_invoice` 822, `cancel_invoice` 1359, `cancel_invoice_xml` 1132, `complete_grouping` 589, `convert_quote_to_order` 616, `convert_service_to_product` 607, `create_brand` 671, `create_cash_entry` 2225, `create_category` 1528, `create_contact` 4570, `create_contact_relation` 1121, `create_crm_stage` 902, `create_crm_subject` 920, `create_crm_subject_action` 1247, `create_crm_subject_annotation` 974, `create_grouping` 2660, `create_invoice_entries` 599, `create_invoice_markers` 984, `create_invoice_stock_entries` 611, `create_order` 9097, `create_order_invoice` 939, `create_order_production` 1804, `create_payable` 2813, `create_payable_markers` 984, `create_price_list` 1703, `create_product` 8309, `create_product_tags` 1261, `create_product_variant` 1861, `create_purchase_order` 4324, `create_purchase_order_entries` 613, `create_purchase_order_markers` 998, `create_purchase_order_stock_entries` 1020, `create_quote` 6871, `create_receivable` 1936, `create_receivable_markers` 990, `create_service` 2058, `create_service_order` 6256, `create_service_order_entries` 611, `create_service_order_markers` 996, `create_service_order_stock_entries` 1013, `create_subject_markers` 913, `create_tags` 976, `delete_bank_statement` 596, `delete_cash_entry` 588, `delete_category` 584, `delete_contact_relation` 734, `delete_crm_stage` 586, `delete_crm_subject` 590, `delete_crm_subject_action` 738, `delete_crm_subject_annotation` 754, `delete_invoice_markers` 598, `delete_order_markers` 606, `delete_payable_markers` 598, `delete_product` 782, `delete_product_attachment` 876, `delete_product_cost` 722, `delete_product_price_list` 755, `delete_product_tags` 592, `delete_product_variant` 734, `delete_product_variant_cost` 858, `delete_purchase_order_markers` 612, `delete_quote` 586, `delete_quote_markers` 611, `delete_receivable_markers` 604, `delete_service` 582, `delete_service_order_markers` 610, `generate_service_order_invoice` 615, `ignore_bank_statement_movement` 767, `import_bank_statement` 858, `link_account_to_bank_statement_movement` 3102, `one_step_shipping` 852, `post_order_accounts` 613, `post_order_stock` 608, `remove_subject_markers` 598, `replace_order_items` 1618, `reverse_bank_statement_movement_entry` 810, `reverse_invoice_entries` 600, `reverse_invoice_stock` 596, `reverse_order_accounts` 618, `reverse_order_stock` 613, `reverse_payable` 952, `reverse_receivable` 966, `set_order_status` 1341, `set_quote_status` 1370, `settle_payable` 1549, `settle_receivable` 1444, `undo_ignore_bank_statement_movement` 784, `update_brand` 774, `update_cash_entry` 2336, `update_category` 996, `update_contact` 4681, `update_contact_crm_status` 1032, `update_contact_relation` 1262, `update_crm_stage` 935, `update_crm_subject` 955, `update_crm_subject_action` 1365, `update_crm_subject_annotation` 1023, `update_crm_subject_star` 849, `update_grouping_shipment` 2442, `update_invoice_markers` 991, `update_invoice_tracking_info` 1594, `update_manufactured_product` 1654, `update_order` 3809, `update_order_markers` 997, `update_order_tracking` 1697, `update_payable` 1221, `update_payable_markers` 991, `update_picking_status` 1090, `update_price_list` 1789, `update_product` 4511, `update_product_attachments` 858, `update_product_cost` 1266, `update_product_kit` 1180, `update_product_price` 904, `update_product_stock` 1411, `update_product_tags` 1268, `update_product_variant` 4636, `update_product_variant_cost` 1418, `update_purchase_order` 3167, `update_purchase_order_markers` 1005, `update_purchase_order_status` 1056, `update_quote` 6974, `update_receivable` 1230, `update_receivable_markers` 997, `update_service` 2158, `update_service_order` 6344, `update_service_order_markers` 1003, `update_service_order_status` 1184, `update_subject_markers` 912, `update_variant_price` 1042
