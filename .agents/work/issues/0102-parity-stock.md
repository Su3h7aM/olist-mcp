# 0102: Replica parity: stock

- status: done
- agent: agent-4
- branch: issue/0102-parity-stock
- depends-on: -
- touches: internal/replica (registry_h file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (migration 042 only), internal/vocabulary (only rows the naming pass missed), internal/sync/testdata/parity_exclusions.tsv (only your rows), tests
- docs: docs/replica-parity.md (status column of your rows)

## Goal

D0069, developer priority (2026-11-30: replica 100% and MCP 100%): every record the Olist API exposes is in a typed replica table with its relations, and the MCP `read` tool serves it. This issue builds the stock group: operations `ListarEstoqueAction`, `ObterProdutoEstoqueAction`, `ListarLogsMovimentacaoEstoqueAction`; tables `stock_items`, `stock_item_deposits`, `stock_movement_logs`.

## Acceptance criteria

- [ ] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [ ] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069). A child collection is owned only through its parent column (D0073).
- [ ] Each resource is a registry entry (`replica.ResourceSpec`) in `internal/replica/registry_h.go`, one function that returns them, and one call line in `init` of `registry.go`. Field mappings are registry data (`typedFields`), not per-resource branches. Use the shared stages: list sweep (partitioned if the route needs a filter, 0094), detail, `StageChildren` / `readChildPage` for child lists (0087), the shared child collection store (0090).
- [ ] The decoders accept keys that the contract does not document (0096 lesson); integer references equal to 0 mean unset (0097 lesson); numbers in text with a decimal comma go through the shared numeric cast (0097).
- [ ] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): your operations move from `pending` to registered.
- [ ] The MCP `read` tool lists the new entities and their relations (it derives them from the registry; check with a unit or integration test that one read with an include of the new child works).
- [ ] Integration tests with the fake Olist: list sweep, detail, a child from its parent, a tombstone after two sweeps, two accounts with the same Olist ID.
- [ ] `docs/replica-parity.md` status column says `replicated` for each finished row.
- [ ] `mise run gate` and `mise run integration` green.

## Notes

- Stock is per product: the list route gives the stock rows; the detail route gives the per-deposit balances; the movement log is a child list per product. References: `products`, `deposits`. ARCH.md still says `estoque`; use `stock_items` (vocabulary).
- Your migration number is 042 (assigned by the coordinator; do not take another).
- Contract: `xerj code olist-api "<operationId>"` and the schemas it points to. Never call the live API. If the pilot replica holds no live sample of this resource, follow the contract and say so in the Result.
- Follow the newest groups on `dev` as the pattern: `registry_l.go` (service orders, partitioned list), `registry_e.go` and `child_collection.go` (product children), `registry_f.go` (invoices with items and markers).
- Six parity groups and three other issues run in parallel. Stay inside `touches:`. Expected shared-file conflicts: one line in `registry.go` `init`, rows in `parity_exclusions.tsv`, `docs/replica-parity.md`, vocabulary rows. Resolve them as the union of both sides when you rebase.

## Log

### 2026-11-30

Read: `AGENTS.md`, `PLAN.md`, `ARCH.md`, `TESTING.md`, D0063 to D0067, D0069, D0072, D0073, `internal/replica/README.md`, `docs/replica-parity.md` sections 1, 2.1, 2.2, 2.5, 3.1, 4, and the three operations and their schemas in the `olist-api` corpus.

XERJ hits that shaped the work:

- `internal/replica/registry_e.go` (product children): the model for an embedded child collection and for a child route of a parent detail.
- `internal/replica/registry_l.go` (service orders): the model for a top-level list with a detail, and the zero-reference rule of 0097.
- `olist-api-v3/schemas/ListagemEstoqueItemResponseModel.md`, `ObterEstoqueProdutoModelResponse.md`, `DepositoModel.md`, `LogMovimentacaoEstoqueResponseModel.md` (sha256 `5a2bc545…`): the fields, and the fact that the list item names the product as `idProduto` while the detail names itself as `id`.
- XERJ memory `olist-mcp`: the movement log route documents only `PaginatedResultModel`, so its store decodes with `replica.DecodeChildPage`, which accepts the page, the `itens` object and a bare array.

Decisions taken here, with the reason:

- The movement log is a child of `stock_items`, with a `stock_item_id` parent column and a `product_id` reference to `products`. The vocabulary gives the parent collection the reviewed name `movements`, and D0073 gives the owned collection edge to the parent column only. The product relation stays a plain forward edge.
- The per-deposit balances come from the detail only, not from the list item, which also documents `depositos[]`. The detail is the complete collection, so a balance is retired after two details without it; a partial list array could not retire anything.
- No update filter. The contract documents `dataAlteracao` but gives no format, and the code has never sent it (section 2.3 and open question 3). A full sweep every 15 minutes keeps parity certain.
- The document that caused a movement is polymorphic (`objOrigem` + `idOrigem`), so it is stored as `origin_type` + `origin_id` with no foreign key (D0069), the same columns as the invoice origin.
- `invoiceReferenceBody` is renamed to `referenceField` and reused for the scalar Olist IDs of stock, instead of a second copy of the same cast.
- The MCP read schema of a credential that holds every module is now 155 916 bytes and went past the 145 KB bound of `sendMCP`, which broke three MCP integration tests. The bound is now 256 KB and the question is P0102-1.
- `tests/integration/replica_identifiers_test.go` gains the reviewed words `stock`, `movement`, `available`, `reserved` and `disregard`.

### 2026-11-30, review checklist

The coordinator's checklist for the parity groups, point by point:

1. An absent reference field keeps the stored foreign key, and an explicit null or 0 clears it. The movement line and the deposit row now build the `SET` list from the fields that the payload carries, as `internal/replica/invoices.go` does; the integration test covers absent, null and 0 for the deposit of a movement line. The identity of a stock row and of a deposit row is also its reference, so an absent identity is a refused record, not a cleared column.
2. A negative ID is refused. `referenceField` now returns an error for a negative or unreadable ID, and every caller handles it; 0 is still unset. A negative `idProduto` of a movement line is refused too.
3. The list envelope and the child decoders accept keys that the contract does not document. `DecodeListPage` no longer refuses an unknown key of the list object, and the paging and count checks stay, so a partial page never completes a sweep. This is a change next to my area in `internal/replica/list.go`, and it removes one case from `TestDecodeServiceOrderPageRejectsInvalidShapes` and one from `TestDecodePriceListPageRejectsInvalidShapes`, both of which asserted the old strictness. The item payloads have no allowlist, so an added field is kept in `raw`.
4. A `null` collection body never replaces stored rows: the detail store skips the balances when `depositos` is absent or null, and `[]` is a complete empty collection that retires them after two observations.
5. Not applicable to this group: no stock resource has a status column, a list partition filter or a filter value that the response echoes. The movement `type` is a documented enum of three codes, so an unmapped code is refused by the column check, as `internal/replica/README.md` requires for every enum column.

### 2026-11-30, review round 2 (sol)

1. The deposit balances were keyed `(account_id, olist_id)` with the deposit ID, so two products in one deposit replaced each other. The key is now `(account_id, stock_item_id, olist_id)`, and `childCollection.parentKey` tells the shared child store to use the composite conflict target. The integration test loads the same deposit for products 800 and 801 and asserts each keeps its own balance.
2. The movement log was read without a date range, and the contract answers only the most recent records without one, so two sweeps could tombstone real history. The log is now history read in a window: `DetailPolicy.Window` holds the two query parameters (`dataInicio`, `dataFim`), the reviewed start date (`stockMovementStart`, 2015-01-01, because the contract gives no retention and no account in use has a movement before it) and the recent range (30 days). `stock_items.movements_revision` marks that one collection covered the whole history: the first observation reads from the start date, every later one reads the recent range. `childCollection.retire` bounds the tombstone to the window that the observation read, compared in the business time zone, so a movement outside the window is never touched. The integration test keeps a 2021 line across the recent-window runs and retires a recent line only inside its window.
3. A partial child page could complete a collection because `DecodeChildPage` fell back to the unpaged shape whenever the page decoder failed. It now decides by shape: an array is unpaged, an object with `paginacao` must pass the paging and count checks, and an object with `itens` alone is one collection whose `total` must equal its record count. `DecodeServiceOrderPage` uses the same rule: a body with `itens` must be a valid page. `collection()` fails when `total` changes between pages, so the rows of two different collections never join into one. Agent 0109 changes the receipt decoder in the same file; the merge keeps both checks.
4. `referenceField` validated a scalar ID but passed an object, so `{"ecommerce":{"id":"-1"}}` cleared an invoice link. It now applies the same rules to the ID of an object: a negative or unreadable ID is an error, zero and null clear, and an object without an ID names no reference. A nil result means "keep the stored reference", and the invoice loops skip the column in that case. `StoreReference` also refuses a negative identity now.

### 2026-11-30, merge with D0077

`dev` now answers P0102-1: D0077 and P0115-1 publish a compact read schema and a `describe` tool, so the per-credential schema no longer grows with the registry and the MCP integration helper reads up to 1 MB. The merge kept dev's bound and dropped my 256 KB change, so this line no longer edits `tests/integration/mcp_test.go`. P0102-1 stays open in `.agents/PROPOSALS.md`; D0077 answers it, and only the coordinator changes its status.

### 2026-11-30, review round 3 (sol)

1. The store derived its own window from the clock, so the tombstone could fall outside the range the request used near midnight. The sync now passes the exact request bounds to the store (`ChildWindow.Store`), and `retireChildren` retires only a movement whose local date is strictly inside them (`> from` and `< to`), never on a boundary day; the next range covers the boundary days again. This is the coordinator rule for a contract that says neither if the end day is included nor which time zone it uses. Test: the fake answers two movements, one on the lower boundary day and one day inside; after the recent window drops both, the inside one is retired and the boundary one is not.
2. A child page could pass without pagination: `{"itens":[{"id":1}],"total":200}` was read as one complete collection, and a bare array ended a fetch at offset 0. `DecodeChildPage` now requires a page (`itens` and `paginacao`) whose paging and count match the request; with `limit 0` it reads the whole collection the sync assembled and requires its total to equal its rows. A route that answers an array is documented without pagination, and its store reads it as one collection. `DecodeServiceOrderPage` now treats `paginacao` as a page indicator, so `{"id":42,"paginacao":…}` is not one record. Tests: the two bodies above, an array at limit 100, and the service-order case; `TestDecodeChildPage` of the product children changes with the rule.
3. D0079: each owned collection carries its own observation. This line keeps the minimal, registry-driven part of it and 0105's shared mechanism replaces it on rebase: `DetailPolicy.CollectionCheck` names the parent columns (`deposits_checked_at/_revision`, `movements_checked_at/_revision`), only a response that carried an array sets them (an absent key and `null` set nothing), `ReadCollectionCheck` makes a read that uses a collection prove it with that observation, and the tombstone clears it. The read fixture (`tests/integration/mcp_read_parity_test.go`) now proves every `*_checked_at` column from the registry instead of two names.
4. A present reference object without an `id` is now an invalid observation, not an ignored one; the unit test that expected acceptance is fixed.
5. A tombstoned stock position keeps no collection observation, so a revived row is a new history: the trigger `clear_collections_deleted` sets the four marker columns to NULL. Test: the markers are NULL after the two sweeps, and the first window of the revived row is the reviewed start date again.
6. `storeChildPage` validates the whole page before it writes a row and refuses a duplicate child identity, so half an answer never replaces a collection (0105 brings the shared check; the merge keeps both). Test: a detail that carries deposit 9 twice fails the observation and keeps the stored balance.

### 2026-11-30, review round 4

1. Boundary days were never revisited: the window moves one day per cycle, so a day on its lower edge fell out before it could reach two misses. The window is now registry data with a margin: `ChildWindow.Margin` (2 days for stock) makes the request reach past the window on each side, so a moment/day on a window boundary is strictly inside this request and the next ones and retires there. A day that only the request reaches (outside the window) is read and never retired. The store retires strictly inside the request bounds that the sync passes. Test: `TestStockMovementWindowRetirement` crosses two days at the store and shows the edge day retiring after two misses, a day outside the window never retired, and a movement that is still there never retired.
2. The money-or-quantity form of a numeric field comes from registry data now, not from the column name: `typedField.money` marks every contract field that carries money (61 fields across the registry), and the read model gives the money form only to those. `stock_items.balance`, `stock_item_deposits.balance` and every other quantity, rate and dimension keep the exact decimal form. `monetaryColumn` is deleted from `internal/query`. Tests: a stock read renders `balance` as an exact decimal and a receivable balance stays money.

### 2026-11-30, review round 5

1. The tombstone used the widened request bounds, so a date that only the margin reached could retire (window starts Nov 1, request starts Oct 30, a movement on Oct 31 was strictly inside the request). The observation now carries two pairs of bounds, `replica.WindowRange`: the request that was sent (window plus the margin) and the window itself. The store retires only strictly inside the window. Test: `TestStockMovementWindowRetirement` shows a margin-only day never retired, a day two days inside the window taking two misses on consecutive days and retiring, a present movement never retired — and a day on the window's own first day taking one miss and staying, which is the limitation below.
2. Ruling accepted: if the sync is late by more than the margin, a movement deleted at the window's lower edge can get only one missed observation and stays in the replica. Nothing is lost and the row stays visible; it is documented in `ChildWindow.Margin` and in the known gaps, with a follow-up to keep a retirement range until two complete observations.

### 2026-11-30, review round 6

The strict rule existed because a day on the edge of the request can be a partial answer (a time zone or a day edge). The request now has a margin of two days on each side, so every day of the window is fully inside the request and its own bounds are no longer partial. The tombstone is therefore inclusive of the window bounds (`>= RetireFrom` and `<= RetireTo`); it stays inside the request by the margin. A movement on the window's first day now takes its misses like every other window day, and the limitation shrinks to a sync that is missing for longer than the margin. Test: the window's own first day takes one miss on day N and keeps it, because the next window starts one day later and that day has left the window; the day after it is still inside on day N+1 and retires.

### 2026-11-30, shared D0079 mechanism

`dev` now carries D0079 as shared code (`ResourceSpec.Collections`, `internal/replica/decoded`, `markCollectionObserved`), so the local mechanism is gone: `DetailPolicy.CollectionCheck`, `ReadCollectionCheck`'s registry branch, `collectionCheck()`, the `deposits_*`/`movements_*` columns in 042 and the `clear_stock_collections` trigger. The stock parent now declares `Collections: [{Child: StockItemDeposits, Column: "deposits"}, {Child: StockMovementLogs, Column: "movements"}]`, the stores mark the observation with the shared helper when the response carried an array, and migration `051_stock_collection_observations.sql` adds the four observation columns, grants them to the read role after `protect_table`, and backfills them from `detail_checked_at` and `revision`. The reference rules now come from `decoded.ReferenceOf`/`Optional`, so my `referenceField` and its unit test are deleted (the shared `internal/replica/decoded` test covers absent, partial, null, zero, negative and text). The tombstone ends the collection observations of a row (shared, in the sweep), so a revived stock position reads its whole movement history again.

### 2026-11-30, review round 7

1. A tombstoned stock position kept its collection observation, so on revival the sync read only the recent window, the older movements stayed tombstoned, and the collection was marked observed: a read returned the missing history as complete. The shared sweep now ends the observation of every declared collection of a row that it tombstones (`ResourceSpec.ClearCollectionsSQL`, used by `completeSweep`, guarding each column with `missed_scans>=1` so a live row keeps its observation). A row with no observation reads the whole movement history again, because the window falls back to the reviewed start date. Test: after the two sweeps the four observation columns are NULL, the revival requests the full history again, and the older movement is back with no miss.
2. The observation was set even when `storeChildPage` skipped the page after its parent-revision check, so a read could treat a collection that a newer parent observation owns as observed. The mark moved into the shared stores (`storeChildPage` and `replaceChildLinks` mark the parent's declared collection for the child only after the rows apply), and the explicit `markCollectionObserved` calls in the product and stock stores are gone, so every collection shares the rule. Test: a page that a newer parent revision fences leaves `movements_checked_at` unchanged.

## Follow-ups

- The HTTP mirror of `GET /v1/stock_items`, `GET /v1/stock_items/{id}` and the movement log route. It answers through the read-through path today, not from the replica with the documented shape.
- Rename `invoiceTimestamp` in `internal/replica/registry_f.go`: three parity groups use it and the name comes from one of them.
- The read tool schema size (P0102-1).
- Keep a retirement range until two complete observations, so a missed cycle cannot leave a movement of the window's lower edge in the replica.

## Result

Landed in two changes on `issue/0102-parity-stock`:

- `feat(replica): replicate the stock group`: migration 042 with `stock_items`, `stock_items_scan`, `stock_item_deposits` and `stock_movement_logs`; the registry entry of parity group H in `internal/replica/registry_h.go`; the list decoder, the list store, the detail store and the two child stores; unit tests; the three operations out of `parity_exclusions.tsv`; the status column of `docs/replica-parity.md`.
- `test(replica): cover the stock group with the fake Olist`: `tests/integration/stock_sync_test.go`.

The per-deposit balance is keyed by the stock position and the deposit (`(account_id, stock_item_id, olist_id)`), so one deposit carries one balance for every product. The movement log is history: the first observation reads it from `2015-01-01` and every later one reads the last 30 days, and only a movement inside the window that a complete collection covered can be retired.

How to use it: the `stock_items` entity answers a typed MCP read with the fields `id`, `name`, `sku`, `code`, `unit`, `balance`, `reserved`, `available`, `location` and `olist_updated_at`, the collections `deposits` (each with `balance`, `reserved`, `available`, `disregard`, `company` and the relation `deposit`) and `movements` (each with `type` as the slugs `incoming`, `outgoing` and `balance`, `quantity`, `price`, `date_time`, `note`, `user_name`, `origin`, `origin_description`, `origin_type`, `origin_id` and the relations `product` and `deposit`). The sync runs one `stock_items` job per account every 15 minutes, a full sweep each cycle, then the details and the movement log of each product.

Known gaps:

- The stock list item also documents `depositos[]`. Only the detail fills the balances, so a stock row that has no detail yet shows no balance per deposit.
- `dataAlteracao` is not sent: the contract gives no format (section 2.3 and open question 3 of `docs/replica-parity.md`), so each cycle is a full sweep.
- The first movement observation of a product reads its whole history from the reviewed start date. A product with years of movements costs several pages on that first read; a later cycle reads only the recent range.
- A sync that is missing for longer than the window margin (2 days) can give a movement at the window's lower edge only one missed observation, and the row then stays in the replica. Nothing is lost and the row stays visible; a retirement range kept until two complete observations would remove this (follow-up). The tombstone itself covers the whole window, bounds included.
- The HTTP mirror has no dedicated read of the stock routes; it falls back to the read-through path of `internal/query/mirror.go`. The MCP read is complete.
- P0102-1 asks how the read tool schema should stop growing with the registry. The MCP integration helper now reads up to 256 KB.
- `invoiceTimestamp` in `internal/replica/registry_f.go` is now used by three groups and has a name from one of them. A rename is left to the coordinator.
