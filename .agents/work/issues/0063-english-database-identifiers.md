# 0063: Rename the replica identifiers to English

- status: open
- agent: -
- branch: issue/0063-replica-names
- depends-on: 0060
- touches: internal/storage/migrations, internal/replica, internal/query, internal/sync, internal/admin (queries), tests
- docs: ARCH.md (replica section, by the coordinator after the merge)

## Goal

D0063 makes English `snake_case` the rule for every identifier we choose, and that includes the database. The control schema already obeys it (`accounts`, `credential_operations`, `access_log`, `jobs`, `write_log`). The `replica` schema does not: its tables and part of its columns are Portuguese, next to English bookkeeping.

Measured on the migrations: 25 tables in total; the replica has `pedido`, `pedido_item`, `pedido_scan`, `conta_receber`, `conta_receber_scan`, `conta_pagar`, `conta_pagar_scan`, `forma_pagamento`, plus `contato` and `produto` from the later slice. Of 218 parsed columns, 40 carry a Portuguese stem (`data_vencimento`, `valor_pago`, `numero_documento`, `situacao`, `vendedor_id`, `forma_envio_id`, `nota_fiscal_id`, `lista_preco_id`, ...).

This lands after 0060: the descriptor carries the storage mapping, so the rename changes that one table instead of the code, and the rename is then exercised against real compiled queries. It does not block 0060 or 0062.

## Acceptance criteria

- [ ] One new migration renames every replica table and column to the name the vocabulary gives it. Applied migrations are not edited.
- [ ] Indexes, unique constraints, foreign keys, the `replica.protect_table` and `replica.protect_reference` calls, row-level security policies, the reader role grants, generated columns and triggers all follow the rename; the migration upgrades an existing database without data loss.
- [ ] No Portuguese identifier remains in the `replica` schema. A test reads `information_schema` (tables, columns) and `pg_indexes` and fails on any identifier that is not ASCII `snake_case` English. The upstream payload keys inside `raw`, `detail`, `list_item` and `markers` are JSON data, not identifiers: the test ignores them, and the descriptor maps them to English at the SQL boundary.
- [ ] Every reference in Go follows: `internal/replica`, `internal/query`, `internal/sync`, `internal/admin`, tests and fixtures.
- [ ] Zero semantic change: the existing replica, sync, mirror and integration tests pass unchanged, and the rename changes no value, no row count and no result.
- [ ] A query that used the old name in a test fixture is updated, not duplicated: no compatibility view and no alias for the old names.
- [ ] The test above is part of the gate, so a later migration cannot introduce a Portuguese identifier.

## Notes

- The migration is a rename, not a data migration. If a rename would rewrite a table, split it.
- Take the names from `internal/vocabulary` (0059), not from ad-hoc translation: `situacao` is `status`, `valor` is `total_value` on an order and `value` on a receivable, and the vocabulary is the only place where that decision is written.
- `ARCH.md` names these tables as examples. The coordinator updates that section after the merge; do not edit `ARCH.md`.

## Log

## Follow-ups

## Result
