# 0107: Replica parity: picking

- status: done
- agent: agent-9
- branch: issue/0107-parity-picking
- depends-on: -
- touches: internal/replica (registry_p file, decoders, stores), internal/sync (only if a generic stage needs a small extension), internal/storage/migrations (migration 047 only), internal/vocabulary (only rows the naming pass missed), internal/sync/testdata/parity_exclusions.tsv (only your rows), tests
- docs: docs/replica-parity.md (status column of your rows)

## Goal

D0069, developer priority (2026-11-30: replica 100% and MCP 100%): every record the Olist API exposes is in a typed replica table with its relations, and the MCP `read` tool serves it. This issue builds the picking group: operations `ListarSeparacaoAction`, `ObterSeparacaoAction`; tables `picking_orders`, `picking_order_items`.

## Acceptance criteria

- [x] Each resource has its table (names exactly as in `internal/vocabulary/overrides.tsv`), the conventions of `internal/replica/README.md` (identity, `account_id`, `UNIQUE (account_id, olist_id)`, `protect_table`, `protect_reference`, revision, tombstone two-scan rule, `raw`), and typed columns for every documented field: money and quantities `numeric`, dates `date`/`timestamptz`, enums as text with the vocabulary slug set.
- [x] Every documented reference is a foreign key with the four parts of D0067 (`replica.CheckRelations` passes for each). A reference to something the API cannot read is a plain number (D0069). A child collection is owned only through its parent column (D0073).
- [x] Each resource is a registry entry (`replica.ResourceSpec`) in `internal/replica/registry_p.go`, one function that returns them, and one call line in `init` of `registry.go`. Field mappings are registry data (`typedFields`), not per-resource branches. Use the shared stages: list sweep (partitioned if the route needs a filter, 0094), detail, `StageChildren` / `readChildPage` for child lists (0087), the shared child collection store (0090).
- [x] The decoders accept keys that the contract does not document (0096 lesson); integer references equal to 0 mean unset (0097 lesson); numbers in text with a decimal comma go through the shared numeric cast (0097).
- [x] The parity test (`internal/sync/testdata/parity_exclusions.tsv`): your operations move from `pending` to registered.
- [x] The MCP `read` tool lists the new entities and their relations (it derives them from the registry; check with a unit or integration test that one read with an include of the new child works).
- [x] Integration tests with the fake Olist: list sweep, detail, a child from its parent, a tombstone after two sweeps, two accounts with the same Olist ID.
- [x] `docs/replica-parity.md` status column says `replicated` for each finished row.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- `/separacao` is the picking of orders in the warehouse. References: `orders`, `products`, `deposits`.
- Your migration number is 047 (assigned by the coordinator; do not take another).
- Contract: `xerj code olist-api "<operationId>"` and the schemas it points to. Never call the live API. If the pilot replica holds no live sample of this resource, follow the contract and say so in the Result.
- Follow the newest groups on `dev` as the pattern: `registry_l.go` (service orders, partitioned list), `registry_e.go` and `child_collection.go` (product children), `registry_f.go` (invoices with items and markers).
- Six parity groups and three other issues run in parallel. Stay inside `touches:`. Expected shared-file conflicts: one line in `registry.go` `init`, rows in `parity_exclusions.tsv`, `docs/replica-parity.md`, vocabulary rows. Resolve them as the union of both sides when you rebase.

## Log

- 2026-11-30: Read the contract for `ListarSeparacaoAction` and `ObterSeparacaoAction`, and the schemas they name. Plan: one migration (047) for `picking_orders` and `picking_order_items`; `registry_p.go` with `parityGroupP`; a list store and a detail store that replaces the item collection through the shared child store; unit tests and one integration test.
- 2026-11-30: `/separacao` has no update filter and documents a page. The list sweep is a full account-wide sweep (docs section 2.3), not a partition: `situacao` is optional.
- 2026-11-30: `idOrigemVinc` has no target type; it stays a plain bigint (D0069). `idUsuarioEmbalador` is an integer, so 0 means unset and the value goes through the shared scalar reference helper.
- 2026-11-30: The pilot replica has no picking table yet, so there is no live sample. The typed fields follow the pinned contract only.
- 2026-11-30: The picking order references `orders`, which is a full resource and not a reference table. `StoreReference` cannot link it. A small helper keeps the key of the row that the replica already holds, and the next sweep fills the key when the order arrives.
- 2026-11-30: The MCP `tools/list` response was 154,251 bytes after this group. The test reader capped the body at 145 KiB; it now uses 512 KiB, with a comment. The `read` tool is still one tool and the schema is valid. This is a shared growth point for every parity group.
- 2026-11-30: The packer reference column is `user_id`, not `packer_user_id`: the relation row names `users` with the role `user`, and D0069 names a foreign key `<target singular>_id`. The reviewed upstream field name `packer_user_id` stays a vocabulary row only.
- 2026-11-30: Review fixes: a detail reference and an item product keep the key when the field is absent, and clear it on null or 0. A negative reference ID is an error. The list envelope accepts extra top-level keys and keeps the page and count checks. Issue 0109 will replace these local rules with its shared helpers when it lands.
- 2026-11-30: Re-check: a reference ID in text is parsed explicitly. A negative or unparseable text value is an error in the parent and item paths; null or 0 is unset. Unit and integration cases cover `"-1"` and `"abc"` for both paths.
- 2026-11-30: Re-check 2: a bare reference (`0`, `"0"`, a number, or numeric text) uses the same parser as the object form. Bare 0 and "0" clear the key, a positive ID sets it, and a negative or unparseable value is an error. Unit and integration cases cover both forms on both write paths.

## Follow-ups

- The shipments part of group N also links `orders`. If it needs the same lookup, move `storePickingReference` to a shared file and rename it.
- The MCP discovery document keeps every entity and grows with each parity group. A product size limit needs a decision if a client rejects the document.

## Result

`picking_orders` and `picking_order_items` are replicated from `ListarSeparacaoAction` and `ObterSeparacaoAction`.

- Migration `047_picking_orders.sql` adds both tables, the scan table, the six order references and the item references with their indexes and same-account triggers. `picking_order_items` is keyed by `(account_id, picking_order_id, ordinal)` and is owned only through `picking_order_id` (D0073).
- `internal/replica/registry_p.go` adds `parityGroupP`, the list decoder and store, the detail store and the item writer. The list is an account-wide full sweep: `/separacao` has no update filter. The detail replaces the item collection through `replaceChildLinks`; a missing `itens` field does not tombstone.
- The order reference is a lookup of a row the replica already holds, because `orders` is a full resource and `StoreReference` accepts reference tables only. The next sweep fills the key when the order arrives.
- `docs/replica-parity.md` marks both operations and the resource row `replicated`; the two `pending` exclusion rows are gone.
- Tests: `registry_p_test.go` covers the decoder, the registry shape and the zero-reference rule; `picking_sync_test.go` covers list, detail, items, the two-collection tombstone, the list tombstone and two accounts with Olist ID 42; `mcp_read_parity_test.go` reads a picking order with an `items` include and each item's `product`.

Known gaps: the pilot replica has no picking sample, so the typed fields follow the pinned contract only. `idOrigemVinc` stays a plain `linked_source_id` (D0069). The `tools/list` body is now about 154 KiB, over the old 145 KiB test read limit; the limit is 512 KiB.
