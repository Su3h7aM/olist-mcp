# Olist replica: relational design

## Scope (current)

The current goal is a faithful replica of the data that Olist's API exposes, with every relationship the API provides. The replica stores facts as the API reports them, typed, and links them by their ids. Reports, metrics and analysis are deferred. Agents that use the MCP can do that analysis on top of the replica later.

Rules for this stage:

1. Store what the API returns, typed, with its ids and foreign keys.
2. Keep history wherever the API gives it: cost points by date, stock movements, change logs. The cost in effect at the time of a sale can be recovered from these rows. Any later margin report must use that cost, never the current cost.
3. Do not derive business facts (purchase counts, sales counts, stock posted) in this stage. Store the links the API gives, and record open business meanings in the docs.

## Purpose

The daemon keeps a local relational replica of the business data that Olist exposes through its read API for each connected account. The replica serves three purposes:

1. Agents query the local database first, with complex filters, joins and reports.
2. The owner keeps their own copy of the data, so a loss at Olist does not lose the business record.
3. The replica is a database, not a cache. Every documented field of every read endpoint maps to a typed column or a child table, and related records are linked with foreign keys.

## Decisions

1. **No raw JSON as data of record.** Responses are parsed and written as typed rows. Nothing stores a payload blob. Fields that Olist documents but the mapping does not cover are counted in a drift report and listed by name in diagnostics. They are not silently stored.
2. **Keys are per account.** Every entity table has `account_id` and `id` (Olist's integer id) as its primary key. Every foreign key is composite: `(account_id, ref_id)` references the parent's `(account_id, id)`. A row can therefore never point into another account.
3. **Foreign keys are enforced** (`PRAGMA foreign_keys = ON`).
4. **Forward references create stubs.** When a child row references a parent that has not been synced yet, the parent row is inserted with `is_stub = 1` and only the id, plus any name the child carries. The parent's real sync replaces the stub and sets `is_stub = 0`. Stubs keep integrity during a staged backfill, and they make missing data visible.
5. **Collections become child tables.** Arrays inside a parent (order items, installments, contact persons, product costs, product tags, and so on) are child tables. Each one has a composite foreign key to its parent with `ON DELETE CASCADE`. A detail write replaces a parent's children in one transaction. A list-only write never touches children.
6. **Types.** Strings are `TEXT`. Integers are `INTEGER`. Booleans are `INTEGER` 0/1 with a `CHECK`. Money is `INTEGER` cents, converted with rounding. A missing or invalid number is `NULL`, never zero. Quantities are `REAL`. Dates and times are UTC `TEXT` in RFC 3339, parsed from Olist's America/Sao_Paulo strings. An unparseable value is `NULL` and is counted.
7. **Enumerations.** Each documented enum gets a `CHECK` constraint with the values from the API schema. Unknown values are rejected by the mapper and counted, so they do not corrupt the table.
8. **Names.** Table and column names are English snake_case. The mapping from each Olist field to its column is documented in `docs/replica-schema.md`.
9. **Read-only.** The replica mirrors GET endpoints only. Write endpoints are out of scope, because mirroring must never change Olist.
10. **Binary and link endpoints are not mirrored.** These are `/notas/{id}/xml`, `/notas/{id}/comprovante`, `/notas/{id}/link`, and `/expedicao/.../etiquetas`.
11. **Deletions.** A sync never hard-deletes a row. A complete full pass that no longer finds a row sets `deleted_at`.
12. **Sync metadata.** Each entity table has `synced_at` (UTC) and `is_stub`. A small `sync_coverage` table records each endpoint's status.

## Census (account yes, 2026-10-30)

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

## Entity registry (shared tables)

These tables are referenced from several domains, so they are defined once, first: `contacts` (contatos), `products` (produtos), `sellers` (vendedores), `users` (usuarios), `deposits` (depositos), `payment_methods` (formas-pagamento), `receipt_methods` (formas-recebimento), `receipt_means` (meios-recebimento), `shipping_methods` (formas-envio), `intermediaries` (intermediadores), `categories` (categorias), `brands` (marcas), `tags` (tags), `tag_groups` (grupos-tags), `price_lists` (listas-precos), `bank_accounts` (contas-bancarias), `financial_accounts` (contas-financeiras), `revenue_expense_categories` (categorias-receita-despesa), `contact_types` (contatos/tipos), `sales_channels` (the `ecommerce` object on orders and invoices).

## Domains and stages

Stage 0, reference data (lists are small, so these are cheap): the registry dimension tables and their lists, plus `/info`, `/servicos`, `/crm/estagios`, `/orcamentos/modelos`.

Stage 1, master data: `/produtos` (list, then one detail per product), `/estoque` (list only), `/contatos` (list first, then detail per contact in the background).

Stage 2, sales and fiscal: `/pedidos` (list, then detail for items and payments), `/notas` (list includes items), `/separacao` (list, then detail), `/expedicao` (list, then detail), `/orcamentos` (list, then detail), `/crm/assuntos` with its actions and notes.

Stage 3, finance and purchasing: `/contas-pagar` and `/contas-receber` (list, then detail with installments and receipts), `/caixa` (list), `/extratos-bancarios`, `/ordem-compra` (list includes items), `/ordem-servico` (synced by date filter).

Stage 1 also includes the inventory facts that reports depend on: `/produtos/{id}/custos` and `/estoque/{id}/logs-movimentacao`, one request per product each. See `docs/replica-inventory.md`.

Stage 4, per-record logs and markers: `/produtos/{id}/logs-alteracao` (product change audit) and every `marcadores` endpoint. These are one request per record and run last, inside the rate budget.

Account-level and rarely changing data (`/info`, `/usuarios`, `/depositos`, `/categorias`, `/formas-*`, `/meios-recebimento`) runs once per day.

## Cost and budget

The full backfill is about 24,500 requests. Most of that is one detail request per product (3,046), per contact (17,145), per receivable or payable (2,182), and per order and budget (about 570). Contacts dominate the cost, so they are staged: the list gives every contact id and the fields it carries in the first pass, and detail follows in the background.

At 60 requests per minute (the account's observed limit), the full backfill is about 7 hours of background work. At the planned share of 60% (36 per minute) it is about 11 hours. Incremental passes after the first backfill are much smaller, because the list endpoints accept change filters.

## Confirmed by the user

- Contacts are staged: list first, detail later in the background. A `get_record` on a contact still in list-only state fetches its detail on demand.
- The replica is read-only for now. A two-way sync may come later; it is not designed here.
- The owner needs a log system that shows what is done and what is left (see next section).

## Sync log and progress

Two views, both backed by the database, so the admin dashboard and the CLI read the same facts.

1. **Progress per endpoint** (`sync_progress`, one row per account and endpoint): expected total reported by Olist (nullable when Olist reports none), rows done, stub rows still pending detail, current stage, state (`pending`, `running`, `paused`, `done`, `error`), last success, last error message, and the time of the next attempt. The dashboard shows this table as "done" and "left" per endpoint, with a percentage when a total is known.
2. **Event log** (`sync_event`, append-only, one row per batch or state change): account, endpoint, event kind, counts (fetched, written, stubbed, rejected, dropped by the mapper), request count, rate-limit headers seen, duration, and a short message. Old events are pruned after a set age. Secrets and personal data are never written to this table.

The CLI log prints one line per batch and one summary line per stage. The dashboard reads the same two tables. No data is stored in the log beyond counts and error text.

Rejected values (an enum not in the schema, an unparseable date) are counted per field in `sync_event` and listed in diagnostics. They are never silently dropped.

## Enrichment model (proposed)

Every entity with a detail endpoint has two levels.

- **Skeleton (`detail_state = 'list'`):** the key and the fields the list endpoint returns. A full list pass creates it. Lists are cheap: contacts take about 172 requests at 100 per page, products about 31.
- **Complete (`detail_state = 'detail'`):** one detail fetch has run. `detail_synced_at` records when. A record is stale when the list shows a newer change timestamp than `detail_synced_at`.

Rules:

1. A list refresh never writes NULL over a detail field. It updates only the fields the list carries and `list_seen_at`. When the list shows a newer change, the record is marked stale.
2. Enrichment is one detail fetch per record, written in one transaction. Children are replaced in that transaction, and `detail_state` becomes `detail`.
3. An agent read of a record in skeleton state fetches its detail first, stores it, then answers. If Olist is slow, the read waits up to a timeout (proposed 5 s) and otherwise returns the skeleton with a note that enrichment is queued.
4. Order processing: when an order's detail is fetched, its customer and product references already exist as skeletons from the list pass. Stubs remain only for references the list did not return. Each stub is counted.
5. Daytime: on-demand reads and the cheap incremental list refresh only. No background detail enrichment during the day.
6. Night window (18:00 to 06:00, Brasília time, `America/Sao_Paulo`): the background queue enriches stale records first, then skeletons in priority order (orders, products, contacts, finance, logs). An agent request interrupts the batch at the next request boundary and takes priority.

Capacity. Core detail requests are about 25,500 (contacts 17,145, products 3,046, payables 1,364, receivables 818, purchase orders 1,236, invoices 1,288, orders 395, quotes 177, and smaller lists). Stage 4 logs and markers add several thousand more.

| Night share | Requests per minute | Core in 12 h | Core in 10 h |
| --- | --- | --- | --- |
| 60% | 36 | about 25,900 (just fits) | about 21,600 (does not fit) |
| 70% | 42 | about 30,200 | about 25,200 (fits) |
| 80% | 48 | about 34,600 | about 28,800 |

The night share is set in "Rate budget" below. The 70% proposal in the table above is superseded.

Progress view: the dashboard shows, per entity, skeleton count, complete count and stale count, so "done" and "left" are visible.

## Rate budget

The Olist limit is per account, and other apps on the same account share it. The value comes from the `X-RateLimit-Limit` header, currently 60 per minute for reads. Every target is a share of that header value, so the targets follow the account's real limit.

| Period (Brasília time) | Background target | Ceiling | Requests per minute at a 60 limit |
| --- | --- | --- | --- |
| 06:00 to 18:00 | 50%, the hard cap on background work | 60%, agent reads and list refresh only | 30 target, 36 ceiling |
| 18:00 to 06:00 | 80%, the hard cap on background work | 90%, agent reads only | 48 target, 54 ceiling |

Rules:

1. The target caps background work: background reads never exceed it, with or without agent activity. The ceiling is for agent reads only. The reserve between target and ceiling is the unused part of the ceiling that agents can use while background stays under target.
2. The controller reads `X-RateLimit-Remaining` on every response. When other apps use the quota, the remaining count falls faster than our own requests explain, and background work slows. The target is never exceeded.
3. Daytime capacity: 12 hours at 30 per minute gives about 21,600 requests, for on-demand reads and the incremental list refresh.
4. Night capacity: 12 hours at 48 per minute gives 34,560 requests, and at 54 per minute gives 38,880. The core backfill is about 31,600 requests, plus list pages. At 80% it fits one night with about 9% spare. At 90% the spare is larger.

List refresh: confirm whether incremental list refresh uses the target (default, as implemented) or the ceiling.

## Timezone

Scheduling. Every schedule time is Brasília time, using the IANA zone `America/Sao_Paulo`. Brazil has had no daylight saving time since 2019, so the offset is UTC minus 3 all year. The code still uses the zone name, so a future rule change does not break it.

API timestamps. The Olist docs do not state a time zone for dates. In the OpenAPI schema, date fields are plain strings with no format and no offset. The product change log `dataHora` is described as ISO 8601, with no offset. Filter dates are `Y-m-d`, with no zone. The zone the API uses is therefore unknown, and it is not assumed.

Confirmed. Product 5234 was created at 17:45:30 Brasília time. Its `dataCriacao` from `GET /produtos?codigo=5234` is `2026-10-29 17:45:30`, with no offset. The clock time matches Brasília exactly; UTC would show 20:45:30. Olist stores local Brasília time, without a zone marker.

Storage rule. Every Olist datetime is parsed by one function with the zone `America/Sao_Paulo`, then stored as RFC 3339 with the America/Sao_Paulo offset (for example 2026-10-29T17:45:30-03:00). Date-only values stay DATE with no zone. Order dates (`dataCriacao` on `/pedidos`) are date-only; product dates carry a time.

Open point. The API date for product 5234 and order 408 is 2026-10-29, but the working date in the session is 2026-10-30. The time-of-day match settles the zone. The date needs the owner's confirmation.
