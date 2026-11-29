# 0063: Rename the replica identifiers to English

- status: done
- agent: agent-1
- branch: issue/0063-replica-names
- depends-on: -
- touches: internal/storage/migrations, internal/replica, internal/query, internal/sync, internal/admin (queries), tests
- docs: ARCH.md (replica section, by the coordinator after the merge)

## Goal

D0063 makes English `snake_case` the rule for every identifier we choose, and that includes the database. The control schema already obeys it (`accounts`, `credential_operations`, `access_log`, `jobs`, `write_log`). The `replica` schema does not: its tables and part of its columns are Portuguese, next to English bookkeeping.

Measured on the migrations: 25 tables in total; the replica has `pedido`, `pedido_item`, `pedido_scan`, `conta_receber`, `conta_receber_scan`, `conta_pagar`, `conta_pagar_scan`, `forma_pagamento`, plus `contato` and `produto` from the later slice. Of 218 parsed columns, 40 carry a Portuguese stem (`data_vencimento`, `valor_pago`, `numero_documento`, `situacao`, `vendedor_id`, `forma_envio_id`, `nota_fiscal_id`, `lista_preco_id`, ...).

This lands after 0060: the descriptor carries the storage mapping, so the rename changes that one table instead of the code, and the rename is then exercised against real compiled queries. It does not block 0060 or 0062.

## Acceptance criteria

- [x] One new migration renames every replica table and column to the name the vocabulary gives it. Applied migrations are not edited.
- [x] Indexes, unique constraints, foreign keys, the `replica.protect_table` and `replica.protect_reference` calls, row-level security policies, the reader role grants, generated columns and triggers all follow the rename; the migration upgrades an existing database without data loss.
- [x] No Portuguese identifier remains in the `replica` schema. A test reads `information_schema` (tables, columns) and `pg_indexes` and fails on any identifier that is not ASCII `snake_case` English. The upstream payload keys inside `raw`, `detail`, `list_item` and `markers` are JSON data, not identifiers: the test ignores them, and the descriptor maps them to English at the SQL boundary.
- [x] Every reference in Go follows: `internal/replica`, `internal/query`, `internal/sync`, `internal/admin`, tests and fixtures.
- [x] Zero semantic change: the existing replica, sync, mirror and integration tests pass unchanged, and the rename changes no value, no row count and no result.
- [x] A query that used the old name in a test fixture is updated, not duplicated: no compatibility view and no alias for the old names.
- [x] The test above is part of the gate, so a later migration cannot introduce a Portuguese identifier.

## Notes

- The migration is a rename, not a data migration. If a rename would rewrite a table, split it.
- Take the names from `internal/vocabulary` (0059), not from ad-hoc translation: `situacao` is `status`, `valor` is `total_value` on an order and `value` on a receivable, and the vocabulary is the only place where that decision is written.
- `ARCH.md` names these tables as examples. The coordinator updates that section after the merge; do not edit `ARCH.md`.

## Coordinator answer (2026-11-29)

Order changed by the developer: the replica with English names is the base, so this issue runs now, before 0060 and before the sync registry (0069). The descriptor does not exist yet: rename the identifiers in the Go code directly (`internal/replica`, `internal/sync`, `internal/query`, `internal/admin`, tests). Take each name from `internal/vocabulary` (0059, merged) where a mapping exists; where it does not, follow D0063 and log the name. Issue 0060 runs in parallel and rewrites `internal/query`; it rebases on your result, so rename the current `internal/query` as it is and do not restructure it. Deadline Monday: one migration, mechanical and complete.

## Log

- Migration 023 renames 24 tables and 69 columns. It renames sequences, constraints, and indexes in place. It calls `replica.protect_reference` again for 21 triggers with renamed arguments. Table protection follows the same table and column IDs. The replica keeps the existing coverage resource values and upstream JSON keys.
- Names without a direct resource or field mapping use the reviewed vocabulary terms as their base. `carriers`, `freight_methods`, and `transaction_types` use the plural of the field names. The five scan tables add `_scan`. `order_items` uses the `orders/items` resource name. The order foreign keys use the reviewed relation names, including `customer_id` and `revenue_expense_category_id`. The financial tables share `contact_id` and `revenue_expense_category_id`. `total_value` and `value` follow the issue notes.
- XERJ sources on the base `6832901a5782`: `olistmcp-src internal/storage/migrations/006_replica_foundation.sql:39`, `olistmcp-src internal/storage/migrations/008_orders.sql:72`, `olistmcp-src internal/storage/migrations/011_agent_reference_fields.sql:1`, `olistmcp-src internal/storage/migrations/012_receivables.sql:33`, `olistmcp-src internal/storage/migrations/016_payables.sql:16`, and `olistmcp-src internal/storage/migrations/022_indexed_relations.sql:19` gave the old catalog and protection rules. `olistmcp-src internal/replica/coverage.go:12`, `olistmcp-src internal/replica/order_references.go:121`, `olistmcp-src internal/query/agent.go:160`, and `olistmcp-src internal/storage/sync_status.go:90` identified the dynamic SQL paths. The reviewed mappings are in `internal/vocabulary/overrides.tsv` on the same base.
- XERJ did not return `tests/integration/contact_product_sync_test.go:168` for a search on `"SELECT nome"`. The full integration run found this dynamic SQL fixture.
- `scripts/gate` and `TESTING.md` are outside the `touches` paths. They add the required catalog check to the gate. The gate uses the existing test database helper and the pinned image.

## Follow-ups

- The coordinator updates the replica section of `ARCH.md` after merge.
- Issue 0060 rebases onto this change and uses these SQL names in its descriptors.

## Result

Migration `023_english_replica_identifiers.sql` runs at Gateway startup. Replica reads, writes, sync, and fixtures use the English SQL names. `mise run gate` and `mise run integration` passed on PostgreSQL 19.0. The upgrade test confirmed that row values and storage files stayed the same, all 22 relations kept their database checks, and the reader could still read the generated columns. A database owner with `NOCREATEROLE` and provisioned reader membership also applied all migrations with `psql`. The optional integration run under that role reached test cleanup, where `DROP DATABASE ... WITH (FORCE)` lacked permission to terminate a process.
