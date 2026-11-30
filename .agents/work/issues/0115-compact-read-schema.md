# 0115: Compact MCP tool schemas

- status: done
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

- [x] Measurements in the issue log (before and after).
- [x] P0115-1 written with a recommendation.
- [x] Identical read and write schema fragments emitted once. The expanded validation rules agree before and after.
- [x] After the coordinator's answer: the chosen option implemented, with tests that every entity and every write is still reachable and validated, and an MCP integration test that an agent can discover and run a read with an include using only the compact schema plus discovery.
- [x] `mise run gate` and integration green.

## Log

- The coordinator approved the `README.md` edit outside `touches:`. The Agent MCP section now shows when to call `describe` and links the MCP guide.
- Proposed sentence for the MCP section of `ARCH.md`: “`tools/list` advertises the tools and root entities granted to the credential, and the read-only `describe` tool returns the full input schema for one granted read entity or write tool.”
- The focused query and MCP unit tests and `mise run gate` passed after review. The full integration run on this base passed before review. The review changed only the shared grant traversal and the case of the write argument error in production Go.
- Review tests use `olistmcp-src internal/proxy/auth.go:12`, `internal/policy/policy.go:55` and `internal/query/typed_request.go:187` (index and base `0acc44bff393`).

- The coordinator accepted P0115-1 option 3 (D0077).
- Baseline at `e7ad3cac`. Measured the JSON-RPC response through the HTTP handler with two fictional accounts and every catalog scope. The PostgreSQL schema came from `storage.Migrate`. A writer stub rejects any call. No upstream requests.
- The wire response uses 360,039 bytes. The read tool uses 145,133 bytes and its input schema uses 144,898 bytes. Its 264 definitions include 79,897 bytes for include shapes, 16,746 for field choices, and 16,693 for predicates (entry sizes include separators). The 143 write tool objects use 214,691 bytes. Their body schemas and `$defs` use 125,837 bytes.
- The deduplicated response uses 346,738 bytes. The read tool uses 131,832 bytes and has 232 definitions, 32 fewer than before. All read branches match the baseline after expansion of each `$ref`.
- The compact response uses 45,602 bytes (87.3% smaller than the baseline). The read tool uses 2,545 bytes, `describe` uses 415 bytes, and write tools use 42,841 bytes. All 30 described read schemas match the baseline after expanding refs. The 143 described write schemas match after resolving aliases and excluding the new account enum, which is filtered by the write grant.
- The sandbox checker reads the entity enum and calls `describe` for each schema. This required a small change outside the initial paths in `cmd/olist-fake`.
- The five focused MCP integration tests passed on the local PostgreSQL. The Gateway returned a 45,712-byte full-grant listing through the network. This measurement includes the JSON-RPC envelope and the production HTTP headers are outside that body size.
- Rebased onto `0acc44bf` (D0076). The integration runner reuses `scripts/lib/contract.sh` to load the pinned contract when PostgreSQL is configured, so the sandbox discovery test runs in CI.
- XERJ locators used: `olistmcp-src internal/query/read_schema.go:15`, `internal/query/execute.go:40`, `internal/mcp/tools.go:58`, `cmd/olist-fake/check.go:82`, `internal/catalog/cataloggen/request.go:1`, and `internal/olistfake/server.go:72` (index `0acc44bff393`, confirmed in `e7ad3cac`). `olist-api olist-api-v3/operations/post_marcas.md:1` and `olist-api-v3/schemas/BaseMarcaModel.md:1` (pinned `catalog.SpecSHA256`) confirmed the sandbox brand write. P0102-1 was not present in the proposals index or the XERJ issue results.

Each entity has a root branch shared in the list. Its standalone bytes include all reachable definitions, so these totals overlap.

| Entity | Baseline branch bytes | Baseline standalone bytes | Described schema bytes |
|---|---:|---:|---:|
| `orders` | 1639 | 71096 | 55254 |
| `receivables` | 1208 | 16154 | 13826 |
| `contacts` | 1375 | 18593 | 16485 |
| `products` | 1300 | 23233 | 19485 |
| `payables` | 1182 | 16017 | 13688 |
| `sellers` | 758 | 9597 | 9289 |
| `deposits` | 661 | 1151 | 1123 |
| `invoices` | 3621 | 52304 | 42763 |
| `financial_accounts` | 714 | 1299 | 1271 |
| `bank_accounts` | 721 | 1266 | 1238 |
| `revenue_expense_categories` | 737 | 1285 | 1257 |
| `intermediaries` | 787 | 1312 | 1284 |
| `users` | 689 | 1277 | 1249 |
| `services` | 933 | 1592 | 1564 |
| `company_details` | 923 | 1781 | 1753 |
| `crm_stages` | 774 | 1290 | 1262 |
| `crm_subjects` | 1860 | 23212 | 20298 |
| `cash_entries` | 1130 | 15497 | 13449 |
| `bank_statements` | 1080 | 17702 | 14622 |
| `service_orders` | 1623 | 26546 | 23324 |
| `contact_types` | 694 | 1309 | 1281 |
| `payment_types` | 685 | 1247 | 1219 |
| `receiving_methods` | 697 | 1267 | 1239 |
| `payment_methods` | 747 | 1923 | 1895 |
| `shipping_methods` | 936 | 4696 | 4379 |
| `brands` | 669 | 1169 | 1141 |
| `product_categories` | 910 | 3474 | 3434 |
| `tag_groups` | 667 | 1161 | 1133 |
| `tags` | 775 | 2135 | 1812 |
| `price_lists` | 1000 | 17265 | 14481 |

Write tool bytes, measured per tool object.

| Tool | Baseline bytes | Compact bytes |
|---|---:|---:|
| `add_bank_statement_movement_entry` | 1487 | 380 |
| `add_consumer_invoice_xml` | 1055 | 287 |
| `add_grouping_sources` | 2774 | 291 |
| `add_invoice_xml` | 1038 | 270 |
| `add_order_markers` | 980 | 291 |
| `add_product_attachments` | 832 | 297 |
| `add_product_cost` | 1234 | 283 |
| `add_product_costs` | 1394 | 270 |
| `add_product_variant_cost` | 1386 | 346 |
| `add_quote_markers` | 985 | 296 |
| `add_supplier_invoice_xml` | 1055 | 287 |
| `add_variant_costs_in_batch` | 977 | 322 |
| `archive_crm_subject` | 834 | 301 |
| `authorize_invoice` | 822 | 285 |
| `cancel_invoice` | 1359 | 302 |
| `cancel_invoice_xml` | 1132 | 282 |
| `complete_grouping` | 589 | 266 |
| `convert_quote_to_order` | 616 | 293 |
| `convert_service_to_product` | 607 | 284 |
| `create_brand` | 671 | 260 |
| `create_cash_entry` | 2225 | 270 |
| `create_category` | 1528 | 266 |
| `create_contact` | 4570 | 264 |
| `create_contact_relation` | 1121 | 297 |
| `create_crm_stage` | 902 | 268 |
| `create_crm_subject` | 920 | 272 |
| `create_crm_subject_action` | 1247 | 301 |
| `create_crm_subject_annotation` | 974 | 309 |
| `create_grouping` | 2660 | 266 |
| `create_invoice_entries` | 599 | 276 |
| `create_invoice_markers` | 984 | 295 |
| `create_invoice_stock_entries` | 611 | 288 |
| `create_order` | 9097 | 277 |
| `create_order_invoice` | 939 | 309 |
| `create_order_production` | 1804 | 319 |
| `create_payable` | 2813 | 264 |
| `create_payable_markers` | 984 | 295 |
| `create_price_list` | 1703 | 270 |
| `create_product` | 8309 | 264 |
| `create_product_tags` | 1261 | 289 |
| `create_product_variant` | 1861 | 295 |
| `create_purchase_order` | 4324 | 278 |
| `create_purchase_order_entries` | 613 | 290 |
| `create_purchase_order_markers` | 998 | 309 |
| `create_purchase_order_stock_entries` | 1020 | 321 |
| `create_quote` | 6871 | 268 |
| `create_receivable` | 1936 | 270 |
| `create_receivable_markers` | 990 | 301 |
| `create_service` | 2058 | 264 |
| `create_service_order` | 6256 | 276 |
| `create_service_order_entries` | 611 | 288 |
| `create_service_order_markers` | 996 | 307 |
| `create_service_order_stock_entries` | 1013 | 312 |
| `create_subject_markers` | 913 | 295 |
| `create_tags` | 976 | 258 |
| `delete_bank_statement` | 596 | 273 |
| `delete_cash_entry` | 588 | 265 |
| `delete_category` | 584 | 261 |
| `delete_contact_relation` | 734 | 322 |
| `delete_crm_stage` | 586 | 263 |
| `delete_crm_subject` | 590 | 267 |
| `delete_crm_subject_action` | 738 | 326 |
| `delete_crm_subject_annotation` | 754 | 342 |
| `delete_invoice_markers` | 598 | 275 |
| `delete_order_markers` | 606 | 283 |
| `delete_payable_markers` | 598 | 275 |
| `delete_product` | 782 | 271 |
| `delete_product_attachment` | 876 | 333 |
| `delete_product_cost` | 722 | 310 |
| `delete_product_price_list` | 755 | 343 |
| `delete_product_tags` | 592 | 269 |
| `delete_product_variant` | 734 | 322 |
| `delete_product_variant_cost` | 858 | 357 |
| `delete_purchase_order_markers` | 612 | 289 |
| `delete_quote` | 586 | 263 |
| `delete_quote_markers` | 611 | 288 |
| `delete_receivable_markers` | 604 | 281 |
| `delete_service` | 582 | 259 |
| `delete_service_order_markers` | 610 | 287 |
| `generate_service_order_invoice` | 615 | 292 |
| `ignore_bank_statement_movement` | 767 | 355 |
| `import_bank_statement` | 858 | 278 |
| `link_account_to_bank_statement_movement` | 3102 | 426 |
| `one_step_shipping` | 852 | 331 |
| `post_order_accounts` | 613 | 290 |
| `post_order_stock` | 608 | 285 |
| `remove_subject_markers` | 598 | 275 |
| `replace_order_items` | 1618 | 298 |
| `reverse_bank_statement_movement_entry` | 810 | 398 |
| `reverse_invoice_entries` | 600 | 277 |
| `reverse_invoice_stock` | 596 | 273 |
| `reverse_order_accounts` | 618 | 295 |
| `reverse_order_stock` | 613 | 290 |
| `reverse_payable` | 952 | 301 |
| `reverse_receivable` | 966 | 307 |
| `set_order_status` | 1341 | 334 |
| `set_quote_status` | 1370 | 300 |
| `settle_payable` | 1549 | 292 |
| `settle_receivable` | 1444 | 298 |
| `undo_ignore_bank_statement_movement` | 784 | 372 |
| `update_brand` | 774 | 274 |
| `update_cash_entry` | 2336 | 284 |
| `update_category` | 996 | 280 |
| `update_contact` | 4681 | 278 |
| `update_contact_crm_status` | 1032 | 300 |
| `update_contact_relation` | 1262 | 341 |
| `update_crm_stage` | 935 | 282 |
| `update_crm_subject` | 955 | 286 |
| `update_crm_subject_action` | 1365 | 345 |
| `update_crm_subject_annotation` | 1023 | 361 |
| `update_crm_subject_star` | 849 | 302 |
| `update_grouping_shipment` | 2442 | 349 |
| `update_invoice_markers` | 991 | 294 |
| `update_invoice_tracking_info` | 1594 | 306 |
| `update_manufactured_product` | 1654 | 304 |
| `update_order` | 3809 | 292 |
| `update_order_markers` | 997 | 300 |
| `update_order_tracking` | 1697 | 308 |
| `update_payable` | 1221 | 278 |
| `update_payable_markers` | 991 | 294 |
| `update_picking_status` | 1090 | 292 |
| `update_price_list` | 1789 | 284 |
| `update_product` | 4511 | 278 |
| `update_product_attachments` | 858 | 323 |
| `update_product_cost` | 1266 | 288 |
| `update_product_kit` | 1180 | 286 |
| `update_product_price` | 904 | 290 |
| `update_product_stock` | 1411 | 291 |
| `update_product_tags` | 1268 | 288 |
| `update_product_variant` | 4636 | 341 |
| `update_product_variant_cost` | 1418 | 351 |
| `update_purchase_order` | 3167 | 292 |
| `update_purchase_order_markers` | 1005 | 308 |
| `update_purchase_order_status` | 1056 | 306 |
| `update_quote` | 6974 | 282 |
| `update_receivable` | 1230 | 284 |
| `update_receivable_markers` | 997 | 300 |
| `update_service` | 2158 | 278 |
| `update_service_order` | 6344 | 290 |
| `update_service_order_markers` | 1003 | 306 |
| `update_service_order_status` | 1184 | 304 |
| `update_subject_markers` | 912 | 294 |
| `update_variant_price` | 1042 | 337 |

## Result

- The compact list advertises the granted read roots and preserves all 143 write tools. Call `describe` for the full schema of one permitted root or write tool. See [MCP tool discovery](../../../docs/mcp.md).
- The Gateway returned 45,712 bytes with full permissions. The discovery test ran an order read with an item include and created a fictional brand through the sandbox fake. The parity test discovers and reads every registered entity.
- `mise run gate` passed on `dev` at `0acc44bf`. `mise run integration` passed under the shared lock with disposable PostgreSQL and the pinned Olist contract in 386.663 seconds.
