# Olist replica: relational design

## Scope

The replica stores the business data Olist's read API returns for each connected account, as typed rows linked by ids. Reports, metrics and analysis are not part of this server. Agents read the replica through the MCP tools in the README.

Rules for this stage:

1. Store what the migration defines: typed columns, ids and foreign keys. The column list is `docs/replica-schema.md`.
2. Keep the history tables the migration defines (`product_cost_history`, `stock_movement`, `product_change_logs`). A later margin report must use the cost stored on those rows, not a current cost. No margin report is built here.
3. Do not derive purchase counts, sales counts or posted stock in this stage. Open business meanings stay out of the stored rows.

## Purpose

The daemon keeps one local relational replica per connected account. It is the database the read tools query. It is not a cache of a JSON document: `migrations/003_replica.sql` has no payload column. `list_records` serves only `produtos`, `contatos` and `pedidos` from that database. The other detail resources have no replica reader yet. `get_record` serves those through a live fetch and save.

## Decisions that match the migration

1. **No JSON document as the stored record.** Responses are written as the typed columns in the migration.
2. **Keys are per account.** Every entity table has primary key `(account_id, id)`. Every foreign key is composite on `(account_id, ref)`.
3. **Foreign keys are turned on** (`PRAGMA foreign_keys = ON` in the migration and in `replica.Apply`).
4. **Forward references use stubs.** Entity tables have `is_stub INTEGER NOT NULL DEFAULT 0`. A parent that is not loaded yet can exist as a stub so a child foreign key still holds.
5. **Collections are child tables.** A child table's foreign key to its parent uses `ON DELETE CASCADE` where the migration says so.
6. **Types.** Strings are `TEXT`. Integers are `INTEGER`. Booleans are `INTEGER` 0 or 1 with a `CHECK` where the migration declares one. Money is `INTEGER` cents. Quantities are `REAL`. `replica.ParseTimestamp` keeps a `YYYY-MM-DD` value as that date and stores every other accepted timestamp as RFC 3339 with the `America/Sao_Paulo` offset. An unparseable value is an error and must be stored as NULL.
7. **Enumerations.** Where the migration declares a `CHECK`, those are the only stored values.
8. **Names.** Names are the migration's names. Many columns keep the Olist field in snake_case (`nome`, `situacao`, `cpf_cnpj`). They are not translated to English.
9. **The replica is filled from reads.** Write endpoints that change Olist are out of scope for the replica.
10. **These paths are not tables:** `/notas/{id}/xml`, `/notas/{id}/comprovante`, `/notas/{id}/link`, and `/expedicao/.../etiquetas`.
11. **`deleted_at` exists on entity tables.** No writer under `internal/replicaingest` sets it. How a deletion in Olist is recorded is an open item.
12. **Sync metadata.** Entity tables have `synced_at` and `is_stub`. Progress is `sync_progress` and `sync_event`, not a coverage table. Tables with a detail pass also have `detail_state` (`list` or `detail`), `detail_synced_at` and `list_seen_at`.

How each endpoint is re-read after the first backfill is `docs/sync-modes.md`. This file does not restate those modes.

## Census (account yes, 2026-10-30)

Recorded counts for one account. Not re-counted for this edit. `docs/sync-modes.md` cites this table.

| Endpoint | Records |
| --- | --- |
| /produtos | 3,046 |
| /estoque | 3,046 (one per product, with per-deposit balances) |
| /contatos | 17,145 |
| /contatos/tipos | 9 |
| /pedidos | 395 |
| /notas | 1,288 (list includes items) |
| /contas-pagar | 1,364 |
| /contas-receber | 818 |
| /caixa | 1,578 |
| /ordem-compra | 1,236 (list includes items) |
| /orcamentos | 177 |
| /marcas | 161 |
| /categorias-receita-despesa | 71 |
| /tags | 29 |
| /usuarios | 30 |
| /vendedores | 22 |
| /formas-pagamento | 21 |
| /formas-recebimento | 21 |
| /formas-envio | 8 |
| /intermediadores | 13 |
| /listas-precos | 11 |
| /contas-financeiras | 15 |
| /contas-bancarias | 4 |
| /grupos-tags | 5 |
| /servicos | 2 |
| /crm/assuntos | 1 |
| /expedicao | 9 |
| /separacao | 68 |
| /extratos-bancarios | 0 |
| /ordem-servico | requires a filter, so the census could not count it |
| /depositos, /meios-recebimento, /categorias/todas, /crm/estagios, /orcamentos/modelos, /info | no total reported |

## Confirmed by the user

- Contacts are staged: list first, detail later in the background. A `get_record` for `produtos`, `contatos` or `pedidos` reads the replica and fetches from Olist only on a miss. For every other detail resource the replica reader does not exist yet, so `get_record` fetches from Olist and saves the row (`internal/gateway.Gateway.Record` falls through when `replicaread` returns an error).
- The replica is read-only for now. A two-way sync may come later; it is not designed here.
- The owner needs a log of what is done and what is left. That log is the two tables below.

## Sync log and progress

Both tables are in the migration, so the admin page and the process read the same rows.

1. **`sync_progress`**, one row per account and endpoint. Columns: `stage`, `state` (`pending`, `running`, `paused`, `done`, `error`), `expected_total` (nullable), `rows_done`, `stubs_pending`, `watermark`, `pass_started_at`, `full_completed`, `pass_rejected`, `last_success_at`, `last_error`, `next_attempt_at`, `updated_at`. Primary key `(account_id, endpoint)`. `replica.Apply` requires `watermark`, `pass_started_at`, `full_completed` and `pass_rejected` when the table already exists.
2. **`sync_event`**, append-only, one row per batch or state change. Columns: `id`, `account_id`, `endpoint`, `kind`, `fetched`, `written`, `stubbed`, `rejected`, `requests`, `rate_remaining`, `duration_ms`, `message`, `created_at`. `internal/replicasync` writes counts and a checkpoint message. Secrets and personal data are not part of this table's columns.

Whether old `sync_event` rows are pruned is an open item: the migration has no retention rule.

## Rate budget

The Olist limit is per account, and other apps on the same account share it. The value comes from the `X-RateLimit-Limit` header, currently 60 per minute for reads. Every target is a share of that header value, so the targets follow the account's real limit.

| Period (Brasília time) | Background target | Ceiling | Requests per minute at a 60 limit |
| --- | --- | --- | --- |
| 06:00 to 18:00 | 50%, the hard cap on background work | 60%, agent reads and list re-read only | 30 target, 36 ceiling |
| 18:00 to 06:00 | 80%, the hard cap on background work | 90%, agent reads only | 48 target, 54 ceiling |

Rules:

1. The target caps background work: background reads never exceed it, with or without agent activity. The ceiling is for agent reads only. The reserve between target and ceiling is the unused part of the ceiling that agents can use while background stays under target.
2. The controller reads `X-RateLimit-Remaining` on every response. When other apps use the quota, the remaining count falls faster than our own requests explain, and background work slows. The target is never exceeded.
3. Daytime capacity: 12 hours at 30 per minute gives about 21,600 requests, for on-demand reads and the incremental list re-read.
4. Night capacity: 12 hours at 48 per minute gives 34,560 requests, and at 54 per minute gives 38,880. The core backfill is about 31,600 requests, plus list pages. At 80% it fits one night with about 9% spare. At 90% the spare is larger.

List re-read: confirm whether the incremental list re-read uses the target (default, as implemented) or the ceiling.

`internal/config` defaults `rate_limit_percent_day` to 50 and `rate_limit_percent_night` to 80. The day ceiling of 60 and the night ceiling of 90 are the comments on those fields. A set day value must be between 10 and 60. A set night value must be between 10 and 90. The old `rate_limit_percent` field is parsed and ignored.

## Timezone

Scheduling. Every schedule time is Brasília time, using the IANA zone `America/Sao_Paulo`. Brazil has had no daylight saving time since 2019, so the offset is UTC minus 3 all year. The code still uses the zone name, so a future rule change does not break it.

API timestamps. The product change log `dataHora` in the shipped `openapi.json` is a string described as ISO 8601, with example `2026-01-15T14:30:00` and no offset. A full pass over every date field in that file was not done for this edit. The zone the API uses is therefore not taken from the schema alone.

Confirmed. Product 5234 was created at 17:45:30 Brasília time. Its `dataCriacao` from `GET /produtos?codigo=5234` is `2026-10-29 17:45:30`, with no offset. The clock time matches Brasília exactly; UTC would show 20:45:30. Olist stores local Brasília time, without a zone marker.

Storage rule. Every Olist datetime is parsed by `replica.ParseTimestamp` with the zone `America/Sao_Paulo`, then stored as RFC 3339 with the America/Sao_Paulo offset (for example 2026-10-29T17:45:30-03:00). Date-only values stay DATE with no zone. Order dates (`dataCriacao` on `/pedidos`) are date-only; product dates carry a time.

Open point. The API date for product 5234 and order 408 is 2026-10-29, but the working date in the session is 2026-10-30. The time-of-day match settles the zone. The date needs the owner's confirmation.

## Embedded customer snapshots and current limitations

`orders` and `invoices` store the documented customer snapshot in `cliente_*` columns independently of the referenced contact. Invoice seller names are stored in `vendedor_nome`. List and detail payloads update carried snapshot members; an absent member preserves its previous value and an explicit null clears it. Snapshot values never update contacts.

Invoice list and detail writes replace `invoice_items` atomically, keyed by account, invoice and position; nullable item IDs are accepted and non-null IDs are unique per invoice. Independently fetched `invoice_item_details` rows survive replacement of the parent item array. This schema is not yet a complete mirror of all documented embedded objects.

Purchase-order documents keep contact snapshot fields in `purchase_order.contato_*`, category name/path in `categoria_nome` and `categoria_caminho_completo`, and product SKU and description in `purchase_order_item.produto_sku` and `produto_descricao`. Contact and product stubs are created only by account-scoped ID; snapshots do not update those entity rows. Purchase-order completeness remains interim; installment number is used as the current child key.
