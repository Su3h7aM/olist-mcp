# 0124: Type and index the business fields for MCP predicates

- status: done
- agent: agent-2
- branch: issue/0124-business-fields
- depends-on: none (0122 runs in parallel; it edits money flags in internal/replica; keep your registry edits to typing and indexes and rebase when 0122 merges)
- touches: internal/storage/migrations (053 and next, yours only), typed maps in internal/replica, internal/replica/read_schema.go, replica and mirror tests, docs/replica-parity.md
- docs: docs/replica-parity.md

## Goal

Work item A of P0123-1, accepted as D0083 (read both in `.agents/PROPOSALS.md` and `.agents/DECISIONS.md` on dev). Make the business fields of the P0123-1 "Predicates and indexes" table typed and indexed so the existing query model enables their predicates. No planner, sort, group or window code (other issues).

## Acceptance criteria

- [x] `orders.created_at` migrates from text to `date`, with one strict shared calendar parser for backfill, list and detail ingress. Invalid legacy values stay NULL in the typed column (raw keeps them) and are counted per account. The mirror output for stored and new rows stays the same (test).
- [x] Indexes `(account_id, date_field DESC NULLS LAST, olist_id)` for the date fields and `(account_id, key)` for the status and key fields in the P0123-1 table. Reuse equivalent indexes. Only the intended fields gain predicates (test on the descriptor).
- [x] Contact `tax_id` has a canonical typed column: digits only, text, valid CPF or CNPJ length and check digit, else NULL. Indexed. The display value stays.
- [x] Seller identity (D0083 item 2): find in the `olist-api` corpus where a seller's CPF is available (seller list, embedded contact, or the contact of the seller). Store the canonical seller CPF as a typed, indexed column, or link the seller to its contact if that is the documented source. If Olist v3 does not expose it, write that in the log with the corpus paths and stop on this item only.
- [x] Product `sku` and stock `sku`/`code` indexed; an empty or blank SKU is NULL in the key column.
- [x] Focused PostgreSQL integration tests and the gate green.

## Notes

- Personal data is returned as stored (D0083 item 1). No redaction code.
- Use migration numbers 053 upward. Tell the coordinator the numbers you take.

## Log

- Migration 053 adds the order parser, the per-account count of invalid historical dates, and the business indexes. Migration 039 already provides the indexes for `orders.order_number`, `orders.status`, and `contacts.code`. The detail queue keeps its partial indexes and its descending ID tie-breaker.
- The order list field comes from `olist-api olist-api-v3/schemas/ListagemPedidoModelResponse.md:30` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`), `tests/mockolist/orders.go:77` (`445fc73f`). The fixture sends `YYYY-MM-DD`, which agrees with the detail example at `olist-api olist-api-v3/schemas/ObterPedidoModelResponse.md:112` (same SHA-256). The mirror reads `list_item` and `detail`. It sends list date filters upstream (`internal/query/orders.go:46`, `internal/query/read.go:59`, `445fc73f`). Issue 0125 covers the live check of list date formats and filters.
- The `GET /vendedores` response includes `itens[].contato`. `ContatoModelResponse` includes `BaseContatoModel`, which has `cpfCnpj`. The order's seller summary contains the seller ID and name. The stored seller CPF is generated from the standalone seller list payload. See the following `olist-api` sources at the SHA-256 above. `olist-api-v3/operations/get_vendedores.md:69`, `olist-api-v3/schemas/ListagemVendedoresModelResponse.md:18`, `olist-api-v3/schemas/ContatoModelResponse.md:12`, `olist-api-v3/schemas/BaseContatoModel.md:44`, and `olist-api-v3/schemas/VendedorResponseModel.md:15`.
- Stock uses the list `sku` and the detail `codigo` from `olist-api olist-api-v3/schemas/ListagemEstoqueItemResponseModel.md:19` and `olist-api-v3/schemas/ObterEstoqueProdutoModelResponse.md:21` (same SHA-256). `internal/replica/reference_lists.go:50` and `internal/replica/typed_fields.go:66` (`445fc73f`) show why a present blank list observation must explicitly clear the stock key.
- The descriptor reads the PostgreSQL catalog for indexes and column types (`internal/replica/read_schema.go:30` and `internal/query/read_model.go:246`, `445fc73f`). The descriptor test compares descriptions before and after migration. It checks the new predicate operators, value formats, and date index order.

## Result

Migration 053 adds the typed and indexed fields in work item A of P0123-1. MCP clients can use `describe` to see the new predicates, including `contacts.tax_id` and `sellers.cpf`. `contacts.tax_id_display` gives the original document text. The operator can query `order_date_migration_counts` to find accounts with legacy order date values that require repair.

The focused PostgreSQL tests passed with `-race` for migration, ingress, mirror parity, stock sync and pending-detail indexes. MCP read parity and compact discovery passed with `-race`. `mise run gate` passed.
