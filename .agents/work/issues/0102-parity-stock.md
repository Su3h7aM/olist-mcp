# 0102: Replica parity: stock

- status: in-progress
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
