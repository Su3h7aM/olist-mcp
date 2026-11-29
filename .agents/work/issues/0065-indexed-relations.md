# 0065: Indexed relations and typed columns for the query surface

- status: done
- agent: agent-1
- branch: issue/0065-indexed-relations
- depends-on: -
- touches: internal/storage/migrations, internal/replica, tests
- docs: ARCH.md (replica, by the coordinator after the merge)

## Goal

The replica declares 22 foreign keys and the same-account triggers, but no index covers any of those columns, the 16 reference tables created by the loop in `008_orders.sql` carry only `nome` plus the raw body, and `produto.preco` is a generated `text` column. So the relations exist on paper and the queries cannot use them: today a filter by customer or seller goes through `list_item->'cliente'->'id'` (`internal/query/agent.go:183`), `list_item#>'{vendedor,id}'` (`internal/query/mirror.go:68`) and `list_item->'vendedor'->'id'` (`internal/query/orders.go:91`), which scans the account partition.

D0067 makes a relation a fact of the schema and requires the compiler to use the key.

This issue changes the schema only. The JSON-path predicates disappear when 0060 rewrites the read path, so do not rewrite them here.

## Acceptance criteria

- [x] An index exists for every declared relation, with `(account_id, <foreign-key column>)` as the leading columns: order to contact, seller, carrier, deposit, shipping method, freight method, price list, operation nature, intermediary, receiving method, payment method, revenue-expense category, invoice and ecommerce; order item to order and to product; receivable to contact, category and receiving method; payable to contact, category and payment method.
- [x] Typed columns exist on the reference tables for the fields the model exposes, at least for the first slice: contact (name, code, document, status, person type, email, phone) and product (name, SKU, status, price as `numeric`, brand). A money or quantity value is `numeric`, never `text`; `produto.preco` stops being a generated `text` column and the surface reads the numeric one.
- [x] A startup check and a test assert the four parts of D0067 per relation from `pg_constraint` and `pg_indexes`: foreign key, index with the right leading columns, same-account trigger, typed target table.
- [x] An integration test measures that a join by contact and by product uses the index (plan contains an index scan, not a sequential scan of the account partition) on a populated fixture.
- [x] The migration upgrades a populated database without data loss and without rewriting a table; existing tests pass unchanged.
- [x] No payload path becomes a new index. The JSON body stays the stored upstream body.

## Notes

- The reference tables are created by the loop in `008_orders.sql`; add the columns to that loop and to the existing tables in one migration, or split by table if a rewrite is needed.
- Do not add a relation that Olist does not guarantee: a reference that only appears inside a payload is loaded through the record's dependency list and exposed later, when it has a table.

## Coordinator answer (2026-11-29)

Order of the D0067 checks: this issue owns the schema and a reusable check of the four facts, driven by the database catalog, not by a hand-written relation list. The test walks every foreign key of the replica tables in `pg_constraint` and asserts the leading-column index, the same-account trigger and the typed target. Expose the check as one function that takes a list of relations, so 0060 calls it at startup with the descriptor's relations. The startup wiring belongs to 0060. No relation list in Go in this issue.

## Log

- 2026-11-29: The startup check in D0067 must validate the query descriptor, but issue 0060 creates that descriptor and depends on this issue. No descriptor exists in this workspace. XERJ searches for `type Descriptor Relations Fields Table` and `pg_constraint pg_indexes same_account schema check` found no implementation. The current startup migration entry is `internal/storage/storage.go:103`; the reference keys are declared in `internal/storage/migrations/008_orders.sql`, `012_receivables.sql` and `016_payables.sql`. A separate relation list here would duplicate the model that 0060 must create. The coordinator must set the ownership and order of the descriptor and its startup check before this issue can meet D0067. No schema change was made.

- 2026-11-29: Migration 022 discovers the replica foreign keys from `pg_constraint` and creates indexes on their source columns with `account_id` first. Virtual columns let PostgreSQL 18 expose contact email and phone, and product price and brand, without rewriting the heap. The price uses the detail when loaded and the list observation otherwise. A price outside the documented JSON number type stays in the payload and returns NULL from the typed column.
- 2026-11-29: `replica.CheckRelations` verifies an enforced foreign key, a full B-tree index with the required leading columns, an enabled same-account trigger with the correct arguments, and the target columns and types that the caller specifies. The integration test discovers all 22 foreign keys and verifies that the checker fails when each fact is wrong. At 4,096 orders and 4,096 order items per account, `EXPLAIN ANALYZE` used the two-column relation indexes for both joins and returned one row for the permitted account. The upgrade preserved all replica heap file IDs and the fixture's row IDs, links, and payloads.
- XERJ, project sources verified at `ef26fa53fee9`: `olistmcp-src internal/storage/migrations/008_orders.sql:36`, `:94`; `olistmcp-src internal/storage/migrations/012_receivables.sql:5`; `olistmcp-src internal/storage/migrations/016_payables.sql:20`; `olistmcp-src internal/storage/migrations/011_agent_reference_fields.sql:10`; `olistmcp-src tests/integration/replica_test.go:50`. The XERJ node reported index commit `96cbb5a21305`; the source files were checked in this workspace.
- XERJ, Olist contract at SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`: `olist-api olist-api-v3/schemas/BaseContatoModel.md:35`, `olist-api olist-api-v3/schemas/ObterProdutoModelResponse.md:95`, `olist-api olist-api-v3/schemas/PrecoProdutoResponseModel.md:1`, `olist-api olist-api-v3/schemas/MarcaResponseModel.md:1`.

## Follow-ups

- 0060 supplies `[]replica.Relation` from its descriptor to `replica.CheckRelations` after migrations at startup. It uses the typed price and the foreign keys in its compiled reads.

## Result

Migration 022 adds 22 relation indexes and exposes the needed typed contact and product fields. `replica.CheckRelations` accepts a database connection and the descriptor's source table, source column, target table, and expected target column types. The PostgreSQL integration test covers a populated upgrade, all declared replica relations, and the contact and product join plans.

`mise run gate` and `mise run integration` passed on the issue line. The integration suite used PostgreSQL 18.7 and completed in 113.493 seconds.
